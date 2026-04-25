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
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/ark4ne/aerodis/internal/aero"
)

const (
	testNamespace = "reddlx"
	testSet       = "it" // set unique à la suite : évite la pollution entre runs
)

var (
	initOnce     sync.Once
	sharedClient aero.Client
	container    testcontainers.Container
	initErr      error
)

// TestMain démarre un container Aerospike unique partagé par tous les tests
// du package (gros gain de temps), puis termine le container à la fin.
func TestMain(m *testing.M) {
	if os.Getenv("SKIP_INTEGRATION") == "1" {
		// Tag integration actif mais exécution explicitement skip : on exit 0
		// sans toucher au SDK Docker.
		os.Exit(0)
	}
	code := m.Run()
	if container != nil {
		_ = container.Terminate(context.Background())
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

	// On bypasse /entrypoint.sh : ce script regénère /etc/aerospike/aerospike.conf
	// depuis un template, et son template force la combinaison
	// `default-ttl > 0 ⇔ nsup-period > 0`. Or pour la sémantique Redis on veut
	// `default-ttl 0` (pas d'expiration par défaut) AVEC `nsup-period > 0`
	// (sinon FAIL_FORBIDDEN sur tout PUT/Touch avec TTL par clé).
	// On lance asd directement avec notre conf qui colle à ces invariants.
	req := testcontainers.ContainerRequest{
		Image:        "aerospike/aerospike-server:latest",
		ExposedPorts: []string{"3000/tcp"},
		Files: []testcontainers.ContainerFile{{
			HostFilePath:      confFile(),
			ContainerFilePath: "/aerospike-test.conf",
			FileMode:          0o644,
		}},
		Entrypoint: []string{"/usr/bin/asd"},
		Cmd:        []string{"--foreground", "--config-file", "/aerospike-test.conf"},
		WaitingFor: wait.ForLog("service ready").WithStartupTimeout(90 * time.Second),
	}

	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		initErr = err
		return
	}
	container = c

	host, err := c.Host(ctx)
	if err != nil {
		initErr = err
		return
	}
	port, err := c.MappedPort(ctx, "3000/tcp")
	if err != nil {
		initErr = err
		return
	}
	portInt, err := strconv.Atoi(port.Port())
	if err != nil {
		initErr = err
		return
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client, err := aero.Connect(ctx, aero.Config{
		Hosts:          []aero.Host{{Name: host, Port: portInt}},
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

// confFile résout le chemin de test/aerospike.conf indépendamment du cwd.
func confFile() string {
	_, thisFile, _, _ := runtime.Caller(0)
	// helper.go → test/integration/aero/ ⇒ aerospike.conf est dans ../../
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "aerospike.conf"))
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
