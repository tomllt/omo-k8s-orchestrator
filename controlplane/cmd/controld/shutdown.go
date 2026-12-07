package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// shutdownTimeoutEnv bounds how long run waits for in-flight requests after
// the context is cancelled.
const shutdownTimeoutEnv = "SHUTDOWN_TIMEOUT"

// defaultShutdownGrace applies when SHUTDOWN_TIMEOUT is unset or unusable.
const defaultShutdownGrace = 10 * time.Second

// shutdownGrace resolves SHUTDOWN_TIMEOUT into a positive duration. A value
// that does not parse, or that is zero or negative, falls back to the default
// rather than disabling the drain.
func shutdownGrace() time.Duration {
	raw := strings.TrimSpace(os.Getenv(shutdownTimeoutEnv))
	if raw == "" {
		return defaultShutdownGrace
	}
	grace, err := time.ParseDuration(raw)
	if err != nil || grace <= 0 {
		return defaultShutdownGrace
	}
	return grace
}

// run serves router on listenAddr until ctx is cancelled, then stops
// accepting connections and waits up to shutdownGrace for in-flight requests.
// It returns nil once the drain succeeds, the grace error if the deadline
// expires, and any other serve or listener error as-is.
func run(ctx context.Context, listenAddr string, router http.Handler) error {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	graceCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace())
	defer cancel()

	// Shutdown closes the listener immediately, so new connections are
	// refused while active requests keep running.
	if err := srv.Shutdown(graceCtx); err != nil {
		// The grace period ran out: force the remaining connections closed so
		// the port is released and no request outlives the bound.
		_ = srv.Close()
		return err
	}
	return nil
}
