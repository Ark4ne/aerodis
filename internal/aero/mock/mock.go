// Package mock fournit un double manuel de aero.Client pour les tests
// unitaires (les tests d'intégration utilisent le vrai client).
//
// Le pattern « function fields » a été préféré à gomock : il est plus lisible,
// debuggable au pas-à-pas, et suffisant tant que l'interface aero.Client
// reste aussi étroite.
package mock

import (
	"context"
	"errors"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
)

// Client est un double manuel de aero.Client.
// Chaque *Func nil remonte errUnexpectedCall pour détecter immédiatement un
// appel non prévu par le test. Le compteur *Calls permet des assertions
// de volume simples.
type Client struct {
	GetFunc              func(ctx context.Context, ns, set, key string) (*aero.Record, error)
	GetHeaderFunc        func(ctx context.Context, ns, set, key string) (*aero.Record, error)
	GetMultiFunc         func(ctx context.Context, keys []aero.BatchKey) ([]*aero.Record, error)
	PutFunc              func(ctx context.Context, ns, set, key string, value []byte, opts aero.WriteOptions) error
	ExistsFunc           func(ctx context.Context, ns, set, key string) (bool, error)
	ExistsMultiFunc      func(ctx context.Context, keys []aero.BatchKey) ([]bool, error)
	DeleteFunc           func(ctx context.Context, ns, set, key string) (bool, error)
	TouchFunc            func(ctx context.Context, ns, set, key string, ttl time.Duration) error
	OperateFunc          func(ctx context.Context, ns, set, key string, ops ...aero.Op) (*aero.Record, error)
	ScanKeysFunc         func(ctx context.Context, ns, set string, max int) ([]string, error)
	PingFunc             func(ctx context.Context) error
	NamespaceObjectsFunc func(ctx context.Context, ns string) (int64, error)
	CloseFunc            func() error

	Calls struct {
		Get, GetHeader, GetMulti, Put, Exists, ExistsMulti, Delete, Touch, Operate, ScanKeys, Ping, NamespaceObjects, Close int
	}
}

var errUnexpectedCall = errors.New("mock: appel inattendu (aucun *Func configuré)")

// New crée un mock avec des valeurs par défaut « neutres » : tout renvoie
// ErrKeyNotFound / false / nil selon la méthode. Surcharger via les *Func.
func New() *Client {
	return &Client{
		GetFunc: func(context.Context, string, string, string) (*aero.Record, error) {
			return nil, aero.ErrKeyNotFound
		},
		GetHeaderFunc: func(context.Context, string, string, string) (*aero.Record, error) {
			return nil, aero.ErrKeyNotFound
		},
		GetMultiFunc: func(_ context.Context, keys []aero.BatchKey) ([]*aero.Record, error) {
			return make([]*aero.Record, len(keys)), nil
		},
		ScanKeysFunc: func(context.Context, string, string, int) ([]string, error) {
			return nil, nil
		},
		PutFunc: func(context.Context, string, string, string, []byte, aero.WriteOptions) error {
			return nil
		},
		ExistsFunc: func(context.Context, string, string, string) (bool, error) {
			return false, nil
		},
		ExistsMultiFunc: func(_ context.Context, keys []aero.BatchKey) ([]bool, error) {
			out := make([]bool, len(keys))
			return out, nil
		},
		DeleteFunc: func(context.Context, string, string, string) (bool, error) {
			return false, nil
		},
		TouchFunc: func(context.Context, string, string, string, time.Duration) error {
			return aero.ErrKeyNotFound
		},
		OperateFunc: func(context.Context, string, string, string, ...aero.Op) (*aero.Record, error) {
			return nil, aero.ErrKeyNotFound
		},
		PingFunc:             func(context.Context) error { return nil },
		NamespaceObjectsFunc: func(context.Context, string) (int64, error) { return 0, nil },
		CloseFunc:            func() error { return nil },
	}
}

// Get implémente aero.Client.
func (m *Client) Get(ctx context.Context, ns, set, key string) (*aero.Record, error) {
	m.Calls.Get++
	if m.GetFunc == nil {
		return nil, errUnexpectedCall
	}
	return m.GetFunc(ctx, ns, set, key)
}

// GetHeader implémente aero.Client.
func (m *Client) GetHeader(ctx context.Context, ns, set, key string) (*aero.Record, error) {
	m.Calls.GetHeader++
	if m.GetHeaderFunc == nil {
		return nil, errUnexpectedCall
	}
	return m.GetHeaderFunc(ctx, ns, set, key)
}

// GetMulti implémente aero.Client.
func (m *Client) GetMulti(ctx context.Context, keys []aero.BatchKey) ([]*aero.Record, error) {
	m.Calls.GetMulti++
	if m.GetMultiFunc == nil {
		return nil, errUnexpectedCall
	}
	return m.GetMultiFunc(ctx, keys)
}

// ScanKeys implémente aero.Client.
func (m *Client) ScanKeys(ctx context.Context, ns, set string, max int) ([]string, error) {
	m.Calls.ScanKeys++
	if m.ScanKeysFunc == nil {
		return nil, errUnexpectedCall
	}
	return m.ScanKeysFunc(ctx, ns, set, max)
}

// Put implémente aero.Client.
func (m *Client) Put(ctx context.Context, ns, set, key string, value []byte, opts aero.WriteOptions) error {
	m.Calls.Put++
	if m.PutFunc == nil {
		return errUnexpectedCall
	}
	return m.PutFunc(ctx, ns, set, key, value, opts)
}

// Exists implémente aero.Client.
func (m *Client) Exists(ctx context.Context, ns, set, key string) (bool, error) {
	m.Calls.Exists++
	if m.ExistsFunc == nil {
		return false, errUnexpectedCall
	}
	return m.ExistsFunc(ctx, ns, set, key)
}

// ExistsMulti implémente aero.Client.
func (m *Client) ExistsMulti(ctx context.Context, keys []aero.BatchKey) ([]bool, error) {
	m.Calls.ExistsMulti++
	if m.ExistsMultiFunc == nil {
		return nil, errUnexpectedCall
	}
	return m.ExistsMultiFunc(ctx, keys)
}

// Delete implémente aero.Client.
func (m *Client) Delete(ctx context.Context, ns, set, key string) (bool, error) {
	m.Calls.Delete++
	if m.DeleteFunc == nil {
		return false, errUnexpectedCall
	}
	return m.DeleteFunc(ctx, ns, set, key)
}

// Touch implémente aero.Client.
func (m *Client) Touch(ctx context.Context, ns, set, key string, ttl time.Duration) error {
	m.Calls.Touch++
	if m.TouchFunc == nil {
		return errUnexpectedCall
	}
	return m.TouchFunc(ctx, ns, set, key, ttl)
}

// Operate implémente aero.Client.
func (m *Client) Operate(ctx context.Context, ns, set, key string, ops ...aero.Op) (*aero.Record, error) {
	m.Calls.Operate++
	if m.OperateFunc == nil {
		return nil, errUnexpectedCall
	}
	return m.OperateFunc(ctx, ns, set, key, ops...)
}

// Ping implémente aero.Client.
func (m *Client) Ping(ctx context.Context) error {
	m.Calls.Ping++
	if m.PingFunc == nil {
		return errUnexpectedCall
	}
	return m.PingFunc(ctx)
}

// NamespaceObjects implémente aero.Client.
func (m *Client) NamespaceObjects(ctx context.Context, ns string) (int64, error) {
	m.Calls.NamespaceObjects++
	if m.NamespaceObjectsFunc == nil {
		return 0, errUnexpectedCall
	}
	return m.NamespaceObjectsFunc(ctx, ns)
}

// Close implémente aero.Client.
func (m *Client) Close() error {
	m.Calls.Close++
	if m.CloseFunc == nil {
		return nil
	}
	return m.CloseFunc()
}
