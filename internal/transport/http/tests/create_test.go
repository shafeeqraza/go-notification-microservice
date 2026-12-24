package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/application"
	httpapi "notification-service/internal/transport/http"
)

type fakeStore struct {
	calls  int
	source string
	err    error
}

func (s *fakeStore) ReserveOrLoad(_ context.Context, r application.Request, c application.Receipt) (application.Receipt, error) {
	s.calls++
	s.source = r.Source
	c.ID = "6c173703-10bf-47ed-87f1-334ecbaf31bd"
	return c, s.err
}

func TestCreate(t *testing.T) {
	const valid = `{"recipient_id":"001","type":"okr.test","subject":"title","body":"body","channels":[]}`
	replace := func(before, after string) string { return strings.Replace(valid, before, after, 1) }
	extra := func(v string) string { return valid[:len(valid)-1] + "," + v + "}" }
	for _, tc := range []struct {
		name, payload string
		want          int
	}{
		{"inbox", valid, 202}, {"missing key", valid, 400}, {"two keys", valid, 400}, {"combined keys", valid, 400}, {"long key", valid, 400}, {"wrong content type", valid, 415},
		{"unknown", extra(`"foo":1`), 400}, {"identity", extra(`"source_service":"evil"`), 400}, {"wrong case", replace("subject", "Subject"), 400},
		{"duplicate", extra(`"b\u006fdy":"changed"`), 400}, {"duplicate nested", extra(`"metadata":{"key":"one","key":"two"}`), 400},
		{"invalid utf8", replace("title", "\xff"), 400}, {"trailing", valid + "{}", 400}, {"malformed", "{", 400}, {"array", "[]", 400},
		{"metadata null", extra(`"metadata":null`), 422}, {"metadata null value", extra(`"metadata":{"x":null}`), 422}, {"metadata number", extra(`"metadata":{"x":1}`), 422},
		{"missing channels", replace(`,"channels":[]`, ""), 422}, {"null channels", replace("[]", "null"), 422}, {"repeated channel", replace("[]", `["push","push"]`), 422},
		{"unknown channel", replace("[]", `["sms"]`), 422}, {"missing destination", replace("[]", `["email"]`), 422}, {"unexpected email", extra(`"email":"secret@example.com"`), 422}, {"explicit null", extra(`"email":null`), 422},
		{"blank", replace("001", " "), 422}, {"header injection", replace("title", `title\nother`), 422}, {"null byte", replace("title", `title\u0000`), 422},
		{"boundary", valid + strings.Repeat(" ", 65536-len(valid)), 202}, {"too large", valid + strings.Repeat(" ", 65537-len(valid)), 413},
		{"draining", valid, 503}, {"storage failure", valid, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{}
			router := httpapi.NewRouter(config.Config{HTTP: config.DefaultHTTP(), AllowedSenders: []string{"okr-service"}}, health.Checks{}, application.Acceptor{Store: store})
			req := httptest.NewRequest("POST", "/api/v1/notifications", strings.NewReader(tc.payload))
			req.ContentLength = -1
			setPrincipal(req, "service")
			req.Header.Set("Content-Type", "application/json; charset=UTF-8")
			req.Header.Set("Idempotency-Key", "test")
			switch tc.name {
			case "missing key":
				req.Header.Del("Idempotency-Key")
			case "two keys":
				req.Header.Add("Idempotency-Key", "two")
			case "combined keys":
				req.Header.Set("Idempotency-Key", "one,two")
			case "long key":
				req.Header.Set("Idempotency-Key", strings.Repeat("x", 129))
			case "wrong content type":
				req.Header.Set("Content-Type", "text/plain")
			case "draining":
				router.Drain()
			case "storage failure":
				store.err = errors.New("secret")
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tc.want || strings.Contains(res.Body.String(), "secret") {
				t.Fatalf("%d %s", res.Code, res.Body)
			}
			var body struct {
				ID        string `json:"notification_id"`
				Code      string
				RequestID string `json:"request_id"`
				Fields    map[string]string
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.want == 202 {
				if body.ID == "" || store.calls != 1 || store.source != "okr-service" {
					t.Fatal("missing receipt or principal")
				}
			} else {
				if body.Code == "" || body.RequestID == "" || tc.want == 422 && len(body.Fields) == 0 {
					t.Fatal(res.Body.String())
				}
				if tc.name != "storage failure" && store.calls != 0 {
					t.Fatal("invalid request reached store")
				}
			}
		})
	}
}

func TestCreateErrorResponse(t *testing.T) {
	const valid = `{"recipient_id":"001","type":"okr.test","subject":"title","body":"body","channels":[]}`
	const missingKey = "The Idempotency-Key header is required."
	const duplicateKey = "The Idempotency-Key header must appear exactly once."
	const validation = "Please correct the following fields."
	const oversized = "The request body exceeds the maximum allowed size of 64 KiB."
	for _, tc := range []struct {
		name, payload string
		status        int
		code, message string
		fields        map[string]string
	}{
		{"missing key", valid, 400, "invalid_request", missingKey, nil},
		{"blank key", valid, 400, "invalid_request", missingKey, nil},
		{"repeated key", valid, 400, "invalid_request", duplicateKey, nil},
		{"combined keys", valid, 400, "invalid_request", duplicateKey, nil},
		{"invalid key", valid, 400, "invalid_request", "The Idempotency-Key header must contain 1 to 128 visible ASCII characters without spaces or commas.", nil},
		{"bad json", "{", 400, "invalid_request", "The request body contains invalid JSON.", nil},
		{"unknown", `{"recipient_name":"secret"}`, 400, "invalid_request", "Unknown field 'recipient_name'.", nil},
		{"unsafe name", `{"secret@example.org":"secret"}`, 400, "invalid_request", "The request body contains an unknown field.", nil},
		{"duplicate", `{"body":"secret","body":"again"}`, 400, "invalid_request", "The request body contains a duplicate JSON field.", nil},
		{"wrong type", `{"subject":1}`, 400, "invalid_request", "Field 'subject' must be a string.", nil},
		{"channel type", `{"channels":[1]}`, 400, "invalid_request", "Each channel must be a string.", nil},
		{"non object", "[]", 400, "invalid_request", "The request body must be a JSON object.", nil},
		{"conflict", valid, 409, "idempotency_conflict", "This idempotency key was already used with a different request.", nil},
		{"oversized", strings.Repeat("a", 65537), 413, "request_too_large", oversized, nil},
		{"streamed", strings.Repeat("a", 65537), 413, "request_too_large", oversized, nil},
		{"custom limit", valid, 413, "request_too_large", "The request body exceeds the maximum allowed size of 20 bytes.", nil},
		{"media type", valid, 415, "unsupported_media_type", "Content-Type must be application/json.", nil},
		{"charset", valid, 415, "unsupported_media_type", "JSON requests must use UTF-8.", nil},
		{"missing fields", `{"type":"test","body":"hello","channels":["email"]}`, 422, "validation_failed", validation, map[string]string{
			"recipient_id": "Recipient ID is required.", "subject": "Subject is required.", "email": "Email is required when the email channel is selected.",
		}},
		{"mixed fields", `{"recipient_id":"001","subject":"hello","channels":["email"],"email":false,"metadata":{"x":null}}`, 422, "validation_failed", validation, map[string]string{
			"type": "Type is required.", "body": "Body is required.", "metadata": "Metadata values must be strings.", "email": "Email must be a string containing one address.",
		}},
		{"subject limit", strings.Replace(valid, "title", strings.Repeat("t", 201), 1), 422, "validation_failed", validation, map[string]string{"subject": "Subject must be at most 200 characters."}},
		{"storage error", valid, 503, "service_unavailable", "Service Unavailable", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{}
			cfg := config.Config{HTTP: config.DefaultHTTP(), AllowedSenders: []string{"okr-service"}}
			req := httptest.NewRequest("POST", "/api/v1/notifications", strings.NewReader(tc.payload))
			setPrincipal(req, "service")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "private-key")
			req.Header.Set("X-Request-ID", "validation-test")
			switch tc.name {
			case "missing key":
				req.Header.Del("Idempotency-Key")
			case "blank key":
				req.Header.Set("Idempotency-Key", " ")
			case "repeated key":
				req.Header.Add("Idempotency-Key", "other")
			case "combined keys":
				req.Header.Set("Idempotency-Key", "first,second")
			case "invalid key":
				req.Header.Set("Idempotency-Key", "private key")
			case "conflict":
				store.err = application.ErrConflict
			case "streamed":
				req.ContentLength = -1
			case "custom limit":
				cfg.HTTP.MaxBodyBytes = 20
			case "media type":
				req.Header.Del("Content-Type")
			case "charset":
				req.Header.Set("Content-Type", "application/json; charset=latin1")
			case "storage error":
				store.err = errors.New("secret storage failure")
			}
			router := httpapi.NewRouter(cfg, health.Checks{}, application.Acceptor{Store: store})
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			want := map[string]any{"code": tc.code, "message": tc.message, "request_id": "validation-test"}
			if tc.fields != nil {
				fields := map[string]any{}
				for k, v := range tc.fields {
					fields[k] = v
				}
				want["fields"] = fields
			}
			var got map[string]any
			if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if res.Code != tc.status || res.Header().Get("Content-Type") != "application/json" || !reflect.DeepEqual(got, want) {
				t.Fatalf("got HTTP %d %v, want HTTP %d %v", res.Code, got, tc.status, want)
			}
			if tc.status != 409 && tc.status != 503 && store.calls != 0 {
				t.Fatal("invalid request reached storage")
			}
		})
	}
}
