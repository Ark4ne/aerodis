package commands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/keymap"
)

// KV regroupe les handlers de données (GET, SET, EXISTS, DEL).
//
// Les handlers ne touchent jamais directement au SDK Aerospike : ils passent
// par aero.Client (mockable) et keymap.Translator (configurable). Cela permet
// de couvrir 95% des cas en tests unitaires avec un mock, en gardant
// l'intégration end-to-end pour les comportements réels d'Aerospike.
type KV struct {
	Aero       aero.Client
	Translator keymap.Translator
	Logger     *slog.Logger
}

// Register branche les handlers KV sur un Registry.
func (kv *KV) Register(r *Registry) {
	r.Register("GET", kv.get)
	r.Register("SET", kv.set)
	r.Register("SETNX", kv.setnx)
	r.Register("EXISTS", kv.exists)
	r.Register("DEL", kv.del)
}

// get implémente GET key.
func (kv *KV) get(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 1 {
		c.WriteError("ERR wrong number of arguments for 'get' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	rec, err := kv.Aero.Get(ctx, ns, set, userKey)
	if err != nil {
		switch {
		case errors.Is(err, aero.ErrKeyNotFound):
			c.WriteNull()
		case errors.Is(err, aero.ErrInvalidRecord):
			kv.logger().Warn("get: enregistrement sans bin valeur",
				"key", string(args[0]), "ns", ns, "set", set)
			c.WriteError("ERR invalid record")
		default:
			c.WriteError("ERR " + err.Error())
		}
		return
	}
	c.WriteBulk(rec.Value)
}

// set implémente SET key value [EX|PX|EXAT|PXAT|KEEPTTL] [NX|XX].
func (kv *KV) set(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 2 {
		c.WriteError("ERR wrong number of arguments for 'set' command")
		return
	}

	opts, perr := parseSetOptions(args[2:])
	if perr != nil {
		c.WriteError(perr.Error())
		return
	}

	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	err := kv.Aero.Put(ctx, ns, set, userKey, args[1], opts)
	if err != nil {
		// NX sur clé existante / XX sur clé absente : Redis renvoie nil bulk,
		// pas une erreur RESP.
		switch {
		case errors.Is(err, aero.ErrKeyExists), errors.Is(err, aero.ErrKeyNotFound):
			c.WriteNull()
		default:
			c.WriteError("ERR " + err.Error())
		}
		return
	}
	c.WriteString("OK")
}

// setnx implémente le legacy SETNX key value (= SET key value NX, mais
// retourne un entier 0/1). go-redis l'utilise encore en v9 quand l'expiration
// vaut 0.
func (kv *KV) setnx(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 2 {
		c.WriteError("ERR wrong number of arguments for 'setnx' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	err := kv.Aero.Put(ctx, ns, set, userKey, args[1], aero.WriteOptions{OnlyCreate: true})
	switch {
	case err == nil:
		c.WriteInt(1)
	case errors.Is(err, aero.ErrKeyExists):
		c.WriteInt(0)
	default:
		c.WriteError("ERR " + err.Error())
	}
}

// exists implémente EXISTS key [key …]. Compte les doublons (cohérent Redis).
func (kv *KV) exists(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'exists' command")
		return
	}
	keys := make([]aero.BatchKey, len(args))
	for i, raw := range args {
		ns, set, userKey := kv.Translator.Translate(string(raw))
		keys[i] = aero.BatchKey{Namespace: ns, Set: set, Key: userKey}
	}

	results, err := kv.Aero.ExistsMulti(ctx, keys)
	if err != nil {
		c.WriteError("ERR " + err.Error())
		return
	}

	var n int64
	for _, e := range results {
		if e {
			n++
		}
	}
	c.WriteInt(n)
}

// del implémente DEL key [key …]. Renvoie le nombre de clés effectivement
// supprimées. En cas d'erreur partielle, toute la commande échoue (cohérent
// avec le comportement Redis sur erreur transitoire d'un node).
func (kv *KV) del(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'del' command")
		return
	}

	type result struct {
		existed bool
		err     error
	}
	out := make([]result, len(args))
	var wg sync.WaitGroup
	for i, raw := range args {
		i, raw := i, raw
		wg.Add(1)
		go func() {
			defer wg.Done()
			ns, set, userKey := kv.Translator.Translate(string(raw))
			ex, err := kv.Aero.Delete(ctx, ns, set, userKey)
			out[i] = result{existed: ex, err: err}
		}()
	}
	wg.Wait()

	for _, r := range out {
		if r.err != nil {
			c.WriteError("ERR " + r.err.Error())
			return
		}
	}
	var n int64
	for _, r := range out {
		if r.existed {
			n++
		}
	}
	c.WriteInt(n)
}

func (kv *KV) logger() *slog.Logger {
	if kv.Logger != nil {
		return kv.Logger
	}
	return slog.Default()
}

// parseSetOptions parse les options de SET au-delà de key et value.
// Sémantique :
//   - EX/PX/EXAT/PXAT/KEEPTTL : exclusivement mutuels
//   - NX/XX : exclusivement mutuels
//   - les deux groupes sont indépendants (EX 30 NX OK, KEEPTTL XX OK, NX KEEPTTL refusé)
//
// Voir docs/EPIC-03-core-kv-commands.md US-03.4 / US-03.5.
func parseSetOptions(args [][]byte) (aero.WriteOptions, error) {
	var (
		opts        aero.WriteOptions
		ttlBranch   bool // EX/PX/EXAT/PXAT/KEEPTTL déjà vu
		existBranch bool // NX/XX déjà vu
	)

	syntax := errors.New("ERR syntax error")
	invalidExpire := errors.New("ERR invalid expire time in 'set' command")

	i := 0
	for i < len(args) {
		token := strings.ToUpper(string(args[i]))
		switch token {
		case "EX":
			if ttlBranch || i+1 >= len(args) {
				return opts, syntax
			}
			secs, err := parsePositiveInt(string(args[i+1]))
			if err != nil {
				return opts, invalidExpire
			}
			opts.TTL = time.Duration(secs) * time.Second
			ttlBranch = true
			i += 2
		case "PX":
			if ttlBranch || i+1 >= len(args) {
				return opts, syntax
			}
			ms, err := parsePositiveInt(string(args[i+1]))
			if err != nil {
				return opts, invalidExpire
			}
			opts.TTL = time.Duration(ms) * time.Millisecond
			ttlBranch = true
			i += 2
		case "EXAT":
			if ttlBranch || i+1 >= len(args) {
				return opts, syntax
			}
			epoch, err := parsePositiveInt(string(args[i+1]))
			if err != nil {
				return opts, invalidExpire
			}
			ttl := time.Until(time.Unix(epoch, 0))
			if ttl <= 0 {
				return opts, invalidExpire
			}
			opts.TTL = ttl
			ttlBranch = true
			i += 2
		case "PXAT":
			if ttlBranch || i+1 >= len(args) {
				return opts, syntax
			}
			ms, err := parsePositiveInt(string(args[i+1]))
			if err != nil {
				return opts, invalidExpire
			}
			ttl := time.Until(time.UnixMilli(ms))
			if ttl <= 0 {
				return opts, invalidExpire
			}
			opts.TTL = ttl
			ttlBranch = true
			i += 2
		case "KEEPTTL":
			if ttlBranch || opts.OnlyCreate {
				// KEEPTTL implique UPDATE_ONLY (cf. EPIC-03 US-03.4) ;
				// combiner avec NX serait contradictoire.
				return opts, syntax
			}
			opts.KeepTTL = true
			opts.OnlyUpdate = true
			ttlBranch = true
			i++
		case "NX":
			if existBranch || opts.KeepTTL {
				// KEEPTTL implique UPDATE_ONLY ; combiner NX serait contradictoire.
				return opts, syntax
			}
			opts.OnlyCreate = true
			existBranch = true
			i++
		case "XX":
			if existBranch || opts.OnlyCreate {
				return opts, syntax
			}
			opts.OnlyUpdate = true
			existBranch = true
			i++
		default:
			return opts, syntax
		}
	}
	return opts, nil
}

func parsePositiveInt(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, fmt.Errorf("non strictement positif: %d", n)
	}
	return n, nil
}
