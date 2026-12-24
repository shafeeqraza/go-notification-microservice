//go:build integration

package postgres_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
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

type lostCommit struct{ application.Repository }

func (l lostCommit) ReserveOrLoad(ctx context.Context, r application.Request, c application.Receipt) (application.Receipt, error) {
	_, err := l.Repository.ReserveOrLoad(ctx, r, c)
	if err != nil {
		return application.Receipt{}, err
	}
	return application.Receipt{}, context.DeadlineExceeded
}

func TestStage05(t *testing.T) {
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
	type response struct {
		status int
		id     string
	}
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
	post := func(key, body string) response {
		w := send(key, body)
		var receipt struct {
			ID string `json:"notification_id"`
		}
		json.Unmarshal(w.Body.Bytes(), &receipt)
		return response{w.Code, receipt.ID}
	}
	const both = `{"recipient_id":"001","type":"okr.test","subject":"title","body":"hello","channels":["email","push"],"email":"test@example.org","metadata":{"a":"1","b":"2"}}`
	t.Run("concurrent HTTP retries", func(t *testing.T) {
		start := make(chan struct{})
		results := make(chan response, 100)
		for range 100 {
			go func() { <-start; results <- post("race", both) }()
		}
		close(start)
		var id string
		var rejected int
		for range 100 {
			r := <-results
			if r.status == 503 {
				rejected++
				continue
			}
			if r.status != 202 || r.id == "" || id != "" && r.id != id {
				t.Fatalf("unexpected response %+v", r)
			}
			id = r.id
		}
		if id == "" {
			t.Fatal("no successful replies")
		}
		t.Logf("first wave %d accepted, %d transient", 100-rejected, rejected)
		for range rejected {
			if post("race", both) != (response{202, id}) {
				t.Fatal("retry failed")
			}
		}
		reordered := strings.NewReplacer(`"email","push"`, `"push","email"`, `"a":"1","b":"2"`, `"b":"2","a":"1"`).Replace(both)
		if post("race", reordered) != (response{202, id}) {
			t.Fatal("reordered replay")
		}
		if post("race", strings.Replace(both, "hello", "different", 1)).status != 409 {
			t.Fatal("missing conflict")
		}
		for table, count := range map[string]int{"receipts": 1, "notifications": 1, "deliveries": 2, "outbox_events": 1} {
			check(t, admin, "SELECT count(*)=$1 FROM notification."+table, count)
		}
		check(t, admin, `SELECT count(DISTINCT provider_key)=2 AND count(DISTINCT current_event_id)=1 FROM notification.deliveries`)
		var data []byte
		if err := admin.QueryRow(t.Context(), "SELECT email_ciphertext FROM notification.deliveries WHERE channel='email'").Scan(&data); err != nil {
			t.Fatal(err)
		}
		if got, err := keys.Open(id, data); err != nil || got != "test@example.org" {
			t.Fatal("bad destination")
		}
	})
	t.Run("lost or invalid acceptance body", func(t *testing.T) {
		for _, key := range []string{"lost-response", "invalid-response"} {
			w := send(key, both)
			if w.Code != 202 {
				t.Fatal("expected success before losing response")
			}
			w.Body.Reset()
			if key == "invalid-response" {
				w.Body.WriteString(`{"notification_id":"invalid"}`)
			}
			var committed string
			if err := admin.QueryRow(t.Context(), `SELECT notification_id::text FROM notification.receipts WHERE source_service='okr' AND idempotency_key=$1`, key).Scan(&committed); err != nil {
				t.Fatal(err)
			}
			if retry := post(key, both); retry != (response{202, committed}) {
				t.Fatal("receipt changed after lost response")
			}
			check(t, admin, `SELECT count(*)=2 FROM notification.deliveries WHERE notification_id=$1`, committed)
		}
	})
	t.Run("read only database", func(t *testing.T) {
		readonly := cfg
		readonly.URL += "&default_transaction_read_only=on"
		p, err := postgres.Open(t.Context(), readonly)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		repo := postgres.NewAcceptance(p, keys, 1<<30)
		if repo.Ready(t.Context()) {
			t.Fatal("ready for writes")
		}
		svc := application.Acceptor{Store: repo}
		if id, err := svc.Accept(t.Context(), application.Request{Source: "okr", Key: "readonly", Notification: domain.Notification{RecipientID: "1", Type: "test", Subject: "Test", Body: "example", Channels: []string{}}}); err == nil || id != "" {
			t.Fatal("accepted read-only write")
		}
		check(t, admin, `SELECT NOT EXISTS(SELECT FROM notification.receipts WHERE idempotency_key='readonly')`)
	})
	t.Run("competing payloads", func(t *testing.T) {
		results := make(chan int, 2)
		for _, body := range []string{both, strings.Replace(both, "hello", "changed", 1)} {
			go func() { results <- post("compete", body).status }()
		}
		a, b := <-results, <-results
		if !(a == 202 && b == 409 || a == 409 && b == 202) {
			t.Fatalf("%d %d", a, b)
		}
	})
	address := "test@example.org"
	command := func(key string, channels ...string) application.Request {
		n := domain.Notification{RecipientID: "001", Type: "test", Subject: "title", Body: "hello", Channels: append([]string{}, channels...)}
		for _, ch := range channels {
			if ch == "email" {
				n.Email = &address
			}
		}
		return application.Request{Source: "okr", Key: key, Notification: n}
	}
	for _, channel := range []string{"", "email", "push"} {
		t.Run("channels "+channel, func(t *testing.T) {
			r := command("single-" + channel)
			count := 0
			if channel != "" {
				r = command(r.Key, channel)
				count = 1
			}
			id, err := service.Accept(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			check(t, admin, `SELECT (SELECT count(*) FROM notification.deliveries WHERE notification_id=$1)=$2
 AND (SELECT count(*) FROM notification.outbox_events WHERE notification_id=$1)=$2
 AND EXISTS(SELECT FROM notification.notifications WHERE id=$1 AND metadata='{}')`, id, count)
			r.Source = "other"
			other, err := service.Accept(t.Context(), r)
			if err != nil || other == id {
				t.Fatal("caller collision")
			}
		})
	}
	t.Run("rollback after each write", func(t *testing.T) {
		for i, table := range []string{"receipts", "notifications", "outbox_events", "deliveries", "deliveries"} {
			key := fmt.Sprintf("rollback-%d", i)
			condition := ""
			if i >= 3 {
				condition = " WHEN (NEW.channel='" + []string{"email", "push"}[i-3] + "')"
			}
			sql(t, admin, `CREATE OR REPLACE FUNCTION public.abort_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test'; END $$;
 CREATE TRIGGER force_failure AFTER INSERT ON notification.`+table+" FOR EACH ROW"+condition+" EXECUTE FUNCTION public.abort_insert()")
			if post(key, both).status != 503 {
				t.Fatal("expected failed transaction", table)
			}
			check(t, admin, "SELECT NOT EXISTS(SELECT FROM notification.receipts WHERE idempotency_key=$1)", key)
			sql(t, admin, "DROP TRIGGER force_failure ON notification."+table)
			if post(key, both).status != 202 {
				t.Fatal("retry failed")
			}
		}
	})
	t.Run("winner rolls back", func(t *testing.T) {
		tx, err := admin.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(t.Context())
		_, err = tx.Exec(t.Context(), `INSERT INTO notification.receipts VALUES ('okr','rollback-winner',gen_random_uuid(),1,decode(repeat('00',32),'hex'))`)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan response, 1)
		go func() { result <- post("rollback-winner", both) }()
		deadline := time.Now().Add(3 * time.Second)
		for {
			var blocked bool
			if err := tx.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
				t.Fatal(err)
			}
			if blocked {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no waiter")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := tx.Rollback(t.Context()); err != nil {
			t.Fatal(err)
		}
		if (<-result).status != 202 {
			t.Fatal("loser did not reserve")
		}
	})
	t.Run("ambiguous commit and storage limit", func(t *testing.T) {
		req := command("ambiguous", "push")
		lost := application.Acceptor{Store: lostCommit{store}}
		if id, err := lost.Accept(t.Context(), req); !errors.Is(err, context.DeadlineExceeded) || id != "" {
			t.Fatal("leaked receipt")
		}
		id, err := service.Accept(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		check(t, admin, `SELECT count(*)=1 FROM notification.notifications WHERE id=$1`, id)
		full := postgres.NewAcceptance(pool, keys, 1)
		if full.Ready(t.Context()) {
			t.Fatal("ready over budget")
		}
		limited := application.Acceptor{Store: full}
		if got, err := limited.Accept(t.Context(), req); err != nil || id != got {
			t.Fatal("lost receipt")
		}
		if _, err := limited.Accept(t.Context(), command("over")); !errors.Is(err, application.ErrUnavailable) {
			t.Fatal("accepted over budget")
		}
	})
}
