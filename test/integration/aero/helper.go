//go:build integration

// Package aero_integration contient les tests d'intégration du package
// internal/aero exécutés contre un vrai Aerospike démarré par testcontainers.
//
// Pour les skipper en local :
//
//	SKIP_INTEGRATION=1 go test -tags=integration ./test/integration/...
package aero_integration

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ark4ne/aerodis/internal/aero"
	"github.com/ark4ne/aerodis/test/integration/aerohelper"
)

const (
	testNamespace = "reddlx"
	testSet       = "it" // set unique à la suite : évite la pollution entre runs
)

var (
	initOnce     sync.Once
	sharedClient aero.Client
	terminate    func()
	initErr      error
)

// TestMain démarre un container Aerospike unique partagé par tous les tests
// du package (gros gain de temps), puis termine le container à la fin.
func TestMain(m *testing.M) {
	if os.Getenv("SKIP_INTEGRATION") == "1" {
		os.Exit(0)
	}
	code := m.Run()
	if terminate != nil {
		terminate()
	}
	os.Exit(code)
}

// getClient retourne le client Aerospike partagé, en démarrant le container
// au premier appel. Les erreurs de bootstrap sont remontées via t.Fatal pour
// que la suite stoppe nettement plutôt que d'enchaîner des tests cassés.
func getClient(t *testing.T) aero.Client {
	t.Helper()
	initOnce.Do(startAerospike)
	if initErr != nil {
		t.Fatalf("bootstrap Aerospike: %v", initErr)
	}
	return sharedClient
}

func startAerospike() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	ep, err := aerohelper.Start(ctx)
	if err != nil {
		initErr = err
		return
	}
	terminate = ep.Terminate

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client, err := aero.Connect(ctx, aero.Config{
		Hosts:          []aero.Host{{Name: ep.Host, Port: ep.Port}},
		Namespace:      testNamespace,
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    time.Second,
		WriteTimeout:   time.Second,
	}, logger)
	if err != nil {
		initErr = err
		return
	}
	sharedClient = client
}

// uniqueKey génère une clé unique par test pour éviter la pollution entre tests
// au sein d'un même run de la suite (qui partage le même container).
func uniqueKey(t *testing.T, suffix string) string {
	t.Helper()
	return t.Name() + "-" + suffix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// deleteKey supprime une clé et l'associe à t.Cleanup pour le nettoyage final.
func deleteKey(t *testing.T, client aero.Client, key string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := client.Delete(ctx, testNamespace, testSet, key); err != nil {
			t.Logf("cleanup delete %q: %v", key, err)
		}
	})
}

// requireCtx crée un context bornné, enregistre l'annulation dans cleanup.
func requireCtx(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// assertClientUsable est un petit sanity check utilisé par les tests pour
// s'assurer que le client est en bon état avant de tester une sous-fonctionnalité.
func assertClientUsable(t *testing.T, client aero.Client) {
	t.Helper()
	require.NoError(t, client.Ping(requireCtx(t, 500*time.Millisecond)))
}
