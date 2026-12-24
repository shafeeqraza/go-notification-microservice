package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"

	"notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

type acceptor interface {
	Accept(context.Context, application.Request) (string, error)
}

func createHeaders(r *http.Request) (key string, status int, message string) {
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || len(r.Header.Values("Content-Type")) != 1 || typ != "application/json" {
		return "", 415, "Content-Type must be application/json."
	}
	if params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return "", 415, "JSON requests must use UTF-8."
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) > 1 || strings.Contains(r.Header.Get("Idempotency-Key"), ",") {
		return "", 400, "The Idempotency-Key header must appear exactly once."
	}
	if len(keys) == 0 || strings.TrimSpace(keys[0]) == "" {
		return "", 400, "The Idempotency-Key header is required."
	}
	return keys[0], 0, ""
}

func (router *Router) create(service acceptor) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if router.draining.Load() {
			fail(w, 503)
			return
		}
		key, status, message := createHeaders(r)
		if status != 0 {
			writeError(w, status, message, nil)
			return
		}
		data, ok := readBody(w, r)
		if !ok {
			return
		}
		n, err := decodeNotification(data)
		var fields domain.Fields
		if err != nil {
			if errors.As(err, &fields) {
				invalidFields(w, fields)
			} else {
				writeError(w, 400, jsonMessage(err), nil)
			}
			return
		}
		principal, _ := PrincipalFromContext(r.Context())
		id, err := service.Accept(r.Context(), application.Request{Source: principal.ID, Key: key, Notification: n})
		switch {
		case errors.As(err, &fields):
			invalidFields(w, fields)
		case errors.Is(err, application.ErrKey):
			writeError(w, 400, "The Idempotency-Key header must contain 1 to 128 visible ASCII characters without spaces or commas.", nil)
		case errors.Is(err, application.ErrConflict):
			writeError(w, 409, "This idempotency key was already used with a different request.", nil)
		case err != nil:
			fail(w, 503)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(map[string]string{"notification_id": id})
		}
	}
}

func invalidFields(w http.ResponseWriter, fields domain.Fields) {
	writeError(w, 422, "Please correct the following fields.", fields)
}
