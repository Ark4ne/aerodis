// Package config charge et valide la configuration Aerodis.
//
// Sources, par ordre de priorité croissante :
//  1. Valeurs par défaut (cf. Defaults).
//  2. Fichier YAML (chemin passé à Load ; à défaut /etc/aerodis/aerodis.yaml
//     puis ./configs/aerodis.yaml).
//  3. Variables d'environnement préfixées par AERODIS_ (cf. envBindings).
//
// Chaque étape surcharge la précédente. Seul le mapping explicite de
// envBindings est exposé — documenter les overrides évite la confusion entre
// séparateurs de niveaux et underscores dans les noms de champs (ex.
// `server.max_connections`).
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// Config est la racine de la configuration Aerodis.
type Config struct {
	Server    ServerConfig    `koanf:"server"`
	Aerospike AerospikeConfig `koanf:"aerospike"`
	Keymap    KeymapConfig    `koanf:"keymap"`
	Logging   LoggingConfig   `koanf:"logging"`
	Metrics   MetricsConfig   `koanf:"metrics"`
	Debug     DebugConfig     `koanf:"debug"`
}

// DebugConfig active les outils de diagnostic prod (EPIC 08 US-08.6).
// Les endpoints exposés ici partagent le même bind que Metrics — par défaut
// 127.0.0.1 — pour éviter toute exposition publique accidentelle.
type DebugConfig struct {
	Pprof PprofConfig `koanf:"pprof"`
}

// PprofConfig : profilage runtime via /debug/pprof/*.
type PprofConfig struct {
	Enabled bool `koanf:"enabled"`
}

// ServerConfig régit le listener RESP (EPIC 02+).
type ServerConfig struct {
	Bind            string        `koanf:"bind"`
	Port            int           `koanf:"port"`
	MaxConnections  int           `koanf:"max_connections"`
	ReadTimeout     time.Duration `koanf:"read_timeout"`
	WriteTimeout    time.Duration `koanf:"write_timeout"`
	ShutdownTimeout time.Duration `koanf:"shutdown_timeout"`
	Auth            AuthConfig    `koanf:"auth"`
	TLS             TLSConfig     `koanf:"tls"`
}

// AuthConfig pilote l'authentification RESP (EPIC 06). Password vide = pas
// d'auth requise (mode dev).
type AuthConfig struct {
	Password  string              `koanf:"password"`
	RateLimit AuthRateLimitConfig `koanf:"rate_limit"`
}

// AuthRateLimitConfig limite les tentatives AUTH par IP. Désactivé si
// MaxAttempts <= 0.
type AuthRateLimitConfig struct {
	MaxAttempts   int           `koanf:"max_attempts"`
	Window        time.Duration `koanf:"window"`
	BlockDuration time.Duration `koanf:"block_duration"`
}

// TLSConfig configure l'option TLS du listener RESP (EPIC 06 US-06.4).
type TLSConfig struct {
	Enabled      bool   `koanf:"enabled"`
	CertFile     string `koanf:"cert_file"`
	KeyFile      string `koanf:"key_file"`
	ClientCAFile string `koanf:"client_ca_file"`
	MinVersion   string `koanf:"min_version"`
}

// AerospikeHost est un endpoint cluster Aerospike.
type AerospikeHost struct {
	Host string `koanf:"host"`
	Port int    `koanf:"port"`
}

// AerospikeConfig regroupe les paramètres du client Aerospike.
type AerospikeConfig struct {
	Hosts      []AerospikeHost     `koanf:"hosts"`
	Namespace  string              `koanf:"namespace"`
	DefaultSet string              `koanf:"default_set"`
	Auth       AerospikeAuthConfig `koanf:"auth"`
	Timeouts   AerospikeTimeouts   `koanf:"timeouts"`
	Pool       AerospikePoolConfig `koanf:"pool"`
}

// AerospikeAuthConfig contient les credentials (optionnels).
type AerospikeAuthConfig struct {
	User     string `koanf:"user"`
	Password string `koanf:"password"`
}

// AerospikeTimeouts : valeurs par défaut appliquées quand le contexte n'a
// pas de deadline plus stricte.
type AerospikeTimeouts struct {
	Connect time.Duration `koanf:"connect"`
	Read    time.Duration `koanf:"read"`
	Write   time.Duration `koanf:"write"`
}

// AerospikePoolConfig règle le pool de connexions du client Aerospike.
type AerospikePoolConfig struct {
	MaxConnectionsPerNode int `koanf:"max_connections_per_node"`
	MinConnectionsPerNode int `koanf:"min_connections_per_node"`
}

// KeymapConfig configure la traduction clé Redis → (ns, set, userKey).
type KeymapConfig struct {
	Strategy    string   `koanf:"strategy"`
	Separator   string   `koanf:"separator"`
	FallbackSet string   `koanf:"fallback_set"`
	AllowedSets []string `koanf:"allowed_sets"`
}

// LoggingConfig pilote internal/logging.
type LoggingConfig struct {
	Level  string `koanf:"level"`
	Format string `koanf:"format"`
}

// MetricsConfig : endpoint Prometheus (EPIC 04+).
type MetricsConfig struct {
	Enabled bool   `koanf:"enabled"`
	Bind    string `koanf:"bind"`
	Port    int    `koanf:"port"`
}

// DefaultConfigPaths listes les chemins scannés quand --config est vide.
var DefaultConfigPaths = []string{
	"/etc/aerodis/aerodis.yaml",
	"./configs/aerodis.yaml",
}

// Defaults retourne les valeurs par défaut fusionnées avant lecture du YAML.
func Defaults() map[string]any {
	return map[string]any{
		"server.bind":             "0.0.0.0",
		"server.port":             6379,
		"server.max_connections":  10000,
		"server.read_timeout":     "5s",
		"server.write_timeout":    "5s",
		"server.shutdown_timeout": "30s",

		"server.auth.password":                  "",
		"server.auth.rate_limit.max_attempts":   10,
		"server.auth.rate_limit.window":         "1m",
		"server.auth.rate_limit.block_duration": "1m",

		"server.tls.enabled":        false,
		"server.tls.cert_file":      "",
		"server.tls.key_file":       "",
		"server.tls.client_ca_file": "",
		"server.tls.min_version":    "1.3",

		"aerospike.hosts": []map[string]any{
			{"host": "127.0.0.1", "port": 3000},
		},
		"aerospike.namespace":                     "reddlx",
		"aerospike.default_set":                   "kv",
		"aerospike.timeouts.connect":              "1s",
		"aerospike.timeouts.read":                 "500ms",
		"aerospike.timeouts.write":                "500ms",
		"aerospike.pool.max_connections_per_node": 300,
		"aerospike.pool.min_connections_per_node": 10,

		"keymap.strategy":     "prefix_split",
		"keymap.separator":    ":",
		"keymap.fallback_set": "kv",

		"logging.level":  "info",
		"logging.format": "json",

		"metrics.enabled": true,
		"metrics.bind":    "127.0.0.1",
		"metrics.port":    9121,

		"debug.pprof.enabled": false,
	}
}

// envBindings mappe une variable d'environnement à un chemin koanf.
// L'énumération explicite évite l'ambiguïté entre séparateurs hiérarchiques
// et underscores dans les noms de champs (ex: `server.max_connections`).
// La valeur spéciale de `AERODIS_AEROSPIKE_HOSTS` est parsée à part par
// parseHostsEnv : "host1:3000,host2:3000".
var envBindings = map[string]string{
	"AERODIS_SERVER_BIND":             "server.bind",
	"AERODIS_SERVER_PORT":             "server.port",
	"AERODIS_SERVER_MAX_CONNECTIONS":  "server.max_connections",
	"AERODIS_SERVER_READ_TIMEOUT":     "server.read_timeout",
	"AERODIS_SERVER_WRITE_TIMEOUT":    "server.write_timeout",
	"AERODIS_SERVER_SHUTDOWN_TIMEOUT": "server.shutdown_timeout",

	"AERODIS_SERVER_AUTH_PASSWORD":                  "server.auth.password",
	"AERODIS_SERVER_AUTH_RATE_LIMIT_MAX_ATTEMPTS":   "server.auth.rate_limit.max_attempts",
	"AERODIS_SERVER_AUTH_RATE_LIMIT_WINDOW":         "server.auth.rate_limit.window",
	"AERODIS_SERVER_AUTH_RATE_LIMIT_BLOCK_DURATION": "server.auth.rate_limit.block_duration",

	"AERODIS_SERVER_TLS_ENABLED":        "server.tls.enabled",
	"AERODIS_SERVER_TLS_CERT_FILE":      "server.tls.cert_file",
	"AERODIS_SERVER_TLS_KEY_FILE":       "server.tls.key_file",
	"AERODIS_SERVER_TLS_CLIENT_CA_FILE": "server.tls.client_ca_file",
	"AERODIS_SERVER_TLS_MIN_VERSION":    "server.tls.min_version",

	"AERODIS_AEROSPIKE_NAMESPACE":       "aerospike.namespace",
	"AERODIS_AEROSPIKE_DEFAULT_SET":     "aerospike.default_set",
	"AERODIS_AEROSPIKE_USER":            "aerospike.auth.user",
	"AERODIS_AEROSPIKE_PASSWORD":        "aerospike.auth.password",
	"AERODIS_AEROSPIKE_CONNECT_TIMEOUT": "aerospike.timeouts.connect",
	"AERODIS_AEROSPIKE_READ_TIMEOUT":    "aerospike.timeouts.read",
	"AERODIS_AEROSPIKE_WRITE_TIMEOUT":   "aerospike.timeouts.write",
	"AERODIS_AEROSPIKE_MAX_CONNS":       "aerospike.pool.max_connections_per_node",
	"AERODIS_AEROSPIKE_MIN_CONNS":       "aerospike.pool.min_connections_per_node",

	"AERODIS_KEYMAP_STRATEGY":     "keymap.strategy",
	"AERODIS_KEYMAP_SEPARATOR":    "keymap.separator",
	"AERODIS_KEYMAP_FALLBACK_SET": "keymap.fallback_set",

	"AERODIS_LOGGING_LEVEL":  "logging.level",
	"AERODIS_LOGGING_FORMAT": "logging.format",

	"AERODIS_METRICS_ENABLED": "metrics.enabled",
	"AERODIS_METRICS_BIND":    "metrics.bind",
	"AERODIS_METRICS_PORT":    "metrics.port",

	"AERODIS_DEBUG_PPROF_ENABLED": "debug.pprof.enabled",
}

// Load charge la configuration selon la stratégie documentée au package.
// path == "" ⇒ scanne DefaultConfigPaths et utilise le premier existant.
// Si aucun fichier n'existe, les defaults + env suffisent.
func Load(path string) (*Config, error) {
	k := koanf.New(".")

	if err := k.Load(confmap.Provider(Defaults(), "."), nil); err != nil {
		return nil, fmt.Errorf("config: defaults: %w", err)
	}

	resolved, err := resolveConfigPath(path)
	if err != nil {
		return nil, err
	}
	if resolved != "" {
		if err := k.Load(file.Provider(resolved), yaml.Parser()); err != nil {
			return nil, fmt.Errorf("config: lecture %q: %w", resolved, err)
		}
	}

	if err := applyEnvOverrides(k); err != nil {
		return nil, err
	}

	var cfg Config
	if err := k.UnmarshalWithConf("", &cfg, koanf.UnmarshalConf{Tag: "koanf"}); err != nil {
		return nil, fmt.Errorf("config: unmarshal: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func resolveConfigPath(path string) (string, error) {
	if path != "" {
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("config: --config %q introuvable: %w", path, err)
		}
		return path, nil
	}
	for _, p := range DefaultConfigPaths {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", nil
}

func applyEnvOverrides(k *koanf.Koanf) error {
	overrides := map[string]any{}
	for env, path := range envBindings {
		if val, ok := os.LookupEnv(env); ok && val != "" {
			overrides[path] = val
		}
	}
	if raw, ok := os.LookupEnv("AERODIS_AEROSPIKE_HOSTS"); ok && raw != "" {
		hosts, err := parseHostsEnv(raw)
		if err != nil {
			return fmt.Errorf("config: AERODIS_AEROSPIKE_HOSTS: %w", err)
		}
		overrides["aerospike.hosts"] = hosts
	}
	if len(overrides) == 0 {
		return nil
	}
	if err := k.Load(confmap.Provider(overrides, "."), nil); err != nil {
		return fmt.Errorf("config: env overrides: %w", err)
	}
	return nil
}

func parseHostsEnv(raw string) ([]map[string]any, error) {
	var out []map[string]any
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		host, portStr, err := net.SplitHostPort(part)
		if err != nil {
			return nil, fmt.Errorf("entrée %q invalide (attendu host:port): %w", part, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, fmt.Errorf("port %q non numérique dans %q", portStr, part)
		}
		out = append(out, map[string]any{"host": host, "port": port})
	}
	if len(out) == 0 {
		return nil, errors.New("aucun host")
	}
	return out, nil
}

// Validate vérifie les invariants non-triviaux.
func (c *Config) Validate() error {
	var errs []string

	if c.Server.Port < 1 || c.Server.Port > 65535 {
		errs = append(errs, fmt.Sprintf("server.port invalide (%d)", c.Server.Port))
	}
	if c.Server.Bind == "" {
		errs = append(errs, "server.bind vide")
	}
	if c.Server.ShutdownTimeout <= 0 {
		errs = append(errs, "server.shutdown_timeout doit être > 0")
	}

	if len(c.Aerospike.Hosts) == 0 {
		errs = append(errs, "aerospike.hosts vide")
	}
	for i, h := range c.Aerospike.Hosts {
		if h.Host == "" {
			errs = append(errs, fmt.Sprintf("aerospike.hosts[%d].host vide", i))
		}
		if h.Port < 1 || h.Port > 65535 {
			errs = append(errs, fmt.Sprintf("aerospike.hosts[%d].port invalide (%d)", i, h.Port))
		}
	}
	if c.Aerospike.Namespace == "" {
		errs = append(errs, "aerospike.namespace vide")
	}
	if c.Aerospike.DefaultSet == "" {
		errs = append(errs, "aerospike.default_set vide")
	}
	if c.Aerospike.Timeouts.Connect <= 0 {
		errs = append(errs, "aerospike.timeouts.connect doit être > 0")
	}

	switch c.Keymap.Strategy {
	case "flat", "prefix_split":
	default:
		errs = append(errs, fmt.Sprintf("keymap.strategy %q inconnu (flat|prefix_split)", c.Keymap.Strategy))
	}
	if c.Keymap.FallbackSet == "" {
		errs = append(errs, "keymap.fallback_set vide")
	}

	switch strings.ToLower(c.Logging.Level) {
	case "", "debug", "info", "warn", "warning", "error":
	default:
		errs = append(errs, fmt.Sprintf("logging.level %q inconnu", c.Logging.Level))
	}
	switch strings.ToLower(c.Logging.Format) {
	case "", "text", "json":
	default:
		errs = append(errs, fmt.Sprintf("logging.format %q inconnu", c.Logging.Format))
	}

	if c.Server.TLS.Enabled {
		if c.Server.TLS.CertFile == "" {
			errs = append(errs, "server.tls.cert_file requis quand TLS est activé")
		}
		if c.Server.TLS.KeyFile == "" {
			errs = append(errs, "server.tls.key_file requis quand TLS est activé")
		}
		switch c.Server.TLS.MinVersion {
		case "", "1.2", "1.3":
		default:
			errs = append(errs, fmt.Sprintf("server.tls.min_version %q inconnu (1.2|1.3)", c.Server.TLS.MinVersion))
		}
	}

	if c.Metrics.Enabled {
		if c.Metrics.Port < 1 || c.Metrics.Port > 65535 {
			errs = append(errs, fmt.Sprintf("metrics.port invalide (%d)", c.Metrics.Port))
		}
		if c.Metrics.Bind == "" {
			errs = append(errs, "metrics.bind vide")
		}
	}

	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("config invalide: %s", strings.Join(errs, "; "))
}
