// Package mtls provides env-var-gated TLS serving configuration for
// inter-service mTLS between split-plane components.
package mtls

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
)

const (
	// EnabledEnv enables TLS serving when set to "true".
	EnabledEnv = "PAPRIKA_MTLS_ENABLED"
	// CertEnv is the path to the TLS certificate file.
	CertEnv = "PAPRIKA_TLS_CERT"
	// KeyEnv is the path to the TLS private key file.
	KeyEnv = "PAPRIKA_TLS_KEY"
	// CAEnv is the optional path to a PEM-encoded client CA bundle. When set
	// alongside EnabledEnv=true, CertEnv, and KeyEnv, servers enforce mutual TLS
	// (tls.RequireAndVerifyClientCert).
	CAEnv = "PAPRIKA_TLS_CA"
)

// ServingConfig returns TLS cert/key paths when mTLS serving is enabled.
// It returns enabled=false when EnabledEnv is not "true" or either path is
// empty, so callers fall back to plaintext serving.
func ServingConfig() (cert, key string, enabled bool) {
	if os.Getenv(EnabledEnv) != "true" {
		return "", "", false
	}
	cert = os.Getenv(CertEnv)
	key = os.Getenv(KeyEnv)
	if cert == "" || key == "" {
		return "", "", false
	}
	return cert, key, true
}

// ServerTLSConfig returns TLS serving paths and a hardened *tls.Config
// (MinVersion TLS 1.2+). When CAEnv is set, it loads the PEM CA bundle and
// enables mutual TLS (RequireAndVerifyClientCert), failing closed if the CA
// bundle cannot be read or contains no valid certificates.
func ServerTLSConfig() (cert, key string, tlsCfg *tls.Config, enabled bool, err error) {
	cert, key, enabled = ServingConfig()
	if !enabled {
		return "", "", nil, false, nil
	}
	tlsCfg = &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	caPath := strings.TrimSpace(os.Getenv(CAEnv))
	if caPath == "" {
		return cert, key, tlsCfg, true, nil
	}
	pemBytes, readErr := os.ReadFile(caPath) //nolint:gosec // Operator-configured client CA bundle path from PAPRIKA_TLS_CA.
	if readErr != nil {
		return "", "", nil, false, fmt.Errorf("read client CA bundle %q: %w", caPath, readErr)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return "", "", nil, false, errors.New("client CA bundle contains no valid PEM certificates")
	}
	tlsCfg.ClientCAs = pool
	tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	return cert, key, tlsCfg, true, nil
}

// ApplyToServer merges a ServerTLSConfig result onto srv.TLSConfig without
// discarding any existing TLS fields.
func ApplyToServer(srv *http.Server, tlsCfg *tls.Config) {
	if srv == nil || tlsCfg == nil {
		return
	}
	if srv.TLSConfig == nil {
		srv.TLSConfig = tlsCfg.Clone()
		return
	}
	merged := srv.TLSConfig.Clone()
	if merged.MinVersion < tlsCfg.MinVersion {
		merged.MinVersion = tlsCfg.MinVersion
	}
	if tlsCfg.ClientCAs != nil {
		merged.ClientCAs = tlsCfg.ClientCAs
		merged.ClientAuth = tlsCfg.ClientAuth
	}
	srv.TLSConfig = merged
}
