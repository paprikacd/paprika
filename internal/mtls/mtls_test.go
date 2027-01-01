package mtls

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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServingConfig(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantCert    string
		wantKey     string
		wantEnabled bool
	}{
		{
			name:        "disabled when env unset",
			env:         nil,
			wantEnabled: false,
		},
		{
			name:        "disabled when not true",
			env:         map[string]string{EnabledEnv: "false"},
			wantEnabled: false,
		},
		{
			name:        "disabled when cert missing",
			env:         map[string]string{EnabledEnv: "true", KeyEnv: "/k"},
			wantEnabled: false,
		},
		{
			name:        "disabled when key missing",
			env:         map[string]string{EnabledEnv: "true", CertEnv: "/c"},
			wantEnabled: false,
		},
		{
			name:        "enabled with cert and key",
			env:         map[string]string{EnabledEnv: "true", CertEnv: "/etc/paprika/tls/tls.crt", KeyEnv: "/etc/paprika/tls/tls.key"},
			wantCert:    "/etc/paprika/tls/tls.crt",
			wantKey:     "/etc/paprika/tls/tls.key",
			wantEnabled: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k := range enabledEnvKeys {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cert, key, enabled := ServingConfig()
			if enabled != tc.wantEnabled {
				t.Fatalf("enabled = %v, want %v", enabled, tc.wantEnabled)
			}
			if cert != tc.wantCert || key != tc.wantKey {
				t.Fatalf("cert=%q key=%q, want cert=%q key=%q", cert, key, tc.wantCert, tc.wantKey)
			}
		})
	}
}

func TestServerTLSConfigAndMutualTLS(t *testing.T) {
	dir := t.TempDir()
	caPEM, serverCert, clientCert := generateTestMTLSBundle(t)

	caFile := filepath.Join(dir, "ca.crt")
	badCAFile := filepath.Join(dir, "bad-ca.crt")
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatalf("write ca: %v", err)
	}
	if err := os.WriteFile(badCAFile, []byte("not-a-cert"), 0o600); err != nil {
		t.Fatalf("write bad ca: %v", err)
	}

	t.Run("server TLS enforces TLS 1.2+ without CA", func(t *testing.T) {
		t.Setenv(EnabledEnv, "true")
		t.Setenv(CertEnv, "/c")
		t.Setenv(KeyEnv, "/k")
		t.Setenv(CAEnv, "")
		_, _, cfg, enabled, err := ServerTLSConfig()
		if err != nil || !enabled || cfg == nil {
			t.Fatalf("ServerTLSConfig() = (%v, %v, %v), want enabled without error", cfg, enabled, err)
		}
		if cfg.MinVersion != tls.VersionTLS12 {
			t.Fatalf("MinVersion = %#x, want TLS 1.2", cfg.MinVersion)
		}
		if cfg.ClientAuth != tls.NoClientCert {
			t.Fatalf("ClientAuth = %v, want NoClientCert", cfg.ClientAuth)
		}
	})

	t.Run("invalid CA bundle fails closed", func(t *testing.T) {
		t.Setenv(EnabledEnv, "true")
		t.Setenv(CertEnv, "/c")
		t.Setenv(KeyEnv, "/k")
		t.Setenv(CAEnv, badCAFile)
		if _, _, _, _, err := ServerTLSConfig(); err == nil {
			t.Fatal("expected error for invalid PEM CA bundle")
		}
		t.Setenv(CAEnv, filepath.Join(dir, "missing.crt"))
		if _, _, _, _, err := ServerTLSConfig(); err == nil {
			t.Fatal("expected error for missing CA bundle")
		}
	})

	t.Run("valid CA enforces mutual TLS client certificate verification", func(t *testing.T) {
		t.Setenv(EnabledEnv, "true")
		t.Setenv(CertEnv, "/c")
		t.Setenv(KeyEnv, "/k")
		t.Setenv(CAEnv, caFile)

		_, _, cfg, enabled, err := ServerTLSConfig()
		if err != nil || !enabled || cfg == nil {
			t.Fatalf("ServerTLSConfig() failed: enabled=%v err=%v", enabled, err)
		}
		if cfg.ClientAuth != tls.RequireAndVerifyClientCert {
			t.Fatalf("ClientAuth = %v, want RequireAndVerifyClientCert", cfg.ClientAuth)
		}

		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		srv.Config.TLSConfig = &tls.Config{
			Certificates: []tls.Certificate{serverCert},
			MinVersion:   tls.VersionTLS12,
		}
		ApplyToServer(srv.Config, cfg)
		srv.TLS = srv.Config.TLSConfig
		srv.StartTLS()
		defer srv.Close()

		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(caPEM)

		// Client without client cert must be rejected.
		noCertClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
		req1, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
		if resp, doErr := noCertClient.Do(req1); doErr == nil {
			_ = resp.Body.Close()
			t.Fatalf("expected handshake error without client cert, got status %d", resp.StatusCode)
		}

		// Client with CA-signed cert succeeds.
		mtlsClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
			RootCAs:      roots,
			Certificates: []tls.Certificate{clientCert},
			MinVersion:   tls.VersionTLS12,
		}}}
		req2, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
		resp, err := mtlsClient.Do(req2)
		if err != nil {
			t.Fatalf("mTLS request with valid client cert failed: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	})
}

func generateTestMTLSBundle(t *testing.T) (caPEM []byte, serverCert, clientCert tls.Certificate) {
	t.Helper()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen ca key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "paprika-test-ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create ca cert: %v", err)
	}
	caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	signLeaf := func(serial int64, cn string, eku x509.ExtKeyUsage) tls.Certificate {
		k, genErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if genErr != nil {
			t.Fatalf("gen leaf key: %v", genErr)
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{eku},
			IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		}
		der, signErr := x509.CreateCertificate(rand.Reader, tmpl, caTmpl, &k.PublicKey, caKey)
		if signErr != nil {
			t.Fatalf("sign leaf cert: %v", signErr)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
	}

	return caPEM, signLeaf(2, "server", x509.ExtKeyUsageServerAuth), signLeaf(3, "client", x509.ExtKeyUsageClientAuth)
}

var enabledEnvKeys = map[string]struct{}{EnabledEnv: {}, CertEnv: {}, KeyEnv: {}, CAEnv: {}}
