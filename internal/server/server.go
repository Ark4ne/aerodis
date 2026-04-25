package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/internal/config"
	"github.com/ark4ne/aerodis/internal/keymap"
	"github.com/ark4ne/aerodis/internal/logging"
)

// Run câble les composants d'Aerodis et bloque jusqu'à ce que ctx soit annulé.
//
// Portée EPIC 01 : logger + client Aerospike + traducteur de clés + gauge
// aerospike_up tenue à jour par une boucle de heartbeat. Le listener RESP
// et les handlers arrivent en EPIC 02/03.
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

	// Heartbeat : maintient aerospike_up à jour hors hot path.
	go heartbeat(ctx, client, logger)

	// translator est déjà construit ; il sera passé aux handlers en EPIC 03.
	// TODO(EPIC 02) : démarrer le listener RESP (redcon) ici.
	// TODO(EPIC 04) : démarrer le serveur HTTP /metrics et /healthz ici.
	_ = translator

	logger.Info("server: prêt (en attente d'un SIGINT/SIGTERM)")
	<-ctx.Done()
	logger.Info("server: arrêt demandé", "cause", context.Cause(ctx))
	return nil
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
