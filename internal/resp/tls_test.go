package resp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ark4ne/aerodis/internal/config"
)

// generateSelfSigned crée une paire cert+key auto-signée pour les tests TLS.
// Renvoie les chemins fichiers cert et key dans tmpDir.
func generateSelfSigned(t *testing.T, tmpDir string) (certPath, keyPath string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("genkey: %v", err)
	}

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "aerodis-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}

	certPath = filepath.Join(tmpDir, "cert.pem")
	keyPath = filepath.Join(tmpDir, "key.pem")

	certPEM, err := os.Create(certPath)
	if err != nil {
		t.Fatalf("cert file: %v", err)
	}
	_ = pem.Encode(certPEM, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	certPEM.Close()

	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM, err := os.Create(keyPath)
	if err != nil {
		t.Fatalf("key file: %v", err)
	}
	_ = pem.Encode(keyPEM, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	keyPEM.Close()

	return certPath, keyPath
}

func TestBuildTLSConfig_Disabled(t *testing.T) {
	cfg, err := BuildTLSConfig(config.TLSConfig{Enabled: false})
	if err != nil || cfg != nil {
		t.Errorf("attendu nil/nil, got cfg=%v err=%v", cfg, err)
	}
}

func TestBuildTLSConfig_MissingFiles(t *testing.T) {
	_, err := BuildTLSConfig(config.TLSConfig{Enabled: true})
	if err == nil {
		t.Fatal("attendu erreur : cert/key manquants")
	}
}

func TestBuildTLSConfig_Success(t *testing.T) {
	dir := t.TempDir()
	cert, key := generateSelfSigned(t, dir)

	cfg, err := BuildTLSConfig(config.TLSConfig{
		Enabled:    true,
		CertFile:   cert,
		KeyFile:    key,
		MinVersion: "1.3",
	})
	if err != nil {
		t.Fatalf("BuildTLSConfig: %v", err)
	}
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("MinVersion=%d", cfg.MinVersion)
	}
	if len(cfg.Certificates) != 1 {
		t.Errorf("cert non chargé")
	}
}

func TestBuildTLSConfig_TLS12(t *testing.T) {
	dir := t.TempDir()
	cert, key := generateSelfSigned(t, dir)

	cfg, err := BuildTLSConfig(config.TLSConfig{
		Enabled:    true,
		CertFile:   cert,
		KeyFile:    key,
		MinVersion: "1.2",
	})
	if err != nil {
		t.Fatalf("BuildTLSConfig: %v", err)
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion=%d", cfg.MinVersion)
	}
}

func TestBuildTLSConfig_BadMinVersion(t *testing.T) {
	dir := t.TempDir()
	cert, key := generateSelfSigned(t, dir)
	_, err := BuildTLSConfig(config.TLSConfig{
		Enabled:    true,
		CertFile:   cert,
		KeyFile:    key,
		MinVersion: "1.0",
	})
	if err == nil {
		t.Fatal("attendu erreur min_version")
	}
}

func TestBuildTLSConfig_MTLS(t *testing.T) {
	dir := t.TempDir()
	cert, key := generateSelfSigned(t, dir)

	cfg, err := BuildTLSConfig(config.TLSConfig{
		Enabled:      true,
		CertFile:     cert,
		KeyFile:      key,
		ClientCAFile: cert, // on réutilise le même comme CA pour le test
		MinVersion:   "1.3",
	})
	if err != nil {
		t.Fatalf("BuildTLSConfig: %v", err)
	}
	if cfg.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Errorf("ClientAuth=%d, want RequireAndVerifyClientCert", cfg.ClientAuth)
	}
	if cfg.ClientCAs == nil {
		t.Error("ClientCAs non chargé")
	}
}

func TestBuildTLSConfig_BadClientCA(t *testing.T) {
	dir := t.TempDir()
	cert, key := generateSelfSigned(t, dir)
	bogus := filepath.Join(dir, "bogus.pem")
	if err := os.WriteFile(bogus, []byte("not a pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := BuildTLSConfig(config.TLSConfig{
		Enabled:      true,
		CertFile:     cert,
		KeyFile:      key,
		ClientCAFile: bogus,
		MinVersion:   "1.3",
	})
	if err == nil {
		t.Fatal("attendu erreur client_ca_file invalide")
	}
}
