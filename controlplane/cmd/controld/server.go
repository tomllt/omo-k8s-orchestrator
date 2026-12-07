package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/admission"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/sse"
)

// scannerInterval is the period of the expiry scanners: needs_classification
// tasks are reaped after expiryWindow, queue / start / run deadlines each
// have their own deadline column and only need the periodic sweep.
const (
	scannerInterval = 30 * time.Second
	expiryWindow    = 30 * time.Minute
)

// retentionInterval is the period of the retention loop; retention keeps
// task_events and artifacts for retentionWindow before pruning.
const (
	retentionInterval = time.Hour
	retentionWindow   = 24 * time.Hour
)

// errNoDatabase is the startup gate for a config with no database handle:
// the product API, the SSE stream and the internal worker endpoints all read
// through the same *sql.DB, so there is nothing meaningful to serve.
var errNoDatabase = errors.New("startConfig has no database handle; the control plane cannot serve the product API")

// schemaPresent reports whether the tasks table already exists, so a second
// start with AUTO_MIGRATE=1 does not replay a non-idempotent DDL script. The
// probe is driver-specific because the catalog table names differ.
func schemaPresent(ctx context.Context, db *sql.DB, driver string) (bool, error) {
	var count int
	var err error
	switch driver {
	case "postgres":
		err = db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'tasks'`,
		).Scan(&count)
	default:
		err = db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'tasks'`,
		).Scan(&count)
	}
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// applyMigrations applies the configured DDL to the database by reading the
// file and Exec-ing its script. The script is not idempotent, so an existing
// schema is left untouched and only logged; startConfigFromEnv only names a
// file for a sqlite database, where the sqlite driver accepts a
// multi-statement script in one Exec.
func applyMigrations(cfg *startConfig) error {
	if cfg.migrationsFile == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	present, err := schemaPresent(ctx, cfg.db, cfg.driver)
	if err != nil {
		return err
	}
	if present {
		slog.Info("auto-migration skipped: schema already present", "file", cfg.migrationsFile)
		return nil
	}
	script, err := os.ReadFile(cfg.migrationsFile)
	if err != nil {
		return err
	}
	if _, err := cfg.db.ExecContext(ctx, string(script)); err != nil {
		return err
	}
	slog.Info("auto-migration applied", "file", cfg.migrationsFile)
	return nil
}

// newControlPlane wires the served control plane: the auth service wrapping
// the product API and the SSE stream, the internal worker endpoints mounted
// outside auth, and the background expiry and retention loops. It returns the
// outer handler plus stop, which cancels the loops' context and waits for
// them so a drained process leaves no scanner behind.
func newControlPlane(cfg *startConfig) (http.Handler, func(), error) {
	if cfg.db == nil {
		return nil, nil, errNoDatabase
	}
	if err := applyMigrations(cfg); err != nil {
		return nil, nil, err
	}

	broker := events.NewBroker()
	pods, err := newPodClient()
	if err != nil {
		return nil, nil, err
	}
	store := newObjectStore()
	dispatcher := dispatch.NewDispatcher(cfg.db, broker, pods)
	authSvc := authz.NewService(cfg.db, authz.Config{})
	apiSrv := api.NewServer(cfg.db, broker, api.ServerOptions{
		ObjectStore:  store,
		DispatchTask: dispatchTaskFromStorage(dispatcher),
		CancelDispatcher: func(ctx context.Context, taskID, attemptID, commandID string) error {
			return dispatcher.RevokeQueuedDispatch(ctx, taskID, attemptID)
		},
	})
	internal := api.NewInternalHandler(cfg.db, broker, nil)
	stream := sse.NewHandler(cfg.db, broker, sse.Config{})

	// The business mux owns the product surface: the SSE stream is registered
	// before the catch-all API server because ServeMux picks the more
	// specific pattern either way, and the ordering keeps the stream mount
	// visible where it is wired.
	business := http.NewServeMux()
	business.Handle("/api/v1/tasks/{id}/stream", stream)
	business.Handle("/", apiSrv)

	// The auth service wraps the whole business mux, so login and refresh stay
	// open while every other route (including the SSE stream) requires a
	// Bearer token. callerMiddleware sits between them and turns the verified
	// actor into the api.Caller the product handlers authorize on; a route
	// auth left anonymous carries no actor and passes through. The internal
	// worker endpoints are mounted outside user auth on the outer mux: they
	// authenticate with the worker token and attempt binding, not with a
	// user session.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", readyHandler(cfg.ping))
	mux.Handle("/internal/", workerIdentityMiddleware(cfg.workerToken, internal))
	mux.Handle("/", authSvc.ServeAuthMux(callerMiddleware(cfg.db, business)))

	stop := startBackgroundLoops(cfg.db)
	return mux, stop, nil
}

// dispatchTaskFromStorage is the ServerOptions.DispatchTask hook: the launch
// is rebuilt from persisted state alone so the same task cannot gain a second
// initial attempt, and the launch error is returned for the handler to log.
func dispatchTaskFromStorage(dispatcher *dispatch.Dispatcher) func(ctx context.Context, taskID string) error {
	return func(ctx context.Context, taskID string) error {
		_, _, err := dispatcher.RedispatchFromStorage(ctx, taskID)
		return err
	}
}

// startBackgroundLoops runs the expiry scanners every 30s and the retention
// cleaner every hour on a child context. Each loop logs its own errors with
// slog and keeps running: a failed pass is a transient database condition,
// not a reason to stop sweeping. The returned func cancels the context and
// waits for every goroutine.
func startBackgroundLoops(db *sql.DB) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 2)

	looper := func(name string, interval time.Duration, run func(context.Context) error) {
		defer func() { done <- struct{}{} }()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := run(ctx); err != nil {
					slog.Error("background loop failed; continuing", "loop", name, "err", err)
				}
			}
		}
	}

	go looper("expiry", scannerInterval, func(ctx context.Context) error {
		now := time.Now().UTC()
		if _, err := admission.ExpireClassifications(ctx, db, now.Add(-expiryWindow)); err != nil {
			return err
		}
		if _, err := admission.ExpireQueuedTasks(ctx, db, now); err != nil {
			return err
		}
		if _, err := admission.ExpireStartDeadlines(ctx, db, now); err != nil {
			return err
		}
		_, err := admission.ExpireRunDeadlines(ctx, db, now)
		return err
	})

	go looper("retention", retentionInterval, func(ctx context.Context) error {
		_, err := events.NewRetentionCleaner(db, nil).RunOnce(ctx, time.Now().UTC().Add(-retentionWindow))
		return err
	})

	return func() {
		cancel()
		<-done
		<-done
	}
}
