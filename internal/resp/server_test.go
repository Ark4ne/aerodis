package resp

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/ark4ne/aerodis/internal/commands"
)

// startTestServer monte un Server sur 127.0.0.1:0 avec une registry minimale
// (PING + une commande SLOW pour tester le drain). Renvoie l'adresse écoutée
// et une fonction d'arrêt.
func startTestServer(t *testing.T, slowDelay time.Duration) (addr string, cancel func()) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	registry := commands.NewRegistry()
	registry.Register("PING", func(_ context.Context, c commands.Conn, _ [][]byte) {
		c.WriteString("PONG")
	})
	if slowDelay > 0 {
		registry.Register("SLOW", func(_ context.Context, c commands.Conn, _ [][]byte) {
			time.Sleep(slowDelay)
			c.WriteString("OK")
		})
	}

	tracker := commands.NewTracker()
	srv := &Server{
		Addr:     ln.Addr().String(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry: registry,
		Tracker:  tracker,
		Listener: ln,
	}

	ctx, ctxCancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = srv.Run(ctx, 2*time.Second)
		close(done)
	}()

	// petit attente : redcon démarre son goroutine Serve sur ln, prêt immédiatement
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
		ctxCancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run n'a pas terminé après cancel")
		}
	}
}

func sendCommand(t *testing.T, addr, cmd string) string {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	if _, err := c.Write([]byte(cmd)); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1024)
	n, err := c.Read(buf)
	if err != nil && err != io.EOF {
		t.Fatalf("read: %v", err)
	}
	return string(buf[:n])
}

func TestServer_PingViaInlineRESP(t *testing.T) {
	addr, cancel := startTestServer(t, 0)
	defer cancel()

	// PING en RESP inline (`PING\r\n`)
	resp := sendCommand(t, addr, "PING\r\n")
	if !strings.HasPrefix(resp, "+PONG") {
		t.Errorf("PING: %q", resp)
	}
}

func TestServer_UnknownCommand(t *testing.T) {
	addr, cancel := startTestServer(t, 0)
	defer cancel()

	resp := sendCommand(t, addr, "BOGUS arg\r\n")
	if !strings.HasPrefix(resp, "-ERR unknown command 'BOGUS'") {
		t.Errorf("got %q", resp)
	}
}

func TestServer_GracefulShutdown_DrainsInflight(t *testing.T) {
	addr, cancel := startTestServer(t, 300*time.Millisecond)

	// On lance une SLOW, puis on cancel. Le drain doit attendre la réponse.
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("SLOW\r\n")); err != nil {
		t.Fatal(err)
	}

	// laisse le serveur recevoir et démarrer la commande
	time.Sleep(50 * time.Millisecond)
	cancel()

	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(c)
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.HasPrefix(line, "+OK") {
		t.Errorf("inflight non drainée: %q", line)
	}
}
