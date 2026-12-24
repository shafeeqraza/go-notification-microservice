package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"notification-service/internal/health"
)

func text(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func (router *Router) readiness(checks health.Checks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if router.draining.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"status":"not_ready"}`)
			return
		}

		pgUp, mqUp := checks.Probe(r.Context())
		status, code := "ready", http.StatusOK
		if !pgUp || router.draining.Load() {
			status, code = "not_ready", http.StatusServiceUnavailable
		}
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{
			"status":     status,
			"postgresql": dependencyStatus(pgUp),
			"rabbitmq":   dependencyStatus(mqUp),
		})
	}
}

func dependencyStatus(up bool) string {
	if up {
		return "up"
	}
	return "down"
}
