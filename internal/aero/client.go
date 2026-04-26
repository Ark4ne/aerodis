package aero

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"time"

	aerospike "github.com/aerospike/aerospike-client-go/v8"
)

// Client expose l'API étroite consommée par les handlers de commandes.
type Client interface {
	Get(ctx context.Context, ns, set, key string) (*Record, error)
	GetHeader(ctx context.Context, ns, set, key string) (*Record, error)
	GetMulti(ctx context.Context, keys []BatchKey) ([]*Record, error)
	Put(ctx context.Context, ns, set, key string, value []byte, opts WriteOptions) error
	Exists(ctx context.Context, ns, set, key string) (bool, error)
	ExistsMulti(ctx context.Context, keys []BatchKey) ([]bool, error)
	Delete(ctx context.Context, ns, set, key string) (existed bool, err error)
	Touch(ctx context.Context, ns, set, key string, ttl time.Duration) error
	Operate(ctx context.Context, ns, set, key string, ops ...Op) (*Record, error)
	ScanKeys(ctx context.Context, ns, set string, max int) ([]string, error)
	Ping(ctx context.Context) error
	NamespaceObjects(ctx context.Context, ns string) (int64, error)
	Close() error
}

// nativeClient : sous-ensemble de *aerospike.Client consommé ici. Défini comme
// interface pour permettre des doubles de test sans dépendre d'un vrai cluster.
type nativeClient interface {
	Get(policy *aerospike.BasePolicy, key *aerospike.Key, binNames ...string) (*aerospike.Record, aerospike.Error)
	GetHeader(policy *aerospike.BasePolicy, key *aerospike.Key) (*aerospike.Record, aerospike.Error)
	BatchGet(policy *aerospike.BatchPolicy, keys []*aerospike.Key, binNames ...string) ([]*aerospike.Record, aerospike.Error)
	Put(policy *aerospike.WritePolicy, key *aerospike.Key, bins aerospike.BinMap) aerospike.Error
	Exists(policy *aerospike.BasePolicy, key *aerospike.Key) (bool, aerospike.Error)
	BatchExists(policy *aerospike.BatchPolicy, keys []*aerospike.Key) ([]bool, aerospike.Error)
	Delete(policy *aerospike.WritePolicy, key *aerospike.Key) (bool, aerospike.Error)
	Touch(policy *aerospike.WritePolicy, key *aerospike.Key) aerospike.Error
	Operate(policy *aerospike.WritePolicy, key *aerospike.Key, ops ...*aerospike.Operation) (*aerospike.Record, aerospike.Error)
	ScanAll(policy *aerospike.ScanPolicy, namespace, setName string, binNames ...string) (*aerospike.Recordset, aerospike.Error)
	IsConnected() bool
	Close()
	GetNodes() []*aerospike.Node
}

// Config est la sous-section nécessaire au package aero (isole du package config).
type Config struct {
	Hosts                 []Host
	Namespace             string
	User                  string
	Password              string
	ConnectTimeout        time.Duration
	ReadTimeout           time.Duration
	WriteTimeout          time.Duration
	MaxConnectionsPerNode int
	MinConnectionsPerNode int
}

// Host désigne un endpoint Aerospike.
type Host struct {
	Name string
	Port int
}

type client struct {
	native       nativeClient
	logger       *slog.Logger
	defaultRead  time.Duration
	defaultWrite time.Duration

	// Policies de base pré-construites (le hot path n'en fait qu'une copie shallow).
	baseRead  *aerospike.BasePolicy
	baseWrite *aerospike.WritePolicy
	baseInfo  *aerospike.InfoPolicy
}

// New construit le client Aerospike en bootstrap immédiat.
//
// NewClient peut échouer franchement si le cluster n'est pas joignable
// (« Node is not yet fully initialized »). Pour bloquer jusqu'à un état
// sain avec retry, préférer Connect().
func New(cfg Config, logger *slog.Logger) (Client, error) {
	if logger == nil {
		return nil, errors.New("aero: logger requis")
	}
	if len(cfg.Hosts) == 0 {
		return nil, errors.New("aero: aucun host")
	}

	policy := aerospike.NewClientPolicy()
	if cfg.ConnectTimeout > 0 {
		policy.Timeout = cfg.ConnectTimeout
	}
	if cfg.User != "" {
		policy.User = cfg.User
		policy.Password = cfg.Password
	}
	if cfg.MaxConnectionsPerNode > 0 {
		policy.ConnectionQueueSize = cfg.MaxConnectionsPerNode
	}
	if cfg.MinConnectionsPerNode > 0 {
		policy.MinConnectionsPerNode = cfg.MinConnectionsPerNode
	}

	hosts := make([]*aerospike.Host, 0, len(cfg.Hosts))
	for _, h := range cfg.Hosts {
		hosts = append(hosts, aerospike.NewHost(h.Name, h.Port))
	}

	native, aerr := aerospike.NewClientWithPolicyAndHost(policy, hosts...)
	if aerr != nil {
		return nil, fmt.Errorf("aero: NewClient: %w", aerr)
	}

	return wrap(native, cfg, logger), nil
}

func wrap(native nativeClient, cfg Config, logger *slog.Logger) *client {
	readTimeout := cfg.ReadTimeout
	if readTimeout <= 0 {
		readTimeout = 500 * time.Millisecond
	}
	writeTimeout := cfg.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = 500 * time.Millisecond
	}

	base := aerospike.NewPolicy()
	base.TotalTimeout = readTimeout
	base.MaxRetries = 2

	write := aerospike.NewWritePolicy(0, 0)
	write.TotalTimeout = writeTimeout
	write.MaxRetries = 0 // les écritures ne se retryent pas naïvement (risque de double-write)
	// SendKey=true : Aerospike stocke le userKey à côté du digest, indispensable
	// pour SCAN qui doit retourner les clés Redis aux clients (cf. EPIC-05 US-05.9).
	write.SendKey = true

	info := aerospike.NewInfoPolicy()
	info.Timeout = 500 * time.Millisecond

	return &client{
		native:       native,
		logger:       logger,
		defaultRead:  readTimeout,
		defaultWrite: writeTimeout,
		baseRead:     base,
		baseWrite:    write,
		baseInfo:     info,
	}
}

// Connect construit le client puis attend que le cluster soit joignable
// (Ping réussi). Retry exponentiel jusqu'à 30s entre tentatives.
// Retourne quand le Ping passe ou quand ctx est annulé.
//
// Le retry encadre la construction *et* le ping : NewClient échoue
// franchement si aucun noeud n'est joignable au démarrage (ex. : Aerospike
// n'a pas fini son bootstrap, "Node is not yet fully initialized"), il faut
// donc retenter la construction elle-même.
func Connect(ctx context.Context, cfg Config, logger *slog.Logger) (Client, error) {
	backoff := 500 * time.Millisecond
	const maxBackoff = 30 * time.Second
	attempt := 0

	for {
		attempt++
		c, err := New(cfg, logger)
		if err == nil {
			pingCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			err = c.Ping(pingCtx)
			cancel()
			if err == nil {
				setUp(true)
				logger.Info("aerospike: connexion établie", "attempt", attempt)
				return c, nil
			}
			_ = c.Close()
		}
		setUp(false)
		logger.Warn("aerospike: bootstrap en attente",
			"attempt", attempt, "err", err, "backoff", backoff)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("aero: bootstrap annulé après %d tentative(s): %w", attempt, ctx.Err())
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// timeoutFrom renvoie le timeout le plus serré entre la valeur par défaut et
// le deadline éventuel du contexte.
func timeoutFrom(ctx context.Context, def time.Duration) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		switch {
		case remaining <= 0:
			return time.Millisecond
		case remaining < def:
			return remaining
		}
	}
	return def
}

func (c *client) readPolicyFor(ctx context.Context) *aerospike.BasePolicy {
	p := *c.baseRead
	p.TotalTimeout = timeoutFrom(ctx, c.defaultRead)
	return &p
}

func (c *client) writePolicyFor(ctx context.Context, opts WriteOptions) *aerospike.WritePolicy {
	p := *c.baseWrite
	p.TotalTimeout = timeoutFrom(ctx, c.defaultWrite)

	switch {
	case opts.OnlyCreate:
		p.RecordExistsAction = aerospike.CREATE_ONLY
	case opts.OnlyUpdate:
		p.RecordExistsAction = aerospike.UPDATE_ONLY
	default:
		p.RecordExistsAction = aerospike.UPDATE
	}

	switch {
	case opts.KeepTTL:
		p.Expiration = math.MaxUint32 - 1 // TTLDontUpdate : conserve la TTL
	case opts.TTL < 0:
		p.Expiration = 0 // TTLServerDefault : hérite du namespace
	case opts.TTL == 0:
		p.Expiration = math.MaxUint32 // TTLDontExpire : persiste
	default:
		secs := int64(opts.TTL.Round(time.Second).Seconds())
		if secs < 1 {
			secs = 1
		}
		p.Expiration = uint32(secs)
	}

	if opts.ExpectGeneration > 0 {
		p.GenerationPolicy = aerospike.EXPECT_GEN_EQUAL
		p.Generation = opts.ExpectGeneration
	}
	return &p
}

func (c *client) infoPolicyFor(ctx context.Context) *aerospike.InfoPolicy {
	p := *c.baseInfo
	p.Timeout = timeoutFrom(ctx, c.baseInfo.Timeout)
	return &p
}

// Get implémente Client.
func (c *client) Get(ctx context.Context, ns, set, key string) (*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return nil, translateError(kerr)
	}
	record, aerr := c.native.Get(c.readPolicyFor(ctx), aKey, ValueBin)
	if aerr != nil {
		return nil, translateError(aerr)
	}
	if record == nil {
		return nil, ErrKeyNotFound
	}
	return toRecord(record)
}

// Put implémente Client.
func (c *client) Put(ctx context.Context, ns, set, key string, value []byte, opts WriteOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return translateError(kerr)
	}
	bins := aerospike.BinMap{ValueBin: value}
	aerr := c.native.Put(c.writePolicyFor(ctx, opts), aKey, bins)
	return translateError(aerr)
}

// GetHeader implémente Client : lit la TTL et la génération sans charger la valeur.
// Utilisé par TTL/PTTL/PERSIST (cf. EPIC-05 US-05.1, US-05.3).
func (c *client) GetHeader(ctx context.Context, ns, set, key string) (*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return nil, translateError(kerr)
	}
	rec, aerr := c.native.GetHeader(c.readPolicyFor(ctx), aKey)
	if aerr != nil {
		return nil, translateError(aerr)
	}
	if rec == nil {
		return nil, ErrKeyNotFound
	}
	return &Record{
		Generation: rec.Generation,
		Expiration: rec.Expiration,
	}, nil
}

// GetMulti implémente Client : lecture batchée pour MGET (EPIC-05 US-05.4).
// L'ordre de la slice retournée matche celui des keys d'entrée ; les clés
// absentes apparaissent en nil.
func (c *client) GetMulti(ctx context.Context, keys []BatchKey) ([]*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}
	aKeys := make([]*aerospike.Key, len(keys))
	for i, k := range keys {
		aKey, kerr := aerospike.NewKey(k.Namespace, k.Set, k.Key)
		if kerr != nil {
			return nil, translateError(kerr)
		}
		aKeys[i] = aKey
	}
	policy := aerospike.NewBatchPolicy()
	policy.TotalTimeout = timeoutFrom(ctx, c.defaultRead)

	records, aerr := c.native.BatchGet(policy, aKeys, ValueBin)
	if aerr != nil {
		return nil, translateError(aerr)
	}
	out := make([]*Record, len(records))
	for i, r := range records {
		if r == nil {
			continue
		}
		converted, err := toRecord(r)
		if err != nil {
			// bin "v" absent → on remonte nil pour cette position (clé sans payload).
			continue
		}
		out[i] = converted
	}
	return out, nil
}

// ScanKeys implémente Client : énumère les clés (userKey) du set donné.
// Utilisé par SCAN (cf. EPIC-05 US-05.9). max borne le nombre de clés
// renvoyées ; au-delà, on retourne une erreur pour éviter de saturer la
// mémoire serveur — la stratégie streaming arrivera en v1.1.
//
// Exige que les writes utilisent SendKey=true (déjà le cas, cf. wrap()).
func (c *client) ScanKeys(ctx context.Context, ns, setName string, max int) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	policy := aerospike.NewScanPolicy()
	policy.TotalTimeout = timeoutFrom(ctx, c.defaultRead*4) // les scans peuvent être longs
	policy.IncludeBinData = false                           // on ne lit pas les valeurs

	rs, aerr := c.native.ScanAll(policy, ns, setName)
	if aerr != nil {
		return nil, translateError(aerr)
	}
	defer rs.Close()

	// v8 expose Records() comme iter.Seq2[*Record, Error] : on itère jusqu'à
	// épuisement, en vérifiant ctx à chaque tour.
	keys := make([]string, 0, 64)
	for rec, err := range rs.Records() {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		if err != nil {
			return nil, translateError(err)
		}
		if rec == nil || rec.Key == nil {
			continue
		}
		user := rec.Key.Value()
		if user == nil {
			// Aerospike ne stocke le userKey que si SendKey=true à l'écriture ;
			// les vieilles données peuvent ne pas l'avoir. On les saute.
			continue
		}
		s, ok := user.GetObject().(string)
		if !ok {
			if b, isBytes := user.GetObject().([]byte); isBytes {
				s = string(b)
			} else {
				continue
			}
		}
		keys = append(keys, s)
		if max > 0 && len(keys) > max {
			return nil, fmt.Errorf("aero: scan dépasse la limite de %d clés", max)
		}
	}
	return keys, nil
}

// ExistsMulti implémente Client : vérifie l'existence de plusieurs clés en
// un seul round-trip via aerospike.BatchExists. L'ordre de la slice retournée
// matche celui des keys d'entrée.
func (c *client) ExistsMulti(ctx context.Context, keys []BatchKey) ([]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}
	aKeys := make([]*aerospike.Key, len(keys))
	for i, k := range keys {
		aKey, kerr := aerospike.NewKey(k.Namespace, k.Set, k.Key)
		if kerr != nil {
			return nil, translateError(kerr)
		}
		aKeys[i] = aKey
	}
	policy := aerospike.NewBatchPolicy()
	policy.TotalTimeout = timeoutFrom(ctx, c.defaultRead)
	results, aerr := c.native.BatchExists(policy, aKeys)
	if aerr != nil {
		return nil, translateError(aerr)
	}
	return results, nil
}

// Exists implémente Client.
func (c *client) Exists(ctx context.Context, ns, set, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return false, translateError(kerr)
	}
	ok, aerr := c.native.Exists(c.readPolicyFor(ctx), aKey)
	if aerr != nil {
		return false, translateError(aerr)
	}
	return ok, nil
}

// Delete implémente Client.
func (c *client) Delete(ctx context.Context, ns, set, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return false, translateError(kerr)
	}
	existed, aerr := c.native.Delete(c.writePolicyFor(ctx, WriteOptions{TTL: -1}), aKey)
	if aerr != nil {
		return false, translateError(aerr)
	}
	return existed, nil
}

// Touch implémente Client. Met à jour la TTL uniquement si la clé existe.
func (c *client) Touch(ctx context.Context, ns, set, key string, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return translateError(kerr)
	}
	p := c.writePolicyFor(ctx, WriteOptions{TTL: ttl})
	p.RecordExistsAction = aerospike.UPDATE_ONLY
	aerr := c.native.Touch(p, aKey)
	return translateError(aerr)
}

// Operate implémente Client.
func (c *client) Operate(ctx context.Context, ns, set, key string, ops ...Op) (*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return nil, errors.New("aero: Operate sans opération")
	}
	aKey, kerr := aerospike.NewKey(ns, set, key)
	if kerr != nil {
		return nil, translateError(kerr)
	}
	record, aerr := c.native.Operate(c.writePolicyFor(ctx, WriteOptions{TTL: -1}), aKey, rawOps(ops)...)
	if aerr != nil {
		return nil, translateError(aerr)
	}
	if record == nil {
		return nil, ErrKeyNotFound
	}
	return toRecord(record)
}

// NamespaceObjects retourne le nombre d'objets actuellement stockés dans
// le namespace Aerospike donné via la commande info "namespace/<ns>".
// Utilisé par DBSIZE (cf. EPIC-04 US-04.5).
func (c *client) NamespaceObjects(ctx context.Context, ns string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !c.native.IsConnected() {
		return 0, ErrTimeout
	}
	nodes := c.native.GetNodes()
	if len(nodes) == 0 {
		return 0, errors.New("aero: aucun noeud disponible")
	}
	cmd := "namespace/" + ns
	info, aerr := nodes[0].RequestInfo(c.infoPolicyFor(ctx), cmd)
	if aerr != nil {
		return 0, translateError(aerr)
	}
	raw, ok := info[cmd]
	if !ok {
		return 0, fmt.Errorf("aero: réponse INFO sans %q", cmd)
	}
	return parseObjects(raw), nil
}

// parseObjects extrait le champ objects=<N> d'une réponse INFO Aerospike au
// format "key=val;key=val;..." ; renvoie 0 si le champ est absent ou non-numérique.
func parseObjects(raw string) int64 {
	for _, part := range splitFields(raw) {
		eq := indexByte(part, '=')
		if eq < 0 {
			continue
		}
		if part[:eq] == "objects" {
			n, err := strconv.ParseInt(part[eq+1:], 10, 64)
			if err != nil {
				return 0
			}
			return n
		}
	}
	return 0
}

func splitFields(s string) []string {
	out := make([]string, 0, 8)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ';' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// Ping implémente Client : RequestInfo trivial sur un noeud quelconque.
func (c *client) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.native.IsConnected() {
		return ErrTimeout
	}
	nodes := c.native.GetNodes()
	if len(nodes) == 0 {
		return errors.New("aero: aucun noeud disponible")
	}
	_, aerr := nodes[0].RequestInfo(c.infoPolicyFor(ctx), "build")
	if aerr != nil {
		return translateError(aerr)
	}
	return nil
}

// Close implémente Client.
func (c *client) Close() error {
	c.native.Close()
	setUp(false)
	return nil
}

func toRecord(r *aerospike.Record) (*Record, error) {
	raw, ok := r.Bins[ValueBin]
	if !ok {
		// Une clé sans bin "v" est anormale : soit la donnée a été écrite
		// hors d'Aerodis, soit le schéma a divergé. On remonte l'erreur typée
		// pour que le handler décide quoi en faire (logger + erreur RESP).
		return nil, ErrInvalidRecord
	}
	val, err := toBytes(raw)
	if err != nil {
		return nil, err
	}
	return &Record{
		Value:      val,
		Generation: r.Generation,
		Expiration: r.Expiration,
	}, nil
}

func toBytes(v any) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case []byte:
		return x, nil
	case string:
		return []byte(x), nil
	case int64:
		return []byte(strconv.FormatInt(x, 10)), nil
	case int:
		return []byte(strconv.Itoa(x)), nil
	default:
		return nil, fmt.Errorf("aero: type de bin inattendu %T", v)
	}
}
