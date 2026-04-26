package resp

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/ark4ne/aerodis/internal/config"
)

// BuildTLSConfig fabrique un *tls.Config à partir de la config Aerodis.
// Retourne nil quand cfg.Enabled est false (pas d'erreur).
//
// Comportement (cf. EPIC 06 US-06.4) :
//   - cert_file/key_file requis si Enabled
//   - min_version par défaut "1.3" ; "1.2" autorisé pour compat
//   - client_ca_file non vide ⇒ mTLS (require + verify)
func BuildTLSConfig(cfg config.TLSConfig) (*tls.Config, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("resp: TLS activé mais cert_file/key_file manquant")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("resp: chargement cert/key: %w", err)
	}
	out := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
	}
	switch cfg.MinVersion {
	case "", "1.3":
		out.MinVersion = tls.VersionTLS13
	case "1.2":
		out.MinVersion = tls.VersionTLS12
	default:
		return nil, fmt.Errorf("resp: TLS min_version %q non supporté", cfg.MinVersion)
	}

	if cfg.ClientCAFile != "" {
		raw, err := os.ReadFile(cfg.ClientCAFile)
		if err != nil {
			return nil, fmt.Errorf("resp: lecture client_ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(raw) {
			return nil, fmt.Errorf("resp: client_ca_file %q ne contient aucun certificat valide", cfg.ClientCAFile)
		}
		out.ClientCAs = pool
		out.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return out, nil
}

// Listen ouvre un listener TCP — TLS si tlsCfg n'est pas nil.
func Listen(addr string, tlsCfg *tls.Config) (net.Listener, error) {
	if tlsCfg != nil {
		return tls.Listen("tcp", addr, tlsCfg)
	}
	return net.Listen("tcp", addr)
}
