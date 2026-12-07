// Package sse implements the task event Server-Sent Events stream with
// subscribe-before-replay ordering, single-sender delivery, bounded catch-up
// for lost wakeups, and retention_reset/source_gap replay semantics.
package sse

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

const (
	defaultCatchUpInterval   = 2 * time.Second
	defaultHeartbeatInterval = 15 * time.Second
	defaultBatchSize         = 100
)

// Config tunes SSE stream intervals and test hooks.
type Config struct {
	CatchUpInterval   time.Duration
	HeartbeatInterval time.Duration
	BatchSize         int
	// AfterSnapshotHook is an optional test hook invoked once right after
	// subscribing and delivering the initial DB snapshot, before entering the
	// live wakeup loop (used to deterministically exercise handoff races).
	AfterSnapshotHook func()
}

// Handler serves GET /api/v1/tasks/{id}/stream.
type Handler struct {
	db     *sql.DB
	broker *events.Broker
	cfg    Config
}

// NewHandler constructs a task SSE stream handler.
func NewHandler(db *sql.DB, broker *events.Broker, cfg Config) *Handler {
	if cfg.CatchUpInterval <= 0 {
		cfg.CatchUpInterval = defaultCatchUpInterval
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = defaultHeartbeatInterval
	}
	if cfg.BatchSize <= 0 || cfg.BatchSize > events.MaxReplayLimit {
		cfg.BatchSize = defaultBatchSize
	}
	return &Handler{
		db:     db,
		broker: broker,
		cfg:    cfg,
	}
}

func extractTaskID(path string) (string, bool) {
	const prefix = "/api/v1/tasks/"
	const suffix = "/stream"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

func parseLastEventID(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if raw == "" {
		raw = strings.TrimSpace(r.URL.Query().Get("after"))
	}
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("invalid Last-Event-ID %q", raw)
	}
	return v, nil
}

// ServeHTTP handles GET /api/v1/tasks/{id}/stream.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	taskID, ok := extractTaskID(r.URL.Path)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	lastSent, err := parseLastEventID(r)
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	// Step 1: Subscribe BEFORE reading watermark or any snapshot rows so no
	// post-snapshot commit can ever be missed across the handoff boundary.
	sub, unsub := h.broker.Subscribe(taskID)
	defer unsub()

	ctx := r.Context()
	wm, err := events.ReadWatermark(ctx, h.db, taskID)
	if errors.Is(err, events.ErrTaskNotFound) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Step 2: Set SSE headers (no Connection header; Cache-Control: no-cache).
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Del("Connection")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Step 3: If client cursor is below retention_pruned_through, emit a
	// retention_reset frame FIRST before replaying retained events.
	if wm.RetentionPrunedThrough > 0 && lastSent < wm.RetentionPrunedThrough {
		resetEv := contract.TaskEvent{
			V:      contract.EnvelopeVersion,
			TaskID: taskID,
			Cursor: wm.RetentionPrunedThrough,
			Type:   contract.EventRetentionReset,
			At:     time.Now().UTC().Format(time.RFC3339Nano),
			Payload: map[string]any{
				"through_cursor": wm.RetentionPrunedThrough,
			},
		}
		if err := writeEventFrame(w, flusher, resetEv); err != nil {
			return
		}
	}

	// Step 4: Single sender loop draining DB rows strictly in cursor order.
	drain := func() error {
		for {
			batch, err := events.Replay(ctx, h.db, taskID, lastSent, h.cfg.BatchSize)
			if err != nil {
				return err
			}
			for _, ev := range batch {
				if err := writeEventFrame(w, flusher, ev); err != nil {
					return err
				}
				lastSent = ev.Cursor
			}
			if len(batch) < h.cfg.BatchSize {
				return nil
			}
		}
	}

	if err := drain(); err != nil {
		return
	}
	if h.cfg.AfterSnapshotHook != nil {
		h.cfg.AfterSnapshotHook()
	}

	catchUp := time.NewTicker(h.cfg.CatchUpInterval)
	defer catchUp.Stop()
	heartbeat := time.NewTicker(h.cfg.HeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-sub:
			if err := drain(); err != nil {
				return
			}
		case <-catchUp.C:
			if err := drain(); err != nil {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeEventFrame(w http.ResponseWriter, flusher http.Flusher, ev contract.TaskEvent) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Cursor, ev.Type, raw); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
