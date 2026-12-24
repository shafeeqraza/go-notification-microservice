package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

func bodyTooLarge(w http.ResponseWriter, limit int64) {
	size := fmt.Sprintf("%d bytes", limit)
	if limit%1024 == 0 {
		size = fmt.Sprintf("%d KiB", limit/1024)
	}
	writeError(w, 413, "The request body exceeds the maximum allowed size of "+size+".", nil)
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
			bodyTooLarge(w, limit)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next(w, r)
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		bodyTooLarge(w, tooLarge.Limit)
		return nil, false
	}
	if err != nil {
		writeError(w, 400, "Could not read the request body.", nil)
		return nil, false
	}
	return body, true
}

func validateBody(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readBody(w, r)
		if !ok {
			return
		}
		checkJSON := (r.Method == "POST" || r.Method == "PATCH") && len(body) > 0
		if checkJSON && (!utf8.Valid(body) || !json.Valid(body)) {
			writeError(w, 400, "The request body contains invalid JSON.", nil)
			return
		}
		if checkJSON {
			var fields map[string]json.RawMessage
			if json.Unmarshal(body, &fields) == nil {
				for field := range fields {
					switch strings.ToLower(field) {
					case "source_service", "caller_id", "principal_id", "principal_type", "user_id":
						writeError(w, 400, "Remove caller identity fields from the request body.", nil)
						return
					}
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		next(w, r)
	}
}
