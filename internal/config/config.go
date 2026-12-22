package config

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Development    bool
	HTTP           HTTP
	AllowedSenders []string
	TLS            ServerTLS
	Readiness      Readiness
}

// Readiness uses optional runtime credentials. The HTTP server can start offline.
type Readiness struct {
	PostgresURL string
	RabbitMQURL string
}

type ServerTLS struct {
	CA, Cert, Key, ClientURI string
}

func setting(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return fallback
}

func loadEnv() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not load .env, check its syntax and permissions")
	}
	return nil
}

type HTTP struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	RequestTimeout    time.Duration
	ShutdownTimeout   time.Duration
	MaxHeaderBytes    int
	MaxBodyBytes      int
	MaxConnections    int
	MaxInFlight       int
}

func DefaultHTTP() HTTP {
	return HTTP{
		Addr:              ":8101",
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		RequestTimeout:    5 * time.Second,
		ShutdownTimeout:   10 * time.Second,
		MaxHeaderBytes:    16384,
		MaxBodyBytes:      65536,
		MaxConnections:    256,
		MaxInFlight:       64,
	}
}

func Load() (Config, error) {
	if err := loadEnv(); err != nil {
		return Config{}, err
	}
	cfg := Config{HTTP: DefaultHTTP()}
	switch os.Getenv("APP_ENV") {
	case "", "production":
	case "development":
		cfg.Development = true
	default:
		return Config{}, errors.New("invalid APP_ENV")
	}
	cfg.TLS = ServerTLS{
		CA:        setting("MTLS_CA_PATH", "/etc/pmf/ca.crt"),
		Cert:      setting("APP_CERT_PATH", "/etc/pmf/server.crt"),
		Key:       setting("APP_KEY_PATH", "/etc/pmf/server.key"),
		ClientURI: setting("EXPECTED_SIDECAR_URI", "spiffe://pmf.dev/notification-service/envoy"),
	}
	if raw := strings.TrimSpace(os.Getenv("NOTIFICATION_ALLOWED_SENDERS")); raw != "" {
		for _, name := range strings.Split(raw, ",") {
			id := strings.TrimSpace(name)
			if id == "" || strings.ContainsAny(id, " \t\r\n:") {
				return Config{}, errors.New("invalid NOTIFICATION_ALLOWED_SENDERS")
			}
			cfg.AllowedSenders = append(cfg.AllowedSenders, id)
		}
	}
	h := &cfg.HTTP
	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		host, p, err := net.SplitHostPort(addr)
		if err != nil || !validPort(p) || strings.ContainsAny(host, " /@?#\t\r\n") {
			return Config{}, errors.New("invalid HTTP_ADDR")
		}
		h.Addr = addr
	}
	for key, dst := range map[string]*time.Duration{
		"HTTP_READ_HEADER_TIMEOUT": &h.ReadHeaderTimeout,
		"HTTP_READ_TIMEOUT":        &h.ReadTimeout,
		"HTTP_WRITE_TIMEOUT":       &h.WriteTimeout,
		"HTTP_IDLE_TIMEOUT":        &h.IdleTimeout,
		"HTTP_REQUEST_TIMEOUT":     &h.RequestTimeout,
		"HTTP_SHUTDOWN_TIMEOUT":    &h.ShutdownTimeout,
	} {
		if raw := os.Getenv(key); raw != "" {
			d, err := time.ParseDuration(raw)
			if err != nil || d <= 0 {
				return Config{}, errors.New("invalid " + key)
			}
			*dst = d
		}
	}
	if h.ReadHeaderTimeout > h.ReadTimeout || h.ReadTimeout >= h.WriteTimeout-h.RequestTimeout || h.WriteTimeout >= 60*time.Second-h.ReadHeaderTimeout {
		return Config{}, errors.New("inconsistent HTTP_READ_HEADER_TIMEOUT, HTTP_READ_TIMEOUT, HTTP_REQUEST_TIMEOUT or HTTP_WRITE_TIMEOUT for 60s gateway")
	}
	for key, dst := range map[string]*int{
		"HTTP_MAX_HEADER_BYTES": &h.MaxHeaderBytes,
		"HTTP_MAX_BODY_BYTES":   &h.MaxBodyBytes,
		"HTTP_MAX_CONNECTIONS":  &h.MaxConnections,
		"HTTP_MAX_IN_FLIGHT":    &h.MaxInFlight,
	} {
		if raw := os.Getenv(key); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 32)
			if err != nil || n <= 0 {
				return Config{}, errors.New("invalid " + key)
			}
			*dst = int(n)
		}
	}
	var err error
	if os.Getenv("DATABASE_URL") != "" || os.Getenv("DB_PASSWORD") != "" {
		cfg.Readiness.PostgresURL, err = runtimeURL()
		if err != nil {
			return Config{}, err
		}
	}
	if os.Getenv("RABBITMQ_URL") != "" || os.Getenv("RABBITMQ_PASSWORD") != "" {
		cfg.Readiness.RabbitMQURL, err = brokerURL()
		if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

func validPort(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n > 0
}
