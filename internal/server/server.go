package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/commands"
	"github.com/ark4ne/aerodis/internal/config"
	"github.com/ark4ne/aerodis/internal/httpapi"
	"github.com/ark4ne/aerodis/internal/keymap"
	"github.com/ark4ne/aerodis/internal/logging"
	"github.com/ark4ne/aerodis/internal/metrics"
	"github.com/ark4ne/aerodis/internal/resp"
)

// Version, Commit et BuildDate sont injectés via -ldflags au packaging
// (cf. .goreleaser.yaml et .gitlab-ci.yml). Ils alimentent la commande HELLO,
// la métrique build_info et la sortie de `aerodis --version`.
var (
	Version   = "0.1.0-dev"
	Commit    = "none"
	BuildDate = "unknown"
)

// Run câble les composants d'Aerodis et bloque jusqu'à ce que ctx soit annulé.
func Run(ctx context.Context, cfg *config.Config) error {
	logger, err := logging.New(logging.Options{
		Level:  cfg.Logging.Level,
		Format: cfg.Logging.Format,
	})
	if err != nil {
		return fmt.Errorf("server: logger: %w", err)
	}

	metrics.Init(Version)
	if cfg.Metrics.Enabled {
		// La gauge aerodis_aerospike_up vit dans internal/aero ; on l'enregistre
		// sur le même registre que les autres métriques.
		aero.RegisterMetrics(metrics.Registry())
	}

	translator, err := keymap.New(
		cfg.Keymap.Strategy,
		cfg.Aerospike.Namespace,
		cfg.Keymap.FallbackSet,
		cfg.Keymap.Separator,
		cfg.Keymap.AllowedSets,
	)
	if err != nil {
		return fmt.Errorf("server: keymap: %w", err)
	}
	logger.Info("server: démarrage",
		"bind", fmt.Sprintf("%s:%d", cfg.Server.Bind, cfg.Server.Port),
		"namespace", cfg.Aerospike.Namespace,
		"keymap", cfg.Keymap.Strategy,
		"version", Version,
	)

	aeroCfg := aeroConfigFrom(cfg)
	rawClient, err := aero.Connect(ctx, aeroCfg, logger)
	if err != nil {
		return fmt.Errorf("server: aero.Connect: %w", err)
	}
	client := metrics.WrapAero(rawClient)
	defer func() { _ = client.Close() }()

	go heartbeat(ctx, client, logger)

	stats := commands.NewStats(generateRunID())
	registry := commands.NewRegistry()
	tracker := commands.NewTracker()

	wrapper := &commands.Wrapper{
		Logger: logger.With("component", "commands"),
		Stats:  stats,
		Silent: map[string]bool{"PING": true}, // évite de spammer les logs des healthchecks
	}
	registry.SetWrapper(wrapper.Wrap)

	// EPIC 06 : auth (password unique). RequireAuth chaîne sa garde sur le
	// wrapper d'instrumentation : NOAUTH passe donc par les logs/métriques.
	authLimiter := commands.NewAuthRateLimiter(
		cfg.Server.Auth.RateLimit.MaxAttempts,
		cfg.Server.Auth.RateLimit.Window,
		cfg.Server.Auth.RateLimit.BlockDuration,
	)
	auth := &commands.Auth{
		Password: cfg.Server.Auth.Password,
		Logger:   logger.With("component", "auth"),
		Limiter:  authLimiter,
	}
	commands.RequireAuth(registry, cfg.Server.Auth.Password)
	auth.Register(registry)

	(&commands.Meta{
		ServerName: "aerodis",
		Version:    Version,
		Tracker:    tracker,
		Auth:       auth,
	}).Register(registry)
	(&commands.KV{
		Aero:       client,
		Translator: translator,
		Logger:     logger.With("component", "kv"),
	}).Register(registry)
	(&commands.Ops{
		Aero:       client,
		Tracker:    tracker,
		Stats:      stats,
		Version:    Version,
		Mode:       "standalone",
		Role:       "master",
		Port:       cfg.Server.Port,
		MaxClients: cfg.Server.MaxConnections,
		Namespace:  cfg.Aerospike.Namespace,
	}).Register(registry)

	// Serveur HTTP /metrics + /healthz (optionnel selon config).
	if cfg.Metrics.Enabled {
		api := &httpapi.Server{
			Addr:        fmt.Sprintf("%s:%d", cfg.Metrics.Bind, cfg.Metrics.Port),
			Logger:      logger.With("component", "httpapi"),
			Registry:    metrics.Registry(),
			Health:      client,
			EnablePprof: cfg.Debug.Pprof.Enabled,
		}
		go func() {
			if err := api.Run(ctx, cfg.Server.ShutdownTimeout); err != nil {
				logger.Error("httpapi: arrêt sur erreur", "err", err)
			}
		}()
	}

	tlsCfg, err := resp.BuildTLSConfig(cfg.Server.TLS)
	if err != nil {
		return fmt.Errorf("server: tls: %w", err)
	}
	respAddr := fmt.Sprintf("%s:%d", cfg.Server.Bind, cfg.Server.Port)
	listener, err := resp.Listen(respAddr, tlsCfg)
	if err != nil {
		return fmt.Errorf("server: listen %q: %w", respAddr, err)
	}
	if tlsCfg != nil {
		logger.Info("resp: TLS activé", "min_version", cfg.Server.TLS.MinVersion, "mtls", cfg.Server.TLS.ClientCAFile != "")
	}

	respServer := &resp.Server{
		Addr:     respAddr,
		Logger:   logger.With("component", "resp"),
		Registry: registry,
		Tracker:  tracker,
		Stats:    stats,
		Listener: listener,
	}

	// Notification systemd : READY=1 dès que le listener accepte des connexions.
	// No-op hors d'une unit Type=notify (NOTIFY_SOCKET non défini).
	if notifySystemd("READY=1\nSTATUS=listening on " + respAddr) {
		logger.Info("systemd: READY=1 envoyé")
	}
	defer notifySystemd("STOPPING=1")

	return respServer.Run(ctx, cfg.Server.ShutdownTimeout)
}

func aeroConfigFrom(cfg *config.Config) aero.Config {
	hosts := make([]aero.Host, 0, len(cfg.Aerospike.Hosts))
	for _, h := range cfg.Aerospike.Hosts {
		hosts = append(hosts, aero.Host{Name: h.Host, Port: h.Port})
	}
	return aero.Config{
		Hosts:                 hosts,
		Namespace:             cfg.Aerospike.Namespace,
		User:                  cfg.Aerospike.Auth.User,
		Password:              cfg.Aerospike.Auth.Password,
		ConnectTimeout:        cfg.Aerospike.Timeouts.Connect,
		ReadTimeout:           cfg.Aerospike.Timeouts.Read,
		WriteTimeout:          cfg.Aerospike.Timeouts.Write,
		MaxConnectionsPerNode: cfg.Aerospike.Pool.MaxConnectionsPerNode,
		MinConnectionsPerNode: cfg.Aerospike.Pool.MinConnectionsPerNode,
	}
}

func heartbeat(ctx context.Context, client aero.Client, logger *slog.Logger) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			err := client.Ping(pingCtx)
			cancel()
			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Warn("aerospike: heartbeat échoué", "err", err)
			}
		}
	}
}

// generateRunID produit un identifiant pseudo-aléatoire 40 chars hex,
// cohérent avec le run_id de Redis. Utilisé par INFO.
func generateRunID() string {
	var buf [20]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
