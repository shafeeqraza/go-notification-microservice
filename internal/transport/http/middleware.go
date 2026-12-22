package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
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

var codes = map[int]string{400: "invalid_request", 401: "unauthorized", 403: "forbidden", 404: "not_found", 405: "method_not_allowed", 413: "request_too_large", 500: "internal_error", 503: "service_unavailable"}

func fail(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"code": codes[status], "message": http.StatusText(status), "request_id": w.Header().Get("X-Request-ID")})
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

// Guard bounds concurrent work and request body size before authentication.
func Guard(slots chan struct{}, limit int64, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			fail(w, 503)
			return
		}
		if r.ContentLength > limit {
			fail(w, 413)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next(w, r)
	}
}

func validateBody(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, 413)
			return
		}
		checkJSON := (r.Method == "POST" || r.Method == "PATCH") && len(body) > 0
		if err != nil || (checkJSON && (!utf8.Valid(body) || !json.Valid(body))) {
			fail(w, 400)
			return
		}
		if checkJSON {
			var fields map[string]json.RawMessage
			if json.Unmarshal(body, &fields) == nil {
				for field := range fields {
					switch strings.ToLower(field) {
					case "source_service", "caller_id", "principal_id", "principal_type", "user_id":
						fail(w, 400)
						return
					}
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		next(w, r)
	}
}

// Handlers must honor cancellation. Reject late results before committing a response.
// Deadline propagates a processing budget and rejects late results.
func Deadline(timeout time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		if ctx.Err() != nil {
			fail(w, 503)
			return
		}
		out := &deadlineWriter{ResponseWriter: w, ctx: ctx}
		next(out, r.WithContext(ctx))
		if !out.committed && ctx.Err() != nil {
			fail(w, 503)
		}
	}
}

type deadlineWriter struct {
	http.ResponseWriter
	ctx       context.Context
	committed bool
}

func (w *deadlineWriter) WriteHeader(status int) {
	if !w.committed && w.ctx.Err() == nil {
		w.committed = true
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *deadlineWriter) Write(b []byte) (int, error) {
	if !w.committed {
		w.WriteHeader(200)
	}
	if !w.committed {
		return 0, w.ctx.Err()
	}
	return w.ResponseWriter.Write(b)
}
