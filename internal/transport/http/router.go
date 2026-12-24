package httpapi

import (
	"io"
	"net/http"
	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/application"
	"sync/atomic"
)

type Router struct {
	http.Handler
	draining atomic.Bool
}

func (r *Router) Drain() { r.draining.Store(true) }

// NewRouterWithChecks lets callers supply independent dependency probes.
func NewRouterWithChecks(cfg config.Config, checks health.Checks) *Router {
	return NewRouter(cfg, checks, application.Acceptor{})
}

func NewRouter(cfg config.Config, checks health.Checks, service acceptor) *Router {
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
	register("GET", "/health/ready", router.readiness(checks))
	slots := make(chan struct{}, cfg.HTTP.MaxInFlight)
	const inbox = "/api/v1/notifications"
	create := Deadline(cfg.HTTP.RequestTimeout, router.create(service))
	register("POST", inbox, Guard(slots, int64(cfg.HTTP.MaxBodyBytes), requirePrincipal(cfg.AllowedSenders, application.Send, create)))
	if cfg.Development {
		register("GET", "/{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"message":"Hello, world!"}`)
		})
		demo := func(method, path, permission string, status int, body string) {
			handler := validateBody(Deadline(cfg.HTTP.RequestTimeout, text(status, body)))
			register(method, inbox+path, Guard(slots, int64(cfg.HTTP.MaxBodyBytes), requirePrincipal(cfg.AllowedSenders, permission, handler)))
		}
		demo("GET", "", application.Read, 200, "Demo: notification inbox")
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
