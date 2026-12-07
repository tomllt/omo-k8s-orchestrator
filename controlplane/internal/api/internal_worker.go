package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

type workerIdentityKey struct{}

// WorkerIdentity represents the mTLS-verified peer identity for internal endpoints (Task 42, 83, 96).
type WorkerIdentity struct {
	AttemptID string
	Fence     int64
	PodUID    string
	ProcessID string
	Role      string // "worker" or "controlplane"
}

// WithWorkerIdentity attaches a verified WorkerIdentity to ctx.
func WithWorkerIdentity(ctx context.Context, id WorkerIdentity) context.Context {
	return context.WithValue(ctx, workerIdentityKey{}, id)
}

// WorkerIdentityFrom extracts the verified WorkerIdentity from ctx.
func WorkerIdentityFrom(ctx context.Context) (WorkerIdentity, bool) {
	id, ok := ctx.Value(workerIdentityKey{}).(WorkerIdentity)
	if !ok || id.Role == "" {
		return WorkerIdentity{}, false
	}
	return id, true
}

// ObservationRequest is the payload sent by a Worker to POST /internal/attempts/{id}/observations.
type ObservationRequest struct {
	DeliveryID      string                `json:"deliveryId"`
	SubscriptionID  string                `json:"subscriptionId,omitempty"`
	SourceSeq       int64                 `json:"sourceSeq,omitempty"`
	SourceGap       *SourceGapPayload     `json:"sourceGap,omitempty"`
	Observation     events.RawObservation `json:"observation"`
}

// SourceGapPayload represents an upstream gap with known [FromSeq, ToSeq] or null bounds (Task 174).
type SourceGapPayload struct {
	FromSeq *int64 `json:"fromSeq"`
	ToSeq   *int64 `json:"toSeq"`
	Reason  string `json:"reason,omitempty"`
}

// ExecuteRequest is sent to register an execution receipt before starting Senpi (Task 96).
type ExecuteRequest struct {
	AttemptID   string `json:"attemptId"`
	PodUID      string `json:"podUid"`
	ProcessID   string `json:"processId"`
	InputDigest string `json:"inputDigest"`
}

// ExecuteReceipt is returned by POST /internal/attempts/{id}/execute.
type ExecuteReceipt struct {
	ReceiptID        string `json:"receiptId"`
	DurableSessionID string `json:"durableSessionId"`
	AttemptID        string `json:"attemptId"`
	PodUID           string `json:"podUid"`
	ProcessID        string `json:"processId"`
	InputDigest      string `json:"inputDigest"`
	Started          bool   `json:"started"`
}

// SessionLauncher is invoked strictly AFTER the unique receipt is registered (Task 96).
type SessionLauncher func(ctx context.Context, receipt ExecuteReceipt) error

// InternalHandler serves mTLS-authenticated Worker internal endpoints (Tasks 42, 83, 85, 96, 174).
type InternalHandler struct {
	db       *sql.DB
	broker   *events.Broker
	launcher SessionLauncher

	mu        sync.Mutex
	receipts  map[string]int64          // attemptID|deliveryId -> committed event cursor
	execRegs  map[string]ExecuteReceipt // attemptID -> registered receipt
}

// NewInternalHandler creates an InternalHandler backed by db and broker.
func NewInternalHandler(db *sql.DB, broker *events.Broker, launcher SessionLauncher) *InternalHandler {
	return &InternalHandler{
		db:       db,
		broker:   broker,
		launcher: launcher,
		receipts: make(map[string]int64),
		execRegs: make(map[string]ExecuteReceipt),
	}
}

// LookupExecuteReceipt returns the registered receipt for an attempt (for verification hooks).
func (h *InternalHandler) LookupExecuteReceipt(attemptID string) (ExecuteReceipt, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.execRegs[attemptID]
	return r, ok
}

func (h *InternalHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := WorkerIdentityFrom(r.Context())
	if !ok {
		writeError(w, contract.CodeUnauthenticated, "an anonymous internal call must be rejected", nil)
		return
	}
	if id.Role != "worker" && id.Role != "controlplane" {
		writeError(w, contract.CodeForbidden, "invalid internal caller role", nil)
		return
	}

	if r.URL.Path == "/internal/readyz" && r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "role": id.Role})
		return
	}

	const prefix = "/internal/attempts/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		writeError(w, contract.CodeNotFound, "unknown internal route", nil)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		writeError(w, contract.CodeNotFound, "unknown internal attempt route", nil)
		return
	}
	attemptID, action := parts[0], parts[1]

	if id.Role == "worker" && id.AttemptID != attemptID {
		writeError(w, contract.CodeForbidden, "cross-attempt worker identity rejected", nil)
		return
	}

	switch {
	case action == "observations" && r.Method == http.MethodPost:
		h.handleObservation(w, r, id, attemptID)
	case action == "execute" && r.Method == http.MethodPost:
		h.handleExecute(w, r, id, attemptID)
	default:
		writeError(w, contract.CodeNotFound, "unknown internal attempt action", nil)
	}
}

func (h *InternalHandler) handleObservation(w http.ResponseWriter, r *http.Request, _ WorkerIdentity, attemptID string) {
	var req ObservationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, contract.CodeInvalidRequest, "invalid observation payload", nil)
		return
	}
	if strings.TrimSpace(req.DeliveryID) == "" {
		writeError(w, contract.CodeInvalidRequest, "deliveryId is required", nil)
		return
	}

	// Look up task_id for attemptID.
	var taskID string
	if err := h.db.QueryRowContext(r.Context(), `SELECT task_id FROM attempts WHERE id = ?`, attemptID).Scan(&taskID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeNotFound, "attempt not found", nil)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	dedupeKey := attemptID + "|" + req.DeliveryID
	h.mu.Lock()
	if cursor, exists := h.receipts[dedupeKey]; exists {
		h.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"acked":      true,
			"deduped":    true,
			"deliveryId": req.DeliveryID,
			"cursor":     cursor,
		})
		return
	}
	h.mu.Unlock()

	var ev contract.TaskEvent
	if req.SourceGap != nil {
		attCopy := attemptID
		gapPayload := map[string]any{
			"fromSeq": req.SourceGap.FromSeq,
			"toSeq":   req.SourceGap.ToSeq,
		}
		if req.SubscriptionID != "" {
			gapPayload["subscriptionId"] = req.SubscriptionID
		}
		if req.SourceGap.Reason != "" {
			gapPayload["reason"] = events.RedactText(req.SourceGap.Reason)
		}
		ev = contract.TaskEvent{
			TaskID:    taskID,
			AttemptID: &attCopy,
			Type:      contract.EventSourceGap,
			Payload:   gapPayload,
		}
	} else {
		raw := req.Observation
		raw.TaskID = taskID
		raw.AttemptID = attemptID
		ev = events.SanitizeObservation(raw)
		if req.SubscriptionID != "" {
			ev.Payload["subscriptionId"] = req.SubscriptionID
		}
		if req.SourceSeq > 0 {
			ev.Payload["sourceSeq"] = req.SourceSeq
		}
		ev.Payload["deliveryId"] = req.DeliveryID
	}

	// Single transaction: persist sanitized event and receipt atomically before ACK.
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer tx.Rollback()

	persisted, err := events.Append(r.Context(), tx, ev)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("append sanitized event: %v", err)})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	h.mu.Lock()
	h.receipts[dedupeKey] = persisted.Cursor
	h.mu.Unlock()
	if h.broker != nil {
		h.broker.Notify(taskID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"acked":      true,
		"deduped":    false,
		"deliveryId": req.DeliveryID,
		"cursor":     persisted.Cursor,
	})
}

func (h *InternalHandler) handleExecute(w http.ResponseWriter, r *http.Request, id WorkerIdentity, attemptID string) {
	var req ExecuteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, contract.CodeInvalidRequest, "invalid execute request", nil)
		return
	}
	if req.ProcessID == "" || req.PodUID == "" || req.InputDigest == "" {
		writeError(w, contract.CodeInvalidRequest, "processId, podUid, and inputDigest are required", nil)
		return
	}
	if id.PodUID != "" && id.PodUID != req.PodUID {
		writeError(w, contract.CodeForbidden, "podUid mismatch with mTLS identity", nil)
		return
	}

	h.mu.Lock()
	if existing, ok := h.execRegs[attemptID]; ok {
		h.mu.Unlock()
		if existing.ProcessID == req.ProcessID && existing.PodUID == req.PodUID && existing.InputDigest == req.InputDigest {
			writeJSON(w, http.StatusOK, existing)
			return
		}
		writeError(w, contract.CodeStateConflict, "different process or podUid cannot start an alternate execution", nil)
		return
	}

	sum := sha256.Sum256([]byte(attemptID + ":" + req.PodUID + ":" + req.ProcessID + ":" + req.InputDigest))
	receipt := ExecuteReceipt{
		ReceiptID:        "rcpt_" + hex.EncodeToString(sum[:8]),
		DurableSessionID: "sess_" + hex.EncodeToString(sum[8:16]),
		AttemptID:        attemptID,
		PodUID:           req.PodUID,
		ProcessID:        req.ProcessID,
		InputDigest:      req.InputDigest,
		Started:          false,
	}

	// Register receipt BEFORE launching session (Task 96).
	if _, err := h.db.ExecContext(r.Context(), `UPDATE attempts SET durable_session_id = ? WHERE id = ?`, receipt.DurableSessionID, attemptID); err != nil {
		h.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	h.execRegs[attemptID] = receipt
	h.mu.Unlock()

	if h.launcher != nil {
		if err := h.launcher(r.Context(), receipt); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}

	h.mu.Lock()
	receipt.Started = true
	h.execRegs[attemptID] = receipt
	h.mu.Unlock()

	writeJSON(w, http.StatusOK, receipt)
}

// ErrOutboxFull is returned when the worker-side bounded observation outbox hits capacity (Task 84).
var ErrOutboxFull = errors.New("api: observation outbox full (backpressure)")

// ErrPermanentRejection is returned when the control plane returns a non-retryable 4xx response (Task 84).
var ErrPermanentRejection = errors.New("api: observation permanently rejected (4xx)")

// ObservationOutbox is a bounded, worker-side pending queue with retry, backpressure,
// permanent 4xx rejection, and retention across control-plane downtime (Task 84).
type ObservationOutbox struct {
	mu       sync.Mutex
	capacity int
	pending  []ObservationRequest
	rejected []ObservationRequest
}

// NewObservationOutbox creates a bounded pending queue of size capacity.
func NewObservationOutbox(capacity int) *ObservationOutbox {
	if capacity <= 0 {
		capacity = 16
	}
	return &ObservationOutbox{capacity: capacity}
}

// Enqueue appends an observation or returns ErrOutboxFull when at capacity.
func (o *ObservationOutbox) Enqueue(req ObservationRequest) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.pending) >= o.capacity {
		return ErrOutboxFull
	}
	o.pending = append(o.pending, req)
	return nil
}

// PendingLen returns the number of unacknowledged observations still retained.
func (o *ObservationOutbox) PendingLen() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.pending)
}

// RejectedLen returns the number of permanently rejected (4xx) observations.
func (o *ObservationOutbox) RejectedLen() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.rejected)
}

// FlushOnce attempts to deliver pending observations in FIFO order to endpointURL.
// - 2xx: removes item from pending.
// - 4xx: removes item from pending, records in rejected, returns ErrPermanentRejection.
// - 5xx / transport error: retains item in pending for retry and returns the error.
func (o *ObservationOutbox) FlushOnce(ctx context.Context, client *http.Client, endpointURL string) error {
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	for {
		o.mu.Lock()
		if len(o.pending) == 0 {
			o.mu.Unlock()
			return nil
		}
		item := o.pending[0]
		o.mu.Unlock()

		body, err := json.Marshal(item)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			// Retain unacknowledged observation during downtime.
			return err
		}
		_ = resp.Body.Close()

		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			o.mu.Lock()
			if len(o.pending) > 0 && o.pending[0].DeliveryID == item.DeliveryID {
				o.pending = o.pending[1:]
			}
			o.mu.Unlock()
		case resp.StatusCode >= 400 && resp.StatusCode < 500:
			o.mu.Lock()
			if len(o.pending) > 0 && o.pending[0].DeliveryID == item.DeliveryID {
				o.pending = o.pending[1:]
				o.rejected = append(o.rejected, item)
			}
			o.mu.Unlock()
			return fmt.Errorf("%w: status=%d deliveryId=%s", ErrPermanentRejection, resp.StatusCode, item.DeliveryID)
		default:
			// 5xx: retain for retry.
			return fmt.Errorf("retryable status %d", resp.StatusCode)
		}
	}
}
