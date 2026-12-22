package httpapi

import (
	"context"
	"crypto/tls"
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
	tc, err := serverTLS(cfg.TLS)
	if err != nil {
		ln.Close()
		return err
	}

	slog.Info("notification API listening", "address", ln.Addr().String(), "development", cfg.Development)
	return serve(ctx, ln, cfg.HTTP, router, router.Drain, tc)
}

// Serve owns the listener and drains the handler when ctx is canceled.
func Serve(ctx context.Context, ln net.Listener, h config.HTTP, handler http.Handler, drain func()) error {
	return serve(ctx, ln, h, handler, drain, nil)
}

func serve(ctx context.Context, ln net.Listener, h config.HTTP, handler http.Handler, drain func(), tc *tls.Config) error {
	// Apply the connection cap before TLS so net/http sees *tls.Conn and sets Request.TLS.
	ln = netutil.LimitListener(ln, h.MaxConnections)
	if tc != nil {
		ln = tls.NewListener(ln, tc)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: h.ReadHeaderTimeout,
		ReadTimeout:       h.ReadTimeout,
		WriteTimeout:      h.WriteTimeout,
		IdleTimeout:       h.IdleTimeout,
		MaxHeaderBytes:    h.MaxHeaderBytes,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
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
