//go:build integration && resilience

package postgres_test

import (
	"encoding/json"
	"fmt"
	"notification-service/internal/devtools/devtoken"
	"notification-service/internal/rabbitmq"
	"notification-service/internal/testkit"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	profile := os.Getenv("TEST_LOAD_PROFILE")
	if profile == "" {
		profile = "smoke"
	}
	rates := map[string][2]int{"smoke": {5, 30}, "baseline": {10, 120}, "normal": {50, 300}, "high": {200, 600}, "stress": {1000, 300}, "soak": {0, 1800}}
	p, ok := rates[profile]
	if !ok {
		t.Fatal("unknown workload")
	}
	if profile == "soak" {
		baseline, err := strconv.Atoi(os.Getenv("TEST_SUSTAINABLE_RATE"))
		if err != nil || baseline < 2 || baseline > 1000 {
			t.Fatal("set measured TEST_SUSTAINABLE_RATE")
		}
		p[0] = baseline * 8 / 10
	}
	if v := os.Getenv("TEST_LOAD_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > p[1] {
			t.Fatal("invalid duration")
		}
		p[1] = n
	}
	file, err := filepath.Abs("../../load/workload.js")
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, 1, "load")
	r.send(t, 0, "warmup")
	r.done(t, 1)
	ch := r.lab.BrokerChannel(t, r.broker, r.pass)
	depth := func(name string) int {
		q, err := ch.QueueInspect(name)
		if err != nil {
			t.Fatal(err)
		}
		return q.Messages
	}
	marker := filepath.Join(r.root, "run-id")
	write(t, marker, r.lab.RunID)
	args := []string{"-e", "RUN_ID=" + r.lab.RunID, "-v", marker + ":/run-id:ro", "-v", file + ":/workload.js:ro", "-e", "K6_NO_USAGE_REPORT=true", "-e", "PROFILE=" + profile, "-e", fmt.Sprint("SECONDS=", p[1]), "-e", fmt.Sprint("RATE=", p[0])}
	var env []string
	for i := 0; i < 4; i++ {
		token, err := devtoken.Issue([]string{"service"}, time.Now().Add(time.Duration(i)*10*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprint("TOKEN", i)
		env = append(env, name+"="+token)
		args = append(args, "-e", name)
	}
	args = append(args, "--user", "0", "grafana/k6:1.3.0", "run", "--quiet", "/workload.js")
	id := r.lab.Start(t, env, args...)
	start := time.Now()
	for {
		state := strings.TrimSpace(string(testkit.Run(t, nil, nil, "docker", "inspect", "-f", "{{.State.Status}}", id)))
		if state == "exited" {
			break
		}
		if time.Since(start) > time.Duration(p[1]+90)*time.Second {
			t.Fatal("load timeout")
		}
		var backlog, claims, connections int
		if err = r.db.QueryRow(t.Context(), "select (select count(*) from pg_stat_activity where datname=current_database()), count(*) filter(where resolved_at is null),count(*) filter(where published_at is not null) from notification.outbox_events").Scan(&connections, &backlog, &claims); err != nil {
			t.Fatal(err)
		}
		stats := testkit.Run(t, nil, nil, "docker", "stats", "--no-stream", "--format", "{{.CPUPerc}} {{.MemUsage}}", r.apps[0], r.broker, r.id)
		t.Logf("elapsed=%s backlog=%d published=%d connections=%d ready=%d API/MQ/DB usage %s", time.Since(start).Round(time.Second), backlog, claims, connections, depth(rabbitmq.Queue), stats)
		time.Sleep(3 * time.Second)
	}
	summary := testkit.Run(t, nil, nil, "docker", "logs", id)
	var metrics map[string]map[string]float64
	if err = json.Unmarshal(summary, &metrics); err != nil {
		t.Fatal("missing k6 summary", err)
	}
	t.Logf("profile=%s k6=%s", profile, summary)
	count := int(metrics["accepted"]["count"])
	if count == 0 || metrics["unexpected"]["count"] != 0 {
		t.Error("invalid HTTP results")
	}
	check(t, r.db, "select count(*)=$1 from notification.receipts", count+1)
	check(t, r.db, "select count(*)=$1 from notification.notifications", count+1)
	var pending int
	if err = r.db.QueryRow(t.Context(), "select count(*) from notification.outbox_events where resolved_at is null").Scan(&pending); err != nil {
		t.Fatal(err)
	}
	drain := time.Now()
	eventually(t, time.Minute+time.Duration(pending)*time.Second/4, "backlog drain", func() bool {
		var ok bool
		return r.db.QueryRow(t.Context(), "select not exists(select from notification.outbox_events where resolved_at is null) and not exists(select from notification.deliveries where status!='accepted')").Scan(&ok) == nil && ok
	})
	r.calls(t, 0)
	if depth(rabbitmq.DeadQueue) != 0 || depth(rabbitmq.Queue) != 0 {
		t.Fatal("broker queue did not drain")
	}
	check(t, r.db, "select not exists(select from notification.quarantine) and not exists(select from notification.delivery_attempts where finished_at is null)")
	var latency string
	if err = r.db.QueryRow(t.Context(), `select percentile_cont(array[0.5,0.95,0.99]) within group(order by extract(epoch from d.updated_at-r.accepted_at))::text from notification.deliveries d join notification.receipts r using(notification_id)`).Scan(&latency); err != nil {
		t.Fatal(err)
	}
	t.Logf("drain=%v delivery_seconds_p50_p95_p99=%s", time.Since(drain), latency)
}
