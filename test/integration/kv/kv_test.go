//go:build integration

package kv_integration

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/commands"
	"github.com/ark4ne/aerodis/internal/keymap"
	"github.com/ark4ne/aerodis/internal/resp"
	"github.com/ark4ne/aerodis/test/integration/aerohelper"
)

const (
	testNamespace = "reddlx"
	testSet       = "kv"
)

var (
	initOnce  sync.Once
	respAddr  string
	terminate func()
	initErr   error
)

func TestMain(m *testing.M) {
	if os.Getenv("SKIP_INTEGRATION") == "1" {
		os.Exit(0)
	}
	code := m.Run()
	if terminate != nil {
		terminate()
	}
	os.Exit(code)
}

func setup(t *testing.T) string {
	t.Helper()
	initOnce.Do(start)
	if initErr != nil {
		t.Fatalf("bootstrap: %v", initErr)
	}
	return respAddr
}

func start() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	ep, err := aerohelper.Start(ctx)
	if err != nil {
		initErr = fmt.Errorf("aerospike: %w", err)
		return
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client, err := aero.Connect(ctx, aero.Config{
		Hosts:          []aero.Host{{Name: ep.Host, Port: ep.Port}},
		Namespace:      testNamespace,
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    time.Second,
		WriteTimeout:   time.Second,
	}, logger)
	if err != nil {
		ep.Terminate()
		initErr = fmt.Errorf("aero.Connect: %w", err)
		return
	}

	translator := &keymap.FlatTranslator{Namespace: testNamespace, Set: testSet}

	registry := commands.NewRegistry()
	tracker := commands.NewTracker()
	(&commands.Meta{ServerName: "aerodis-it", Version: "test", Tracker: tracker}).Register(registry)
	(&commands.KV{Aero: client, Translator: translator, Logger: logger}).Register(registry)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = client.Close()
		ep.Terminate()
		initErr = err
		return
	}

	srv := &resp.Server{
		Addr:     ln.Addr().String(),
		Logger:   logger,
		Registry: registry,
		Tracker:  tracker,
		Listener: ln,
	}

	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan struct{})
	go func() {
		_ = srv.Run(srvCtx, 2*time.Second)
		close(srvDone)
	}()

	// petit ping pour que le port soit prêt
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, derr := net.Dial("tcp", ln.Addr().String())
		if derr == nil {
			_ = c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	respAddr = ln.Addr().String()
	terminate = func() {
		srvCancel()
		<-srvDone
		_ = client.Close()
		ep.Terminate()
	}
}

func newGoRedis(t *testing.T) *redis.Client {
	t.Helper()
	c := redis.NewClient(&redis.Options{
		Addr:     setup(t),
		Protocol: 3,
	})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestKV_SetGet_RoundTrip(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	require.Equal(t, "OK", c.Set(ctx, "set:1", "hello", 0).Val())

	got, err := c.Get(ctx, "set:1").Result()
	require.NoError(t, err)
	require.Equal(t, "hello", got)
}

func TestKV_Get_Missing(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := c.Get(ctx, "set:absent-"+strconv.FormatInt(time.Now().UnixNano(), 36)).Result()
	require.ErrorIs(t, err, redis.Nil)
}

func TestKV_Set_BinarySafe(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	value := make([]byte, 256)
	for i := range value {
		value[i] = byte(i)
	}
	require.Equal(t, "OK", c.Set(ctx, "bin:1", value, 0).Val())

	got, err := c.Get(ctx, "bin:1").Bytes()
	require.NoError(t, err)
	require.Equal(t, value, got)
}

func TestKV_Set_EX(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// EX 1s : juste après écriture la clé existe, après 1.5s elle a expiré.
	require.Equal(t, "OK", c.Set(ctx, "ttl:1", "fugace", time.Second).Val())
	got, err := c.Get(ctx, "ttl:1").Result()
	require.NoError(t, err)
	require.Equal(t, "fugace", got)

	time.Sleep(1500 * time.Millisecond)
	_, err = c.Get(ctx, "ttl:1").Result()
	require.ErrorIs(t, err, redis.Nil)
}

func TestKV_Set_NX_OnlyCreates(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	key := "nx:1-" + strconv.FormatInt(time.Now().UnixNano(), 36)

	ok, err := c.SetNX(ctx, key, "v1", 0).Result()
	require.NoError(t, err)
	require.True(t, ok, "premier NX doit poser la clé")

	ok, err = c.SetNX(ctx, key, "v2", 0).Result()
	require.NoError(t, err)
	require.False(t, ok, "second NX doit échouer")

	require.Equal(t, "v1", c.Get(ctx, key).Val())
}

func TestKV_Set_XX_OnlyUpdates(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	key := "xx:1-" + strconv.FormatInt(time.Now().UnixNano(), 36)

	ok, err := c.SetXX(ctx, key, "v1", 0).Result()
	require.NoError(t, err)
	require.False(t, ok, "XX sur clé absente doit échouer")

	require.Equal(t, "OK", c.Set(ctx, key, "initial", 0).Val())

	ok, err = c.SetXX(ctx, key, "updated", 0).Result()
	require.NoError(t, err)
	require.True(t, ok, "XX sur clé présente doit réussir")
	require.Equal(t, "updated", c.Get(ctx, key).Val())
}

func TestKV_Exists_Counts(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	require.Equal(t, "OK", c.Set(ctx, "ex:a", "1", 0).Val())
	require.Equal(t, "OK", c.Set(ctx, "ex:b", "1", 0).Val())

	n, err := c.Exists(ctx, "ex:a", "ex:b", "ex:absent").Result()
	require.NoError(t, err)
	require.Equal(t, int64(2), n)

	// duplicates : doivent compter plusieurs fois
	n, err = c.Exists(ctx, "ex:a", "ex:a", "ex:a").Result()
	require.NoError(t, err)
	require.Equal(t, int64(3), n)
}

func TestKV_Del_Multi(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for _, k := range []string{"del:a", "del:b", "del:c"} {
		require.Equal(t, "OK", c.Set(ctx, k, "x", 0).Val())
	}

	n, err := c.Del(ctx, "del:a", "del:b", "del:absent").Result()
	require.NoError(t, err)
	require.Equal(t, int64(2), n)

	// "del:c" toujours là
	require.Equal(t, "x", c.Get(ctx, "del:c").Val())
}

func TestKV_PHPRedisFlow(t *testing.T) {
	// Reproduit le scénario phpredis du smoke test, mais avec go-redis.
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	require.Equal(t, "PONG", c.Ping(ctx).Val())
	require.Equal(t, "OK", c.Set(ctx, "smoke:1", "hello", 0).Val())
	require.Equal(t, "hello", c.Get(ctx, "smoke:1").Val())

	n, err := c.Exists(ctx, "smoke:1").Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	n, err = c.Del(ctx, "smoke:1").Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	_, err = c.Get(ctx, "smoke:1").Result()
	require.ErrorIs(t, err, redis.Nil)
}
