package config

import (
	"errors"
	"github.com/joho/godotenv"
	"os"
	"strings"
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
	if err := configureHTTP(&cfg.HTTP); err != nil {
		return Config{}, err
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
