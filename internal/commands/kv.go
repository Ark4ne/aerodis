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
	r.Register("SETEX", kv.setex)
	r.Register("PSETEX", kv.psetex)
	r.Register("GETSET", kv.getset)
	r.Register("GETEX", kv.getex)
	r.Register("GETDEL", kv.getdel)
	r.Register("EXISTS", kv.exists)
	r.Register("DEL", kv.del)

	kv.registerTTL(r)
	kv.registerMulti(r)
	kv.registerCounters(r)
	kv.registerScan(r)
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

// setex implémente le legacy SETEX key seconds value (= SET key value EX seconds).
func (kv *KV) setex(ctx context.Context, c Conn, args [][]byte) {
	kv.setexImpl(ctx, c, args, "setex", time.Second)
}

// psetex implémente le legacy PSETEX key milliseconds value.
func (kv *KV) psetex(ctx context.Context, c Conn, args [][]byte) {
	kv.setexImpl(ctx, c, args, "psetex", time.Millisecond)
}

func (kv *KV) setexImpl(ctx context.Context, c Conn, args [][]byte, name string, unit time.Duration) {
	if len(args) != 3 {
		c.WriteError("ERR wrong number of arguments for '" + name + "' command")
		return
	}
	n, err := strconv.ParseInt(string(args[1]), 10, 64)
	if err != nil || n <= 0 {
		c.WriteError("ERR invalid expire time in '" + name + "' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	werr := kv.Aero.Put(ctx, ns, set, userKey, args[2], aero.WriteOptions{
		TTL: time.Duration(n) * unit,
	})
	if werr != nil {
		c.WriteError("ERR " + werr.Error())
		return
	}
	c.WriteString("OK")
}

// getset implémente GETSET key value : Operate atomique avec GetOp + PutOp.
// Retourne l'ancienne valeur (ou nil si absente) puis pose la nouvelle.
func (kv *KV) getset(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 2 {
		c.WriteError("ERR wrong number of arguments for 'getset' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	rec, err := kv.Aero.Operate(ctx, ns, set, userKey, aero.GetValueOp(), aero.PutBytesOp(args[1]))
	switch {
	case err == nil:
		c.WriteBulk(rec.Value)
	case errors.Is(err, aero.ErrKeyNotFound):
		// Clé absente : pas d'ancienne valeur. On crée la nouvelle clé puis
		// on retourne nil. Pas atomique, mais pas plus risqué que le pattern
		// SET+GET côté client.
		if perr := kv.Aero.Put(ctx, ns, set, userKey, args[1], aero.WriteOptions{}); perr != nil {
			c.WriteError("ERR " + perr.Error())
			return
		}
		c.WriteNull()
	default:
		c.WriteError("ERR " + err.Error())
	}
}

// getex implémente GETEX key [EX|PX|EXAT|PXAT|PERSIST]. GET + modif TTL atomique
// quand l'option est posée. Sans option, équivaut à GET.
func (kv *KV) getex(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'getex' command")
		return
	}
	ttl, persist, err := parseGetexOptions(args[1:])
	if err != nil {
		c.WriteError(err.Error())
		return
	}

	ns, set, userKey := kv.Translator.Translate(string(args[0]))

	// Si aucune modif TTL demandée, simple GET.
	if !persist && ttl == nil {
		kv.get(ctx, c, args[:1])
		return
	}

	// Lecture de la valeur, puis Touch (atomicité best-effort : Aerospike v8
	// ne permet pas Get+Touch dans un Operate avec TTL custom car Touch utilise
	// la TTL du WritePolicy global de l'Operate). On fait donc Get puis Touch
	// séparés ; en cas de DEL concurrent, le Touch retourne KEY_NOT_FOUND et
	// on remonte nil — sémantique cohérente avec GETDEL/RACE.
	rec, gerr := kv.Aero.Get(ctx, ns, set, userKey)
	if gerr != nil {
		if errors.Is(gerr, aero.ErrKeyNotFound) {
			c.WriteNull()
			return
		}
		c.WriteError("ERR " + gerr.Error())
		return
	}

	switch {
	case persist:
		if terr := kv.Aero.Touch(ctx, ns, set, userKey, 0); terr != nil && !errors.Is(terr, aero.ErrKeyNotFound) {
			c.WriteError("ERR " + terr.Error())
			return
		}
	case ttl != nil:
		if terr := kv.Aero.Touch(ctx, ns, set, userKey, *ttl); terr != nil && !errors.Is(terr, aero.ErrKeyNotFound) {
			c.WriteError("ERR " + terr.Error())
			return
		}
	}
	c.WriteBulk(rec.Value)
}

// getdel implémente GETDEL key : GET puis DEL. v1 non atomique (Aerospike n'a
// pas de "Delete dans Operate"). Race possible si la clé est réécrite entre
// les deux : on conserve la valeur lue mais la version réécrite reste en place.
// Acceptable pour un cache ; à durcir en v1.1 si besoin.
func (kv *KV) getdel(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 1 {
		c.WriteError("ERR wrong number of arguments for 'getdel' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	rec, gerr := kv.Aero.Get(ctx, ns, set, userKey)
	if gerr != nil {
		if errors.Is(gerr, aero.ErrKeyNotFound) {
			c.WriteNull()
			return
		}
		c.WriteError("ERR " + gerr.Error())
		return
	}
	if _, derr := kv.Aero.Delete(ctx, ns, set, userKey); derr != nil {
		c.WriteError("ERR " + derr.Error())
		return
	}
	c.WriteBulk(rec.Value)
}

// parseGetexOptions parse les options de GETEX. Retourne (ttl, persist, err).
// ttl != nil → Touch avec cette durée ; persist=true → Touch avec TTLDontExpire.
func parseGetexOptions(args [][]byte) (*time.Duration, bool, error) {
	if len(args) == 0 {
		return nil, false, nil
	}
	syntax := errors.New("ERR syntax error")
	invalid := errors.New("ERR invalid expire time in 'getex' command")

	if len(args) == 1 && strings.EqualFold(string(args[0]), "PERSIST") {
		return nil, true, nil
	}
	if len(args) != 2 {
		return nil, false, syntax
	}
	n, err := strconv.ParseInt(string(args[1]), 10, 64)
	if err != nil {
		return nil, false, invalid
	}
	switch strings.ToUpper(string(args[0])) {
	case "EX":
		if n <= 0 {
			return nil, false, invalid
		}
		d := time.Duration(n) * time.Second
		return &d, false, nil
	case "PX":
		if n <= 0 {
			return nil, false, invalid
		}
		d := time.Duration(n) * time.Millisecond
		return &d, false, nil
	case "EXAT":
		d := time.Until(time.Unix(n, 0))
		if d <= 0 {
			return nil, false, invalid
		}
		return &d, false, nil
	case "PXAT":
		d := time.Until(time.UnixMilli(n))
		if d <= 0 {
			return nil, false, invalid
		}
		return &d, false, nil
	default:
		return nil, false, syntax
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
