package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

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
