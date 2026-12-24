package devkeys

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Generate creates development credentials.
func Generate(dir string, names []string) error {
	seen := map[string]bool{}
	valid := regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	for _, name := range names {
		if !valid.MatchString(name) || seen[name] || name == "jwt" || name == "ca" {
			return errors.New("invalid or duplicate service name")
		}
		seen[name] = true
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, sub := range append([]string{"jwt", "ca"}, names...) {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			return errors.New("cannot create dev key directories, use a fresh directory")
		}
	}
	write := func(name string, data []byte) error {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return errors.Join(err, f.Close())
	}
	private := func(name string, k any) error {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return err
		}
		return write(name, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return err
	}
	if err = private("jwt/auth-private.pem", key); err != nil {
		return err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	if err = write("jwt/auth-public.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})); err != nil {
		return err
	}
	kid := os.Getenv("JWT_KEY_ID")
	if kid == "" {
		kid = "pmf-auth-dev-01"
	}
	encode := base64.RawURLEncoding.EncodeToString
	jwks, err := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kid": kid, "use": "sig", "kty": "RSA", "alg": "RS256", "n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes()),
	}}})
	if err != nil {
		return err
	}
	if err = write("jwt/jwks.json", jwks); err != nil {
		return err
	}

	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "PMF local development CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0)}
	cert := func(name string, tmpl *x509.Certificate, k *ecdsa.PrivateKey) error {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &k.PublicKey, caKey)
		if err != nil {
			return err
		}
		if err = private(name+".key", k); err != nil {
			return err
		}
		return write(name+".crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	if err = cert("ca/ca", ca, caKey); err != nil {
		return err
	}
	serial := int64(1)
	for _, name := range names {
		for _, role := range []string{"server", "client"} {
			serial++
			k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				return err
			}
			leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name + " " + role}, KeyUsage: x509.KeyUsageDigitalSignature, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter}
			if role == "server" {
				leaf.DNSNames = []string{name}
				leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			} else {
				leaf.URIs = []*url.URL{{Scheme: "spiffe", Host: "pmf.dev", Path: "/" + name + "/envoy"}}
				leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			}
			if err = cert(name+"/"+role, leaf, k); err != nil {
				return err
			}
		}
	}
	return Mailbox(dir)
}

// Mailbox adds a standalone development key without rotating TLS or JWT keys.
func Mailbox(dir string) error {
	raw := make([]byte, 32)
	rand.Read(raw)
	file, err := os.OpenFile(filepath.Join(dir, "mailbox.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(file).Encode(map[string]any{"active": "dev-1", "keys": map[string][]byte{"dev-1": raw}})
	return errors.Join(err, file.Close())
}
