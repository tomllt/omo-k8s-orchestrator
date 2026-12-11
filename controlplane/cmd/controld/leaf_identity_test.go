package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

func TestTaskSubmissionBindsPodAfterCreatingLeafIdentitySecret(t *testing.T) {
	const ns = "/api/v1/namespaces/omo-system"
	type metadata struct {
		Name   string            `json:"name"`
		UID    string            `json:"uid,omitempty"`
		Labels map[string]string `json:"labels"`
	}
	var mu sync.Mutex
	var secret struct {
		Metadata metadata          `json:"metadata"`
		Data     map[string][]byte `json:"data"`
	}
	cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST " + ns + "/secrets":
			if err := json.NewDecoder(r.Body).Decode(&secret); err != nil || len(secret.Data) != 3 ||
				len(secret.Data["leaf.crt"]) == 0 || len(secret.Data["leaf.key"]) == 0 || len(secret.Data["ca.crt"]) == 0 {
				t.Errorf("Secret did not carry the three identity files: decode error %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case "POST " + ns + "/pods":
			var pod struct {
				Metadata metadata `json:"metadata"`
				Spec     struct {
					Volumes []struct {
						Name   string `json:"name"`
						Secret struct {
							Name string `json:"secretName"`
						} `json:"secret"`
					} `json:"volumes"`
				} `json:"spec"`
			}
			err := json.NewDecoder(r.Body).Decode(&pod)
			var leafVolume *struct {
				Name   string `json:"name"`
				Secret struct {
					Name string `json:"secretName"`
				} `json:"secret"`
			}
			for i := range pod.Spec.Volumes {
				if pod.Spec.Volumes[i].Name == "leaf-identity" {
					leafVolume = &pod.Spec.Volumes[i]
				}
			}
			if err != nil || leafVolume == nil ||
				secret.Metadata.Name == "" || leafVolume.Secret.Name != secret.Metadata.Name ||
				pod.Metadata.Labels["omo.dev/attempt-id"] != secret.Metadata.Labels["omo.dev/attempt-id"] {
				t.Errorf("Pod was submitted without its leaf Secret: decode error %v, leaf volume %v", err, leafVolume)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			pod.Metadata.UID = "worker-uid"
			_ = json.NewEncoder(w).Encode(pod)
		default:
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, ns+"/pods/") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			t.Errorf("unexpected Kubernetes request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(cluster.Close)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("K8S_API_SERVER", cluster.URL)
	t.Setenv("K8S_NAMESPACE", "omo-system")
	t.Setenv("K8S_CA_FILE", "")
	t.Setenv("K8S_TOKEN", "")

	db := wiringTestDB(t)
	// Serialize the test's SQLite reads and writes while the stream and
	// detached dispatcher run concurrently.
	db.SetMaxOpenConns(1)
	handler, stop, err := newControlPlane(&startConfig{db: db, driver: "sqlite", migrationsFile: migPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	ctx := context.Background()
	if err := authz.CreateUser(ctx, db, "usr_leaf", "leaf@example.test", "dispatch-test-password"); err != nil {
		t.Fatal(err)
	}
	seedDispatchTask(t, db, "tsk_fixture", "prj_leaf")
	if _, err := db.ExecContext(ctx, `INSERT INTO project_members (project_id, user_id, role, granted_by)
		VALUES ('prj_leaf', 'usr_leaf', 'submitter', 'usr_leaf');
		INSERT INTO project_repos (project_id, repo_url, default_branch, allowed)
		VALUES ('prj_leaf', 'https://example.test/r.git', 'main', 1)`); err != nil {
		t.Fatal(err)
	}
	loginResp := doWiring(handler, http.MethodPost, "/api/v1/auth/login", `{"email":"leaf@example.test","password":"dispatch-test-password"}`)
	var login struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(loginResp.Body.Bytes(), &login); err != nil || login.AccessToken == "" {
		t.Fatalf("login status %d: decode error %v", loginResp.Code, err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_leaf/tasks",
		strings.NewReader(`{"repoUrl":"https://example.test/r.git","category":"bugfix","description":"exercise worker dispatch"}`))
	req.Header.Set("Authorization", "Bearer "+login.AccessToken)
	req.Header.Set("Idempotency-Key", "leaf-dispatch")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var task struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil || rec.Code != http.StatusAccepted || task.ID == "" {
		t.Fatalf("submit status %d, body %s, decode error %v", rec.Code, rec.Body.String(), err)
	}

	// Replay the persisted bound event or receive it live, without waiting by time.
	server := httptest.NewServer(handler)
	defer server.Close()
	streamCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stream, err := http.NewRequestWithContext(streamCtx, http.MethodGet, server.URL+"/api/v1/tasks/"+task.ID+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream.Header.Set("Authorization", "Bearer "+login.AccessToken)
	resp, err := server.Client().Do(stream)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("task stream returned %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		if lines.Text() == "event: attempt_bound" {
			return
		}
	}
	t.Fatalf("task stream ended without an attempt_bound event: %v", lines.Err())
}
