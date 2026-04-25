package commands

import (
	"context"
	"strings"
	"testing"
)

func TestConfig_Get_Specific(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("GET"), []byte("maxmemory")})
	got := c.transcript()
	if !strings.Contains(got, "*2") {
		t.Errorf("attendu Array de 2: %q", got)
	}
	if !strings.Contains(got, "$maxmemory") || !strings.Contains(got, "$0") {
		t.Errorf("paire manquante: %q", got)
	}
}

func TestConfig_Get_Glob(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("GET"), []byte("maxmemory*")})
	got := c.transcript()
	// Doit matcher au moins maxmemory et maxmemory-policy → 4 entrées
	if !strings.Contains(got, "*4") {
		t.Errorf("glob maxmemory* doit matcher 2 clés: %q", got)
	}
	if !strings.Contains(got, "$maxmemory-policy") {
		t.Errorf("maxmemory-policy manquante: %q", got)
	}
}

func TestConfig_Get_Star(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("GET"), []byte("*")})
	got := c.transcript()
	// 7 clés × 2 = 14 entrées
	if !strings.Contains(got, "*14") {
		t.Errorf("attendu Array 14, got %q", got)
	}
}

func TestConfig_Get_Unknown(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("GET"), []byte("does-not-exist")})
	got := c.transcript()
	if !strings.HasPrefix(got, "*0") {
		t.Errorf("pattern sans match → array vide, got %q", got)
	}
}

func TestConfig_Set_NotSupported(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("SET"), []byte("maxmemory"), []byte("10")})
	if !strings.HasPrefix(c.transcript(), "-ERR CONFIG SET") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestConfig_Resetstat(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("RESETSTAT")})
	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestConfig_NoArgs(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, nil)
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestConfig_UnknownSubcommand(t *testing.T) {
	ops, c := newOps(t)
	ops.config(context.Background(), c, [][]byte{[]byte("BOGUS")})
	if !strings.HasPrefix(c.transcript(), "-ERR Unknown CONFIG") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestOps_Register_AllCommands(t *testing.T) {
	r := NewRegistry()
	ops, _ := newOps(t)
	ops.Register(r)
	for _, name := range []string{"INFO", "DBSIZE", "CONFIG"} {
		if !r.Has(name) {
			t.Errorf("Ops.Register n'a pas exposé %s", name)
		}
	}
}
