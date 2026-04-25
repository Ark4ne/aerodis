package aero

import (
	"context"
	"errors"
	"testing"
)

func TestTranslateError_Nil(t *testing.T) {
	if got := translateError(nil); got != nil {
		t.Errorf("nil → %v", got)
	}
}

func TestTranslateError_PassThroughContext(t *testing.T) {
	if got := translateError(context.Canceled); !errors.Is(got, context.Canceled) {
		t.Errorf("context.Canceled perdu: %v", got)
	}
	if got := translateError(context.DeadlineExceeded); !errors.Is(got, context.DeadlineExceeded) {
		t.Errorf("context.DeadlineExceeded perdu: %v", got)
	}
}

func TestTranslateError_PlainError(t *testing.T) {
	plain := errors.New("bogus")
	got := translateError(plain)
	if !errors.Is(got, plain) {
		t.Errorf("erreur arbitraire devrait passer tel-quel, got %v", got)
	}
}

// Les mappings types.ResultCode → sentinelle (ErrKeyNotFound/ErrKeyExists/…)
// sont vérifiés par les tests d'intégration (test/integration/aero). Fabriquer
// un faux aerospike.Error complet ici serait fragile : l'interface du SDK
// expose une dizaine de méthodes (Node, SetInDoubt, Iter, Trace…) qui
// évoluent entre versions mineures.
