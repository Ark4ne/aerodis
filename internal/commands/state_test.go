package commands

import (
	"context"
	"testing"
)

func TestTracker_AddRemoveCount(t *testing.T) {
	tr := NewTracker()
	if tr.Count() != 0 {
		t.Fatalf("count initial=%d", tr.Count())
	}

	a := NewConnState("a:1")
	b := NewConnState("b:2")
	tr.Add(a)
	tr.Add(b)
	if tr.Count() != 2 {
		t.Errorf("count après 2 add = %d", tr.Count())
	}
	tr.Remove(a.ID())
	if tr.Count() != 1 {
		t.Errorf("count après 1 remove = %d", tr.Count())
	}
	snap := tr.Snapshot()
	if len(snap) != 1 || snap[0].ID() != b.ID() {
		t.Errorf("snapshot après remove inattendu: %+v", snap)
	}
}

func TestConnState_LastCmd(t *testing.T) {
	s := NewConnState("x")
	if s.LastCmd() != "" {
		t.Errorf("lastCmd initial=%q", s.LastCmd())
	}
	s.SetLastCmd("PING")
	if s.LastCmd() != "PING" {
		t.Errorf("lastCmd=%q", s.LastCmd())
	}
}

func TestConnState_IDsAreMonotonic(t *testing.T) {
	a := NewConnState("a")
	b := NewConnState("b")
	if b.ID() <= a.ID() {
		t.Errorf("IDs non monotones: a=%d b=%d", a.ID(), b.ID())
	}
}

func TestRegistry_Has(t *testing.T) {
	r := NewRegistry()
	if r.Has("foo") {
		t.Error("Has avant Register devrait être false")
	}
	r.Register("foo", func(context.Context, Conn, [][]byte) {})
	if !r.Has("FOO") {
		t.Error("Has case-insensitif")
	}
}

func TestMeta_Register_AllCommands(t *testing.T) {
	r := NewRegistry()
	(&Meta{Tracker: NewTracker()}).Register(r)
	for _, name := range []string{"PING", "HELLO", "CLIENT", "QUIT", "COMMAND"} {
		if !r.Has(name) {
			t.Errorf("Meta.Register n'a pas exposé %s", name)
		}
	}
}
