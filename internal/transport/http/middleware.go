package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

type requestIDKey struct{}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func requestID(h http.Header) string {
	if ids := h.Values("X-Request-ID"); len(ids) == 1 && safeID.MatchString(ids[0]) {
		return ids[0]
	}
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

var codes = map[int]string{
	400: "invalid_request",
	401: "unauthorized",
	403: "forbidden",
	404: "not_found",
	405: "method_not_allowed",
	409: "idempotency_conflict",
	413: "request_too_large",
	415: "unsupported_media_type",
	422: "validation_failed",
	500: "internal_error",
	503: "service_unavailable",
}

type errorResponse struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	RequestID string            `json:"request_id"`
	Fields    map[string]string `json:"fields,omitempty"`
}

func fail(w http.ResponseWriter, status int) {
	writeError(w, status, http.StatusText(status), nil)
}

// Only pass public descriptions here. Parser and storage errors can contain request data.
func writeError(w http.ResponseWriter, status int, message string, fields map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(errorResponse{
		Code: codes[status], Message: message, RequestID: w.Header().Get("X-Request-ID"), Fields: fields,
	})
}

type response struct {
	http.ResponseWriter
	status int
}

func (w *response) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *response) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(p)
}

// Observe sets the correlation ID, logs the outcome and recovers handler panics.
func Observe(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := requestID(r.Header)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
		w.Header().Set("X-Request-ID", id)
		out := &response{ResponseWriter: w}
		defer func() {
			crashed := recover() != nil
			if crashed && out.status == 0 {
				fail(out, 500)
			}
			slog.Info("http request", "request_id", id, "method", r.Method, "route", r.Pattern, "status", out.status, "duration", time.Since(start), "panic", crashed)
		}()
		next.ServeHTTP(out, r)
		if out.status == 0 {
			out.status = 200
		}
	}
}
