package metrics

import (
	"context"
	"errors"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
)

// WrapAero retourne un aero.Client qui enregistre la latence et le status
// de chaque opération via RecordAeroOp avant de déléguer à inner. Statuts :
//   - "ok"      : appel sans erreur
//   - "missing" : ErrKeyNotFound (cas attendu pour GET/Touch/Delete absent)
//   - "err"     : toute autre erreur (ErrTimeout, network, etc.)
func WrapAero(inner aero.Client) aero.Client {
	return &aeroDecorator{inner: inner}
}

type aeroDecorator struct{ inner aero.Client }

func (d *aeroDecorator) record(op string, start time.Time, err error) {
	RecordAeroOp(op, aeroStatus(err), time.Since(start))
}

func aeroStatus(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, aero.ErrKeyNotFound), errors.Is(err, aero.ErrKeyExists):
		// "missing" couvre les écarts attendus (NX/XX, GET absent) — pas une vraie erreur.
		return "missing"
	default:
		return "err"
	}
}

func (d *aeroDecorator) Get(ctx context.Context, ns, set, key string) (*aero.Record, error) {
	start := time.Now()
	rec, err := d.inner.Get(ctx, ns, set, key)
	d.record("get", start, err)
	return rec, err
}

func (d *aeroDecorator) GetHeader(ctx context.Context, ns, set, key string) (*aero.Record, error) {
	start := time.Now()
	rec, err := d.inner.GetHeader(ctx, ns, set, key)
	d.record("get_header", start, err)
	return rec, err
}

func (d *aeroDecorator) GetMulti(ctx context.Context, keys []aero.BatchKey) ([]*aero.Record, error) {
	start := time.Now()
	out, err := d.inner.GetMulti(ctx, keys)
	d.record("get_multi", start, err)
	return out, err
}

func (d *aeroDecorator) ScanKeys(ctx context.Context, ns, set string, max int) ([]string, error) {
	start := time.Now()
	out, err := d.inner.ScanKeys(ctx, ns, set, max)
	d.record("scan_keys", start, err)
	return out, err
}

func (d *aeroDecorator) Put(ctx context.Context, ns, set, key string, value []byte, opts aero.WriteOptions) error {
	start := time.Now()
	err := d.inner.Put(ctx, ns, set, key, value, opts)
	d.record("put", start, err)
	return err
}

func (d *aeroDecorator) Exists(ctx context.Context, ns, set, key string) (bool, error) {
	start := time.Now()
	ok, err := d.inner.Exists(ctx, ns, set, key)
	d.record("exists", start, err)
	return ok, err
}

func (d *aeroDecorator) ExistsMulti(ctx context.Context, keys []aero.BatchKey) ([]bool, error) {
	start := time.Now()
	out, err := d.inner.ExistsMulti(ctx, keys)
	d.record("exists_multi", start, err)
	return out, err
}

func (d *aeroDecorator) Delete(ctx context.Context, ns, set, key string) (bool, error) {
	start := time.Now()
	ex, err := d.inner.Delete(ctx, ns, set, key)
	d.record("delete", start, err)
	return ex, err
}

func (d *aeroDecorator) Touch(ctx context.Context, ns, set, key string, ttl time.Duration) error {
	start := time.Now()
	err := d.inner.Touch(ctx, ns, set, key, ttl)
	d.record("touch", start, err)
	return err
}

func (d *aeroDecorator) Operate(ctx context.Context, ns, set, key string, ops ...aero.Op) (*aero.Record, error) {
	start := time.Now()
	rec, err := d.inner.Operate(ctx, ns, set, key, ops...)
	d.record("operate", start, err)
	return rec, err
}

func (d *aeroDecorator) Ping(ctx context.Context) error {
	start := time.Now()
	err := d.inner.Ping(ctx)
	d.record("ping", start, err)
	return err
}

func (d *aeroDecorator) NamespaceObjects(ctx context.Context, ns string) (int64, error) {
	start := time.Now()
	n, err := d.inner.NamespaceObjects(ctx, ns)
	d.record("namespace_objects", start, err)
	return n, err
}

func (d *aeroDecorator) Close() error {
	return d.inner.Close()
}
