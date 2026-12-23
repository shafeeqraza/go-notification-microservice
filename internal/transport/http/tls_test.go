package httpapi

import (
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"notification-service/internal/config"
	"notification-service/internal/devtools/devkeys"
	"path/filepath"
	"testing"
)

func TestServerTLS(t *testing.T) {
	dir := t.TempDir()
	if err := devkeys.Generate(dir, []string{"notify"}); err != nil {
		t.Fatal(err)
	}
	expected := "spiffe://pmf.dev/notify/envoy"
	valid := config.ServerTLS{CA: filepath.Join(dir, "ca", "ca.crt"), Cert: filepath.Join(dir, "notify", "server.crt"), Key: filepath.Join(dir, "notify", "server.key"), ClientURI: expected}
	for _, tc := range []struct {
		name   string
		change func(*config.ServerTLS)
	}{
		{"missing_ca", func(c *config.ServerTLS) { c.CA = "" }}, {"missing_key", func(c *config.ServerTLS) { c.Key = "" }}, {"invalid_identity", func(c *config.ServerTLS) { c.ClientURI = "notify" }}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.change(&cfg)
			if _, err := serverTLS(cfg); err == nil {
				t.Fatal("accepted invalid TLS configuration")
			}
		})
	}
	cfg, err := serverTLS(valid)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MinVersion != tls.VersionTLS13 || cfg.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatal("invalid TLS policy")
	}
	for _, tc := range []struct {
		name, uri string
		allowed   bool
	}{{"assigned", expected, true}, {"other", "spiffe://pmf.dev/other/envoy", false}, {"absent", "", false}} {
		t.Run(tc.name, func(t *testing.T) {
			leaf := &x509.Certificate{}
			if tc.uri != "" {
				id, err := url.Parse(tc.uri)
				if err != nil {
					t.Fatal(err)
				}
				leaf.URIs = []*url.URL{id}
			}
			err := cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}})
			if (err == nil) != tc.allowed {
				t.Fatal("unexpected verification result", err)
			}
		})
	}
}
