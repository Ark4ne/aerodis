package commands

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ark4ne/aerodis/internal/aero/mock"
)

func newOps(t *testing.T) (*Ops, *fakeConn) {
	t.Helper()
	m := mock.New()
	m.NamespaceObjectsFunc = func(_ context.Context, _ string) (int64, error) {
		return 42, nil
	}
	tracker := NewTracker()
	tracker.Add(NewConnState("127.0.0.1:1234"))
	return &Ops{
		Aero:       m,
		Tracker:    tracker,
		Stats:      NewStats("run-abc"),
		Version:    "1.2.3",
		Mode:       "standalone",
		Role:       "master",
		Port:       6379,
		MaxClients: 10000,
		Namespace:  "reddlx",
	}, newFakeConn("127.0.0.1:1234")
}

func TestInfo_AllSections(t *testing.T) {
	ops, c := newOps(t)
	ops.info(context.Background(), c, nil)

	got := c.transcript()
	for _, want := range []string{
		"$# Server",
		"redis_version:7.4.0-aerodis-1.2.3",
		"redis_mode:standalone",
		"tcp_port:6379",
		"run_id:run-abc",
		"# Clients",
		"connected_clients:1",
		"maxclients:10000",
		"# Memory",
		"used_memory:",
		"# Stats",
		"total_connections_received:",
		"# Replication",
		"role:master",
		"connected_slaves:0",
		"# Cpu",
		"used_cpu_sys:",
		"# Keyspace",
		"db0:keys=42",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("INFO manque %q dans la sortie", want)
		}
	}
}

func TestInfo_SpecificSection(t *testing.T) {
	ops, c := newOps(t)
	ops.info(context.Background(), c, [][]byte{[]byte("server")})

	got := c.transcript()
	if !strings.Contains(got, "redis_version") {
		t.Errorf("section server absente: %q", got)
	}
	if strings.Contains(got, "# Clients") {
		t.Errorf("INFO server devrait omettre Clients: %q", got)
	}
}

func TestInfo_KeyspaceFallsThroughOnError(t *testing.T) {
	ops, c := newOps(t)
	ops.Aero.(*mock.Client).NamespaceObjectsFunc = func(context.Context, string) (int64, error) {
		return 0, errors.New("aero down")
	}
	ops.info(context.Background(), c, [][]byte{[]byte("keyspace")})

	got := c.transcript()
	if strings.Contains(got, "db0:keys=") {
		t.Errorf("keyspace devrait être omise sur erreur Aero: %q", got)
	}
}

func TestDbsize_OK(t *testing.T) {
	ops, c := newOps(t)
	ops.dbsize(context.Background(), c, nil)
	if c.transcript() != ":42" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestDbsize_Error(t *testing.T) {
	ops, c := newOps(t)
	ops.Aero.(*mock.Client).NamespaceObjectsFunc = func(context.Context, string) (int64, error) {
		return 0, errors.New("aero down")
	}
	ops.dbsize(context.Background(), c, nil)
	if !strings.HasPrefix(c.transcript(), "-ERR aero down") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestDbsize_WrongArgs(t *testing.T) {
	ops, c := newOps(t)
	ops.dbsize(context.Background(), c, [][]byte{[]byte("extra")})
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number of arguments") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[uint64]string{
		1023:                           "1023B",
		2048:                           "2.00K",
		2 * 1024 * 1024:                "2.00M",
		uint64(3) * 1024 * 1024 * 1024: "3.00G",
	}
	for n, want := range cases {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d)=%q, want %q", n, got, want)
		}
	}
}
