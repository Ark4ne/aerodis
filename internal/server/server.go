package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/commands"
	"github.com/ark4ne/aerodis/internal/config"
	"github.com/ark4ne/aerodis/internal/keymap"
	"github.com/ark4ne/aerodis/internal/logging"
	"github.com/ark4ne/aerodis/internal/resp"
)

// Version est exposé par la commande HELLO. Sera surchargé via -ldflags
// "-X github.com/ark4ne/aerodis/internal/server.Version=<tag>" lors du
// packaging (EPIC 08).
var Version = "0.1.0-dev"

// Run câble les composants d'Aerodis et bloque jusqu'à ce que ctx soit annulé.
//
// EPIC 02 : ajoute le listener RESP (redcon) au-dessus du client Aerospike
// déjà câblé en EPIC 01. Les handlers de données (GET, SET, ...) arrivent
// en EPIC 03 et seront enregistrés dans la même Registry.
func Run(ctx context.Context, cfg *config.Config) error {
	logger, err := logging.New(logging.Options{
		Level:  cfg.Logging.Level,
		Format: cfg.Logging.Format,
	})
	if err != nil {
		return fmt.Errorf("server: logger: %w", err)
	}

	aero.RegisterMetrics(prometheus.DefaultRegisterer)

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
	)

	aeroCfg := aeroConfigFrom(cfg)
	client, err := aero.Connect(ctx, aeroCfg, logger)
	if err != nil {
		return fmt.Errorf("server: aero.Connect: %w", err)
	}
	defer func() { _ = client.Close() }()

	go heartbeat(ctx, client, logger)

	registry := commands.NewRegistry()
	tracker := commands.NewTracker()
	(&commands.Meta{
		ServerName: "aerodis",
		Version:    Version,
		Tracker:    tracker,
	}).Register(registry)
	(&commands.KV{
		Aero:       client,
		Translator: translator,
		Logger:     logger.With("component", "commands"),
	}).Register(registry)

	respServer := &resp.Server{
		Addr:     fmt.Sprintf("%s:%d", cfg.Server.Bind, cfg.Server.Port),
		Logger:   logger.With("component", "resp"),
		Registry: registry,
		Tracker:  tracker,
	}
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
