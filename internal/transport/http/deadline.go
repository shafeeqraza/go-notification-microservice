package httpapi

import (
	"context"
	"net/http"
	"time"
)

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
