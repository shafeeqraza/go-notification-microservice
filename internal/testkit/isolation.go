// Package testkit owns disposable test infrastructure. Never import it from production.
package testkit

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Env is also used by migration and test service subprocesses. Never inherit
// application configuration, libpq routing, credentials or Compose overrides.
func Env(extra ...string) []string {
	var env []string
	for _, k := range []string{"PATH", "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP", "TMPDIR", "GOPATH", "GOMODCACHE", "GOCACHE", "GOROOT"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, extra...)
}

// Clean clears process-wide driver defaults before pgx or config is used.
func Clean() {
	for _, pair := range os.Environ() {
		k, _, _ := strings.Cut(pair, "=")
		for _, prefix := range []string{"PG", "DATABASE_", "MIGRATION_", "DB_", "POSTGRES_", "RABBITMQ_", "AMQP_", "PMF_", "NOTIFICATION_", "MAILBOX_", "FAKE_PROVIDERS", "QUEUE_", "PUBLISH_", "WORKER_", "DELIVERY_", "PUSH_TIMEOUT", "EMAIL_TIMEOUT", "APP_ENV", "COMPOSE_", "DOCKER_"} {
			if strings.HasPrefix(strings.ToUpper(k), prefix) {
				os.Unsetenv(k)
				break
			}
		}
	}
}

func Command(ctx context.Context, input []byte, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = Env(env...)
	cmd.Stdin = bytes.NewReader(input)
	return cmd.Output()
}
func Run(t *testing.T, input []byte, env []string, name string, args ...string) []byte {
	t.Helper()
	out, err := Command(t.Context(), input, env, name, args...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Logf("%s: %.500s", name, exit.Stderr)
		}
		t.Fatalf("%s failed: %v", name, err)
	}
	return out
}

const label = "pmf.test.run"

var idPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type Lab struct{ Network, RunID string }

func New(t *testing.T) *Lab {
	t.Helper()
	endpoint := strings.TrimSpace(string(Run(t, nil, nil, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")))
	if !strings.HasPrefix(endpoint, "npipe://") && !strings.HasPrefix(endpoint, "unix:///") {
		t.Fatal("local Docker required")
	}
	l := &Lab{RunID: strings.ToLower(rand.Text())}
	l.Network = l.create(t, "network", nil, "network", "create", "--label", label+"="+l.RunID, "pmf-"+l.RunID)
	return l
}
func (l *Lab) owned(ctx context.Context, kind, id string) bool {
	if !idPattern.MatchString(id) {
		return false
	}
	field := ".Config.Labels"
	if kind == "network" {
		field = ".Labels"
	}
	out, err := Command(ctx, nil, nil, "docker", kind, "inspect", "-f", "{{index "+field+" \""+label+"\"}}", id)
	return err == nil && strings.TrimSpace(string(out)) == l.RunID
}
func (l *Lab) create(t *testing.T, kind string, env []string, args ...string) string {
	id := strings.TrimSpace(string(Run(t, nil, env, "docker", args...)))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if !l.owned(ctx, kind, id) {
			t.Errorf("refusing cleanup of unverified %s", kind)
			return
		}
		args := []string{kind, "rm"}
		if kind == "container" {
			args = append(args, "-fv")
		}
		if _, err := Command(ctx, nil, nil, "docker", append(args, id)...); err != nil {
			t.Errorf("cleanup %s: %v", id, err)
		}
	})
	if !l.owned(t.Context(), kind, id) {
		t.Fatal("resource identity mismatch")
	}
	return id
}
func (l *Lab) Start(t *testing.T, env []string, args ...string) string {
	return l.create(t, "container", env, append([]string{"run", "-d", "--network", l.Network, "--label", label + "=" + l.RunID}, args...)...)
}
func (l *Lab) Check(t *testing.T, id string) {
	if !l.owned(t.Context(), "container", id) {
		t.Fatal("unverified test container")
	}
}
func (l *Lab) Port(t *testing.T, id, port string) string {
	l.Check(t, id)
	addr := strings.TrimSpace(string(Run(t, nil, nil, "docker", "port", id, port+"/tcp")))
	host, p, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" || p == "" {
		t.Fatal("unsafe test port")
	}
	return addr
}
func (l *Lab) Broker(t *testing.T, password string) (string, string) {
	id := l.Start(t, []string{"RABBITMQ_DEFAULT_PASS=" + password}, "--network-alias", "rabbitmq", "-e", "RABBITMQ_DEFAULT_USER=test", "-e", "RABBITMQ_DEFAULT_PASS", "-p", "127.0.0.1::5672", "rabbitmq:4-management")
	return id, "amqp://test:" + password + "@" + l.Port(t, id, "5672") + "/"
}
func (l *Lab) VerifyDB(ctx context.Context, id, addr string) error {
	if !l.owned(ctx, "container", id) {
		return errors.New("unowned database")
	}
	port, err := Command(ctx, nil, nil, "docker", "port", id, "5432/tcp")
	if err != nil || strings.TrimSpace(string(port)) != addr || !strings.HasPrefix(addr, "127.0.0.1:") {
		return errors.New("database binding mismatch")
	}
	marker, err := Command(ctx, nil, nil, "docker", "exec", id, "psql", "-XAt", "-U", "postgres", "-c", "SHOW cluster_name")
	if err != nil || strings.TrimSpace(string(marker)) != l.RunID {
		return errors.New("database identity mismatch")
	}
	return nil
}
