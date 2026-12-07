package main

import (
	"context"
	"net/http"
	"time"
)

// readyTimeout bounds a readiness ping so a wedged database cannot hold the
// probe open.
const readyTimeout = 2 * time.Second

// readyHandler answers GET /readyz: 200 only when the database answers a ping
// within readyTimeout, 503 otherwise. The failure body is a fixed string so a
// driver error (which may name the DSN) never reaches the client.
func readyHandler(ping pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()

		status, body := http.StatusOK, "ready"
		if ping == nil || ping(ctx) != nil {
			status, body = http.StatusServiceUnavailable, "not ready"
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// readinessPing resolves DATABASE_URL into the /readyz dependency. The startup
// gate rejects a missing DATABASE_URL before this runs; an unsupported URL is
// still not a startup failure, so /healthz stays live and /readyz reports 503
// until the database is configured.
func readinessPing(dsn string) pinger {
	db, err := openDatabase(dsn)
	if err != nil {
		return func(context.Context) error { return err }
	}
	return db.ping
}
