// Commande aerodis — bridge RESP3 → Aerospike.
//
// L'entrypoint est volontairement minimal : parse des flags, installation
// du gestionnaire de signaux, délégation à internal/server.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ark4ne/aerodis/internal/config"
	"github.com/ark4ne/aerodis/internal/server"
)

func main() {
	configPath := flag.String("config", "",
		"chemin vers le fichier YAML (défaut: /etc/aerodis/aerodis.yaml puis ./configs/aerodis.yaml)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "aerodis:", err)
		os.Exit(1)
	}

	if err := server.Run(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "aerodis:", err)
		os.Exit(1)
	}
}
