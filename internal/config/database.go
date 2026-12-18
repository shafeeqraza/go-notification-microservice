package config

import (
	"errors"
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
	url := strings.TrimSpace(os.Getenv("MIGRATION_DATABASE_URL"))
	if url == "" {
		return "", errors.New("set MIGRATION_DATABASE_URL")
	}
	return url, nil
}

func LoadDatabase() (Database, error) {
	if err := loadEnv(); err != nil {
		return Database{}, err
	}
	cfg := Database{URL: strings.TrimSpace(os.Getenv("DATABASE_URL")), MaxConns: 4, OperationTimeout: 5 * time.Second}
	if cfg.URL == "" {
		return Database{}, errors.New("set DATABASE_URL")
	}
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
