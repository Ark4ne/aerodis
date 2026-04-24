// Commande aerodis — bridge RESP3 → Aerospike.
//
// L'entrypoint est volontairement minimal : parse des flags, installation
// du gestionnaire de signaux, délégation à internal/server (ajouté en EPIC 01+).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	configPath := flag.String("config", "",
		"chemin vers le fichier YAML (défaut: /etc/aerodis/aerodis.yaml puis ./configs/aerodis.yaml)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, *configPath); err != nil {
		fmt.Fprintln(os.Stderr, "aerodis:", err)
		os.Exit(1)
	}
}

// run sera remplacé par server.Run(ctx, cfg) à partir de l'EPIC 01.
func run(ctx context.Context, configPath string) error {
	fmt.Fprintf(os.Stderr, "aerodis: squelette EPIC-00 — config=%q\n", configPath)
	fmt.Fprintln(os.Stderr, "aerodis: la logique serveur sera câblée en EPIC 01+")
	<-ctx.Done()
	fmt.Fprintln(os.Stderr, "aerodis: arrêt")
	return nil
}
