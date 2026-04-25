package commands

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegistry_DispatchKnown(t *testing.T) {
	r := NewRegistry()
	called := atomic.Int32{}
	r.Register("foo", func(_ context.Context, c Conn, args [][]byte) {
		called.Add(1)
		c.WriteString("ok")
	})
	c := newFakeConn("test")
	r.Dispatch(context.Background(), c, "FOO", nil)
	if called.Load() != 1 {
		t.Fatal("handler non appelé")
	}
	if c.transcript() != "+ok" {
		t.Errorf("transcript=%q", c.transcript())
	}
}

func TestRegistry_DispatchCaseInsensitive(t *testing.T) {
	r := NewRegistry()
	r.Register("Ping", func(_ context.Context, c Conn, _ [][]byte) { c.WriteString("PONG") })
	c := newFakeConn("test")
	r.Dispatch(context.Background(), c, "ping", nil)
	if c.transcript() != "+PONG" {
		t.Errorf("dispatch case-insensitif KO: %q", c.transcript())
	}
}

func TestRegistry_Unknown(t *testing.T) {
	r := NewRegistry()
	c := newFakeConn("test")
	r.Dispatch(context.Background(), c, "BOGUS", [][]byte{[]byte("a"), []byte("b")})
	got := c.transcript()
	if !strings.HasPrefix(got, "-ERR unknown command 'BOGUS'") {
		t.Errorf("préfixe inattendu: %q", got)
	}
	if !strings.Contains(got, "'a' 'b'") {
		t.Errorf("args manquants dans l'erreur: %q", got)
	}
}

func TestRegistry_Hooks(t *testing.T) {
	r := NewRegistry()
	var (
		dispatchCalls atomic.Int32
		unknownCalls  atomic.Int32
		lastCmd       string
		lastPanicked  bool
	)
	r.SetHooks(Hooks{
		OnDispatch: func(cmd string, _ time.Duration, panicked bool) {
			dispatchCalls.Add(1)
			lastCmd = cmd
			lastPanicked = panicked
		},
		OnUnknown: func(string) { unknownCalls.Add(1) },
	})

	r.Register("known", func(_ context.Context, _ Conn, _ [][]byte) {})

	r.Dispatch(context.Background(), newFakeConn("a"), "known", nil)
	r.Dispatch(context.Background(), newFakeConn("b"), "unknown", nil)

	if dispatchCalls.Load() != 2 {
		t.Errorf("OnDispatch=%d, want 2", dispatchCalls.Load())
	}
	if unknownCalls.Load() != 1 {
		t.Errorf("OnUnknown=%d, want 1", unknownCalls.Load())
	}
	if lastCmd != "UNKNOWN" {
		t.Errorf("dernier cmd=%q", lastCmd)
	}
	if lastPanicked {
		t.Error("dernier dispatch ne devrait pas avoir paniqué")
	}
}

func TestRegistry_Recover(t *testing.T) {
	r := NewRegistry()
	var panicked atomic.Bool
	r.SetHooks(Hooks{
		OnDispatch: func(_ string, _ time.Duration, p bool) {
			panicked.Store(p)
		},
	})
	r.Register("boom", func(_ context.Context, _ Conn, _ [][]byte) {
		panic("kaboom")
	})

	c := newFakeConn("test")
	// ne doit pas paniquer côté caller
	r.Dispatch(context.Background(), c, "BOOM", nil)

	if !panicked.Load() {
		t.Error("hook devrait avoir vu panicked=true")
	}
	got := c.transcript()
	if !strings.HasPrefix(got, "-ERR internal:") {
		t.Errorf("erreur côté client absente: %q", got)
	}
}

func TestWriteUnknownCommandError_NoArgs(t *testing.T) {
	c := newFakeConn("x")
	WriteUnknownCommandError(c, "BOGUS", nil)
	if c.transcript() != "-ERR unknown command 'BOGUS', with args beginning with:" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestWriteUnknownCommandError_LongArgTruncated(t *testing.T) {
	c := newFakeConn("x")
	long := strings.Repeat("a", 200)
	WriteUnknownCommandError(c, "X", [][]byte{[]byte(long)})
	got := c.transcript()
	// 128 chars de 'a' max
	if !strings.Contains(got, " '"+strings.Repeat("a", 128)+"'") {
		t.Errorf("troncature absente: %q", got[:60])
	}
	if strings.Contains(got, strings.Repeat("a", 129)) {
		t.Error("argument non tronqué")
	}
}
