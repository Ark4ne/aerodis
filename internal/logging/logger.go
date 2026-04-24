// Package logging fournit un *slog.Logger configuré pour Aerodis.
//
// Format : "text" (dev) ou "json" (prod).
// Niveau : "debug", "info", "warn", "error".
//
// Toutes les dépendances passent par injection : ne jamais appeler slog.Default()
// ni log.Default() dans le code applicatif — transporter le logger via constructeur
// ou via contexte (slog.With / slog.NewContext).
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Options pilote la création du logger.
type Options struct {
	// Format : "text" (par défaut) ou "json".
	Format string
	// Level : "debug", "info" (par défaut), "warn", "error".
	Level string
	// Output : destination des logs. os.Stderr si nil.
	Output io.Writer
}

// New construit un *slog.Logger à partir des options.
// Retourne une erreur si Format ou Level est invalide.
func New(opts Options) (*slog.Logger, error) {
	level, err := ParseLevel(opts.Level)
	if err != nil {
		return nil, err
	}

	out := opts.Output
	if out == nil {
		out = os.Stderr
	}

	handlerOpts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	switch strings.ToLower(strings.TrimSpace(opts.Format)) {
	case "", "text":
		handler = slog.NewTextHandler(out, handlerOpts)
	case "json":
		handler = slog.NewJSONHandler(out, handlerOpts)
	default:
		return nil, fmt.Errorf("logging: format %q inconnu (attendu: text|json)", opts.Format)
	}

	return slog.New(handler), nil
}

// ParseLevel convertit une chaîne en slog.Level. Chaîne vide → Info.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logging: niveau %q inconnu (attendu: debug|info|warn|error)", s)
	}
}
