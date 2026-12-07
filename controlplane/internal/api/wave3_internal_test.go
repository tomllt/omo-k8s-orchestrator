package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func seedInternalDB(t *testing.T, taskID, attemptID string) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_int', 'Int', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES (?, 'prj_int', 'running', 'tpl1', 'v1', 'h1')`, taskID)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES (?, ?, 1, 'active')`, attemptID, taskID)
	return db
}

// Task 42: shared v3 fixture exists & validates; internal /readyz and observations enforce mTLS identity.
func TestWorkerInboundIdentity(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "..", "testdata", "template-v3.json")
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read template-v3.json: %v", err)
	}
	var tpl map[string]any
	if err := json.Unmarshal(raw, &tpl); err != nil {
		t.Fatalf("parse template-v3.json: %v", err)
	}
	if tpl["schemaVersion"] != "v3" {
		t.Fatalf("schemaVersion=%v, want v3", tpl["schemaVersion"])
	}

	db := seedInternalDB(t, "tsk_42", "att_42")
	h := api.NewInternalHandler(db.Handle, events.NewBroker(), nil)

	// Anonymous call -> 401.
	req := httptest.NewRequest(http.MethodGet, "/internal/readyz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an anonymous internal call must be rejected with 401, got %d", rec.Code)
	}

	// Wrong role -> 403.
	reqWrong := httptest.NewRequest(http.MethodGet, "/internal/readyz", nil)
	reqWrong = reqWrong.WithContext(api.WithWorkerIdentity(reqWrong.Context(), api.WorkerIdentity{Role: "guest"}))
	recWrong := httptest.NewRecorder()
	h.ServeHTTP(recWrong, reqWrong)
	if recWrong.Code != http.StatusForbidden {
		t.Fatalf("wrong role must be rejected with 403, got %d", recWrong.Code)
	}

	// Valid mTLS worker role -> 200.
	reqOK := httptest.NewRequest(http.MethodGet, "/internal/readyz", nil)
	reqOK = reqOK.WithContext(api.WithWorkerIdentity(reqOK.Context(), api.WorkerIdentity{AttemptID: "att_42", Role: "worker"}))
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("valid worker identity /internal/readyz got %d, want 200", recOK.Code)
	}
}

// Task 83: mTLS worker observation dedupes by deliveryId, sanitizes before commit, and rejects cross-attempt.
func TestObservationReceiptAndSanitize(t *testing.T) {
	db := seedInternalDB(t, "tsk_83", "att_83")
	h := api.NewInternalHandler(db.Handle, events.NewBroker(), nil)

	payload, _ := json.Marshal(api.ObservationRequest{
		DeliveryID: "dlv_1",
		Observation: events.RawObservation{
			Phase:     "test",
			Tool:      "go_test",
			Summary:   "pass with secret sk-LEAKED99999999",
			Reasoning: "PRIVATE_THOUGHT_83",
		},
	})

	// Cross-attempt identity -> 403 with zero DB writes.
	reqCross := httptest.NewRequest(http.MethodPost, "/internal/attempts/att_83/observations", bytes.NewReader(payload))
	reqCross = reqCross.WithContext(api.WithWorkerIdentity(reqCross.Context(), api.WorkerIdentity{AttemptID: "att_other", Role: "worker"}))
	recCross := httptest.NewRecorder()
	h.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("cross-attempt identity got %d, want 403", recCross.Code)
	}

	postValid := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/internal/attempts/att_83/observations", bytes.NewReader(payload))
		req = req.WithContext(api.WithWorkerIdentity(req.Context(), api.WorkerIdentity{AttemptID: "att_83", Role: "worker"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec1 := postValid()
	if rec1.Code != http.StatusOK {
		t.Fatalf("first delivery got %d: %s", rec1.Code, rec1.Body.String())
	}

	rec2 := postValid()
	if rec2.Code != http.StatusOK {
		t.Fatalf("duplicate delivery got %d: %s", rec2.Code, rec2.Body.String())
	}

	var count int
	var savedPayload string
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_83'`).Scan(&count); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 deduplicated event, got %d", count)
	}
	_ = db.Handle.QueryRow(`SELECT payload FROM task_events WHERE task_id = 'tsk_83' LIMIT 1`).Scan(&savedPayload)
	if strings.Contains(savedPayload, "sk-LEAKED99999999") || strings.Contains(savedPayload, "PRIVATE_THOUGHT_83") {
		t.Fatalf("sanitization failed before DB commit: %s", savedPayload)
	}
}

// Task 84: bounded outbox retains unacked items across downtime, retries, applies backpressure, and rejects 4xx permanently.
func TestObservationRetryAndBackpressure(t *testing.T) {
	outbox := api.NewObservationOutbox(2)
	if err := outbox.Enqueue(api.ObservationRequest{DeliveryID: "d1"}); err != nil {
		t.Fatalf("enqueue d1: %v", err)
	}
	if err := outbox.Enqueue(api.ObservationRequest{DeliveryID: "d2"}); err != nil {
		t.Fatalf("enqueue d2: %v", err)
	}
	if err := outbox.Enqueue(api.ObservationRequest{DeliveryID: "d3"}); !errors.Is(err, api.ErrOutboxFull) {
		t.Fatalf("expected ErrOutboxFull backpressure, got %v", err)
	}

	var mode atomic.Int32 // 0 = 503 downtime, 1 = 200 ok, 2 = 400 permanent reject
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 1:
			w.WriteHeader(http.StatusOK)
		case 2:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	if err := outbox.FlushOnce(context.Background(), srv.Client(), srv.URL); err == nil {
		t.Fatal("expected error during 503 downtime")
	}
	if outbox.PendingLen() != 2 {
		t.Fatalf("an unacknowledged observation must be retained; pending=%d want 2", outbox.PendingLen())
	}

	mode.Store(1)
	if err := outbox.FlushOnce(context.Background(), srv.Client(), srv.URL); err != nil {
		t.Fatalf("flush after recovery: %v", err)
	}
	if outbox.PendingLen() != 0 {
		t.Fatalf("pending=%d want 0 after recovery", outbox.PendingLen())
	}

	_ = outbox.Enqueue(api.ObservationRequest{DeliveryID: "d_bad"})
	mode.Store(2)
	if err := outbox.FlushOnce(context.Background(), srv.Client(), srv.URL); !errors.Is(err, api.ErrPermanentRejection) {
		t.Fatalf("expected ErrPermanentRejection on 400, got %v", err)
	}
	if outbox.PendingLen() != 0 || outbox.RejectedLen() != 1 {
		t.Fatalf("pending=%d rejected=%d, want 0 and 1", outbox.PendingLen(), outbox.RejectedLen())
	}
}

// Task 85: reused sourceSeq across distinct subscriptionIds allocates distinct cursors without collision.
func TestSubscriptionSeqReuse(t *testing.T) {
	db := seedInternalDB(t, "tsk_85", "att_85")
	h := api.NewInternalHandler(db.Handle, events.NewBroker(), nil)

	send := func(dlv, sub string, seq int64) int64 {
		b, _ := json.Marshal(api.ObservationRequest{
			DeliveryID:     dlv,
			SubscriptionID: sub,
			SourceSeq:      seq,
			Observation:    events.RawObservation{Phase: "run", Summary: sub},
		})
		req := httptest.NewRequest(http.MethodPost, "/internal/attempts/att_85/observations", bytes.NewReader(b))
		req = req.WithContext(api.WithWorkerIdentity(req.Context(), api.WorkerIdentity{AttemptID: "att_85", Role: "worker"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("send %s/%d failed: %d %s", sub, seq, rec.Code, rec.Body.String())
		}
		var out struct {
			Cursor int64 `json:"cursor"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Cursor
	}

	c1 := send("dlv_sub1_1", "sub-1", 1)
	c2 := send("dlv_sub2_1", "sub-2", 1)
	if c1 == c2 || c1 != 1 || c2 != 2 {
		t.Fatalf("a reused sourceSeq on a new subscription must not collide: c1=%d c2=%d", c1, c2)
	}
}

// Task 174: source_gap with known bounds and null bounds are both persisted and replayable.
func TestSourceGapBounds(t *testing.T) {
	db := seedInternalDB(t, "tsk_174", "att_174")
	h := api.NewInternalHandler(db.Handle, events.NewBroker(), nil)

	from, to := int64(10), int64(15)
	cases := []api.ObservationRequest{
		{
			DeliveryID:     "gap_known",
			SubscriptionID: "sub-a",
			SourceGap:      &api.SourceGapPayload{FromSeq: &from, ToSeq: &to, Reason: "buffer_overflow"},
		},
		{
			DeliveryID:     "gap_unknown",
			SubscriptionID: "sub-b",
			SourceGap:      &api.SourceGapPayload{FromSeq: nil, ToSeq: nil, Reason: "upstream_reset"},
		},
	}

	for _, tc := range cases {
		b, _ := json.Marshal(tc)
		req := httptest.NewRequest(http.MethodPost, "/internal/attempts/att_174/observations", bytes.NewReader(b))
		req = req.WithContext(api.WithWorkerIdentity(req.Context(), api.WorkerIdentity{AttemptID: "att_174", Role: "worker"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("post %s failed: %d %s", tc.DeliveryID, rec.Code, rec.Body.String())
		}
	}

	replayed, err := events.Replay(context.Background(), db.Handle, "tsk_174", 0, 10)
	if err != nil {
		t.Fatalf("replay source_gap events: %v", err)
	}
	if len(replayed) != 2 {
		t.Fatalf("a source gap with an unknown bound must still be replayable; got %d events", len(replayed))
	}
	if replayed[1].Payload["fromSeq"] != nil || replayed[1].Payload["toSeq"] != nil {
		t.Fatalf("expected null bounds on unknown gap, got %+v", replayed[1].Payload)
	}
}

// Task 96: execute receipt is registered BEFORE session starts; same process/binding/input replays same receipt; different process/UID rejected.
func TestExecuteReceiptBeforeLaunch(t *testing.T) {
	db := seedInternalDB(t, "tsk_96", "att_96")

	var registeredBeforeLaunch bool
	var launchCount int
	var h *api.InternalHandler
	h = api.NewInternalHandler(db.Handle, events.NewBroker(), func(_ context.Context, rcpt api.ExecuteReceipt) error {
		launchCount++
		if existing, ok := h.LookupExecuteReceipt("att_96"); ok && existing.ReceiptID == rcpt.ReceiptID {
			registeredBeforeLaunch = true
		}
		return nil
	})

	postExec := func(proc, uid, digest string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(api.ExecuteRequest{
			AttemptID:   "att_96",
			PodUID:      uid,
			ProcessID:   proc,
			InputDigest: digest,
		})
		req := httptest.NewRequest(http.MethodPost, "/internal/attempts/att_96/execute", bytes.NewReader(b))
		req = req.WithContext(api.WithWorkerIdentity(req.Context(), api.WorkerIdentity{AttemptID: "att_96", PodUID: uid, Role: "worker"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec1 := postExec("proc-1", "uid-1", "sha256:abc")
	if rec1.Code != http.StatusOK {
		t.Fatalf("first execute got %d: %s", rec1.Code, rec1.Body.String())
	}
	if !registeredBeforeLaunch {
		t.Fatal("the receipt must be registered before the session starts")
	}

	rec2 := postExec("proc-1", "uid-1", "sha256:abc")
	if rec2.Code != http.StatusOK {
		t.Fatalf("replay execute got %d: %s", rec2.Code, rec2.Body.String())
	}
	var r1, r2 api.ExecuteReceipt
	_ = json.Unmarshal(rec1.Body.Bytes(), &r1)
	_ = json.Unmarshal(rec2.Body.Bytes(), &r2)
	if r1.ReceiptID != r2.ReceiptID || launchCount != 1 {
		t.Fatalf("replay must return same receipt with 1 launch: r1=%s r2=%s launches=%d", r1.ReceiptID, r2.ReceiptID, launchCount)
	}

	rec3 := postExec("proc-2", "uid-1", "sha256:abc")
	if rec3.Code != http.StatusConflict {
		t.Fatalf("different process must be rejected with 409, got %d", rec3.Code)
	}
	if launchCount != 1 {
		t.Fatalf("expected launchCount=1, got %d", launchCount)
	}
}
