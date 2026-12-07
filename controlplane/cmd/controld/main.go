// Command controld is the control-plane server. This unit owns only the
// process skeleton and the liveness probe: a logger configured from the
// environment, an HTTP router, and a runnable main.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

const defaultPort = "8080"

func main() {
	logger := newLogger(os.Getenv("LOG_LEVEL"))

	// A missing DATABASE_URL is a deployment mistake, not a transient outage:
	// refuse to start rather than serve a permanently unready process.
	cfg, err := startConfigFromEnv()
	if err != nil {
		logger.Error("invalid startup configuration", "err", err)
		os.Exit(1)
	}

	// SIGTERM is what Kubernetes sends on pod eviction; SIGINT covers the
	// local Ctrl-C path. Both cancel ctx and hand off to the drain in run.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// The product surface is wired in newControlPlane; the process skeleton
	// here only owns the listener and the signal handoff. stop waits for the
	// background loops and closeFn releases the database handle once the
	// drain in run has finished.
	handler, stopLoops, err := newControlPlane(cfg)
	if err != nil {
		logger.Error("cannot start control plane", "err", err)
		os.Exit(1)
	}
	defer stopLoops()
	defer cfg.closeFn()

	logger.Info("control plane listening", "addr", cfg.addr)

	if err := run(ctx, cfg.addr, handler); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// The signal asked the process to stop; requests that outlived the
			// grace period were force-closed, and a clean exit is still owed.
			logger.Warn("shutdown grace expired; remaining connections closed", "grace", shutdownGrace().String())
			return
		}
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}

	logger.Info("control plane stopped")
}

// newRouter builds the control-plane HTTP surface. Keeping it separate from
// main lets tests exercise the real handler over httptest. The readiness
// dependency is injected so the router owns no database handle of its own.
func newRouter(ping pinger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", readyHandler(ping))
	return mux
}

// newLogger returns a JSON slog logger at the level named by LOG_LEVEL
// (debug, info, warn, error). An unknown or empty value falls back to info.
func newLogger(level string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: parseLevel(level)}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

func parseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
