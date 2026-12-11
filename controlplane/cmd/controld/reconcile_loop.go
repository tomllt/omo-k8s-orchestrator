package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/reconcile"
)

const reconcileInterval = 3 * time.Second

const workerPort = 8080

var errWorkerNotReady = errors.New("worker gateway not ready")

type podProxyRequestor interface {
	ProxyRequest(ctx context.Context, method, podName string, port int, path string, body any, headers map[string]string) (int, []byte, error)
}

func startReconcileLoop(ctx context.Context, db *sql.DB, ctrl *reconcile.AttemptController, pods dispatch.PodClient, workerToken string) func() {
	loop := &reconcileLoop{db: db, ctrl: ctrl, pods: pods, workerToken: workerToken, http: &http.Client{Timeout: 15 * time.Second}, delivering: map[string]bool{}}
	if proxy, ok := pods.(podProxyRequestor); ok {
		loop.proxy = proxy
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(reconcileInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := loop.runOnce(ctx); err != nil {
					slog.Error("reconcile loop failed; continuing", "err", err)
				}
			}
		}
	}()
	return func() { wg.Wait() }
}

type reconcileLoop struct {
	db          *sql.DB
	ctrl        *reconcile.AttemptController
	pods        dispatch.PodClient
	workerToken string
	http        *http.Client

	mu         sync.Mutex
	delivering map[string]bool
	port       int
	proxy      podProxyRequestor
}

type reconcileRow struct {
	attemptID  string
	taskID     string
	fence      int64
	podName    string
	podUID     string
	taskStatus string
	execInput  string
	runBudget  int64
	sessionID  string
}

func (l *reconcileLoop) runOnce(ctx context.Context) error {
	rows, err := l.db.QueryContext(ctx, `
		SELECT a.id, a.task_id, a.fence, COALESCE(a.pod_name, ''), COALESCE(a.pod_uid, ''),
		       t.status, COALESCE(t.execution_input, ''), COALESCE(t.run_budget_sec, 0),
		       COALESCE(a.durable_session_id, '')
		FROM attempts a
		JOIN tasks t ON t.id = a.task_id
		WHERE a.status = 'bound' AND t.status IN ('queued', 'starting')`)
	if err != nil {
		return fmt.Errorf("select bound attempts: %w", err)
	}
	var pending []reconcileRow
	for rows.Next() {
		var r reconcileRow
		if err := rows.Scan(&r.attemptID, &r.taskID, &r.fence, &r.podName, &r.podUID, &r.taskStatus, &r.execInput, &r.runBudget, &r.sessionID); err != nil {
			rows.Close()
			return fmt.Errorf("scan bound attempt: %w", err)
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate bound attempts: %w", err)
	}
	rows.Close()

	for _, r := range pending {
		if r.podName == "" || r.podUID == "" {
			continue
		}
		rec, ok, err := l.pods.GetPod(ctx, r.podName)
		if err != nil {
			slog.Error("reconcile: get pod failed", "task", r.taskID, "attempt", r.attemptID, "pod", r.podName, "err", err)
			continue
		}
		if !ok || rec.UID != r.podUID {
			continue
		}
		st, err := l.ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
			TaskID:         r.taskID,
			AttemptID:      r.attemptID,
			PodUID:         rec.UID,
			Scheduled:      rec.Scheduled,
			ImageReady:     rec.ImageReady,
			ContainerReady: rec.ContainerReady,
			ImagePulling:   rec.ImagePulling,
			ImagePullError: rec.ImagePullError,
		})
		if err != nil {
			slog.Error("reconcile: observe pod facts failed", "task", r.taskID, "attempt", r.attemptID, "err", err)
			continue
		}
		if st != contract.TaskStatusStarting || r.sessionID != "" {
			continue
		}
		if err := l.deliver(ctx, r, rec.PodIP); err != nil {
			if errors.Is(err, errWorkerNotReady) {
				slog.Debug("reconcile: worker gateway not ready; retrying", "task", r.taskID, "attempt", r.attemptID)
				continue
			}
			slog.Error("reconcile: deliver execution input failed", "task", r.taskID, "attempt", r.attemptID, "err", err)
		}
	}
	return nil
}

type executionInput struct {
	RepoURL     string `json:"repoUrl"`
	BaseCommit  string `json:"baseCommit"`
	Description string `json:"description"`
}

func (l *reconcileLoop) deliver(ctx context.Context, r reconcileRow, podIP string) error {
	if podIP == "" {
		return nil
	}
	l.mu.Lock()
	if l.delivering[r.attemptID] {
		l.mu.Unlock()
		return nil
	}
	l.delivering[r.attemptID] = true
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.delivering, r.attemptID)
		l.mu.Unlock()
	}()

	var in executionInput
	if r.execInput != "" {
		if err := json.Unmarshal([]byte(r.execInput), &in); err != nil {
			return fmt.Errorf("parse execution input: %w", err)
		}
	}
	if in.Description == "" {
		return fmt.Errorf("execution input has no description")
	}
	budget := r.runBudget
	if budget <= 0 {
		budget = 600
	}
	body, err := json.Marshal(map[string]any{
		"taskId":              r.taskID,
		"mode":                "prompt",
		"prompt":              in.Description,
		"executionTimeoutSec": budget,
	})
	if err != nil {
		return err
	}

	sessionID, err := l.postTask(ctx, podIP, r.podName, r.taskID, body)
	if err != nil {
		return err
	}
	if sessionID == "" {
		return fmt.Errorf("worker accepted task without a sessionId")
	}
	digest := sha256.Sum256([]byte(r.execInput))
	if _, _, err := l.ctrl.AcceptWorkerReceipt(ctx, reconcile.WorkerReceipt{
		TaskID:      r.taskID,
		AttemptID:   r.attemptID,
		Fence:       r.fence,
		PodUID:      r.podUID,
		ProcessID:   sessionID,
		InputDigest: hex.EncodeToString(digest[:]),
		AcceptedAt:  time.Now().UTC(),
		RunBudget:   time.Duration(budget) * time.Second,
	}); err != nil {
		return fmt.Errorf("accept worker receipt: %w", err)
	}
	return nil
}

func (l *reconcileLoop) relayHeaders() map[string]string {
	if l.workerToken == "" {
		return nil
	}
	return map[string]string{"X-Omo-Worker-Token": l.workerToken}
}

func (l *reconcileLoop) workerPort() int {
	if l.port != 0 {
		return l.port
	}
	return workerPort
}

func (l *reconcileLoop) postTask(ctx context.Context, podIP, podName, taskID string, body []byte) (string, error) {
	status, data, err := l.post(ctx, podIP, podName, "/v1/tasks", body)
	if err != nil {
		return "", err
	}
	if status == http.StatusConflict {
		return l.recoverSession(ctx, podIP, podName, taskID)
	}
	if status == http.StatusBadGateway || status == http.StatusServiceUnavailable {
		return "", fmt.Errorf("%w (status %d)", errWorkerNotReady, status)
	}
	if status < 200 || status > 299 {
		return "", fmt.Errorf("worker gateway status %d: %s", status, string(data))
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("decode worker response: %w", err)
	}
	return out.SessionID, nil
}

func (l *reconcileLoop) post(ctx context.Context, podIP, podName, path string, body []byte) (int, []byte, error) {
	if l.proxy != nil {
		var payload any
		if err := json.Unmarshal(body, &payload); err != nil {
			return 0, nil, err
		}
		return l.proxy.ProxyRequest(ctx, http.MethodPost, podName, l.workerPort(), path, payload, l.relayHeaders())
	}
	url := fmt.Sprintf("http://%s:%d%s", podIP, l.workerPort(), path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if l.workerToken != "" {
		req.Header.Set("Authorization", "Bearer "+l.workerToken)
	}
	resp, err := l.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", errWorkerNotReady, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, nil
}

func (l *reconcileLoop) recoverSession(ctx context.Context, podIP, podName, taskID string) (string, error) {
	path := fmt.Sprintf("/v1/tasks/%s", taskID)
	status, data, err := l.get(ctx, podIP, podName, path)
	if err != nil {
		return "", err
	}
	if status < 200 || status > 299 {
		return "", fmt.Errorf("worker task lookup status %d: %s", status, string(data))
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("decode worker task lookup: %w", err)
	}
	return out.SessionID, nil
}

func (l *reconcileLoop) get(ctx context.Context, podIP, podName, path string) (int, []byte, error) {
	if l.proxy != nil {
		return l.proxy.ProxyRequest(ctx, http.MethodGet, podName, l.workerPort(), path, nil, l.relayHeaders())
	}
	url := fmt.Sprintf("http://%s:%d%s", podIP, l.workerPort(), path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	if l.workerToken != "" {
		req.Header.Set("Authorization", "Bearer "+l.workerToken)
	}
	resp, err := l.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, nil
}
