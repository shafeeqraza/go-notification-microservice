package config

import (
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Database struct {
	URL                string
	MaxConns, MinConns int32
	OperationTimeout   time.Duration
}

func MigrationURL() (string, error) {
	if err := loadEnv(); err != nil {
		return "", err
	}
	return localURL("MIGRATION_DATABASE_URL", "MIGRATION_PASSWORD", "notification_migrator", "POSTGRES_PORT", "5433")
}

func LoadDatabase() (Database, error) {
	if err := loadEnv(); err != nil {
		return Database{}, err
	}
	dsn, err := runtimeURL()
	if err != nil {
		return Database{}, err
	}
	cfg := Database{URL: dsn, MaxConns: 4, OperationTimeout: 5 * time.Second}

	for key, dest := range map[string]*int32{"DB_MIN_CONNS": &cfg.MinConns, "DB_MAX_CONNS": &cfg.MaxConns} {
		if raw := os.Getenv(key); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 32)
			if err != nil {
				return Database{}, errors.New("invalid " + key)
			}
			*dest = int32(n)
		}
	}
	if cfg.MinConns < 0 || cfg.MaxConns < 1 || cfg.MinConns > cfg.MaxConns {
		return Database{}, errors.New("DB_MAX_CONNS must be positive and 0 <= DB_MIN_CONNS <= DB_MAX_CONNS")
	}
	if raw := os.Getenv("DB_OPERATION_TIMEOUT"); raw != "" {
		timeout, err := time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			return Database{}, errors.New("invalid DB_OPERATION_TIMEOUT")
		}
		cfg.OperationTimeout = timeout
	}
	return cfg, nil
}

type Broker struct{ URL string }

// Dependencies loads both clients for checkdeps without requiring HTTP or JWT settings.
func Dependencies() (Database, Broker, error) {
	db, err := LoadDatabase()
	if err != nil {
		return Database{}, Broker{}, err
	}
	if p := os.Getenv("RABBITMQ_MANAGEMENT_PORT"); p != "" && !validPort(p) {
		return Database{}, Broker{}, errors.New("invalid RABBITMQ_MANAGEMENT_PORT")
	}
	addr, err := brokerURL()
	return db, Broker{URL: addr}, err
}

func runtimeURL() (string, error) {
	return localURL("DATABASE_URL", "DB_PASSWORD", "notification_runtime", "POSTGRES_PORT", "5433")
}

func brokerURL() (string, error) {
	return localURL("RABBITMQ_URL", "RABBITMQ_PASSWORD", "pmf", "RABBITMQ_PORT", "5673")
}

func localURL(key, password, user, portKey, fallback string) (string, error) {
	if explicit := strings.TrimSpace(os.Getenv(key)); explicit != "" {
		return explicit, nil
	}
	port := os.Getenv(portKey)
	if port == "" {
		port = fallback
	}
	if !validPort(port) {
		return "", errors.New("invalid " + portKey)
	}
	secret := os.Getenv(password)
	if secret == "" {
		return "", errors.New("set " + key + " or " + password)
	}
	host := "127.0.0.1"
	if os.Getenv("PMF_COMPOSE") == "true" {
		host = "postgres"
		if key == "RABBITMQ_URL" {
			host = "rabbitmq"
		}
	}
	u := url.URL{Host: host + ":" + port, User: url.UserPassword(user, secret), Scheme: "postgres", Path: "/pmf_master_db", RawQuery: "sslmode=disable"}
	if key == "RABBITMQ_URL" {
		u.Scheme, u.Path, u.RawQuery = "amqp", "/", ""
	}
	return u.String(), nil
}
