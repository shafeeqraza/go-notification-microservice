package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	httpapi "notification-service/internal/transport/http"
)

func TestObservation(t *testing.T) {
	safeID := regexp.MustCompile("^[A-Za-z0-9._-]{1,128}$")
	var log bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	seen := map[string]bool{}
	handler := httpapi.Observe(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpapi.RequestID(r.Context()) != w.Header().Get("X-Request-ID") {
			t.Error("context ID")
		}
		if r.Method == "POST" {
			panic("sensitive")
		}
		w.WriteHeader(200)
	}))
	for _, ids := range [][]string{nil, {"one", "two"}, {"bad id"}, {strings.Repeat("a", 129)}, {"gateway.ok-1"}} {
		r := httptest.NewRequest("POST", "/sensitive?key=sensitive", strings.NewReader("sensitive"))
		r.Header.Set("Authorization", "Bearer sensitive")
		for _, id := range ids {
			r.Header.Add("X-Request-ID", id)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		id := w.Header().Get("X-Request-ID")
		var body map[string]string
		if !safeID.MatchString(id) || seen[id] || w.Code != 500 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["request_id"] != id || body["code"] != "internal_error" || strings.Contains(w.Body.String(), "sensitive") {
			t.Fatal("recovery or ID failed")
		}
		seen[id] = true
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || strings.Contains(log.String(), "sensitive") || !strings.Contains(log.String(), "gateway.ok-1") {
		t.Fatal("logging or recovery failed")
	}
}

func TestGuard(t *testing.T) {
	slots := make(chan struct{}, 1)
	h := httpapi.Guard(slots, 8, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(202) })
	slots <- struct{}{}
	for _, tc := range []struct {
		body   string
		status int
	}{{"", 503}, {"123456789", 413}, {"{}", 202}} {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("POST", "/", strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Fatal(w.Code)
		}
		if tc.status == 503 {
			<-slots
		}
	}
}

func TestDeadline(t *testing.T) {
	for _, early := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		w := httptest.NewRecorder()
		limit := 20 * time.Millisecond
		if early {
			limit = time.Second
		}
		h := httpapi.Deadline(limit, func(w http.ResponseWriter, r *http.Request) {
			if early {
				cancel()
			}
			<-r.Context().Done()
			if early && r.Context().Err() != context.Canceled {
				t.Error("lost cancellation")
			}
			w.WriteHeader(202)
			w.Write([]byte("late"))
		})
		h(w, httptest.NewRequestWithContext(ctx, "POST", "/", nil))
		cancel()
		if w.Code != 503 || strings.Contains(w.Body.String(), "late") {
			t.Fatal("late success")
		}
	}
}
