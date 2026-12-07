package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// H5: two submits sharing an Idempotency-Key can both pass the handler's
// pre-check, and the loser's INSERT then hits UNIQUE(project_id, idempotency_key).
// That loser must answer with the same replay the serial path gives (or 409 when
// the payload differs), never 400 invalid_request.
//
// The race is simulated deterministically inside the window the handler really
// has: the pre-check runs before BaseCommitResolver, the INSERT after it. A
// resolver that writes the competing row, or that holds both requests until each
// has passed its pre-check, lands the competing INSERT in exactly that window.

// submitFingerprintFields mirrors the leading fields of the handler's submit
// request with identical tags and order, so CanonicalFingerprint yields the hash
// the handler computes for the same JSON body: the omitted trailing fields are
// empty and omitempty, so they contribute no bytes.
type submitFingerprintFields struct {
	RepoURL         string `json:"repoUrl"`
	BaseCommit      string `json:"baseCommit,omitempty"`
	Category        string `json:"category,omitempty"`
	Description     string `json:"description"`
	ResourceProfile string `json:"resourceProfile,omitempty"`
}

// newSubmitRacePlatform builds the API on a fresh database. resolverFor receives
// that database so a resolver hook can write to it inside the handler's race window.
func newSubmitRacePlatform(t *testing.T, resolverFor func(db *testdb.DB) api.BaseCommitResolver) (*testdb.DB, *api.Server) {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		MaxActiveProjects:  2,
		BaseCommitResolver: resolverFor(db),
	})
	return db, srv
}

func h5Body(description, category string) map[string]any {
	return map[string]any{"repoUrl": "https://git.example.test/repo.git", "category": category, "description": description}
}

func h5Fingerprint(t *testing.T, body map[string]any) string {
	t.Helper()
	fp, err := api.CanonicalFingerprint(submitFingerprintFields{
		RepoURL:     body["repoUrl"].(string),
		Category:    body["category"].(string),
		Description: body["description"].(string),
	})
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	return fp
}

// seedCompetingTask inserts the row the losing request collides with, as the
// winning concurrent submit would have written it.
func seedCompetingTask(t *testing.T, db *testdb.DB, projectID, taskID, idemKey, fingerprint string) {
	t.Helper()
	if _, err := db.Handle.Exec(
		`INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash,
			status, idempotency_key, submission_fingerprint, submitted_by)
		 VALUES (?, ?, 'bugfix', 'tpl1', 'v1', 'h1', 'queued', ?, ?, 'u_h5')`,
		taskID, projectID, idemKey, fingerprint,
	); err != nil {
		t.Fatalf("seed competing task: %v", err)
	}
}

func assertSingleTaskForKey(t *testing.T, db *testdb.DB, projectID, idemKey string) {
	t.Helper()
	var n int
	if err := db.Handle.QueryRow(
		`SELECT COUNT(*) FROM tasks WHERE project_id = ? AND idempotency_key = ?`, projectID, idemKey,
	).Scan(&n); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if n != 1 {
		t.Fatalf("idempotency key %q must own exactly one task row, found %d", idemKey, n)
	}
}

// submitResult is what a goroutine-driven submit reports back to the test
// goroutine, which owns every assertion.
type submitResult struct {
	code         int
	replayHeader string
	body         string
}

// serveSubmitJSON serves one submit without a testing.T so it is safe to call
// from a goroutine that is not the test goroutine.
func serveSubmitJSON(srv http.Handler, key string, body any) submitResult {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return submitResult{code: -1, body: "encode: " + err.Error()}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_h5/tasks", &buf)
	req = req.WithContext(api.WithCaller(req.Context(), api.Caller{UserID: "u_h5"}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)
	return submitResult{code: rr.Code, replayHeader: rr.Header().Get("Idempotent-Replay"), body: rr.Body.String()}
}

func TestSubmitReplaysOnUniqueConflict(t *testing.T) {
	body := h5Body("fix panic", "bugfix")
	fp := h5Fingerprint(t, body)
	// The competing submit wins the window between this request's pre-check and
	// its INSERT, so the pre-check sees nothing and the INSERT hits the unique index.
	db, srv := newSubmitRacePlatform(t, func(db *testdb.DB) api.BaseCommitResolver {
		return func(_ context.Context, projectID, _, _ string) (string, error) {
			seedCompetingTask(t, db, projectID, "tsk_h5_winner", "k1", fp)
			return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
		}
	})
	seedUser(t, db, "u_h5", "u_h5@example.test")
	seedProjectWithMember(t, db, "prj_h5", "active", 2, "u_h5", "submitter")
	seedValidatedTemplate(t, db, "prj_h5", "bugfix", "tpl1", "v1", "h1", 600)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_h5/tasks", api.Caller{UserID: "u_h5"}, map[string]string{"Idempotency-Key": "k1"}, body)
	if rr.Code != http.StatusOK || rr.Header().Get("Idempotent-Replay") != "true" {
		t.Fatalf("a submit losing the unique race with the same fingerprint must replay with 200: got %d hdr=%q body=%s", rr.Code, rr.Header().Get("Idempotent-Replay"), rr.Body.String())
	}
	var got struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode replay body: %v", err)
	}
	if got.ID != "tsk_h5_winner" || got.Status != "queued" {
		t.Fatalf("replay must return the stored task: got %+v, want id tsk_h5_winner status queued", got)
	}
	assertSingleTaskForKey(t, db, "prj_h5", "k1")
}

func TestSubmitSameKeyDifferentFingerprintConflicts(t *testing.T) {
	body := h5Body("fix panic", "bugfix")
	fp := h5Fingerprint(t, body)
	db, srv := newSubmitRacePlatform(t, func(db *testdb.DB) api.BaseCommitResolver {
		return func(_ context.Context, projectID, _, _ string) (string, error) {
			seedCompetingTask(t, db, projectID, "tsk_h5_fp", "k1", fp)
			return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
		}
	})
	seedUser(t, db, "u_h5", "u_h5@example.test")
	seedProjectWithMember(t, db, "prj_h5", "active", 2, "u_h5", "submitter")
	seedValidatedTemplate(t, db, "prj_h5", "bugfix", "tpl1", "v1", "h1", 600)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_h5/tasks", api.Caller{UserID: "u_h5"}, map[string]string{"Idempotency-Key": "k1"}, h5Body("different description", "bugfix"))
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), string(contract.CodeIdempotencyConflict)) {
		t.Fatalf("a submit losing the unique race with a different fingerprint must return 409 idempotency_conflict: got %d %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), string(contract.CodeInvalidRequest)) {
		t.Fatalf("losing the unique race must not surface as invalid_request: %s", rr.Body.String())
	}
	assertSingleTaskForKey(t, db, "prj_h5", "k1")
}

func TestSubmitConcurrentSameKeyNeverInvalidRequest(t *testing.T) {
	// raceBarrier holds every submit of one round in the resolver until all have
	// passed their pre-check, so all reach the INSERT believing the key is free.
	type raceBarrier struct {
		arrived sync.WaitGroup
		release chan struct{}
	}
	barriers := make([]*raceBarrier, 3)
	for i := range barriers {
		b := &raceBarrier{release: make(chan struct{})}
		b.arrived.Add(2)
		go func() { b.arrived.Wait(); close(b.release) }()
		barriers[i] = b
	}
	var round atomic.Int32
	db, srv := newSubmitRacePlatform(t, func(*testdb.DB) api.BaseCommitResolver {
		return func(context.Context, string, string, string) (string, error) {
			b := barriers[round.Load()]
			b.arrived.Done()
			<-b.release
			return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
		}
	})
	seedUser(t, db, "u_h5", "u_h5@example.test")
	seedProjectWithMember(t, db, "prj_h5", "active", 2, "u_h5", "submitter")
	seedValidatedTemplate(t, db, "prj_h5", "bugfix", "tpl1", "v1", "h1", 600)

	for n := 0; n < len(barriers); n++ {
		round.Store(int32(n))
		key := fmt.Sprintf("k-race-%d", n)
		body := h5Body("fix panic", "bugfix")
		results := make(chan submitResult, 2)
		for i := 0; i < 2; i++ {
			go func() { results <- serveSubmitJSON(srv, key, body) }()
		}
		got := []submitResult{<-results, <-results}
		accepted, replayed := 0, 0
		for _, res := range got {
			switch {
			case res.code == http.StatusAccepted:
				accepted++
			case res.code == http.StatusOK && res.replayHeader == "true":
				replayed++
			default:
				t.Fatalf("round %d: unexpected answer %d replay=%q body=%s", n, res.code, res.replayHeader, res.body)
			}
		}
		if accepted != 1 || replayed != 1 {
			t.Fatalf("round %d: accepted=%d replayed=%d, want exactly one 202 and one 200 replay; results=%+v", n, accepted, replayed, got)
		}
		assertSingleTaskForKey(t, db, "prj_h5", key)
	}
}
