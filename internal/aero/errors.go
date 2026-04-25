package aero

import (
	"context"
	"errors"

	"github.com/aerospike/aerospike-client-go/v8"
	"github.com/aerospike/aerospike-client-go/v8/types"
)

// Erreurs métier exposées par le package. Elles sont comparées via errors.Is
// par les handlers pour dériver la réponse RESP appropriée.
var (
	// ErrKeyNotFound : la clé demandée n'existe pas.
	ErrKeyNotFound = errors.New("aero: clé introuvable")
	// ErrKeyExists : écriture NX (OnlyCreate) sur une clé existante.
	ErrKeyExists = errors.New("aero: clé déjà existante")
	// ErrGenerationMismatch : optimistic locking en échec.
	ErrGenerationMismatch = errors.New("aero: génération divergente")
	// ErrTimeout : la requête Aerospike a dépassé le deadline.
	ErrTimeout = errors.New("aero: timeout")
	// ErrInvalidRecord : la clé existe côté Aerospike mais ne porte pas le
	// bin attendu (corruption ou enregistrement écrit hors d'Aerodis).
	ErrInvalidRecord = errors.New("aero: enregistrement sans bin valeur")
)

// translateError convertit une erreur du SDK Aerospike vers nos sentinelles.
// Les erreurs stdlib (notamment context.DeadlineExceeded / context.Canceled)
// sont laissées telles quelles pour préserver errors.Is par le caller.
//
// Note : aerospike.Error a des méthodes non exportées, donc impossible de
// l'implémenter ailleurs ; on s'appuie uniquement sur la méthode publique
// Matches(codes...) plutôt que sur un hypothétique ResultCode().
func translateError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	if aeroErr, ok := errors.AsType[aerospike.Error](err); ok {
		switch {
		case aeroErr.Matches(types.KEY_NOT_FOUND_ERROR):
			return ErrKeyNotFound
		case aeroErr.Matches(types.KEY_EXISTS_ERROR):
			return ErrKeyExists
		case aeroErr.Matches(types.GENERATION_ERROR):
			return ErrGenerationMismatch
		case aeroErr.Matches(types.TIMEOUT, types.NO_AVAILABLE_CONNECTIONS_TO_NODE):
			return ErrTimeout
		}
	}
	return err
}
