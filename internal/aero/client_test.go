package aero

import (
	"context"
	"math"
	"testing"
	"time"

	aerospike "github.com/aerospike/aerospike-client-go/v8"
)

func TestTimeoutFrom_NoDeadline(t *testing.T) {
	got := timeoutFrom(context.Background(), 200*time.Millisecond)
	if got != 200*time.Millisecond {
		t.Errorf("sans deadline, on garde la valeur par défaut: %v", got)
	}
}

func TestTimeoutFrom_DeadlinePlusCourt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	got := timeoutFrom(ctx, 1*time.Second)
	if got <= 0 || got > 50*time.Millisecond {
		t.Errorf("deadline plus court devrait raccourcir le timeout: %v", got)
	}
}

func TestTimeoutFrom_DeadlineDepasse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), -1*time.Second)
	defer cancel()
	got := timeoutFrom(ctx, 1*time.Second)
	if got != time.Millisecond {
		t.Errorf("deadline dépassé devrait donner 1ms, got %v", got)
	}
}

func TestWritePolicyFor_TTL(t *testing.T) {
	c := testClient(t)

	cases := []struct {
		name   string
		ttl    time.Duration
		wantEx uint32
	}{
		{"TTL<0 : server default", -1 * time.Second, 0},
		{"TTL=0 : never expire", 0, math.MaxUint32},
		{"TTL>0 : arrondi à la seconde", 30 * time.Second, 30},
		{"TTL micro-seconde → 1s minimum", 100 * time.Microsecond, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := c.writePolicyFor(context.Background(), WriteOptions{TTL: tc.ttl})
			if p.Expiration != tc.wantEx {
				t.Errorf("Expiration=%d, want %d", p.Expiration, tc.wantEx)
			}
		})
	}
}

func TestWritePolicyFor_RecordExistsAction(t *testing.T) {
	c := testClient(t)

	cases := []struct {
		name string
		opts WriteOptions
		want aerospike.RecordExistsAction
	}{
		{"default UPDATE", WriteOptions{TTL: -1}, aerospike.UPDATE},
		{"OnlyCreate → CREATE_ONLY", WriteOptions{TTL: -1, OnlyCreate: true}, aerospike.CREATE_ONLY},
		{"OnlyUpdate → UPDATE_ONLY", WriteOptions{TTL: -1, OnlyUpdate: true}, aerospike.UPDATE_ONLY},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := c.writePolicyFor(context.Background(), tc.opts)
			if p.RecordExistsAction != tc.want {
				t.Errorf("RecordExistsAction=%v, want %v", p.RecordExistsAction, tc.want)
			}
		})
	}
}

func TestToBytes(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
		err  bool
	}{
		{"nil", nil, "", false},
		{"[]byte", []byte("abc"), "abc", false},
		{"string", "xyz", "xyz", false},
		{"int64", int64(42), "42", false},
		{"int", 7, "7", false},
		{"inconnu", 3.14, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := toBytes(tc.in)
			if tc.err {
				if err == nil {
					t.Fatal("attendu erreur")
				}
				return
			}
			if err != nil {
				t.Fatalf("erreur inattendue: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("got %q, want %q", string(got), tc.want)
			}
		})
	}
}

// testClient produit un *client vide utilisable pour les tests unitaires qui
// ne touchent pas au SDK (timeouts, calcul de policies…).
func testClient(t *testing.T) *client {
	t.Helper()
	return wrap(nil, Config{
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
	}, newTestLogger(t))
}
