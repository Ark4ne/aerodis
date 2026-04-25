// Package aero fournit un client Aerospike étroit et testable, consommé par
// les handlers de commandes. Toute l'abstraction vis-à-vis du SDK officiel
// (aerospike/aerospike-client-go/v8) est concentrée ici.
//
// La surface publique volontairement mince permet :
//   - d'injecter un mock (internal/aero/mock) dans les tests unitaires ;
//   - de faire évoluer le SDK sans polluer le reste du code ;
//   - de gérer en un seul endroit la traduction des erreurs et les policies.
package aero

import (
	"time"

	aerospike "github.com/aerospike/aerospike-client-go/v8"
)

// ValueBin est le nom du bin Aerospike où on stocke la valeur Redis brute.
// On n'utilise qu'un bin pour toutes les commandes KV : cela suffit pour
// GET/SET/INCR/TTL et simplifie la sérialisation.
const ValueBin = "v"

// Record représente une entrée lue depuis Aerospike.
type Record struct {
	// Value est la charge utile brute stockée dans ValueBin.
	Value []byte
	// Generation permet l'optimistic locking (non utilisé en v1).
	Generation uint32
	// Expiration est le TTL restant, en secondes. 0 ⇒ TTL serveur par défaut.
	// math.MaxUint32 ⇒ n'expire jamais.
	Expiration uint32
}

// WriteOptions pilote les écritures.
//
// Règle de TTL cohérente avec Redis :
//   - TTL == 0  ⇒ aucun TTL, la clé persiste (Aerospike "TTLDontExpire").
//   - TTL <  0  ⇒ TTL par défaut du namespace ("TTLServerDefault").
//   - TTL >  0  ⇒ durée de vie explicite, arrondie à la seconde.
type WriteOptions struct {
	TTL        time.Duration
	OnlyCreate bool // équivalent NX : échoue si la clé existe déjà (ErrKeyExists).
	OnlyUpdate bool // équivalent XX : échoue si la clé n'existe pas (ErrKeyNotFound).
}

// Op encapsule une opération Aerospike pour Client.Operate.
// Le type opaque évite aux handlers d'importer aerospike-client-go directement.
type Op struct {
	raw *aerospike.Operation
}

// GetValueOp lit la valeur dans une chaîne Operate.
// On lit tous les bins (il n'y a que ValueBin dans notre schéma) : évite de
// dépendre d'un helper spécifique au SDK qui change de nom entre versions.
func GetValueOp() Op {
	return Op{raw: aerospike.GetOp()}
}

// AddIntOp incrémente atomiquement la valeur entière du bin principal.
// Délégué à Aerospike : sert de base à INCR/DECR/INCRBY/DECRBY (EPIC 05).
func AddIntOp(delta int64) Op {
	return Op{raw: aerospike.AddOp(aerospike.NewBin(ValueBin, delta))}
}

// PutBytesOp remplace la valeur du bin principal.
func PutBytesOp(value []byte) Op {
	return Op{raw: aerospike.PutOp(aerospike.NewBin(ValueBin, value))}
}

// TouchOp met à jour la TTL sans toucher à la valeur.
func TouchOp() Op {
	return Op{raw: aerospike.TouchOp()}
}

func rawOps(ops []Op) []*aerospike.Operation {
	if len(ops) == 0 {
		return nil
	}
	out := make([]*aerospike.Operation, 0, len(ops))
	for _, o := range ops {
		if o.raw == nil {
			continue
		}
		out = append(out, o.raw)
	}
	return out
}
