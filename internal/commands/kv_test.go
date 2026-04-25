package commands

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/aero/mock"
	"github.com/ark4ne/aerodis/internal/keymap"
)

func newKV(client *mock.Client) *KV {
	return &KV{
		Aero:       client,
		Translator: &keymap.FlatTranslator{Namespace: "ns", Set: "kv"},
	}
}

// ---- GET ---------------------------------------------------------------

func TestGet_Hit(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(_ context.Context, ns, set, key string) (*aero.Record, error) {
		if ns != "ns" || set != "kv" || key != "foo" {
			t.Fatalf("clé traduite inattendue: %s/%s/%s", ns, set, key)
		}
		return &aero.Record{Value: []byte("bar")}, nil
	}
	c := newFakeConn("x")
	newKV(m).get(context.Background(), c, [][]byte{[]byte("foo")})
	if c.transcript() != "$bar" {
		t.Errorf("transcript=%q", c.transcript())
	}
}

func TestGet_Miss(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).get(context.Background(), c, [][]byte{[]byte("foo")})
	if c.transcript() != "_" {
		t.Errorf("attendu null, got %q", c.transcript())
	}
}

func TestGet_InvalidRecord(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrInvalidRecord
	}
	c := newFakeConn("x")
	newKV(m).get(context.Background(), c, [][]byte{[]byte("foo")})
	if !strings.Contains(c.transcript(), "ERR invalid record") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestGet_WrongArgs(t *testing.T) {
	for _, args := range [][][]byte{nil, {[]byte("a"), []byte("b")}} {
		c := newFakeConn("x")
		newKV(mock.New()).get(context.Background(), c, args)
		if !strings.HasPrefix(c.transcript(), "-ERR wrong number of arguments") {
			t.Errorf("args=%d got %q", len(args), c.transcript())
		}
	}
}

// ---- SET ---------------------------------------------------------------

func TestSet_Basic(t *testing.T) {
	m := mock.New()
	var captured aero.WriteOptions
	var capturedValue []byte
	m.PutFunc = func(_ context.Context, ns, set, key string, value []byte, opts aero.WriteOptions) error {
		captured = opts
		capturedValue = value
		return nil
	}
	c := newFakeConn("x")
	newKV(m).set(context.Background(), c, [][]byte{[]byte("foo"), []byte("bar")})

	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
	if string(capturedValue) != "bar" {
		t.Errorf("value=%q", capturedValue)
	}
	if captured.TTL != 0 || captured.OnlyCreate || captured.OnlyUpdate || captured.KeepTTL {
		t.Errorf("opts par défaut attendues, got %+v", captured)
	}
}

func TestSet_NX_Conflict(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return aero.ErrKeyExists
	}
	c := newFakeConn("x")
	newKV(m).set(context.Background(), c, [][]byte{
		[]byte("foo"), []byte("bar"), []byte("NX"),
	})
	if c.transcript() != "_" {
		t.Errorf("NX échoué doit retourner null, got %q", c.transcript())
	}
}

func TestSet_XX_Missing(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).set(context.Background(), c, [][]byte{
		[]byte("foo"), []byte("bar"), []byte("XX"),
	})
	if c.transcript() != "_" {
		t.Errorf("XX échoué doit retourner null, got %q", c.transcript())
	}
}

func TestSet_WrongArgs(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).set(context.Background(), c, [][]byte{[]byte("only-one")})
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number of arguments") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestSet_PutErrorPropagated(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return errors.New("boom")
	}
	c := newFakeConn("x")
	newKV(m).set(context.Background(), c, [][]byte{[]byte("foo"), []byte("bar")})
	if !strings.HasPrefix(c.transcript(), "-ERR boom") {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- parseSetOptions ---------------------------------------------------

func TestParseSetOptions(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    aero.WriteOptions
		wantErr string // sous-chaîne de l'erreur attendue, vide si OK
	}{
		{"vide", nil, aero.WriteOptions{}, ""},
		{"EX 30", []string{"EX", "30"}, aero.WriteOptions{TTL: 30 * time.Second}, ""},
		{"PX 5000", []string{"PX", "5000"}, aero.WriteOptions{TTL: 5 * time.Second}, ""},
		{"NX", []string{"NX"}, aero.WriteOptions{OnlyCreate: true}, ""},
		{"XX", []string{"XX"}, aero.WriteOptions{OnlyUpdate: true}, ""},
		{"EX 60 NX", []string{"EX", "60", "NX"}, aero.WriteOptions{TTL: 60 * time.Second, OnlyCreate: true}, ""},
		{"NX EX 60", []string{"NX", "EX", "60"}, aero.WriteOptions{TTL: 60 * time.Second, OnlyCreate: true}, ""},
		{"KEEPTTL → UPDATE_ONLY", []string{"KEEPTTL"}, aero.WriteOptions{KeepTTL: true, OnlyUpdate: true}, ""},
		{"KEEPTTL XX", []string{"KEEPTTL", "XX"}, aero.WriteOptions{KeepTTL: true, OnlyUpdate: true}, ""},
		{"NX XX", []string{"NX", "XX"}, aero.WriteOptions{}, "syntax error"},
		{"EX et PX", []string{"EX", "1", "PX", "1000"}, aero.WriteOptions{}, "syntax error"},
		{"KEEPTTL et EX", []string{"KEEPTTL", "EX", "1"}, aero.WriteOptions{}, "syntax error"},
		{"KEEPTTL NX (contradiction)", []string{"KEEPTTL", "NX"}, aero.WriteOptions{}, "syntax error"},
		{"NX KEEPTTL", []string{"NX", "KEEPTTL"}, aero.WriteOptions{}, "syntax error"},
		{"EX sans valeur", []string{"EX"}, aero.WriteOptions{}, "syntax error"},
		{"EX 0", []string{"EX", "0"}, aero.WriteOptions{}, "invalid expire"},
		{"EX -10", []string{"EX", "-10"}, aero.WriteOptions{}, "invalid expire"},
		{"EX abc", []string{"EX", "abc"}, aero.WriteOptions{}, "invalid expire"},
		{"option inconnue", []string{"FOO"}, aero.WriteOptions{}, "syntax error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := make([][]byte, len(tc.args))
			for i, s := range tc.args {
				args[i] = []byte(s)
			}
			got, err := parseSetOptions(args)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("attendu erreur contenant %q", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("erreur=%q, attendu sous-chaîne %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("erreur inattendue: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseSetOptions_EXAT(t *testing.T) {
	future := time.Now().Add(2 * time.Hour).Unix()
	got, err := parseSetOptions([][]byte{[]byte("EXAT"), []byte(strFormatInt(future))})
	if err != nil {
		t.Fatal(err)
	}
	if got.TTL <= time.Hour || got.TTL > 2*time.Hour+time.Second {
		t.Errorf("TTL=%v en dehors de [1h..2h]", got.TTL)
	}
}

func TestParseSetOptions_EXAT_Past(t *testing.T) {
	_, err := parseSetOptions([][]byte{[]byte("EXAT"), []byte("1")})
	if err == nil || !strings.Contains(err.Error(), "invalid expire") {
		t.Errorf("attendu invalid expire pour EXAT dans le passé, got %v", err)
	}
}

// ---- EXISTS ------------------------------------------------------------

func TestExists_Single(t *testing.T) {
	m := mock.New()
	m.ExistsMultiFunc = func(_ context.Context, keys []aero.BatchKey) ([]bool, error) {
		return []bool{true}, nil
	}
	c := newFakeConn("x")
	newKV(m).exists(context.Background(), c, [][]byte{[]byte("foo")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestExists_Multi_CountsDuplicates(t *testing.T) {
	m := mock.New()
	m.ExistsMultiFunc = func(_ context.Context, keys []aero.BatchKey) ([]bool, error) {
		// "foo" deux fois et "bar" une fois ; le mock simule "foo" présent et "bar" absent
		out := make([]bool, len(keys))
		for i, k := range keys {
			if k.Key == "foo" {
				out[i] = true
			}
		}
		return out, nil
	}
	c := newFakeConn("x")
	newKV(m).exists(context.Background(), c, [][]byte{
		[]byte("foo"), []byte("foo"), []byte("bar"),
	})
	if c.transcript() != ":2" {
		t.Errorf("doublons devraient compter 2x, got %q", c.transcript())
	}
}

func TestExists_NoArgs(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).exists(context.Background(), c, nil)
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestExists_BackendError(t *testing.T) {
	m := mock.New()
	m.ExistsMultiFunc = func(context.Context, []aero.BatchKey) ([]bool, error) {
		return nil, errors.New("network down")
	}
	c := newFakeConn("x")
	newKV(m).exists(context.Background(), c, [][]byte{[]byte("foo")})
	if !strings.Contains(c.transcript(), "ERR network down") {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- DEL ---------------------------------------------------------------

func TestDel_Single_Existing(t *testing.T) {
	m := mock.New()
	m.DeleteFunc = func(context.Context, string, string, string) (bool, error) {
		return true, nil
	}
	c := newFakeConn("x")
	newKV(m).del(context.Background(), c, [][]byte{[]byte("foo")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestDel_Single_Missing(t *testing.T) {
	m := mock.New()
	m.DeleteFunc = func(context.Context, string, string, string) (bool, error) {
		return false, nil
	}
	c := newFakeConn("x")
	newKV(m).del(context.Background(), c, [][]byte{[]byte("foo")})
	if c.transcript() != ":0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestDel_Multi_Mixed(t *testing.T) {
	m := mock.New()
	var deleteCount atomic.Int32
	m.DeleteFunc = func(_ context.Context, _, _, key string) (bool, error) {
		deleteCount.Add(1)
		return key == "a" || key == "c", nil
	}
	c := newFakeConn("x")
	newKV(m).del(context.Background(), c, [][]byte{
		[]byte("a"), []byte("b"), []byte("c"), []byte("d"),
	})
	if c.transcript() != ":2" {
		t.Errorf("got %q", c.transcript())
	}
	if deleteCount.Load() != 4 {
		t.Errorf("attendu 4 appels parallèles à Delete, got %d", deleteCount.Load())
	}
}

func TestDel_Error(t *testing.T) {
	m := mock.New()
	m.DeleteFunc = func(_ context.Context, _, _, key string) (bool, error) {
		if key == "b" {
			return false, errors.New("boom")
		}
		return true, nil
	}
	c := newFakeConn("x")
	newKV(m).del(context.Background(), c, [][]byte{[]byte("a"), []byte("b")})
	if !strings.Contains(c.transcript(), "ERR boom") {
		t.Errorf("attendu ERR boom, got %q", c.transcript())
	}
}

func TestDel_NoArgs(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).del(context.Background(), c, nil)
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestSetNX_Created(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(_ context.Context, _, _, _ string, _ []byte, opts aero.WriteOptions) error {
		if !opts.OnlyCreate {
			t.Error("SETNX devrait passer OnlyCreate=true")
		}
		return nil
	}
	c := newFakeConn("x")
	newKV(m).setnx(context.Background(), c, [][]byte{[]byte("foo"), []byte("bar")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestSetNX_Exists(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return aero.ErrKeyExists
	}
	c := newFakeConn("x")
	newKV(m).setnx(context.Background(), c, [][]byte{[]byte("foo"), []byte("bar")})
	if c.transcript() != ":0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestSetNX_WrongArgs(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).setnx(context.Background(), c, [][]byte{[]byte("only-key")})
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestSetNX_PutErrorPropagated(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return errors.New("network down")
	}
	c := newFakeConn("x")
	newKV(m).setnx(context.Background(), c, [][]byte{[]byte("foo"), []byte("bar")})
	if !strings.Contains(c.transcript(), "ERR network down") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestKV_Register_AllCommands(t *testing.T) {
	r := NewRegistry()
	newKV(mock.New()).Register(r)
	for _, name := range []string{"GET", "SET", "SETNX", "EXISTS", "DEL"} {
		if !r.Has(name) {
			t.Errorf("KV.Register n'a pas exposé %s", name)
		}
	}
}

// helpers

func strFormatInt(n int64) string {
	return fmtInt(n)
}

func fmtInt(n int64) string {
	// petite indirection pour éviter d'importer strconv juste pour le test
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
