package httpapi_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	httpapi "notification-service/internal/transport/http"
)

func TestRoutes(t *testing.T) {
	for _, dev := range []bool{false, true} {
		router := newTestRouter(config.Config{Development: dev, HTTP: config.DefaultHTTP()})
		for _, tc := range []struct {
			method, path string
			prod, demo   int
			body         string
		}{
			{"GET", "/", 404, 200, `{"message":"Hello, world!"}`},
			{"GET", "/health/live", 200, 200, "Alive"},
			{"GET", "/health/ready", 503, 503, ""},
			{"GET", "/missing", 404, 404, ""},
			{"POST", "/health/live", 405, 405, ""},
			{"PUT", "/api/v1/notifications", 405, 405, ""},
			{"POST", "/api/v1/notifications", 401, 401, ""},
			{"GET", "/api/v1/notifications", 405, 401, ""},
			{"GET", "/api/v1/notifications/unread-count", 404, 401, ""},
			{"PATCH", "/api/v1/notifications/1/read", 404, 401, ""},
			{"PATCH", "/api/v1/notifications/read-all", 404, 401, ""},
		} {
			t.Run(fmt.Sprintf("development_%t_%s_%s", dev, tc.method, strings.ReplaceAll(strings.Trim(tc.path, "/"), "/", "_")), func(t *testing.T) {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(tc.method, tc.path, nil)
				r.Header.Set("X-Request-ID", "gateway-1")
				router.ServeHTTP(w, r)
				if tc.path == "/health/ready" {
					var body map[string]string
					if json.Unmarshal(w.Body.Bytes(), &body) != nil || body["postgresql"] != "down" || body["rabbitmq"] != "down" {
						t.Error("missing credentials must report both dependencies down")
					}
				}
				want := tc.prod
				if dev {
					want = tc.demo
				}
				if w.Code != want || w.Header().Get("X-Request-ID") != "gateway-1" || want == 405 && w.Header().Get("Allow") == "" || want == 200 && tc.body != "" && w.Body.String() != tc.body {
					t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
				}
				if tc.path != "/health/live" || want != 200 {
					if w.Header().Get("Content-Type") != "application/json" || !json.Valid(w.Body.Bytes()) {
						t.Error("expected JSON", tc.path)
					}
				}
			})
		}
		router.Drain()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/health/ready", nil))
		if w.Code != 503 {
			t.Error("ready during drain")
		}
	}
}

func TestNotificationAccess(t *testing.T) {
	router := newTestRouter(config.Config{Development: true, HTTP: config.DefaultHTTP(), AllowedSenders: []string{"okr-service"}})
	const inbox = "/api/v1/notifications"

	for _, tc := range []struct {
		name, method, path, kind string
		want                     int
	}{
		{"missing identity", "GET", inbox, "", 401},
		{"unverified transport", "GET", inbox, "user", 401},
		{"unknown type", "GET", inbox, "robot", 401},
		{"duplicate ID", "GET", inbox, "user", 401},
		{"duplicate scopes", "GET", inbox, "user", 401},
		{"missing scope", "GET", inbox, "user", 403},
		{"wrong sender", "POST", inbox, "service", 403},
		{"service cannot read", "GET", inbox, "service", 403},
		{"service cannot count", "GET", inbox + "/unread-count", "service", 403},
		{"service cannot patch", "PATCH", inbox + "/123/read", "service", 403},
		{"service cannot patch all", "PATCH", inbox + "/read-all", "service", 403},
		{"user cannot send", "POST", inbox, "user", 403},
		{"missing content type", "POST", inbox, "service", 415},
		{"list", "GET", inbox, "user", 200},
		{"count", "GET", inbox + "/unread-count", "user", 200},
		{"read", "PATCH", inbox + "/123/read", "user", 200},
		{"read all", "PATCH", inbox + "/read-all", "user", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.kind != "" {
				setPrincipal(req, tc.kind)
			}
			switch tc.name {
			case "unverified transport":
				req.TLS = nil
			case "duplicate ID":
				req.Header.Add("X-PMF-Principal-ID", "other")
			case "duplicate scopes":
				req.Header.Add("X-PMF-Scopes", "notifications:send")
			case "missing scope":
				req.Header.Del("X-PMF-Scopes")
			case "wrong sender":
				req.Header.Set("X-PMF-Principal-ID", "other")
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if tc.want < 300 {
				expected := map[string]string{"list": "Demo: notification inbox", "count": "0", "read": "Demo: notification marked as read", "read all": "Demo: all notifications marked as read"}
				if res.Body.String() != expected[tc.name] || res.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
					t.Error("wrong demo response")
				}
				if tc.method != "GET" {
					for _, b := range []struct {
						body string
						want int
					}{{`{"source_service":"other"}`, 400}, {`{"caller_id":"other"}`, 400}, {`{"recipient_id":"user-123"}`, tc.want}, {"{}", tc.want}, {"{", 400}, {"{} {}", 400}, {strings.Repeat(" ", 65534) + "{}", tc.want}, {strings.Repeat("a", 65537), 413}} {
						payload := httptest.NewRequest(tc.method, tc.path, strings.NewReader(b.body))
						payload.Header = req.Header.Clone()
						payload.TLS = req.TLS
						payload.ContentLength = -1
						w := httptest.NewRecorder()
						router.ServeHTTP(w, payload)
						if w.Code != b.want {
							t.Errorf("size %d got %d want %d", len(b.body), w.Code, b.want)
						}
					}
				}
			}
			if res.Code != tc.want {
				t.Fatalf("got HTTP %d, want %d", res.Code, tc.want)
			}
			if tc.want == http.StatusUnauthorized && res.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("missing Bearer challenge")
			}
		})
	}
}

type waitingBody struct {
	started chan struct{}
	release chan struct{}
}

func (b waitingBody) Read([]byte) (int, error) {
	close(b.started)
	<-b.release
	return 0, io.EOF
}

func TestSaturatedDemo(t *testing.T) {
	cfg := config.Config{Development: true, HTTP: config.DefaultHTTP(), AllowedSenders: []string{"okr-service"}}
	cfg.HTTP.MaxInFlight = 1
	router := newTestRouter(cfg)
	post := func(body io.Reader) int {
		r := httptest.NewRequest("POST", "/api/v1/notifications", body)
		setPrincipal(r, "service")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "K1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w.Code
	}
	b := waitingBody{make(chan struct{}), make(chan struct{})}
	done := make(chan int, 1)
	go func() { done <- post(b) }()
	select {
	case <-b.started:
	case <-time.After(time.Second):
		close(b.release)
		t.Fatal("first request never started")
	}
	if post(nil) != 503 {
		t.Error("expected overload rejection")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/health/live", nil))
	if w.Code != 200 {
		t.Error("health blocked")
	}
	close(b.release)
	if <-done != 400 || post(nil) != 400 {
		t.Error("capacity not restored")
	}
}

func TestReadiness(t *testing.T) {
	for _, dev := range []bool{true, false} {
		for _, tc := range []struct{ pg, mq string }{
			{"up", "up"}, {"up", "down"}, {"down", "up"}, {"down", "down"},
		} {
			var calls atomic.Int32
			probe := func(state string) func(context.Context) bool {
				return func(ctx context.Context) bool {
					calls.Add(1)
					if end, ok := ctx.Deadline(); !ok || time.Until(end) > 3*time.Second {
						t.Error("missing probe deadline")
					}
					return state == "up"
				}
			}
			checks := health.Checks{Postgres: probe(tc.pg), RabbitMQ: probe(tc.mq)}
			router := httpapi.NewRouterWithChecks(config.Config{Development: dev, HTTP: config.DefaultHTTP()}, checks)
			request := func(path string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				return w
			}
			if request("/health/live").Code != 200 || calls.Load() != 0 {
				t.Fatal("liveness contacted a dependency")
			}
			w := request("/health/ready")
			code, status := 503, "not_ready"
			if tc.pg == "up" {
				code, status = 200, "ready"
			}
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != code || body["status"] != status || body["postgresql"] != tc.pg || body["rabbitmq"] != tc.mq || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 2 {
				t.Fatalf("dev=%t postgres=%s rabbitmq=%s: %d %s", dev, tc.pg, tc.mq, w.Code, w.Body)
			}
			router.Drain()
			if request("/health/ready").Code != 503 || calls.Load() != 2 {
				t.Error("drain should skip probes")
			}
		}
	}
}

func TestReadinessCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 2)
	probe := func(ctx context.Context) bool {
		started <- struct{}{}
		<-ctx.Done()
		return false
	}
	router := httpapi.NewRouterWithChecks(config.Config{}, health.Checks{Postgres: probe, RabbitMQ: probe})
	done := make(chan struct{})
	go func() {
		defer close(done)
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/health/ready", nil))
	}()
	for range 2 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("checks did not start concurrently")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("checks ignored cancellation")
	}
}

func setPrincipal(r *http.Request, kind string) {
	// The network suite tests the real certificate exchange. Model verified TLS here.
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
	r.Header.Set("X-PMF-Principal-Type", kind)
	if kind == "service" {
		r.Header.Set("X-PMF-Principal-ID", "okr-service")
		r.Header.Set("X-PMF-Scopes", "notifications:send")
	} else {
		r.Header.Set("X-PMF-Principal-ID", "user-123")
		r.Header.Set("X-PMF-Scopes", "notifications:read notifications:update")
	}
}

func newTestRouter(cfg config.Config) *httpapi.Router {
	unavailable := func(context.Context) bool { return false }
	return httpapi.NewRouterWithChecks(cfg, health.Checks{Postgres: unavailable, RabbitMQ: unavailable})
}
