//go:build integration

package resp_integration

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/ark4ne/aerodis/internal/commands"
	"github.com/ark4ne/aerodis/internal/resp"
)

// startServerWithAuth démarre un Server RESP exigeant un password donné.
// Si tlsCert est non vide, le listener écoute en TLS.
func startServerWithAuth(t *testing.T, password, tlsCertFile, tlsKeyFile string) (string, func()) {
	t.Helper()

	registry := commands.NewRegistry()
	tracker := commands.NewTracker()
	auth := &commands.Auth{
		Password: password,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Limiter:  commands.NewAuthRateLimiter(10, time.Minute, time.Minute),
	}
	commands.RequireAuth(registry, password)
	auth.Register(registry)
	(&commands.Meta{
		ServerName: "aerodis-test",
		Version:    "0.0.0-test",
		Tracker:    tracker,
		Auth:       auth,
	}).Register(registry)
	// Une commande "DATA" custom hors whitelist pour tester la garde.
	registry.Register("DATA", func(_ context.Context, c commands.Conn, _ [][]byte) {
		c.WriteBulkString("payload")
	})

	var ln net.Listener
	if tlsCertFile != "" {
		cert, err := tls.LoadX509KeyPair(tlsCertFile, tlsKeyFile)
		require.NoError(t, err)
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS13,
		})
		require.NoError(t, err)
	} else {
		var err error
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
	}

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

func TestAuth_GoRedis_HappyPath(t *testing.T) {
	addr, stop := startServerWithAuth(t, "s3cret", "", "")
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// go-redis Options.Password ⇒ AUTH automatique au handshake.
	cli := redis.NewClient(&redis.Options{
		Addr:     addr,
		Protocol: 3,
		Password: "s3cret",
	})
	defer cli.Close()

	require.Equal(t, "PONG", cli.Ping(ctx).Val())
	got, err := cli.Do(ctx, "DATA").Text()
	require.NoError(t, err)
	require.Equal(t, "payload", got)
}

func TestAuth_GoRedis_WrongPassword(t *testing.T) {
	addr, stop := startServerWithAuth(t, "s3cret", "", "")
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cli := redis.NewClient(&redis.Options{
		Addr:     addr,
		Protocol: 3,
		Password: "BAD",
	})
	defer cli.Close()

	err := cli.Ping(ctx).Err()
	require.Error(t, err, "WRONGPASS attendu lors du handshake")
	require.Contains(t, err.Error(), "WRONGPASS")
}

func TestAuth_NOAUTH_BeforeAuth(t *testing.T) {
	addr, stop := startServerWithAuth(t, "s3cret", "", "")
	defer stop()

	// On utilise net.Conn brut pour éviter l'auth automatique de go-redis.
	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Write([]byte("DATA\r\n"))
	require.NoError(t, err)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, _ := c.Read(buf)
	require.Contains(t, string(buf[:n]), "NOAUTH Authentication required.")
}

func TestAuth_PINGAllowedWithoutAuth(t *testing.T) {
	addr, stop := startServerWithAuth(t, "s3cret", "", "")
	defer stop()

	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Write([]byte("PING\r\n"))
	require.NoError(t, err)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, _ := c.Read(buf)
	require.Contains(t, string(buf[:n]), "+PONG")
}

func TestAuth_AUTHThenCommand(t *testing.T) {
	addr, stop := startServerWithAuth(t, "s3cret", "", "")
	defer stop()

	c, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Write([]byte("AUTH s3cret\r\nDATA\r\n"))
	require.NoError(t, err)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, _ := c.Read(buf)
	got := string(buf[:n])
	require.Contains(t, got, "+OK")
	require.Contains(t, got, "$7\r\npayload")
}

func TestAuth_TLS_GoRedis(t *testing.T) {
	tmp := t.TempDir()
	cert, key := generateTLSCertForTest(t, tmp)

	addr, stop := startServerWithAuth(t, "s3cret", cert, key)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cli := redis.NewClient(&redis.Options{
		Addr:      addr,
		Protocol:  3,
		Password:  "s3cret",
		TLSConfig: &tls.Config{InsecureSkipVerify: true},
	})
	defer cli.Close()

	require.Equal(t, "PONG", cli.Ping(ctx).Val())
}
