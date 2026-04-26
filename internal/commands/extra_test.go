package commands

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/aero/mock"
)

// ---- TTL/PTTL ----------------------------------------------------------

func TestTTL_Missing(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).ttl(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":-2" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestTTL_Persistent(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Expiration: math.MaxUint32}, nil
	}
	c := newFakeConn("x")
	newKV(m).ttl(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":-1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestTTL_Seconds(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Expiration: 60}, nil
	}
	c := newFakeConn("x")
	newKV(m).ttl(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":60" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPTTL_Milliseconds(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Expiration: 60}, nil
	}
	c := newFakeConn("x")
	newKV(m).pttl(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":60000" {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- EXPIRE / PEXPIRE / EXPIREAT / PEXPIREAT ---------------------------

func TestExpire_OnExisting(t *testing.T) {
	m := mock.New()
	var captured time.Duration
	m.TouchFunc = func(_ context.Context, _, _, _ string, ttl time.Duration) error {
		captured = ttl
		return nil
	}
	c := newFakeConn("x")
	newKV(m).expire(context.Background(), c, [][]byte{[]byte("k"), []byte("60")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
	if captured != 60*time.Second {
		t.Errorf("ttl=%v", captured)
	}
}

func TestExpire_OnMissing(t *testing.T) {
	m := mock.New()
	m.TouchFunc = func(context.Context, string, string, string, time.Duration) error {
		return aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).expire(context.Background(), c, [][]byte{[]byte("k"), []byte("60")})
	if c.transcript() != ":0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestExpire_NegativeDeletes(t *testing.T) {
	m := mock.New()
	m.DeleteFunc = func(context.Context, string, string, string) (bool, error) {
		return true, nil
	}
	c := newFakeConn("x")
	newKV(m).expire(context.Background(), c, [][]byte{[]byte("k"), []byte("-1")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPexpire_Milliseconds(t *testing.T) {
	m := mock.New()
	var captured time.Duration
	m.TouchFunc = func(_ context.Context, _, _, _ string, ttl time.Duration) error {
		captured = ttl
		return nil
	}
	c := newFakeConn("x")
	newKV(m).pexpire(context.Background(), c, [][]byte{[]byte("k"), []byte("1500")})
	if captured != 1500*time.Millisecond {
		t.Errorf("ttl=%v", captured)
	}
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestExpireat_PastEpoch_Deletes(t *testing.T) {
	m := mock.New()
	deleted := false
	m.DeleteFunc = func(context.Context, string, string, string) (bool, error) {
		deleted = true
		return true, nil
	}
	c := newFakeConn("x")
	newKV(m).expireat(context.Background(), c, [][]byte{[]byte("k"), []byte("1")})
	if !deleted {
		t.Error("EXPIREAT dans le passé devrait DELete")
	}
}

func TestExpire_InvalidArg(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).expire(context.Background(), c, [][]byte{[]byte("k"), []byte("abc")})
	if !strings.HasPrefix(c.transcript(), "-ERR value is not an integer") {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- PERSIST -----------------------------------------------------------

func TestPersist_Missing(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).persist(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPersist_AlreadyPersistent(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Expiration: math.MaxUint32}, nil
	}
	c := newFakeConn("x")
	newKV(m).persist(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":0" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPersist_RemovesTTL(t *testing.T) {
	m := mock.New()
	m.GetHeaderFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Expiration: 30}, nil
	}
	var captured time.Duration = -999
	m.TouchFunc = func(_ context.Context, _, _, _ string, ttl time.Duration) error {
		captured = ttl
		return nil
	}
	c := newFakeConn("x")
	newKV(m).persist(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
	if captured != 0 {
		t.Errorf("Touch devrait recevoir TTL=0 (TTLDontExpire), got %v", captured)
	}
}

// ---- MGET / MSET ------------------------------------------------------

func TestMget_MixHitMiss(t *testing.T) {
	m := mock.New()
	m.GetMultiFunc = func(_ context.Context, keys []aero.BatchKey) ([]*aero.Record, error) {
		out := make([]*aero.Record, len(keys))
		for i, k := range keys {
			if k.Key == "a" {
				out[i] = &aero.Record{Value: []byte("vA")}
			}
		}
		return out, nil
	}
	c := newFakeConn("x")
	newKV(m).mget(context.Background(), c, [][]byte{[]byte("a"), []byte("b")})
	got := c.transcript()
	if !strings.HasPrefix(got, "*2|$vA|_") {
		t.Errorf("got %q", got)
	}
}

func TestMget_NoArgs(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).mget(context.Background(), c, nil)
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestMset_OK(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return nil
	}
	c := newFakeConn("x")
	newKV(m).mset(context.Background(), c, [][]byte{
		[]byte("a"), []byte("1"), []byte("b"), []byte("2"),
	})
	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestMset_OddArgs(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).mset(context.Background(), c, [][]byte{[]byte("a"), []byte("1"), []byte("b")})
	if !strings.HasPrefix(c.transcript(), "-ERR wrong number") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestMset_Error(t *testing.T) {
	m := mock.New()
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return errors.New("boom")
	}
	c := newFakeConn("x")
	newKV(m).mset(context.Background(), c, [][]byte{[]byte("a"), []byte("1")})
	if !strings.Contains(c.transcript(), "ERR boom") {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- INCR / DECR / INCRBY / DECRBY ------------------------------------

func TestIncr_AbsentKey_CreatesAtDelta(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	var captured []byte
	m.PutFunc = func(_ context.Context, _, _, _ string, value []byte, opts aero.WriteOptions) error {
		captured = value
		if !opts.OnlyCreate {
			t.Error("clé absente → OnlyCreate attendu")
		}
		return nil
	}
	c := newFakeConn("x")
	newKV(m).incr(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":1" {
		t.Errorf("got %q", c.transcript())
	}
	if string(captured) != "1" {
		t.Errorf("valeur initiale=%q", captured)
	}
}

func TestIncr_ExistingKey_CASPath(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("10"), Generation: 7}, nil
	}
	var captured aero.WriteOptions
	var capturedValue []byte
	m.PutFunc = func(_ context.Context, _, _, _ string, value []byte, opts aero.WriteOptions) error {
		captured = opts
		capturedValue = value
		return nil
	}
	c := newFakeConn("x")
	newKV(m).incrby(context.Background(), c, [][]byte{[]byte("k"), []byte("5")})
	if c.transcript() != ":15" {
		t.Errorf("got %q", c.transcript())
	}
	if captured.ExpectGeneration != 7 || !captured.KeepTTL {
		t.Errorf("CAS opts inattendues: %+v", captured)
	}
	if string(capturedValue) != "15" {
		t.Errorf("valeur=%q", capturedValue)
	}
}

func TestIncr_NonInteger(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("hello"), Generation: 1}, nil
	}
	c := newFakeConn("x")
	newKV(m).incr(context.Background(), c, [][]byte{[]byte("k")})
	if !strings.Contains(c.transcript(), "value is not an integer") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestIncr_Overflow(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("9223372036854775806"), Generation: 1}, nil
	}
	c := newFakeConn("x")
	newKV(m).incrby(context.Background(), c, [][]byte{[]byte("k"), []byte("100")})
	if !strings.Contains(c.transcript(), "overflow") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestIncr_GenerationRetry(t *testing.T) {
	m := mock.New()
	calls := 0
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		calls++
		return &aero.Record{Value: []byte("5"), Generation: uint32(calls)}, nil
	}
	first := true
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		if first {
			first = false
			return aero.ErrGenerationMismatch
		}
		return nil
	}
	c := newFakeConn("x")
	newKV(m).incr(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != ":6" {
		t.Errorf("got %q", c.transcript())
	}
	if calls < 2 {
		t.Errorf("attendu retry, Get calls=%d", calls)
	}
}

func TestDecrby(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("10"), Generation: 1}, nil
	}
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return nil
	}
	c := newFakeConn("x")
	newKV(m).decrby(context.Background(), c, [][]byte{[]byte("k"), []byte("3")})
	if c.transcript() != ":7" {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- TYPE --------------------------------------------------------------

func TestType_Existing(t *testing.T) {
	m := mock.New()
	m.ExistsFunc = func(context.Context, string, string, string) (bool, error) {
		return true, nil
	}
	c := newFakeConn("x")
	newKV(m).typeCmd(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != "+string" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestType_None(t *testing.T) {
	m := mock.New()
	m.ExistsFunc = func(context.Context, string, string, string) (bool, error) {
		return false, nil
	}
	c := newFakeConn("x")
	newKV(m).typeCmd(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != "+none" {
		t.Errorf("got %q", c.transcript())
	}
}

// ---- SCAN --------------------------------------------------------------

func TestScan_AllKeys(t *testing.T) {
	m := mock.New()
	m.ScanKeysFunc = func(context.Context, string, string, int) ([]string, error) {
		return []string{"a", "b", "c"}, nil
	}
	c := newFakeConn("x")
	newKV(m).scan(context.Background(), c, [][]byte{[]byte("0")})
	got := c.transcript()
	if !strings.HasPrefix(got, "*2|$0|*3|$a|$b|$c") {
		t.Errorf("got %q", got)
	}
}

func TestScan_MatchFilter(t *testing.T) {
	m := mock.New()
	m.ScanKeysFunc = func(context.Context, string, string, int) ([]string, error) {
		return []string{"post:1", "post:2", "user:1"}, nil
	}
	c := newFakeConn("x")
	newKV(m).scan(context.Background(), c, [][]byte{
		[]byte("0"), []byte("MATCH"), []byte("post:*"),
	})
	got := c.transcript()
	if !strings.Contains(got, "*2|$0|*2|$post:1|$post:2") {
		t.Errorf("MATCH glob: got %q", got)
	}
}

func TestScan_InvalidCursor(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).scan(context.Background(), c, [][]byte{[]byte("not-a-cursor")})
	if !strings.HasPrefix(c.transcript(), "-ERR invalid cursor") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestScan_CountIgnored(t *testing.T) {
	m := mock.New()
	m.ScanKeysFunc = func(context.Context, string, string, int) ([]string, error) {
		return []string{"a"}, nil
	}
	c := newFakeConn("x")
	newKV(m).scan(context.Background(), c, [][]byte{
		[]byte("0"), []byte("COUNT"), []byte("100"),
	})
	got := c.transcript()
	if !strings.Contains(got, "*2|$0|*1|$a") {
		t.Errorf("got %q", got)
	}
}

// ---- SETEX / PSETEX / GETSET / GETEX / GETDEL --------------------------

func TestSetex(t *testing.T) {
	m := mock.New()
	var captured aero.WriteOptions
	m.PutFunc = func(_ context.Context, _, _, _ string, _ []byte, opts aero.WriteOptions) error {
		captured = opts
		return nil
	}
	c := newFakeConn("x")
	newKV(m).setex(context.Background(), c, [][]byte{[]byte("k"), []byte("60"), []byte("v")})
	if c.transcript() != "+OK" {
		t.Errorf("got %q", c.transcript())
	}
	if captured.TTL != 60*time.Second {
		t.Errorf("TTL=%v", captured.TTL)
	}
}

func TestSetex_NegativeTTL(t *testing.T) {
	c := newFakeConn("x")
	newKV(mock.New()).setex(context.Background(), c, [][]byte{[]byte("k"), []byte("-1"), []byte("v")})
	if !strings.Contains(c.transcript(), "invalid expire") {
		t.Errorf("got %q", c.transcript())
	}
}

func TestPsetex(t *testing.T) {
	m := mock.New()
	var captured aero.WriteOptions
	m.PutFunc = func(_ context.Context, _, _, _ string, _ []byte, opts aero.WriteOptions) error {
		captured = opts
		return nil
	}
	c := newFakeConn("x")
	newKV(m).psetex(context.Background(), c, [][]byte{[]byte("k"), []byte("1500"), []byte("v")})
	if captured.TTL != 1500*time.Millisecond {
		t.Errorf("TTL=%v", captured.TTL)
	}
}

func TestGetset_Existing(t *testing.T) {
	m := mock.New()
	m.OperateFunc = func(context.Context, string, string, string, ...aero.Op) (*aero.Record, error) {
		return &aero.Record{Value: []byte("old")}, nil
	}
	c := newFakeConn("x")
	newKV(m).getset(context.Background(), c, [][]byte{[]byte("k"), []byte("new")})
	if c.transcript() != "$old" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestGetset_Absent(t *testing.T) {
	m := mock.New()
	m.OperateFunc = func(context.Context, string, string, string, ...aero.Op) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	m.PutFunc = func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
		return nil
	}
	c := newFakeConn("x")
	newKV(m).getset(context.Background(), c, [][]byte{[]byte("k"), []byte("new")})
	if c.transcript() != "_" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestGetex_PERSIST(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("hello")}, nil
	}
	var captured time.Duration = -999
	m.TouchFunc = func(_ context.Context, _, _, _ string, ttl time.Duration) error {
		captured = ttl
		return nil
	}
	c := newFakeConn("x")
	newKV(m).getex(context.Background(), c, [][]byte{[]byte("k"), []byte("PERSIST")})
	if c.transcript() != "$hello" {
		t.Errorf("got %q", c.transcript())
	}
	if captured != 0 {
		t.Errorf("PERSIST devrait passer TTL=0, got %v", captured)
	}
}

func TestGetex_EX(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("x")}, nil
	}
	var captured time.Duration
	m.TouchFunc = func(_ context.Context, _, _, _ string, ttl time.Duration) error {
		captured = ttl
		return nil
	}
	c := newFakeConn("x")
	newKV(m).getex(context.Background(), c, [][]byte{[]byte("k"), []byte("EX"), []byte("10")})
	if captured != 10*time.Second {
		t.Errorf("got %v", captured)
	}
}

func TestGetex_NoOption(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("hello")}, nil
	}
	c := newFakeConn("x")
	newKV(m).getex(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != "$hello" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestGetex_Missing(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).getex(context.Background(), c, [][]byte{[]byte("k"), []byte("PERSIST")})
	if c.transcript() != "_" {
		t.Errorf("got %q", c.transcript())
	}
}

func TestGetdel_Existing(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return &aero.Record{Value: []byte("v")}, nil
	}
	deleted := false
	m.DeleteFunc = func(context.Context, string, string, string) (bool, error) {
		deleted = true
		return true, nil
	}
	c := newFakeConn("x")
	newKV(m).getdel(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != "$v" {
		t.Errorf("got %q", c.transcript())
	}
	if !deleted {
		t.Error("Delete pas appelé")
	}
}

func TestGetdel_Missing(t *testing.T) {
	m := mock.New()
	m.GetFunc = func(context.Context, string, string, string) (*aero.Record, error) {
		return nil, aero.ErrKeyNotFound
	}
	c := newFakeConn("x")
	newKV(m).getdel(context.Background(), c, [][]byte{[]byte("k")})
	if c.transcript() != "_" {
		t.Errorf("got %q", c.transcript())
	}
}
