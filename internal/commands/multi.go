package commands

import (
	"context"
	"sync"

	"github.com/ark4ne/aerodis/internal/aero"
)

// MGET / MSET (EPIC-05 US-05.4 / US-05.5).

func (kv *KV) registerMulti(r *Registry) {
	r.Register("MGET", kv.mget)
	r.Register("MSET", kv.mset)
}

// mget implémente MGET key [key …] : utilise BatchGet pour un seul round-trip.
func (kv *KV) mget(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'mget' command")
		return
	}
	keys := make([]aero.BatchKey, len(args))
	for i, raw := range args {
		ns, set, userKey := kv.Translator.Translate(string(raw))
		keys[i] = aero.BatchKey{Namespace: ns, Set: set, Key: userKey}
	}
	records, err := kv.Aero.GetMulti(ctx, keys)
	if err != nil {
		c.WriteError("ERR " + err.Error())
		return
	}
	c.WriteArray(len(args))
	for i := range args {
		var rec *aero.Record
		if i < len(records) {
			rec = records[i]
		}
		if rec == nil {
			c.WriteNull()
			continue
		}
		c.WriteBulk(rec.Value)
	}
}

// mset implémente MSET key val [key val …]. Pas atomique entre clés (Aerospike
// ne supporte pas de transaction multi-clés en mode standalone) ; documenté.
// Si une écriture échoue, on retourne la première erreur ; les autres écritures
// éventuellement déjà appliquées restent en place (semaine non-rollback).
func (kv *KV) mset(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 2 || len(args)%2 != 0 {
		c.WriteError("ERR wrong number of arguments for 'mset' command")
		return
	}

	pairs := len(args) / 2
	errs := make([]error, pairs)

	var wg sync.WaitGroup
	for i := 0; i < pairs; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			ns, set, userKey := kv.Translator.Translate(string(args[2*i]))
			errs[i] = kv.Aero.Put(ctx, ns, set, userKey, args[2*i+1], aero.WriteOptions{})
		}()
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			c.WriteError("ERR " + err.Error())
			return
		}
	}
	c.WriteString("OK")
}
