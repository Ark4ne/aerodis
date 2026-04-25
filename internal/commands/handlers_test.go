package commands

import (
	"context"
	"strings"
	"testing"
)

func newMeta() *Meta {
	return &Meta{Tracker: NewTracker()}
}

func TestPing_NoArg(t *testing.T) {
	c := newFakeConn("x")
	newMeta().ping(context.Background(), c, nil)
	if c.transcript() != "+PONG" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPing_Echo(t *testing.T) {
	c := newFakeConn("x")
	newMeta().ping(context.Background(), c, [][]byte{[]byte("hello")})
	if c.transcript() != "$hello" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPing_TooManyArgs(t *testing.T) {
	c := newFakeConn("x")
	newMeta().ping(context.Background(), c, [][]byte{[]byte("a"), []byte("b")})
	if !strings.HasPrefix(c.transcript(), "-ERR") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestHello_DefaultProto(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)

	newMeta().hello(context.Background(), c, nil)

	// pas de bump, on reste en RESP2 et on répond en Array
	if state.Proto() != 2 {
		t.Errorf("proto=%d", state.Proto())
	}
	if !strings.HasPrefix(c.transcript(), "*14") {
		t.Errorf("attendu Array de 14 entrées, got %q", c.transcript()[:20])
	}
}

func TestHello_Proto3(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)

	newMeta().hello(context.Background(), c, [][]byte{[]byte("3")})

	if state.Proto() != 3 {
		t.Errorf("proto=%d", state.Proto())
	}
	if !strings.HasPrefix(c.transcript(), "%7|$server|") {
		t.Errorf("Map RESP3 attendue, got %q", c.transcript()[:20])
	}
	if !strings.Contains(c.transcript(), "$mode|$standalone") {
		t.Errorf("mode standalone attendu: %q", c.transcript())
	}
}

func TestHello_NOPROTO(t *testing.T) {
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().hello(context.Background(), c, [][]byte{[]byte("4")})
	if !strings.HasPrefix(c.transcript(), "-NOPROTO") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestHello_SETNAME(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)

	newMeta().hello(context.Background(), c, [][]byte{
		[]byte("3"), []byte("SETNAME"), []byte("phpredis-1"),
	})
	if state.Name() != "phpredis-1" {
		t.Errorf("name=%q", state.Name())
	}
}

func TestHello_AUTHAccepted(t *testing.T) {
	// EPIC 06 fera l'auth réelle ; en v1 on accepte sans valider.
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().hello(context.Background(), c, [][]byte{
		[]byte("3"), []byte("AUTH"), []byte("u"), []byte("p"),
	})
	if !strings.HasPrefix(c.transcript(), "%7") {
		t.Errorf("AUTH refusé alors qu'on devrait l'accepter: %q", c.transcript())
	}
}

func TestClient_SETNAME_GETNAME(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)
	m := newMeta()

	m.client(context.Background(), c, [][]byte{[]byte("SETNAME"), []byte("foo")})
	if state.Name() != "foo" {
		t.Fatalf("SETNAME a échoué: %q", state.Name())
	}

	c.writes = nil
	m.client(context.Background(), c, [][]byte{[]byte("GETNAME")})
	if c.transcript() != "$foo" {
		t.Errorf("GETNAME: %q", c.transcript())
	}
}

func TestClient_GETNAME_Empty(t *testing.T) {
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().client(context.Background(), c, [][]byte{[]byte("GETNAME")})
	if c.transcript() != "_" {
		t.Errorf("attendu null, got %q", c.transcript())
	}
}

func TestClient_SETNAME_RejectsSpaces(t *testing.T) {
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().client(context.Background(), c, [][]byte{[]byte("SETNAME"), []byte("a b")})
	if !strings.HasPrefix(c.transcript(), "-ERR") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestClient_ID(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)
	newMeta().client(context.Background(), c, [][]byte{[]byte("ID")})
	if !strings.HasPrefix(c.transcript(), ":") {
		t.Errorf("ID devrait écrire un int: %q", c.transcript())
	}
}

func TestClient_SETINFO(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)
	m := newMeta()

	m.client(context.Background(), c, [][]byte{[]byte("SETINFO"), []byte("lib-name"), []byte("phpredis")})
	if state.LibName() != "phpredis" {
		t.Errorf("lib-name=%q", state.LibName())
	}
	c.writes = nil
	m.client(context.Background(), c, [][]byte{[]byte("SETINFO"), []byte("lib-ver"), []byte("6.0")})
	if state.LibVer() != "6.0" {
		t.Errorf("lib-ver=%q", state.LibVer())
	}
}

func TestClient_NoEvict(t *testing.T) {
	c := newFakeConn("x")
	state := NewConnState("x")
	c.SetContext(state)
	m := newMeta()

	m.client(context.Background(), c, [][]byte{[]byte("NO-EVICT"), []byte("ON")})
	if !state.NoEvict() {
		t.Error("NO-EVICT ON devrait activer le flag")
	}
	c.writes = nil
	m.client(context.Background(), c, [][]byte{[]byte("NO-EVICT"), []byte("OFF")})
	if state.NoEvict() {
		t.Error("NO-EVICT OFF devrait désactiver le flag")
	}
}

func TestClient_GETREDIR(t *testing.T) {
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().client(context.Background(), c, [][]byte{[]byte("GETREDIR")})
	if c.transcript() != ":-1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestClient_LIST(t *testing.T) {
	tracker := NewTracker()
	state := NewConnState("127.0.0.1:42")
	state.SetName("alice")
	state.SetProto(3)
	tracker.Add(state)

	m := &Meta{Tracker: tracker}
	c := newFakeConn("127.0.0.1:42")
	c.SetContext(state)

	m.client(context.Background(), c, [][]byte{[]byte("LIST")})
	got := c.transcript()
	if !strings.Contains(got, "addr=127.0.0.1:42") || !strings.Contains(got, "name=alice") || !strings.Contains(got, "resp=3") {
		t.Errorf("LIST output inattendu: %q", got)
	}
}

func TestClient_UnknownSubcommand(t *testing.T) {
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().client(context.Background(), c, [][]byte{[]byte("BOGUS")})
	if !strings.HasPrefix(c.transcript(), "-ERR Unknown CLIENT subcommand") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestQuit_ClosesConnection(t *testing.T) {
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	newMeta().quit(context.Background(), c, nil)
	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
	if !c.closed {
		t.Error("QUIT devrait fermer la connexion")
	}
}

func TestCommand_NoArgs(t *testing.T) {
	c := newFakeConn("x")
	newMeta().command(context.Background(), c, nil)
	if c.transcript() != "*0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestCommand_Count(t *testing.T) {
	c := newFakeConn("x")
	newMeta().command(context.Background(), c, [][]byte{[]byte("COUNT")})
	if c.transcript() != ":0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestStateFromConn_FallbackInitializes(t *testing.T) {
	c := newFakeConn("addr:1")
	s := stateFromConn(c)
	if s == nil {
		t.Fatal("nil state")
	}
	if c.Context() != s {
		t.Error("state non attaché au contexte")
	}
}
