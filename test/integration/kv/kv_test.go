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
	"strings"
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
	stats := commands.NewStats("integration-test")
	(&commands.Meta{ServerName: "aerodis-it", Version: "test", Tracker: tracker}).Register(registry)
	(&commands.KV{Aero: client, Translator: translator, Logger: logger}).Register(registry)
	(&commands.Ops{
		Aero:       client,
		Tracker:    tracker,
		Stats:      stats,
		Version:    "test",
		Mode:       "standalone",
		Role:       "master",
		Port:       0,
		MaxClients: 100,
		Namespace:  testNamespace,
	}).Register(registry)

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
		Stats:    stats,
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
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	// Clé unique pour éviter les courses entre runs.
	key := "ttl:" + strconv.FormatInt(time.Now().UnixNano(), 36)

	// EX 2s : juste après écriture la clé existe, après 3s elle a expiré.
	// Marge volontairement large : Aerospike + go-redis arrondissent à la seconde
	// près, donc EX 1s+sleep 1.5s laisse une fenêtre flake.
	require.Equal(t, "OK", c.Set(ctx, key, "fugace", 2*time.Second).Val())
	got, err := c.Get(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, "fugace", got)

	time.Sleep(3 * time.Second)
	_, err = c.Get(ctx, key).Result()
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

func TestOps_Info(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := c.Info(ctx).Result()
	require.NoError(t, err)
	for _, want := range []string{
		"# Server",
		"redis_version:",
		"# Clients",
		"connected_clients:",
		"# Stats",
		"total_connections_received:",
	} {
		require.Containsf(t, out, want, "INFO doit contenir %q", want)
	}
}

func TestOps_Info_Section(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := c.Info(ctx, "server").Result()
	require.NoError(t, err)
	require.Contains(t, out, "redis_version:")
	require.NotContains(t, out, "# Clients")
}

func TestOps_DBSize(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	n, err := c.DBSize(ctx).Result()
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, int64(0))
}

func TestOps_ConfigGet(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := c.ConfigGet(ctx, "maxmemory*").Result()
	require.NoError(t, err)
	require.Equal(t, "0", res["maxmemory"])
	require.Equal(t, "noeviction", res["maxmemory-policy"])
}

func TestOps_ConfigSet_NotSupported(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := c.ConfigSet(ctx, "maxmemory", "100mb").Result()
	require.Error(t, err)
	require.Contains(t, err.Error(), "not supported")
}

// ---- EPIC-05 : commandes étendues ------------------------------------

func TestKV_TTL_AndPersist(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	key := "ttl:" + strconv.FormatInt(time.Now().UnixNano(), 36)

	// Clé absente → TTL=-2
	d, err := c.TTL(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, time.Duration(-2), d) // go-redis garde -2 en raw ns

	// Clé sans TTL → TTL=-1
	require.Equal(t, "OK", c.Set(ctx, key, "v", 0).Val())
	d, err = c.TTL(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, time.Duration(-1), d)

	// EXPIRE 60 → TTL ∈ [58..60]
	ok, err := c.Expire(ctx, key, 60*time.Second).Result()
	require.NoError(t, err)
	require.True(t, ok)

	d, err = c.TTL(ctx, key).Result()
	require.NoError(t, err)
	require.GreaterOrEqual(t, d, 58*time.Second)
	require.LessOrEqual(t, d, 60*time.Second)

	// PERSIST → TTL=-1 à nouveau
	ok, err = c.Persist(ctx, key).Result()
	require.NoError(t, err)
	require.True(t, ok)
	d, _ = c.TTL(ctx, key).Result()
	require.Equal(t, time.Duration(-1), d)
}

func TestKV_PExpire_Milliseconds(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	key := "pexp:" + strconv.FormatInt(time.Now().UnixNano(), 36)
	require.Equal(t, "OK", c.Set(ctx, key, "v", 0).Val())

	ok, err := c.PExpire(ctx, key, 10*time.Second).Result()
	require.NoError(t, err)
	require.True(t, ok)

	pttl, err := c.PTTL(ctx, key).Result()
	require.NoError(t, err)
	require.Greater(t, pttl, 8*time.Second)
}

func TestKV_Expire_NegativeDeletes(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	key := "exneg:" + strconv.FormatInt(time.Now().UnixNano(), 36)
	require.Equal(t, "OK", c.Set(ctx, key, "v", 0).Val())

	ok, err := c.Expire(ctx, key, -1*time.Second).Result()
	require.NoError(t, err)
	require.True(t, ok)

	_, err = c.Get(ctx, key).Result()
	require.ErrorIs(t, err, redis.Nil)
}

func TestKV_MGet_MSet(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	require.Equal(t, "OK", c.MSet(ctx, "mg:a", "1", "mg:b", "2", "mg:c", "3").Val())

	out, err := c.MGet(ctx, "mg:a", "mg:absent", "mg:c").Result()
	require.NoError(t, err)
	require.Len(t, out, 3)
	require.Equal(t, "1", out[0])
	require.Nil(t, out[1])
	require.Equal(t, "3", out[2])
}

func TestKV_Counters_Atomic(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	key := "cnt:" + strconv.FormatInt(time.Now().UnixNano(), 36)

	// INCR sur clé absente → 1
	n, err := c.Incr(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	// INCR ×3 → 4
	for i := 0; i < 3; i++ {
		_, err := c.Incr(ctx, key).Result()
		require.NoError(t, err)
	}
	n, err = c.Get(ctx, key).Int64()
	require.NoError(t, err)
	require.Equal(t, int64(4), n)

	// INCRBY 10
	n, err = c.IncrBy(ctx, key, 10).Result()
	require.NoError(t, err)
	require.Equal(t, int64(14), n)

	// DECRBY 5
	n, err = c.DecrBy(ctx, key, 5).Result()
	require.NoError(t, err)
	require.Equal(t, int64(9), n)

	// DECR
	n, err = c.Decr(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, int64(8), n)
}

func TestKV_INCR_NonInteger(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	key := "cnt-bad:" + strconv.FormatInt(time.Now().UnixNano(), 36)
	require.Equal(t, "OK", c.Set(ctx, key, "hello", 0).Val())

	_, err := c.Incr(ctx, key).Result()
	require.Error(t, err)
	require.Contains(t, err.Error(), "not an integer")
}

func TestKV_Type(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	key := "type:" + strconv.FormatInt(time.Now().UnixNano(), 36)

	require.Equal(t, "none", c.Type(ctx, key).Val())
	require.Equal(t, "OK", c.Set(ctx, key, "v", 0).Val())
	require.Equal(t, "string", c.Type(ctx, key).Val())
}

func TestKV_Setex_Getset(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	key := "sex:" + strconv.FormatInt(time.Now().UnixNano(), 36)
	require.Equal(t, "OK", c.SetEx(ctx, key, "v1", 60*time.Second).Val())

	d, err := c.TTL(ctx, key).Result()
	require.NoError(t, err)
	require.LessOrEqual(t, d, 60*time.Second)
	require.Greater(t, d, 30*time.Second)

	old, err := c.GetSet(ctx, key, "v2").Result()
	require.NoError(t, err)
	require.Equal(t, "v1", old)
	require.Equal(t, "v2", c.Get(ctx, key).Val())
}

func TestKV_Getex_Getdel(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	key := "gex:" + strconv.FormatInt(time.Now().UnixNano(), 36)
	require.Equal(t, "OK", c.Set(ctx, key, "hello", 60*time.Second).Val())

	// GETEX PERSIST → TTL retiré
	got, err := c.GetEx(ctx, key, 0).Result() // 0 = PERSIST en go-redis v9
	require.NoError(t, err)
	require.Equal(t, "hello", got)
	d, _ := c.TTL(ctx, key).Result()
	require.Equal(t, time.Duration(-1), d)

	// GETDEL → retourne valeur et supprime
	got, err = c.GetDel(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, "hello", got)
	_, err = c.Get(ctx, key).Result()
	require.ErrorIs(t, err, redis.Nil)
}

func TestKV_Scan_ReturnsKeys(t *testing.T) {
	c := newGoRedis(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Pose quelques clés avec préfixe unique pour ce test.
	prefix := "scan-" + strconv.FormatInt(time.Now().UnixNano(), 36) + ":"
	for i := 0; i < 5; i++ {
		require.Equal(t, "OK", c.Set(ctx, prefix+strconv.Itoa(i), "v", 0).Val())
	}

	// SCAN 0 MATCH <prefix>*
	keys, cursor, err := c.Scan(ctx, 0, prefix+"*", 100).Result()
	require.NoError(t, err)
	require.Equal(t, uint64(0), cursor, "cursor should be 0 (single-shot scan v1)")
	require.GreaterOrEqual(t, len(keys), 5)
	for _, k := range keys {
		require.True(t, strings.HasPrefix(k, prefix), "clé hors filter: %q", k)
	}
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
