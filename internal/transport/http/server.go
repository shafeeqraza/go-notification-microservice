package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"golang.org/x/net/netutil"

	"notification-service/internal/config"
)

// Run binds the configured address and serves until cancellation.
func Run(ctx context.Context, cfg config.Config) error {
	router := NewRouter(cfg)
	ln, err := net.Listen("tcp", cfg.HTTP.Addr)
	if err != nil {
		return errors.New("cannot bind HTTP_ADDR, check the address and port availability")
	}
	slog.Info("notification API listening", "address", ln.Addr().String(), "development", cfg.Development)
	return Serve(ctx, ln, cfg.HTTP, router, router.Drain)
}

// Serve owns the listener and drains the handler when ctx is canceled.
func Serve(ctx context.Context, ln net.Listener, h config.HTTP, handler http.Handler, drain func()) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: h.ReadHeaderTimeout,
		ReadTimeout:       h.ReadTimeout,
		WriteTimeout:      h.WriteTimeout,
		IdleTimeout:       h.IdleTimeout,
		MaxHeaderBytes:    h.MaxHeaderBytes,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(netutil.LimitListener(ln, h.MaxConnections)) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain()
		shutdown, cancel := context.WithTimeout(context.Background(), h.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
			return err
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
