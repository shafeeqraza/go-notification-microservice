package httpapi

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"strings"

	"notification-service/internal/config"
)

func serverTLS(c config.ServerTLS) (*tls.Config, error) {
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(c.CA)
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid MTLS_CA_PATH")
	}
	pair, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return nil, errors.New("invalid API server certificate or key")
	}
	if !strings.HasPrefix(c.ClientURI, "spiffe://") {
		return nil, errors.New("invalid EXPECTED_SIDECAR_URI")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{pair},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    roots,
		VerifyConnection: func(cs tls.ConnectionState) error {
			// Normal TLS chain and client-auth verification run before this callback.
			ids := cs.PeerCertificates[0].URIs
			if len(ids) != 1 || ids[0].String() != c.ClientURI {
				return errors.New("unexpected sidecar identity")
			}
			return nil
		},
	}, nil
}
