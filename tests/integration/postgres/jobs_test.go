//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	amqp "github.com/rabbitmq/amqp091-go"
	"notification-service/internal/delivery"
	"notification-service/internal/rabbitmq"
	"notification-service/internal/worker"

	"sync"

	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/devtools/devkeys"
	"notification-service/internal/health"
	"notification-service/internal/mailbox"
	"notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	"notification-service/internal/postgres"
	httpapi "notification-service/internal/transport/http"
)

func TestPublisherWorkers(t *testing.T) {
	c := start(t)
	c.bootstrap(t, "postgres")
	admin := c.connect(t, "postgres", "postgres")
	cfg := config.Database{URL: c.url("notification_runtime", "postgres"), MaxConns: 4, OperationTimeout: 5 * time.Second}
	pool, err := postgres.NewPool(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	dir := t.TempDir()
	if err := devkeys.Mailbox(dir); err != nil {
		t.Fatal(err)
	}
	keys, err := mailbox.Load(filepath.Join(dir, "mailbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	store := postgres.NewAcceptance(pool, keys, 1<<30)
	if store.Ready(t.Context()) {
		t.Fatal("ready before migration")
	}
	c.migrate(t, "version 5", "up")
	if !store.Ready(t.Context()) {
		t.Fatal("not ready after migration")
	}
	service := application.Acceptor{Store: store}
	router := httpapi.NewRouter(config.Config{HTTP: config.DefaultHTTP(), AllowedSenders: []string{"okr"}}, health.Checks{Postgres: store.Ready, RabbitMQ: func(context.Context) bool { return false }}, service)
	send := func(key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/notifications", strings.NewReader(body))
		req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
		for k, v := range map[string]string{"X-PMF-Principal-Type": "service", "X-PMF-Principal-ID": "okr", "X-PMF-Scopes": "notifications:send", "Content-Type": "application/json", "Idempotency-Key": key} {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	const both = `{"recipient_id":"001","type":"okr.test","subject":"title","body":"hello","channels":["email","push"],"email":"test@example.org","metadata":{"a":"1","b":"2"}}`
	ctx := t.Context()
	post := func(key string) application.Event {
		w := send(key, both)
		var r struct {
			ID string `json:"notification_id"`
		}
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		e := application.Event{Version: 1, Notification: r.ID}
		if err := admin.QueryRow(ctx, "select event_id::text from notification.outbox_events where notification_id=$1", r.ID).Scan(&e.ID); err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := post("manual")
	claims, err := pool.ClaimEvents(ctx, 1, time.Minute)
	if err != nil || len(claims) != 1 {
		t.Fatal(err, claims)
	}
	if more, err := pool.ClaimEvents(ctx, 1, time.Minute); err != nil || len(more) != 0 {
		t.Fatal(err, more)
	}
	x, err := store.Next(ctx, e, time.Minute)
	if err != nil || x == nil || x.Channel != "push" {
		t.Fatal(err)
	}
	if _, err = store.Next(ctx, e, time.Minute); err != application.ErrBusy {
		t.Fatal(err)
	}
	if err = store.Complete(ctx, *x, domain.Result{Outcome: domain.Accepted}, "accepted", 0); err != nil {
		t.Fatal(err)
	}
	d := application.Deliverer{Store: store, Sender: delivery.Fake{Timeout: "email"}, Limit: 2, Lease: time.Minute, Push: time.Second, Email: time.Millisecond}
	body, _ := json.Marshal(e)
	for range 2 {
		if err = d.Handle(ctx, body, e.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err = pool.FinishPublish(ctx, claims[0], "", 0); err != nil {
		t.Fatal(err)
	}
	if more, err := pool.ClaimEvents(ctx, 1, time.Minute); err != nil || len(more) != 0 {
		t.Fatal(err)
	}
	for range 2 {
		if err = d.Handle(ctx, []byte("bad"), ""); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = admin.QueryRow(ctx, "select count(*) from notification.quarantine").Scan(&count); err != nil || count != 1 {
		t.Fatal(err, count)
	}
	password := rand.Text()
	_, brokerURL := c.lab.Broker(t, password)
	j, err := config.LoadJobs(config.Config{Development: true, Readiness: config.Readiness{RabbitMQURL: brokerURL}}, cfg.OperationTimeout)
	if err != nil {
		t.Fatal(err)
	}
	j.Limit = 2
	j.Interval = 100 * time.Millisecond
	j.MaxBackoff = time.Second
	run, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	wg.Go(func() { worker.Publish(run, j, pool, cfg.OperationTimeout) })
	for range 4 {
		wg.Go(func() { worker.Consume(run, j, d) })
	}
	post("automatic")
	for until := time.Now().Add(75 * time.Second); time.Now().Before(until); time.Sleep(250 * time.Millisecond) {
		err = admin.QueryRow(ctx, `select count(*) from notification.deliveries where (channel='push' and status='accepted' and attempt_count=1) or (channel='email' and status='exhausted' and attempt_count=2)`).Scan(&count)
		if err != nil {
			t.Fatal(err)
		}
		if count == 4 {
			if err = admin.QueryRow(ctx, "select count(*) from notification.outbox_events where resolved_at is not null and published_at is not null").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == 4 {
				cancel()
				wg.Wait()
				t.Run("expired attempt and stale writer", func(t *testing.T) {
					e := post("interrupted")
					claims, err := pool.ClaimEvents(ctx, 1, time.Millisecond)
					if err != nil || len(claims) != 1 {
						t.Fatal(err)
					}
					old, err := store.Next(ctx, e, time.Millisecond)
					if err != nil || old == nil {
						t.Fatal(err)
					}
					time.Sleep(15 * time.Millisecond)
					fresh, err := pool.ClaimEvents(ctx, 1, time.Minute)
					if err != nil || len(fresh) != 1 || !fresh[0].Expired {
						t.Fatal(err)
					}
					if err = pool.FinishPublish(ctx, claims[0], "", 0); err != nil {
						t.Fatal(err)
					}
					recovered, err := store.Next(ctx, e, time.Minute)
					if err != nil || recovered == nil || !recovered.Interrupted || recovered.Number != 1 {
						t.Fatal(err)
					}
					if err = store.Complete(ctx, *old, domain.Result{Outcome: domain.Accepted}, "accepted", 0); err == nil {
						t.Fatal("stale writer")
					}
					if err = store.Complete(ctx, *recovered, domain.Result{Outcome: domain.Uncertain}, "retry_wait", time.Minute); err != nil {
						t.Fatal(err)
					}
					if err = admin.QueryRow(ctx, "select count(*) from notification.outbox_events where lease_token=$1 and published_at is null", fresh[0].Token).Scan(&count); err != nil || count != 1 {
						t.Fatal(err, count)
					}
				})
				t.Run("broker dead letters and returns", func(t *testing.T) {
					conn, err := amqp.Dial(j.URL)
					if err != nil {
						t.Fatal("dial")
					}
					defer conn.Close()
					ch, err := conn.Channel()
					if err != nil {
						t.Fatal(err)
					}
					pub, err := rabbitmq.Open(ctx, j, true)
					if err != nil {
						t.Fatal(err)
					}
					defer pub.Close()
					bound, stop := context.WithTimeout(ctx, 10*time.Second)
					defer stop()
					if reason := pub.Publish(bound, e); reason != "" {
						t.Fatal(reason)
					}
					for bound.Err() == nil {
						m, ok, err := ch.Get(rabbitmq.Queue, false)
						if err != nil {
							t.Fatal(err)
						}
						if ok {
							if m.MessageId != e.ID || m.DeliveryMode != amqp.Persistent || string(m.Body) != string(body) {
								t.Fatal("unexpected envelope")
							}
							if err = m.Reject(true); err != nil {
								t.Fatal(err)
							}
						}
						_, dead, err := ch.Get(rabbitmq.DeadQueue, true)
						if err != nil {
							t.Fatal(err)
						}
						if dead {
							break
						}
						time.Sleep(50 * time.Millisecond)
					}
					if bound.Err() != nil {
						t.Fatal("no dead letter")
					}
					if _, err = ch.QueueDelete(rabbitmq.Queue, false, false, false); err != nil {
						t.Fatal(err)
					}
					if reason := pub.Publish(bound, e); reason != "unroutable" {
						t.Fatal(reason)
					}
				})
				return
			}
		}
	}
	t.Fatal("incomplete deliveries or outbox", count)
}
