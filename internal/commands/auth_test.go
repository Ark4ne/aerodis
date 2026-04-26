package commands

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAuth_NoPasswordConfigured(t *testing.T) {
	a := &Auth{Password: ""}
	c := newFakeConn("1.2.3.4:42")
	c.SetContext(NewConnState("1.2.3.4:42"))
	a.handle(context.Background(), c, [][]byte{[]byte("foo")})
	if !strings.HasPrefix(c.transcript(), "-ERR Client sent AUTH") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestAuth_WrongPassword(t *testing.T) {
	a := &Auth{Password: "secret"}
	c := newFakeConn("1.2.3.4:42")
	state := NewConnState("1.2.3.4:42")
	c.SetContext(state)
	a.handle(context.Background(), c, [][]byte{[]byte("nope")})
	if !strings.HasPrefix(c.transcript(), "-WRONGPASS") {
		t.Errorf("got %q", c.transcript())
	}
	if state.Authenticated() {
		t.Error("ne devrait pas être authentifié")
	}
}

func TestAuth_CorrectPassword(t *testing.T) {
	a := &Auth{Password: "secret"}
	c := newFakeConn("1.2.3.4:42")
	state := NewConnState("1.2.3.4:42")
	c.SetContext(state)
	a.handle(context.Background(), c, [][]byte{[]byte("secret")})
	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
	if !state.Authenticated() {
		t.Error("devrait être authentifié")
	}
}

func TestAuth_UserPasswordForm(t *testing.T) {
	// Forme Redis 6 : on ignore l'username, on ne vérifie que le password.
	a := &Auth{Password: "secret"}
	c := newFakeConn("1.2.3.4:42")
	state := NewConnState("1.2.3.4:42")
	c.SetContext(state)
	a.handle(context.Background(), c, [][]byte{[]byte("alice"), []byte("secret")})
	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
	if !state.Authenticated() {
		t.Error("devrait être authentifié")
	}
}

func TestAuth_NoArgs(t *testing.T) {
	a := &Auth{Password: "secret"}
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	a.handle(context.Background(), c, nil)
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number of arguments") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestRequireAuth_BlocksUnauthenticated(t *testing.T) {
	r := NewRegistry()
	RequireAuth(r, "secret")
	r.Register("GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteBulkString("value")
	})

	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	r.Dispatch(context.Background(), c, "GET", [][]byte{[]byte("k")})
	if !strings.HasPrefix(c.transcript(), "-NOAUTH") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestRequireAuth_AllowsAuthenticated(t *testing.T) {
	r := NewRegistry()
	RequireAuth(r, "secret")
	r.Register("GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteBulkString("value")
	})

	c := newFakeConn("x")
	state := NewConnState("x")
	state.SetAuthenticated(true)
	c.SetContext(state)
	r.Dispatch(context.Background(), c, "GET", [][]byte{[]byte("k")})
	if c.transcript() != "$value" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestRequireAuth_Whitelist(t *testing.T) {
	r := NewRegistry()
	RequireAuth(r, "secret")
	for _, name := range []string{"PING", "AUTH", "HELLO", "QUIT", "COMMAND", "RESET"} {
		called := false
		r.Register(name, func(_ context.Context, c Conn, _ [][]byte) {
			called = true
			c.WriteString("OK")
		})
		c := newFakeConn("x")
		c.SetContext(NewConnState("x"))
		r.Dispatch(context.Background(), c, name, nil)
		if !called {
			t.Errorf("%s devrait passer la garde sans AUTH (got %q)", name, c.transcript())
		}
	}
}

func TestRequireAuth_BypassWhenPasswordEmpty(t *testing.T) {
	r := NewRegistry()
	RequireAuth(r, "") // mode dev : pas de garde
	r.Register("GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteBulkString("value")
	})

	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	r.Dispatch(context.Background(), c, "GET", [][]byte{[]byte("k")})
	if c.transcript() != "$value" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestRequireAuth_ChainsWithExistingWrapper(t *testing.T) {
	// Le Wrapper (instrumentation) doit toujours pouvoir capturer le résultat
	// même quand la garde renvoie NOAUTH.
	r := NewRegistry()
	captured := ""
	r.SetWrapper(func(name string, h Handler) Handler {
		return func(ctx context.Context, c Conn, args [][]byte) {
			capt := &capturingConn{Conn: c}
			h(ctx, capt, args)
			captured = capt.status()
		}
	})
	RequireAuth(r, "secret")
	r.Register("GET", func(_ context.Context, c Conn, _ [][]byte) {
		c.WriteBulkString("value")
	})

	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	r.Dispatch(context.Background(), c, "GET", [][]byte{[]byte("k")})
	if !strings.HasPrefix(c.transcript(), "-NOAUTH") {
		t.Errorf("transcript=%q", c.transcript())
	}
	if captured != "err" {
		t.Errorf("status capturé=%q, want err", captured)
	}
}

func TestAuthRateLimiter_BlocksAfterMaxFailures(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewAuthRateLimiter(3, time.Minute, time.Minute)
	l.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		l.Failure("1.2.3.4")
		if l.Blocked("1.2.3.4") {
			t.Fatalf("ne devrait pas être bloqué après %d échecs", i+1)
		}
	}
	l.Failure("1.2.3.4")
	if !l.Blocked("1.2.3.4") {
		t.Fatal("devrait être bloqué après le 3e échec")
	}
}

func TestAuthRateLimiter_UnblocksAfterDuration(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewAuthRateLimiter(2, time.Minute, time.Minute)
	l.now = func() time.Time { return now }
	l.Failure("ip")
	l.Failure("ip")
	if !l.Blocked("ip") {
		t.Fatal("attendu bloqué")
	}
	now = now.Add(2 * time.Minute)
	if l.Blocked("ip") {
		t.Fatal("blocage devrait être expiré")
	}
}

func TestAuthRateLimiter_SuccessResets(t *testing.T) {
	l := NewAuthRateLimiter(3, time.Minute, time.Minute)
	l.Failure("ip")
	l.Failure("ip")
	l.Success("ip")
	// On peut échouer 2 fois sans être bloqué
	l.Failure("ip")
	l.Failure("ip")
	if l.Blocked("ip") {
		t.Fatal("Success aurait dû reset le compteur")
	}
}

func TestAuthRateLimiter_Disabled(t *testing.T) {
	if NewAuthRateLimiter(0, time.Minute, time.Minute) != nil {
		t.Error("max=0 devrait désactiver le limiter")
	}
}

func TestVerifyPassword_ConstantTime(t *testing.T) {
	if !verifyPassword("abc", "abc") {
		t.Error("comparaison correcte refusée")
	}
	if verifyPassword("abc", "abd") {
		t.Error("comparaison incorrecte acceptée")
	}
	if verifyPassword("", "abc") {
		t.Error("password vide ne doit jamais matcher")
	}
}

func TestRemoteHost(t *testing.T) {
	if got := remoteHost("1.2.3.4:42"); got != "1.2.3.4" {
		t.Errorf("got %q", got)
	}
	if got := remoteHost("[::1]:42"); got != "::1" {
		t.Errorf("got %q", got)
	}
	if got := remoteHost("plainstr"); got != "plainstr" {
		t.Errorf("got %q", got)
	}
}

func TestHelloAUTH_VerifiesPassword(t *testing.T) {
	auth := &Auth{Password: "secret"}
	m := &Meta{Tracker: NewTracker(), Auth: auth}

	// Wrong password → WRONGPASS
	c := newFakeConn("1.2.3.4:42")
	state := NewConnState("1.2.3.4:42")
	c.SetContext(state)
	m.hello(context.Background(), c, [][]byte{
		[]byte("3"), []byte("AUTH"), []byte("default"), []byte("nope"),
	})
	if !strings.HasPrefix(c.transcript(), "-WRONGPASS") {
		t.Errorf("got %q", c.transcript())
	}
	if state.Authenticated() {
		t.Error("ne devrait pas être authentifié sur WRONGPASS")
	}

	// Bon password → Map RESP3 + état authentifié
	c2 := newFakeConn("1.2.3.4:43")
	state2 := NewConnState("1.2.3.4:43")
	c2.SetContext(state2)
	m.hello(context.Background(), c2, [][]byte{
		[]byte("3"), []byte("AUTH"), []byte("default"), []byte("secret"),
	})
	if !strings.HasPrefix(c2.transcript(), "%7") {
		t.Errorf("got %q", c2.transcript())
	}
	if !state2.Authenticated() {
		t.Error("devrait être authentifié")
	}
}

func TestHelloAUTH_NoAuthConfigured_StillTolerated(t *testing.T) {
	// Sans Auth câblée, HELLO AUTH passe sans validation (rétrocompat v1).
	m := &Meta{Tracker: NewTracker()}
	c := newFakeConn("x")
	c.SetContext(NewConnState("x"))
	m.hello(context.Background(), c, [][]byte{
		[]byte("3"), []byte("AUTH"), []byte("u"), []byte("p"),
	})
	if !strings.HasPrefix(c.transcript(), "%7") {
		t.Errorf("HELLO AUTH devrait être toléré quand pas d'Auth: %q", c.transcript())
	}
}
