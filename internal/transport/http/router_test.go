package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"notification-service/internal/auth"
	"notification-service/internal/config"
)

func TestNotificationAccess(t *testing.T) {
	cfg := config.JWT{
		Secret:   []byte("test-only-signing-key-for-notification-routes"),
		Issuer:   "test-gateway",
		Audience: "notification-service",
	}
	router := NewRouter(cfg)
	const inbox = "/api/v1/notifications"

	for _, tc := range []struct {
		name, method, path, tokenUse string
		want                         int
	}{
		{"missing token", "GET", inbox, "", 401},
		{"expired", "GET", inbox, auth.User, 401},
		{"missing expiry", "GET", inbox, auth.User, 401},
		{"wrong audience", "GET", inbox, auth.User, 401},
		{"wrong issuer", "GET", inbox, auth.User, 401},
		{"invalid signature", "GET", inbox, auth.User, 401},
		{"wrong algorithm", "GET", inbox, auth.User, 401},
		{"missing subject", "GET", inbox, auth.User, 401},
		{"service cannot read", "GET", inbox, auth.Service, 403},
		{"user cannot send", "POST", inbox, auth.User, 403},
		{"create", "POST", inbox, auth.Service, 202},
		{"list", "GET", inbox, auth.User, 200},
		{"count", "GET", inbox + "/unread-count", auth.User, 200},
		{"read", "PATCH", inbox + "/123/read", auth.User, 200},
		{"read all", "PATCH", inbox + "/read-all", auth.User, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			claims := jwt.MapClaims{
				"iss": cfg.Issuer, "aud": cfg.Audience, "sub": "123",
				"exp": time.Now().Add(time.Minute).Unix(), "token_use": tc.tokenUse,
			}
			key := cfg.Secret
			algorithm := jwt.SigningMethodHS256
			switch tc.name {
			case "expired":
				claims["exp"] = time.Now().Add(-time.Minute).Unix()
			case "missing expiry":
				delete(claims, "exp")
			case "wrong audience":
				claims["aud"] = "other-service"
			case "wrong issuer":
				claims["iss"] = "other-issuer"
			case "invalid signature":
				key = []byte("different-test-only-key-for-this-request")
			case "wrong algorithm":
				algorithm = jwt.SigningMethodHS384
			case "missing subject":
				delete(claims, "sub")
			}
			if tc.tokenUse != "" {
				token, err := jwt.NewWithClaims(algorithm, claims).SignedString(key)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+token)
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("got HTTP %d, want %d", res.Code, tc.want)
			}
			if tc.want == http.StatusUnauthorized && res.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("missing Bearer challenge")
			}
		})
	}
}
