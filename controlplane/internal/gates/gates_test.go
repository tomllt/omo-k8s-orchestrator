package gates_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/sse"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

type gateResult struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Evidence string `json:"evidence"`
}

type fakePodClient struct {
	pods            map[string]dispatch.PodRecord
	createCalls     int
	failFirstCreate bool
}

func newFakePodClient() *fakePodClient {
	return &fakePodClient{pods: make(map[string]dispatch.PodRecord)}
}

func (f *fakePodClient) CreatePod(_ context.Context, spec dispatch.PodSpec) (dispatch.PodRecord, error) {
	f.createCalls++
	if _, exists := f.pods[spec.Name]; exists {
		return dispatch.PodRecord{}, dispatch.ErrPodAlreadyExists
	}
	rec := dispatch.PodRecord{
		Name:      spec.Name,
		UID:       "uid-" + spec.Name,
		Labels:    spec.Labels,
		AttemptID: spec.Labels["omo.dev/attempt-id"],
	}
	f.pods[spec.Name] = rec
	if f.failFirstCreate {
		f.failFirstCreate = false
		return dispatch.PodRecord{}, errors.New("simulated lost create receipt")
	}
	return rec, nil
}

func (f *fakePodClient) GetPod(_ context.Context, name string) (dispatch.PodRecord, bool, error) {
	rec, ok := f.pods[name]
	return rec, ok, nil
}

func (f *fakePodClient) DeletePodByUID(_ context.Context, name, uid string) error {
	if rec, ok := f.pods[name]; ok && rec.UID == uid {
		delete(f.pods, name)
	}
	return nil
}

func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return abs
}

func seedGateDB(t *testing.T) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join(repoRoot(t), "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	return db
}

func runGate1(t *testing.T) gateResult {
	t.Helper()
	db := seedGateDB(t)
	_, err := db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_g1', 'Gate1', 'org', 'example.test')`)
	if err != nil {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: err.Error()}
	}
	_, err = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_g1', 'prj_g1', 'queued', 'tpl1', 'v1', 'h1')`)
	if err != nil {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: err.Error()}
	}

	pods := newFakePodClient()
	pods.failFirstCreate = true
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()

	intent, err := disp.CommitLaunchIntent(ctx, "tsk_g1", "att_g1", "omo-worker:v1")
	if err != nil {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: fmt.Sprintf("commit intent failed: %v", err)}
	}

	// First send loses receipt even though Pod exists in cluster.
	if _, err := disp.SendCreateOrRecover(ctx, "tsk_g1", "att_g1"); err == nil {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: "expected lost create receipt error on first attempt"}
	}

	// Second send retries with the same deterministic pod name and adopts the existing Pod.
	rec, err := disp.SendCreateOrRecover(ctx, "tsk_g1", "att_g1")
	if err != nil {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: fmt.Sprintf("same-name recovery failed: %v", err)}
	}

	if len(pods.pods) != 1 {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: fmt.Sprintf("expected exactly 1 pod, got %d", len(pods.pods))}
	}
	if rec.Name != intent.PodName {
		return gateResult{Name: "gate-1-single-pod-recovery", OK: false, Evidence: fmt.Sprintf("pod name mismatch: got %q want %q", rec.Name, intent.PodName)}
	}

	return gateResult{
		Name:     "gate-1-single-pod-recovery",
		OK:       true,
		Evidence: fmt.Sprintf("pod=%s uid=%s total_pods=1 create_calls=%d", rec.Name, rec.UID, pods.createCalls),
	}
}

func runGate2(t *testing.T) gateResult {
	t.Helper()
	db := seedGateDB(t)
	_, err := db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_g2', 'Gate2', 'org', 'example.test')`)
	if err != nil {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: err.Error()}
	}
	_, err = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_g2', 'prj_g2', 'running', 'tpl1', 'v1', 'h1')`)
	if err != nil {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: err.Error()}
	}
	_, err = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name) VALUES ('att_g2', 'tsk_g2', 1, 'active', 'pod-g2')`)
	if err != nil {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: err.Error()}
	}

	broker := events.NewBroker()
	ctx := context.Background()
	const totalEvents = 6
	for i := 1; i <= totalEvents; i++ {
		tx, err := db.Handle.BeginTx(ctx, nil)
		if err != nil {
			return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("begin tx %d: %v", i, err)}
		}
		ev, err := events.Append(ctx, tx, contract.TaskEvent{
			TaskID:    "tsk_g2",
			AttemptID: func() *string { v := "att_g2"; return &v }(),
			Type:      contract.EventProgressNote,
			Payload:   map[string]any{"step": i},
		})
		if err != nil {
			_ = tx.Rollback()
			return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("append event %d: %v", i, err)}
		}
		if err := tx.Commit(); err != nil {
			return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("commit event %d: %v", i, err)}
		}
		_ = ev
		broker.Notify("tsk_g2")
	}

	handler := sse.NewHandler(db.Handle, broker, sse.Config{
		HeartbeatInterval: 10 * time.Second,
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()

	readN := func(lastID int64, want int) ([]int64, error) {
		reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/v1/tasks/tsk_g2/stream", nil)
		if err != nil {
			return nil, err
		}
		if lastID > 0 {
			req.Header.Set("Last-Event-ID", strconv.FormatInt(lastID, 10))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
		}

		var got []int64
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "id: ") {
				idVal, err := strconv.ParseInt(strings.TrimPrefix(line, "id: "), 10, 64)
				if err != nil {
					return nil, err
				}
				got = append(got, idVal)
				if len(got) == want {
					cancel()
					break
				}
			}
		}
		return got, nil
	}

	// Client reads first 3 events, then disconnects.
	part1, err := readN(0, 3)
	if err != nil {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("initial stream failed: %v", err)}
	}
	if len(part1) != 3 {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("expected 3 initial events, got %v", part1)}
	}

	// Client reconnects with Last-Event-ID of the 3rd event and receives the remaining 3 events.
	part2, err := readN(part1[len(part1)-1], 3)
	if err != nil {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("resume stream failed: %v", err)}
	}

	combined := append(append([]int64{}, part1...), part2...)
	if len(combined) != totalEvents {
		return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("expected %d total events, got %v", totalEvents, combined)}
	}
	for i, id := range combined {
		want := int64(i + 1)
		if id != want {
			return gateResult{Name: "gate-2-sse-resume-no-loss", OK: false, Evidence: fmt.Sprintf("event sequence mismatch at %d: got %d want %d (all=%v)", i, id, want, combined)}
		}
	}

	return gateResult{
		Name:     "gate-2-sse-resume-no-loss",
		OK:       true,
		Evidence: fmt.Sprintf("part1=%v part2=%v zero_dupes=true zero_drops=true", part1, part2),
	}
}

func runGate5(t *testing.T) gateResult {
	t.Helper()
	// 1. PodSpec hardening & zero control-plane credentials.
	spec := dispatch.BuildHardenedPodSpec(dispatch.PodSpecInput{
		TaskID:    "tsk_g5",
		AttemptID: "att_g5",
		Fence:     1,
		Image:     "omo-worker:v1",
	})
	if spec.AutomountServiceAccountToken {
		return gateResult{Name: "gate-5-isolation-and-credentials", OK: false, Evidence: "AutomountServiceAccountToken must be false"}
	}
	if !spec.RunAsNonRoot || !spec.ReadOnlyRootFilesystem {
		return gateResult{Name: "gate-5-isolation-and-credentials", OK: false, Evidence: "PodSpec must enforce RunAsNonRoot and ReadOnlyRootFilesystem"}
	}
	for _, forbidden := range []string{"DATABASE_URL", "CONTROL_PLANE_SECRET", "ADMIN_TOKEN", "SESSION_SECRET", "KUBECONFIG"} {
		if _, leaked := spec.Env[forbidden]; leaked {
			return gateResult{Name: "gate-5-isolation-and-credentials", OK: false, Evidence: fmt.Sprintf("control-plane credential %s leaked into PodSpec", forbidden)}
		}
	}

	// 2. Egress policy denies unlisted destinations.
	policy := dispatch.DefaultWorkerEgressPolicy("git.example.test", "s3.example.test", "cp.example.test")
	if policy.Allows("evil.example.com", 443) {
		return gateResult{Name: "gate-5-isolation-and-credentials", OK: false, Evidence: "egress policy must deny unlisted host evil.example.com:443"}
	}
	if !policy.Allows("git.example.test", 443) || !policy.Allows("cp.example.test", 8443) {
		return gateResult{Name: "gate-5-isolation-and-credentials", OK: false, Evidence: "egress policy must allow repo and control-plane hosts"}
	}

	// 3. Cross-project read isolation returns 403.
	db := seedGateDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO users (id, email, name, role) VALUES ('usr_a', 'a@example.test', 'User A', 'member')`)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_secret', 'Secret', 'org', 'example.test')`)
	apiSrv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/prj_secret", nil)
	req = req.WithContext(api.WithCaller(req.Context(), api.Caller{UserID: "usr_a", IsPlatformAdmin: false}))
	rec := httptest.NewRecorder()
	apiSrv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		return gateResult{Name: "gate-5-isolation-and-credentials", OK: false, Evidence: fmt.Sprintf("cross-project GET returned %d, want 403", rec.Code)}
	}

	return gateResult{
		Name:     "gate-5-isolation-and-credentials",
		OK:       true,
		Evidence: "sa_token=false non_root=true ro_rootfs=true cp_creds_absent=true unlisted_egress=denied cross_project_read=403",
	}
}

// Task 81: Gate 1 scenario driver.
func TestGate1(t *testing.T) {
	res := runGate1(t)
	if !res.OK {
		t.Fatalf("Gate 1 failed (task 81): %s", res.Evidence)
	}
}

// Task 172: Gate 2 SSE resume scenario driver.
func TestGate2(t *testing.T) {
	res := runGate2(t)
	if !res.OK {
		t.Fatalf("Gate 2 failed (task 172): %s", res.Evidence)
	}
}

// Task 173: Gate 5 isolation & credential boundary driver.
func TestGate5(t *testing.T) {
	res := runGate5(t)
	if !res.OK {
		t.Fatalf("Gate 5 failed (task 173): %s", res.Evidence)
	}
}

// Task 82: M1 Exit aggregator — runs Gates 1/2/5, verifies Task 51 verdict, and writes gates-m1.json.
func TestM1Exit(t *testing.T) {
	results := []gateResult{
		runGate1(t),
		runGate2(t),
		runGate5(t),
	}

	verdictPath := filepath.Join(repoRoot(t), ".omo", "evidence", "omo-orchestration-platform-v1", "task-51-verdict.md")
	verdictBytes, err := os.ReadFile(verdictPath)
	if err != nil {
		results = append(results, gateResult{
			Name:     "task-51-migration-verdict",
			OK:       false,
			Evidence: fmt.Sprintf("unable to read task-51-verdict.md: %v", err),
		})
	} else {
		content := string(verdictBytes)
		hasPass := strings.Contains(content, "PASS")
		hasFail := strings.Contains(content, "FAIL")
		ok := hasPass && !hasFail
		results = append(results, gateResult{
			Name:     "task-51-migration-verdict",
			OK:       ok,
			Evidence: fmt.Sprintf("file=task-51-verdict.md has_pass=%v has_fail=%v", hasPass, hasFail),
		})
	}

	outPath := filepath.Join(repoRoot(t), ".omo", "evidence", "omo-orchestration-platform-v1", "gates-m1.json")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatalf("mkdir evidence dir: %v", err)
	}
	payload, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		t.Fatalf("marshal gates-m1.json: %v", err)
	}
	if err := os.WriteFile(outPath, append(payload, '\n'), 0o644); err != nil {
		t.Fatalf("write gates-m1.json: %v", err)
	}

	for _, r := range results {
		if !r.OK {
			t.Fatalf("M1 exit gate %q failed: %s", r.Name, r.Evidence)
		}
	}
}
