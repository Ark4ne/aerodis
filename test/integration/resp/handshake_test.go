//go:build integration

package resp_integration

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/ark4ne/aerodis/internal/commands"
	"github.com/ark4ne/aerodis/internal/resp"
)

// startServer démarre un Server RESP sur un port libre avec uniquement les
// handlers Meta (pas besoin d'Aerospike pour ces tests).
func startServer(t *testing.T) (string, func()) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	registry := commands.NewRegistry()
	tracker := commands.NewTracker()
	(&commands.Meta{
		ServerName: "aerodis-test",
		Version:    "0.0.0-test",
		Tracker:    tracker,
	}).Register(registry)

	srv := &resp.Server{
		Addr:     ln.Addr().String(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry: registry,
		Tracker:  tracker,
		Listener: ln,
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = srv.Run(ctx, 2*time.Second)
		close(done)
	}()

	// attente que le port accepte
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	return ln.Addr().String(), func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("server.Run n'a pas terminé")
		}
	}
}

func TestHandshake_GoRedis(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Protocol: 3,
	})
	defer client.Close()

	require.Equal(t, "PONG", client.Ping(ctx).Val())

	id, err := client.ClientID(ctx).Result()
	require.NoError(t, err)
	require.Greater(t, id, int64(0))

	// go-redis v9 n'expose pas ClientSetName publiquement : on passe par Do.
	res, err := client.Do(ctx, "CLIENT", "SETNAME", "aerodis-test").Text()
	require.NoError(t, err)
	require.Equal(t, "OK", res)
	require.Equal(t, "aerodis-test", client.ClientGetName(ctx).Val())
}

func TestHandshake_Concurrent_UniqueIDs(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	const n = 50
	ids := make([]int64, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cli := redis.NewClient(&redis.Options{Addr: addr, Protocol: 3})
			defer cli.Close()
			require.Equal(t, "PONG", cli.Ping(ctx).Val())
			id, err := cli.ClientID(ctx).Result()
			require.NoError(t, err)
			ids[i] = id
		}(i)
	}
	wg.Wait()

	seen := map[int64]bool{}
	for _, id := range ids {
		require.False(t, seen[id], "ID %d dupliqué", id)
		seen[id] = true
	}
}

func TestHandshake_QuitClosesConnection(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Write([]byte("QUIT\r\n"))
	require.NoError(t, err)

	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, _ := c.Read(buf)
	require.Contains(t, string(buf[:n]), "+OK")

	// La socket devrait se fermer côté serveur (read = 0, EOF)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	n2, err := c.Read(buf)
	require.Truef(t, n2 == 0 && (err == io.EOF || err != nil),
		"connexion devrait être fermée après QUIT: n=%d err=%v", n2, err)
}

func TestHandshake_UnknownCommand(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Write([]byte("BOGUS x y\r\n"))
	require.NoError(t, err)

	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, _ := c.Read(buf)
	got := string(buf[:n])
	require.Contains(t, got, "ERR unknown command 'BOGUS'")
	require.Contains(t, got, "'x' 'y'")
}
