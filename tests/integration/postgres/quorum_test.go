//go:build integration && resilience

package postgres_test

import (
	"crypto/rand"
	"fmt"
	"notification-service/internal/testkit"
	"strings"
	"testing"
	"time"
)

func (r *rig) quorum(t *testing.T) {
	cookie := rand.Text()
	for i := range 3 {
		name := fmt.Sprintf("mq%d", i)
		id := r.lab.Start(t, []string{"TEST_COOKIE=" + cookie, "RABBITMQ_DEFAULT_PASS=" + r.pass},
			"--hostname", name,
			"--network-alias", name,
			"--network-alias", "rabbitmq",
			"-e", "TEST_COOKIE",
			"-e", "RABBITMQ_DEFAULT_PASS",
			"-e", "RABBITMQ_DEFAULT_USER=test",
			"-e", "RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS=+S 2:2",
			"--entrypoint", "sh", "rabbitmq:4-management", "-ec", `umask 077; printf %s "$TEST_COOKIE" > /var/lib/rabbitmq/.erlang.cookie; chown rabbitmq:rabbitmq /var/lib/rabbitmq/.erlang.cookie; exec docker-entrypoint.sh rabbitmq-server`)
		r.nodes = append(r.nodes, id)
	}
	for i, id := range r.nodes {
		r.lab.Check(t, id)
		eventually(t, 120*time.Second, "running broker", func() bool {
			_, err := testkit.Command(t.Context(), nil, nil, "docker", "exec", "-u", "rabbitmq", id, "rabbitmq-diagnostics", "-q", "check_running")
			return err == nil
		})
		if i > 0 {
			for _, cmd := range [][]string{{"stop_app"}, {"join_cluster", "rabbit@mq0"}, {"start_app"}} {
				testkit.Run(t, nil, nil, "docker", append([]string{"exec", "-u", "rabbitmq", id, "rabbitmqctl"}, cmd...)...)
			}
		}
	}
}
func TestQuorumFailover(t *testing.T) {
	r := newRig(t, 1, "quorum")
	r.send(t, 0, "initial")
	r.done(t, 1)
	status := func(i int) string {
		return string(testkit.Run(t, nil, nil, "docker", "exec", "-u", "rabbitmq", r.nodes[i], "rabbitmqctl", "list_queues", "name", "leader", "online", "--timeout", "15"))
	}
	leader := -1
	for _, line := range strings.Split(status(0), "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 3 && parts[0] == "notification.delivery.v1" && strings.Count(line, "rabbit@") == 4 {
			fmt.Sscanf(parts[1], "rabbit@mq%d", &leader)
		}
	}
	if leader < 0 {
		t.Fatal("missing three-member quorum", status(0))
	}
	f := (leader + 1) % 3
	r.action(t, r.nodes[f], "stop")
	r.send(t, 0, "follower")
	r.done(t, 2)
	r.action(t, r.nodes[f], "start")
	eventually(t, time.Minute, "quorum rejoin", func() bool { return strings.Count(status(leader), "rabbit@") >= 8 })
	r.action(t, r.nodes[leader], "stop")
	r.send(t, 0, "leader")
	r.done(t, 3)
	r.action(t, r.nodes[f], "stop")
	r.send(t, 0, "minority")
	time.Sleep(3 * time.Second)
	check(t, r.db, "select exists(select from notification.outbox_events where resolved_at is null)")
	r.action(t, r.nodes[f], "start")
	r.action(t, r.nodes[leader], "start")
	r.done(t, 4)
	r.calls(t, 0)
}
