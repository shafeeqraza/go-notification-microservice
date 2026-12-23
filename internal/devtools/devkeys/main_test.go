package devkeys

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestDevKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JWT_KEY_ID", "local-1")
	if err := Generate(dir, []string{"notification-service", "okr-service"}); err != nil {
		t.Fatal(err)
	}
	if Generate(dir, []string{"notification-service"}) == nil {
		t.Fatal("replaced existing keys")
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var jwks struct{ Keys []map[string]string }
	if err := json.Unmarshal(read("jwt/jwks.json"), &jwks); err != nil || len(jwks.Keys) != 1 {
		t.Fatal("invalid JWKS")
	}
	j := jwks.Keys[0]
	if j["kid"] != "local-1" || j["alg"] != "RS256" || len(j["n"]) != 512 || j["d"] != "" {
		t.Fatal("bad public key")
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(read("ca/ca.crt"))
	for _, name := range []string{"notification-service", "okr-service"} {
		for _, role := range []string{"client", "server"} {
			path := name + "/" + role
			b := read(path + ".crt")
			if _, err := tls.X509KeyPair(b, read(path+".key")); err != nil {
				t.Fatal(err)
			}
			block, _ := pem.Decode(b)
			leaf, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			opts := x509.VerifyOptions{Roots: roots, DNSName: name}
			if role == "client" {
				opts.DNSName = ""
				opts.KeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
				if len(leaf.URIs) != 1 || leaf.URIs[0].String() != "spiffe://pmf.dev/"+name+"/envoy" {
					t.Fatal("wrong sidecar URI")
				}
			}
			if _, err := leaf.Verify(opts); err != nil {
				t.Fatal(err)
			}
		}
	}
}
