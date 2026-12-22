package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/application"
)

type Router struct {
	http.Handler
	draining atomic.Bool
}

func (r *Router) Drain() { r.draining.Store(true) }

func NewRouter(cfg config.Config) *Router {
	return NewRouterWithChecks(cfg, health.New(cfg.Readiness.PostgresURL, cfg.Readiness.RabbitMQURL))
}

// NewRouterWithChecks lets callers supply independent dependency probes.
func NewRouterWithChecks(cfg config.Config, checks health.Checks) *Router {
	router := &Router{}
	mux := http.NewServeMux()
	// Explicit fallbacks keep routing errors in the same JSON format as handler errors.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404) })
	methods := map[string]string{}
	register := func(method, path string, handler http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, handler)
		if methods[path] != "" {
			methods[path] += ", "
		}
		methods[path] += method
		if method == "GET" {
			methods[path] += ", HEAD"
		}
	}
	register("GET", "/health/live", text(200, "Alive"))
	register("GET", "/health/ready", router.readiness(cfg.Development, checks))
	if cfg.Development {
		register("GET", "/{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"message":"Hello, world!"}`)
		})
		slots := make(chan struct{}, cfg.HTTP.MaxInFlight)
		const inbox = "/api/v1/notifications"
		demo := func(method, path, permission string, status int, body string) {
			handler := validateBody(Deadline(cfg.HTTP.RequestTimeout, text(status, body)))
			register(method, inbox+path, Guard(slots, int64(cfg.HTTP.MaxBodyBytes), requirePrincipal(cfg.AllowedSenders, permission, handler)))
		}
		demo("GET", "", application.Read, 200, "Demo: notification inbox")
		demo("POST", "", application.Send, 202, "Demo: notification accepted")
		demo("GET", "/unread-count", application.Read, 200, "0")
		demo("PATCH", "/{id}/read", application.Update, 200, "Demo: notification marked as read")
		demo("PATCH", "/read-all", application.Update, 200, "Demo: all notifications marked as read")
	}
	for path, allow := range methods {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allow)
			fail(w, 405)
		})
	}
	router.Handler = Observe(mux)
	return router
}

func text(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func (router *Router) readiness(development bool, checks health.Checks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if router.draining.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"status":"not_ready"}`)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		pg := make(chan bool, 1)
		go func() { pg <- checks.Postgres(ctx) }()
		mqUp := checks.RabbitMQ(ctx)
		pgUp := <-pg

		// The demo serves static responses. Production cannot accept durable work yet.
		status, code := "ready", http.StatusOK
		if !development || router.draining.Load() {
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
