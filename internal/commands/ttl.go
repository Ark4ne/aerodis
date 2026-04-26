package commands

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
)

// TTL register names: TTL, PTTL, EXPIRE, PEXPIRE, EXPIREAT, PEXPIREAT, PERSIST.
// Tous reposent sur GetHeader (lecture sans payload) ou Touch.

func (kv *KV) registerTTL(r *Registry) {
	r.Register("TTL", kv.ttl)
	r.Register("PTTL", kv.pttl)
	r.Register("EXPIRE", kv.expire)
	r.Register("PEXPIRE", kv.pexpire)
	r.Register("EXPIREAT", kv.expireat)
	r.Register("PEXPIREAT", kv.pexpireat)
	r.Register("PERSIST", kv.persist)
}

// ttl implémente TTL key : -2 si absente, -1 si pas de TTL, sinon secondes restantes.
func (kv *KV) ttl(ctx context.Context, c Conn, args [][]byte) {
	kv.ttlImpl(ctx, c, args, "ttl", time.Second)
}

// pttl implémente PTTL key : idem en millisecondes.
func (kv *KV) pttl(ctx context.Context, c Conn, args [][]byte) {
	kv.ttlImpl(ctx, c, args, "pttl", time.Millisecond)
}

func (kv *KV) ttlImpl(ctx context.Context, c Conn, args [][]byte, name string, unit time.Duration) {
	if len(args) != 1 {
		c.WriteError("ERR wrong number of arguments for '" + name + "' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	rec, err := kv.Aero.GetHeader(ctx, ns, set, userKey)
	if err != nil {
		if errors.Is(err, aero.ErrKeyNotFound) {
			c.WriteInt(-2)
			return
		}
		c.WriteError("ERR " + err.Error())
		return
	}
	if rec.Expiration == math.MaxUint32 || rec.Expiration == 0 {
		// Aerospike : MaxUint32 = TTLDontExpire ; 0 = TTLServerDefault, qu'on
		// considère ici comme "pas d'expiration explicite côté Aerodis".
		c.WriteInt(-1)
		return
	}
	// Le client Aerospike Go expose Expiration en SECONDES restantes (pas en epoch).
	remaining := time.Duration(rec.Expiration) * time.Second
	c.WriteInt(int64(remaining / unit))
}

// expire implémente EXPIRE key seconds.
func (kv *KV) expire(ctx context.Context, c Conn, args [][]byte) {
	kv.expireImpl(ctx, c, args, "expire", time.Second, false)
}

// pexpire implémente PEXPIRE key milliseconds.
func (kv *KV) pexpire(ctx context.Context, c Conn, args [][]byte) {
	kv.expireImpl(ctx, c, args, "pexpire", time.Millisecond, false)
}

// expireat implémente EXPIREAT key unix-seconds.
func (kv *KV) expireat(ctx context.Context, c Conn, args [][]byte) {
	kv.expireImpl(ctx, c, args, "expireat", time.Second, true)
}

// pexpireat implémente PEXPIREAT key unix-milliseconds.
func (kv *KV) pexpireat(ctx context.Context, c Conn, args [][]byte) {
	kv.expireImpl(ctx, c, args, "pexpireat", time.Millisecond, true)
}

// expireImpl factorise la logique : parse l'argument numérique, calcule le
// TTL relatif, applique Touch (ou Delete si TTL ≤ 0). Retourne 0/1.
func (kv *KV) expireImpl(ctx context.Context, c Conn, args [][]byte, name string, unit time.Duration, absolute bool) {
	if len(args) != 2 {
		c.WriteError("ERR wrong number of arguments for '" + name + "' command")
		return
	}
	n, err := strconv.ParseInt(string(args[1]), 10, 64)
	if err != nil {
		c.WriteError("ERR value is not an integer or out of range")
		return
	}

	var ttl time.Duration
	if absolute {
		var target time.Time
		if unit == time.Second {
			target = time.Unix(n, 0)
		} else {
			target = time.UnixMilli(n)
		}
		ttl = time.Until(target)
	} else {
		ttl = time.Duration(n) * unit
	}

	ns, set, userKey := kv.Translator.Translate(string(args[0]))

	if ttl <= 0 {
		// Comportement Redis : un TTL ≤ 0 supprime immédiatement la clé.
		existed, derr := kv.Aero.Delete(ctx, ns, set, userKey)
		if derr != nil {
			c.WriteError("ERR " + derr.Error())
			return
		}
		if existed {
			c.WriteInt(1)
			return
		}
		c.WriteInt(0)
		return
	}

	terr := kv.Aero.Touch(ctx, ns, set, userKey, ttl)
	switch {
	case terr == nil:
		c.WriteInt(1)
	case errors.Is(terr, aero.ErrKeyNotFound):
		c.WriteInt(0)
	default:
		c.WriteError("ERR " + terr.Error())
	}
}

// persist implémente PERSIST key. Retire la TTL si présente.
func (kv *KV) persist(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 1 {
		c.WriteError("ERR wrong number of arguments for 'persist' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))

	// On lit l'en-tête pour distinguer "absente" / "sans TTL" / "avec TTL".
	rec, err := kv.Aero.GetHeader(ctx, ns, set, userKey)
	if err != nil {
		if errors.Is(err, aero.ErrKeyNotFound) {
			c.WriteInt(0)
			return
		}
		c.WriteError("ERR " + err.Error())
		return
	}
	if rec.Expiration == math.MaxUint32 || rec.Expiration == 0 {
		// déjà persistante → no-op + 0 (cohérent Redis)
		c.WriteInt(0)
		return
	}

	// Touch avec TTL=0 → notre WriteOptions{TTL:0} = TTLDontExpire, ce qu'on veut.
	if terr := kv.Aero.Touch(ctx, ns, set, userKey, 0); terr != nil {
		if errors.Is(terr, aero.ErrKeyNotFound) {
			c.WriteInt(0)
			return
		}
		c.WriteError("ERR " + terr.Error())
		return
	}
	c.WriteInt(1)
}
