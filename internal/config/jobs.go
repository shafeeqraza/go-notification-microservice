package config

import (
	"errors"
	"strconv"
	"time"
)

type Jobs struct {
	URL                                                                string
	Fake                                                               bool
	Replicas                                                           int
	Batch, Capacity, Limit, Workers, Prefetch, Attempts                int
	Interval, Confirm, Lease, Stale, MaxBackoff, Push, Email, Delivery time.Duration
}

func LoadJobs(cfg Config, dbTimeout time.Duration) (Jobs, error) {
	j := Jobs{URL: cfg.Readiness.RabbitMQURL}
	if j.URL == "" {
		return j, errors.New("configure RABBITMQ_URL or RABBITMQ_PASSWORD")
	}
	fake, replicas := "false", "3"
	if cfg.Development {
		fake, replicas = "true", "1"
	}
	var err error
	if raw := setting("FAKE_PROVIDERS", ""); raw != "" {
		fake = raw
	}
	j.Fake, err = strconv.ParseBool(fake)
	if err != nil || j.Fake && !cfg.Development {
		return j, errors.New("FAKE_PROVIDERS requires development mode and a boolean value")
	}
	for _, x := range []struct {
		name, value string
		dst         *int
		limit       int
	}{
		{"QUEUE_REPLICAS", replicas, &j.Replicas, 255},
		{"QUEUE_CAPACITY", "100000", &j.Capacity, 2147483647},
		{"QUEUE_DELIVERY_LIMIT", "20", &j.Limit, 2147483647},
		{"PUBLISH_BATCH", "10", &j.Batch, 1000},
		{"WORKER_COUNT", "4", &j.Workers, 128},
		{"WORKER_PREFETCH", "1", &j.Prefetch, 65535},
		{"DELIVERY_MAX_ATTEMPTS", "6", &j.Attempts, 1000},
	} {
		n, e := strconv.Atoi(setting(x.name, x.value))
		if e != nil || n < 1 || n > x.limit {
			return j, errors.New("invalid " + x.name)
		}
		*x.dst = n
	}
	for _, x := range []struct {
		name, value string
		dst         *time.Duration
	}{
		{"PUBLISH_INTERVAL", "1s", &j.Interval},
		{"PUBLISH_TIMEOUT", "5s", &j.Confirm},
		{"PUBLISH_LEASE", "60s", &j.Lease},
		{"PUBLISH_STALE", "5m", &j.Stale},
		{"PUBLISH_BACKOFF_MAX", "60s", &j.MaxBackoff},
		{"PUSH_TIMEOUT", "10s", &j.Push},
		{"EMAIL_TIMEOUT", "30s", &j.Email},
		{"DELIVERY_LEASE", "60s", &j.Delivery},
	} {
		d, e := time.ParseDuration(setting(x.name, x.value))
		if e != nil || d < time.Millisecond || d > 24*time.Hour {
			return j, errors.New("invalid " + x.name)
		}
		*x.dst = d
	}
	if j.Lease-j.Confirm <= dbTimeout || j.Delivery-max(j.Email, j.Push) <= dbTimeout {
		return j, errors.New("leases must cover operation and database commit")
	}
	return j, nil
}
