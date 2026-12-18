package httpapi

import (
	"net/http"
	"strings"

	"notification-service/internal/auth"
	"notification-service/internal/config"
)

func requireToken(cfg config.JWT, tokenUse string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		if len(headers) != 1 {
			unauthorized(w)
			return
		}
		fields := strings.Fields(headers[0])
		if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
			unauthorized(w)
			return
		}
		claims, err := auth.Verify(fields[1], cfg)
		if err != nil {
			unauthorized(w)
			return
		}
		if claims.TokenUse != tokenUse {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}
