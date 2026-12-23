package postgres

import (
	"context"
	"testing"
)

func TestProbeFailure(t *testing.T) {
	for _, tc := range []struct{ name, url string }{{"missing", ""}, {"malformed", ":://"}, {"cancelled", "postgres://127.0.0.1:1/local"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if Ping(ctx, tc.url) {
				t.Fatal("reported an unavailable dependency as up")
			}
		})
	}
}
