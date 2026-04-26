package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad_Defaults(t *testing.T) {
	// Aucun path, aucun env : on doit tomber sur les defaults.
	clearEnv(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Port != 6379 {
		t.Errorf("port défaut %d, want 6379", cfg.Server.Port)
	}
	if cfg.Aerospike.Namespace != "reddlx" {
		t.Errorf("namespace défaut %q", cfg.Aerospike.Namespace)
	}
	if cfg.Aerospike.Timeouts.Read != 500*time.Millisecond {
		t.Errorf("timeout read: %v", cfg.Aerospike.Timeouts.Read)
	}
	if cfg.Keymap.Strategy != "prefix_split" {
		t.Errorf("strategy défaut %q", cfg.Keymap.Strategy)
	}
}

func TestLoad_MinimalYAML(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	path := writeYAML(t, dir, "min.yaml", `
aerospike:
  hosts:
    - host: "aero-1"
      port: 3000
  namespace: "custom_ns"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Aerospike.Namespace != "custom_ns" {
		t.Errorf("namespace=%q, want custom_ns", cfg.Aerospike.Namespace)
	}
	if len(cfg.Aerospike.Hosts) != 1 || cfg.Aerospike.Hosts[0].Host != "aero-1" {
		t.Errorf("hosts: %+v", cfg.Aerospike.Hosts)
	}
	// les autres champs doivent garder les defaults
	if cfg.Server.Port != 6379 {
		t.Errorf("server.port non par défaut: %d", cfg.Server.Port)
	}
}

func TestLoad_FullYAML(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	path := writeYAML(t, dir, "full.yaml", `
server:
  bind: "127.0.0.1"
  port: 7000
  max_connections: 50
  read_timeout: 2s
  write_timeout: 2s
  shutdown_timeout: 10s

aerospike:
  hosts:
    - host: "a"
      port: 3000
    - host: "b"
      port: 3000
  namespace: "ns1"
  default_set: "s1"
  auth:
    user: "u"
    password: "p"
  timeouts:
    connect: 2s
    read: 1s
    write: 1s
  pool:
    max_connections_per_node: 100
    min_connections_per_node: 5

keymap:
  strategy: "flat"
  separator: "/"
  fallback_set: "misc"
  allowed_sets: ["post", "user"]

logging:
  level: "debug"
  format: "text"

metrics:
  enabled: false
  bind: "0.0.0.0"
  port: 9999
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Port != 7000 {
		t.Errorf("port=%d", cfg.Server.Port)
	}
	if len(cfg.Aerospike.Hosts) != 2 {
		t.Errorf("hosts: %+v", cfg.Aerospike.Hosts)
	}
	if cfg.Keymap.Strategy != "flat" {
		t.Errorf("strategy=%q", cfg.Keymap.Strategy)
	}
	if len(cfg.Keymap.AllowedSets) != 2 {
		t.Errorf("allowed_sets=%v", cfg.Keymap.AllowedSets)
	}
	if cfg.Logging.Level != "debug" {
		t.Errorf("log level=%q", cfg.Logging.Level)
	}
	if cfg.Metrics.Enabled {
		t.Error("metrics devrait être disabled")
	}
}

func TestLoad_InvalidYAML(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	path := writeYAML(t, dir, "bad.yaml", "server: [this is not\n  valid yaml")
	if _, err := Load(path); err == nil {
		t.Fatal("attendu erreur YAML invalide")
	}
}

func TestLoad_MissingFile(t *testing.T) {
	clearEnv(t)
	if _, err := Load("/nonexistent/aerodis.yaml"); err == nil {
		t.Fatal("attendu erreur fichier absent")
	}
}

func TestLoad_AuthAndTLS_FromEnv(t *testing.T) {
	clearEnv(t)
	t.Setenv("AERODIS_SERVER_AUTH_PASSWORD", "s3cret")
	t.Setenv("AERODIS_SERVER_TLS_ENABLED", "true")
	t.Setenv("AERODIS_SERVER_TLS_CERT_FILE", "/tmp/cert.pem")
	t.Setenv("AERODIS_SERVER_TLS_KEY_FILE", "/tmp/key.pem")
	t.Setenv("AERODIS_SERVER_TLS_MIN_VERSION", "1.2")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Auth.Password != "s3cret" {
		t.Errorf("password=%q", cfg.Server.Auth.Password)
	}
	if !cfg.Server.TLS.Enabled || cfg.Server.TLS.CertFile != "/tmp/cert.pem" || cfg.Server.TLS.MinVersion != "1.2" {
		t.Errorf("tls=%+v", cfg.Server.TLS)
	}
	if cfg.Server.Auth.RateLimit.MaxAttempts != 10 || cfg.Server.Auth.RateLimit.Window != time.Minute {
		t.Errorf("rate_limit défaut=%+v", cfg.Server.Auth.RateLimit)
	}
}

func TestLoad_EnvOverride(t *testing.T) {
	clearEnv(t)
	t.Setenv("AERODIS_AEROSPIKE_NAMESPACE", "overridden")
	t.Setenv("AERODIS_SERVER_PORT", "12345")
	t.Setenv("AERODIS_LOGGING_LEVEL", "warn")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Aerospike.Namespace != "overridden" {
		t.Errorf("namespace=%q", cfg.Aerospike.Namespace)
	}
	if cfg.Server.Port != 12345 {
		t.Errorf("port=%d", cfg.Server.Port)
	}
	if cfg.Logging.Level != "warn" {
		t.Errorf("level=%q", cfg.Logging.Level)
	}
}

func TestLoad_EnvHostsOverride(t *testing.T) {
	clearEnv(t)
	t.Setenv("AERODIS_AEROSPIKE_HOSTS", "h1:3000,h2:3001")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Aerospike.Hosts) != 2 {
		t.Fatalf("hosts=%+v", cfg.Aerospike.Hosts)
	}
	if cfg.Aerospike.Hosts[0].Host != "h1" || cfg.Aerospike.Hosts[0].Port != 3000 {
		t.Errorf("hosts[0]=%+v", cfg.Aerospike.Hosts[0])
	}
	if cfg.Aerospike.Hosts[1].Host != "h2" || cfg.Aerospike.Hosts[1].Port != 3001 {
		t.Errorf("hosts[1]=%+v", cfg.Aerospike.Hosts[1])
	}
}

func TestLoad_EnvHostsInvalid(t *testing.T) {
	clearEnv(t)
	t.Setenv("AERODIS_AEROSPIKE_HOSTS", "bogus-without-port")
	if _, err := Load(""); err == nil {
		t.Fatal("attendu erreur host invalide")
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{"baseline valide", func(c *Config) {}, false},
		{"port 0", func(c *Config) { c.Server.Port = 0 }, true},
		{"port trop grand", func(c *Config) { c.Server.Port = 99999 }, true},
		{"bind vide", func(c *Config) { c.Server.Bind = "" }, true},
		{"shutdown 0", func(c *Config) { c.Server.ShutdownTimeout = 0 }, true},
		{"pas de host aero", func(c *Config) { c.Aerospike.Hosts = nil }, true},
		{"host sans nom", func(c *Config) { c.Aerospike.Hosts = []AerospikeHost{{Port: 3000}} }, true},
		{"host port 0", func(c *Config) { c.Aerospike.Hosts = []AerospikeHost{{Host: "x", Port: 0}} }, true},
		{"namespace vide", func(c *Config) { c.Aerospike.Namespace = "" }, true},
		{"default_set vide", func(c *Config) { c.Aerospike.DefaultSet = "" }, true},
		{"connect timeout 0", func(c *Config) { c.Aerospike.Timeouts.Connect = 0 }, true},
		{"strategy bogus", func(c *Config) { c.Keymap.Strategy = "foo" }, true},
		{"fallback_set vide", func(c *Config) { c.Keymap.FallbackSet = "" }, true},
		{"log level bogus", func(c *Config) { c.Logging.Level = "trace" }, true},
		{"log format bogus", func(c *Config) { c.Logging.Format = "xml" }, true},
		{"metrics désactivées: port 0 ok", func(c *Config) {
			c.Metrics.Enabled = false
			c.Metrics.Port = 0
			c.Metrics.Bind = ""
		}, false},
		{"metrics activées mais port invalide", func(c *Config) {
			c.Metrics.Enabled = true
			c.Metrics.Port = 0
		}, true},
		{"tls activé sans cert", func(c *Config) {
			c.Server.TLS.Enabled = true
			c.Server.TLS.CertFile = ""
			c.Server.TLS.KeyFile = "k"
		}, true},
		{"tls activé sans key", func(c *Config) {
			c.Server.TLS.Enabled = true
			c.Server.TLS.CertFile = "c"
			c.Server.TLS.KeyFile = ""
		}, true},
		{"tls activé min_version invalide", func(c *Config) {
			c.Server.TLS.Enabled = true
			c.Server.TLS.CertFile = "c"
			c.Server.TLS.KeyFile = "k"
			c.Server.TLS.MinVersion = "1.0"
		}, true},
		{"tls activé valide", func(c *Config) {
			c.Server.TLS.Enabled = true
			c.Server.TLS.CertFile = "c"
			c.Server.TLS.KeyFile = "k"
			c.Server.TLS.MinVersion = "1.3"
		}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baselineValidConfig()
			tc.mutate(&c)
			err := c.Validate()
			if tc.wantErr && err == nil {
				t.Errorf("validation aurait dû échouer")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("validation refusée: %v", err)
			}
		})
	}
}

func baselineValidConfig() Config {
	return Config{
		Server: ServerConfig{
			Bind:            "0.0.0.0",
			Port:            6379,
			ShutdownTimeout: 30 * time.Second,
		},
		Aerospike: AerospikeConfig{
			Hosts:      []AerospikeHost{{Host: "127.0.0.1", Port: 3000}},
			Namespace:  "reddlx",
			DefaultSet: "kv",
			Timeouts:   AerospikeTimeouts{Connect: time.Second, Read: 500 * time.Millisecond, Write: 500 * time.Millisecond},
		},
		Keymap: KeymapConfig{
			Strategy:    "prefix_split",
			Separator:   ":",
			FallbackSet: "kv",
		},
		Logging: LoggingConfig{Level: "info", Format: "json"},
		Metrics: MetricsConfig{Enabled: true, Bind: "127.0.0.1", Port: 9121},
	}
}

func clearEnv(t *testing.T) {
	t.Helper()
	// on nettoie toutes les variables AERODIS_* potentiellement présentes
	for e := range envBindings {
		t.Setenv(e, "")
	}
	t.Setenv("AERODIS_AEROSPIKE_HOSTS", "")
	// t.Setenv("", "") ne supprime pas — un Setenv vide est traité comme "pas d'override"
	// car applyEnvOverrides filtre sur val != "".
}
