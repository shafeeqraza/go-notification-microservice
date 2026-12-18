package httpapi

import (
	"io"
	"net/http"

	"notification-service/internal/auth"
	"notification-service/internal/config"
)

func NewRouter(cfg config.JWT) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"message":"Hello, world!"}`)
	})
	mux.HandleFunc("GET /health/live", text(http.StatusOK, "Alive"))
	mux.HandleFunc("GET /health/ready", text(http.StatusOK, "Ready for demo requests"))

	userResponse := func(body string) http.HandlerFunc {
		return requireToken(cfg, auth.User, text(http.StatusOK, body))
	}
	create := text(http.StatusAccepted, "Demo: notification accepted")
	mux.HandleFunc("POST /api/v1/notifications", requireToken(cfg, auth.Service, create))
	mux.HandleFunc("GET /api/v1/notifications", userResponse("Demo: notification inbox"))
	mux.HandleFunc("GET /api/v1/notifications/unread-count", userResponse("0"))
	mux.HandleFunc("PATCH /api/v1/notifications/{id}/read", userResponse("Demo: notification marked as read"))
	mux.HandleFunc("PATCH /api/v1/notifications/read-all", userResponse("Demo: all notifications marked as read"))
	return mux
}

func text(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}
