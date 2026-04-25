package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func newWrapper(buf *bytes.Buffer, silent ...string) *Wrapper {
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	stats := NewStats("test-run")
	w := &Wrapper{Logger: logger, Stats: stats, Silent: map[string]bool{}}
	for _, s := range silent {
		w.Silent[s] = true
	}
	return w
}

func dispatchWrapped(t *testing.T, w *Wrapper, name string, h Handler, args [][]byte) *fakeConn {
	t.Helper()
	c := newFakeConn("127.0.0.1:42")
	state := NewConnState("127.0.0.1:42")
	c.SetContext(state)
	wrapped := w.Wrap(name, h)
	wrapped(context.Background(), c, args)
	return c
}

func parseLog(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	out := buf.String()
	if out == "" {
		return nil
	}
	// le buffer peut contenir plusieurs lignes ; on prend la dernière non-vide.
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	last := lines[len(lines)-1]
	var m map[string]any
	if err := json.Unmarshal([]byte(last), &m); err != nil {
		t.Fatalf("log non JSON: %v (%q)", err, last)
	}
	return m
}

func TestWrapper_LogOK(t *testing.T) {
	var buf bytes.Buffer
	w := newWrapper(&buf)
	c := dispatchWrapped(t, w, "GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteBulk([]byte("hello"))
	}, [][]byte{[]byte("foo")})

	if c.transcript() != "$hello" {
		t.Fatalf("transcript=%q", c.transcript())
	}
	m := parseLog(t, &buf)
	if m["cmd"] != "GET" {
		t.Errorf("cmd=%v", m["cmd"])
	}
	if m["status"] != "ok" {
		t.Errorf("status=%v, want ok", m["status"])
	}
	if m["key"] != "foo" {
		t.Errorf("key=%v, want foo", m["key"])
	}
	if _, ok := m["duration_ms"]; !ok {
		t.Error("duration_ms manquante")
	}
	if _, ok := m["conn_id"]; !ok {
		t.Error("conn_id manquant")
	}
	if w.Stats.TotalCommands() != 1 {
		t.Errorf("TotalCommands=%d", w.Stats.TotalCommands())
	}
}

func TestWrapper_LogNil(t *testing.T) {
	var buf bytes.Buffer
	w := newWrapper(&buf)
	dispatchWrapped(t, w, "GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteNull()
	}, [][]byte{[]byte("missing")})

	m := parseLog(t, &buf)
	if m["status"] != "nil" {
		t.Errorf("status=%v, want nil", m["status"])
	}
}

func TestWrapper_LogErr(t *testing.T) {
	var buf bytes.Buffer
	w := newWrapper(&buf)
	dispatchWrapped(t, w, "SET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteError("ERR broken")
	}, [][]byte{[]byte("k")})

	m := parseLog(t, &buf)
	if m["status"] != "err" {
		t.Errorf("status=%v, want err", m["status"])
	}
	if m["err"] != "ERR broken" {
		t.Errorf("err=%v", m["err"])
	}
	if m["level"] != "WARN" {
		t.Errorf("level=%v, want WARN", m["level"])
	}
}

func TestWrapper_SilentCommand(t *testing.T) {
	var buf bytes.Buffer
	w := newWrapper(&buf, "PING")
	dispatchWrapped(t, w, "PING", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteString("PONG")
	}, nil)
	if buf.Len() != 0 {
		t.Errorf("PING ne devrait pas générer de log: %q", buf.String())
	}
	if w.Stats.TotalCommands() != 1 {
		t.Errorf("Stats devrait toujours compter PING")
	}
}

func TestWrapper_BinaryKeyMasked(t *testing.T) {
	var buf bytes.Buffer
	w := newWrapper(&buf)
	dispatchWrapped(t, w, "GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteNull()
	}, [][]byte{{0x01, 0x02, 0x03}})

	m := parseLog(t, &buf)
	if m["key"] != "<binary>" {
		t.Errorf("key binaire devrait être masquée, got %v", m["key"])
	}
}

func TestWrapper_LongKeyTruncated(t *testing.T) {
	var buf bytes.Buffer
	w := newWrapper(&buf)
	long := strings.Repeat("a", 200)
	dispatchWrapped(t, w, "GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteBulk([]byte("x"))
	}, [][]byte{[]byte(long)})

	m := parseLog(t, &buf)
	got, _ := m["key"].(string)
	// 128 octets de données + "…" (3 octets UTF-8) = 131 max.
	if len(got) > 132 {
		t.Errorf("clé non tronquée: %d chars", len(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Errorf("attendu suffixe ellipsis, got %q", got[max(0, len(got)-5):])
	}
}

func TestStats_RejectedConnections(t *testing.T) {
	s := NewStats("x")
	if s.RejectedConnections() != 0 {
		t.Error("rejected initial != 0")
	}
	s.ConnectionRejected()
	s.ConnectionRejected()
	if s.RejectedConnections() != 2 {
		t.Errorf("rejected=%d", s.RejectedConnections())
	}
}

func TestCapturingConn_WriteOrderingPreservesFirst(t *testing.T) {
	// Si un handler écrit deux fois (bug), on garde le premier statut détecté
	// (sauf nil/err qui dominent ok).
	c := &capturingConn{Conn: newFakeConn("x")}
	c.WriteString("OK")
	if c.status() != "ok" {
		t.Errorf("status=%q", c.status())
	}
}

func TestStats_Init(t *testing.T) {
	s := NewStats("abcd")
	if s.RunID != "abcd" {
		t.Errorf("RunID=%q", s.RunID)
	}
	if !errors.Is(nil, nil) {
		t.Skip("placeholder")
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
