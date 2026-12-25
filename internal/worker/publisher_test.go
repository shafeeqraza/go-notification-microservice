package worker

import (
	"context"
	"notification-service/internal/config"
	app "notification-service/internal/notification/application"
	"testing"
	"time"
)

type fakeOutbox struct {
	saved []string
	fail  bool
}

func (f *fakeOutbox) ClaimEvents(context.Context, int, time.Duration) ([]app.Claim, error) {
	return []app.Claim{{Attempt: 1}, {Attempt: 1}}, nil
}
func (f *fakeOutbox) FinishPublish(_ context.Context, _ app.Claim, code string, delay time.Duration) error {
	if f.fail {
		return context.DeadlineExceeded
	}
	if code == "timeout" && delay <= 0 {
		panic("missing retry delay")
	}
	f.saved = append(f.saved, code)
	return nil
}

type publishFunc func() string

func (f publishFunc) Publish(context.Context, app.Event) string { return f() }
func TestBatchRecovery(t *testing.T) {
	j := config.Jobs{Confirm: time.Second, Lease: time.Minute, MaxBackoff: time.Minute, Stale: time.Minute}
	t.Run("shutdown releases unstarted jobs", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		store := new(fakeOutbox)
		publishBatch(ctx, j, store, publishFunc(func() string { cancel(); return "" }), time.Second)
		if len(store.saved) != 2 || store.saved[0] != "" || store.saved[1] != "unstarted" {
			t.Fatal(store.saved)
		}
	})
	t.Run("timeout discards session", func(t *testing.T) {
		store := new(fakeOutbox)
		if publishBatch(t.Context(), j, store, publishFunc(func() string { return "timeout" }), time.Second) || len(store.saved) != 2 || store.saved[0] != "timeout" || store.saved[1] != "unstarted" {
			t.Fatal(store.saved)
		}
	})
	t.Run("storage outage stops further sends", func(t *testing.T) {
		store := &fakeOutbox{fail: true}
		calls := 0
		if publishBatch(t.Context(), j, store, publishFunc(func() string { calls++; return "" }), time.Second) || calls != 1 {
			t.Fatal(calls)
		}
	})
}
