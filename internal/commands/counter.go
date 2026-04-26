package commands

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/ark4ne/aerodis/internal/aero"
)

// INCR/DECR/INCRBY/DECRBY (EPIC-05 US-05.7).
//
// Stratégie : compat stricte Redis via "Option 2" (cf. EPIC). On ne stocke
// PAS dans un bin entier dédié : on parse la valeur du bin "v" en int64,
// on calcule, on réécrit avec CAS sur la génération. Retry max 3x sur conflit.
//
// Avantages :
//   - Une clé créée par SET foo "5" puis INCR foo passe de "5" à "6".
//   - Une clé créée par INCR puis lue via GET retourne la chaîne décimale.
//
// Limites :
//   - Sous très forte contention (>3 writers concurrents sur la même clé),
//     INCR peut échouer avec ErrGenerationMismatch après 3 retries.
//   - Si la valeur n'est pas un int64 valide → ERR comme Redis.

const incrMaxRetries = 3

func (kv *KV) registerCounters(r *Registry) {
	r.Register("INCR", kv.incr)
	r.Register("DECR", kv.decr)
	r.Register("INCRBY", kv.incrby)
	r.Register("DECRBY", kv.decrby)
}

func (kv *KV) incr(ctx context.Context, c Conn, args [][]byte) {
	kv.deltaCommand(ctx, c, args, "incr", 1, false)
}

func (kv *KV) decr(ctx context.Context, c Conn, args [][]byte) {
	kv.deltaCommand(ctx, c, args, "decr", -1, false)
}

func (kv *KV) incrby(ctx context.Context, c Conn, args [][]byte) {
	kv.deltaCommand(ctx, c, args, "incrby", 0, true)
}

func (kv *KV) decrby(ctx context.Context, c Conn, args [][]byte) {
	kv.deltaCommand(ctx, c, args, "decrby", 0, true)
}

// deltaCommand factorise INCR/DECR (delta±1, sans arg de delta) et
// INCRBY/DECRBY (delta lu depuis args[1]). negative inverse le signe pour DECRBY.
func (kv *KV) deltaCommand(ctx context.Context, c Conn, args [][]byte, name string, fixed int64, withArg bool) {
	switch {
	case withArg && len(args) != 2:
		c.WriteError("ERR wrong number of arguments for '" + name + "' command")
		return
	case !withArg && len(args) != 1:
		c.WriteError("ERR wrong number of arguments for '" + name + "' command")
		return
	}

	delta := fixed
	if withArg {
		n, err := strconv.ParseInt(string(args[1]), 10, 64)
		if err != nil {
			c.WriteError("ERR value is not an integer or out of range")
			return
		}
		delta = n
		if name == "decrby" {
			delta = -delta
		}
	}

	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	newVal, err := kv.applyDelta(ctx, ns, set, userKey, delta)
	switch {
	case err == nil:
		c.WriteInt(newVal)
	case errors.Is(err, errIntegerInvalid):
		c.WriteError("ERR value is not an integer or out of range")
	case errors.Is(err, errOverflow):
		c.WriteError("ERR increment or decrement would overflow")
	default:
		c.WriteError("ERR " + err.Error())
	}
}

var (
	errIntegerInvalid = errors.New("not an integer")
	errOverflow       = errors.New("overflow")
)

// applyDelta exécute la séquence Get → parse → CAS Put avec retry sur
// génération divergente. Si la clé est absente, on tente un CREATE_ONLY avec
// la valeur initiale = delta ; en cas de race (ErrKeyExists), on retombe
// dans la boucle CAS.
func (kv *KV) applyDelta(ctx context.Context, ns, set, key string, delta int64) (int64, error) {
	for attempt := 0; attempt < incrMaxRetries; attempt++ {
		rec, err := kv.Aero.Get(ctx, ns, set, key)
		if err != nil {
			if !errors.Is(err, aero.ErrKeyNotFound) {
				return 0, err
			}
			// Clé absente : tentative de création atomique avec delta comme valeur.
			created := delta
			val := []byte(strconv.FormatInt(created, 10))
			perr := kv.Aero.Put(ctx, ns, set, key, val, aero.WriteOptions{OnlyCreate: true})
			if perr == nil {
				return created, nil
			}
			if errors.Is(perr, aero.ErrKeyExists) {
				continue // race : un autre client a créé entre-temps, on retente la lecture.
			}
			return 0, perr
		}

		current, perr := strconv.ParseInt(string(rec.Value), 10, 64)
		if perr != nil {
			return 0, errIntegerInvalid
		}
		if (delta > 0 && current > math.MaxInt64-delta) ||
			(delta < 0 && current < math.MinInt64-delta) {
			return 0, errOverflow
		}
		next := current + delta
		val := []byte(strconv.FormatInt(next, 10))

		werr := kv.Aero.Put(ctx, ns, set, key, val, aero.WriteOptions{
			KeepTTL:          true, // INCR ne touche pas la TTL existante
			ExpectGeneration: rec.Generation,
		})
		switch {
		case werr == nil:
			return next, nil
		case errors.Is(werr, aero.ErrGenerationMismatch):
			continue // un autre writer a modifié la clé entre Get et Put
		case errors.Is(werr, aero.ErrKeyNotFound):
			continue // race : la clé a été supprimée entre Get et Put
		default:
			return 0, werr
		}
	}
	return 0, errors.New("INCR/DECR: trop de conflits CAS, abandon après " + strconv.Itoa(incrMaxRetries) + " tentatives")
}
