//go:build integration

package aerohelper

import (
	"context"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Endpoint décrit un Aerospike démarré : Host:Port et un Terminate à appeler
// quand le test (ou la suite) est terminé.
type Endpoint struct {
	Host      string
	Port      int
	Terminate func()
}

// Start démarre un container Aerospike avec test/aerospike.conf monté et
// asd lancé directement (bypass de l'entrypoint qui regénère la conf).
//
// Le ctx fourni doit avoir un timeout assez large (≥ 90s recommandé) pour
// couvrir le pull de l'image et le bootstrap d'Aerospike.
func Start(ctx context.Context) (*Endpoint, error) {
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
		return nil, err
	}

	host, err := c.Host(ctx)
	if err != nil {
		_ = c.Terminate(context.Background())
		return nil, err
	}
	port, err := c.MappedPort(ctx, "3000/tcp")
	if err != nil {
		_ = c.Terminate(context.Background())
		return nil, err
	}
	portInt, err := strconv.Atoi(port.Port())
	if err != nil {
		_ = c.Terminate(context.Background())
		return nil, err
	}

	return &Endpoint{
		Host: host,
		Port: portInt,
		Terminate: func() {
			_ = c.Terminate(context.Background())
		},
	}, nil
}

// confFile retourne le chemin absolu vers test/aerospike.conf indépendamment
// du cwd : chaque package qui démarre Aerospike pointe sur la même conf.
func confFile() string {
	_, thisFile, _, _ := runtime.Caller(0)
	// aerohelper/aerospike.go → ../../aerospike.conf (test/aerospike.conf)
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "aerospike.conf"))
}
