package main_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"notification-service/internal/bootstrap"
	"notification-service/internal/config"
	httpapi "notification-service/internal/transport/http"
)

func listener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func socket(t *testing.T, ln net.Listener, request string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestSlowRequests(t *testing.T) {
	ln := listener(t)
	h := config.DefaultHTTP()
	h.Addr = ln.Addr().String()
	if err := bootstrap.Run(t.Context(), config.Config{HTTP: h}); err == nil {
		t.Fatal("occupied port")
	}
	h.ReadHeaderTimeout = 100 * time.Millisecond
	h.ReadTimeout = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- httpapi.Serve(ctx, ln, h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadAll(r.Body); err != nil {
				w.WriteHeader(400)
			}
		}), func() {})
	}()
	for _, req := range []string{"GET / HTTP/1.1\r\nHost:", "POST / HTTP/1.1\r\nHost: local\r\nConnection: close\r\nContent-Length: 8\r\n\r\na"} {
		conn := socket(t, ln, req)
		if _, err := io.ReadAll(conn); errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("slow socket stayed open")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDrain(t *testing.T) {
	for _, force := range []bool{false, true} {
		ln := listener(t)
		h := config.DefaultHTTP()
		h.MaxConnections = 1
		if force {
			h.ShutdownTimeout = 50 * time.Millisecond
		}
		ctx, cancel := context.WithCancel(t.Context())
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		drained := make(chan struct{})
		done := make(chan error, 1)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			entered <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		go func() { done <- httpapi.Serve(ctx, ln, h, handler, func() { close(drained) }) }()
		const request = "GET / HTTP/1.1\r\nHost: local\r\nConnection: close\r\n\r\n"
		socket(t, ln, request)
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("no request")
		}
		second := socket(t, ln, request)
		select {
		case <-entered:
			cancel()
			t.Fatal("connection cap exceeded")
		case <-time.After(50 * time.Millisecond):
		}
		second.Close()
		cancel()
		<-drained
		if !force {
			close(release)
		}
		select {
		case err := <-done:
			if force && !errors.Is(err, context.DeadlineExceeded) || !force && err != nil {
				t.Fatalf("force %t: %v", force, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("shutdown hung")
		}
	}
}

func TestDisconnect(t *testing.T) {
	ln := listener(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan error, 1)
	done := make(chan error, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		stopped <- r.Context().Err()
	})
	go func() { done <- httpapi.Serve(ctx, ln, config.DefaultHTTP(), handler, func() {}) }()
	conn := socket(t, ln, "GET / HTTP/1.1\r\nHost: local\r\n\r\n")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request never started")
	}
	conn.Close()
	select {
	case err := <-stopped:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("disconnect did not cancel request")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
