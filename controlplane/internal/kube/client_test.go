package kube

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
)

// fakeAPIServer serves the pod collection and per-pod endpoints, recording
// request bodies for assertions.
type fakeAPIServer struct {
	t *testing.T

	mu       sync.Mutex
	createB  map[string]any
	deleteB  map[string]any
	getPaths []string

	pods map[string]podFixture
	srv  *httptest.Server
}

type podFixture struct {
	name   string
	uid    string
	labels map[string]string
}

func startFakeAPIServer(t *testing.T, pods ...podFixture) *fakeAPIServer {
	t.Helper()
	f := &fakeAPIServer{
		t:    t,
		pods: map[string]podFixture{},
	}
	for _, p := range pods {
		f.pods[p.name] = p
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPIServer) client() *Client {
	f.t.Helper()
	c, err := New(Config{APIServer: f.srv.URL, Namespace: "omo-system"})
	if err != nil {
		f.t.Fatalf("New: %v", err)
	}
	return c
}

func (f *fakeAPIServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces/omo-system/pods":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			f.t.Fatalf("read create body: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(body, &parsed); err != nil {
			f.t.Errorf("create body is not JSON: %v", err)
		}
		f.createB = parsed
		meta := parsed["metadata"].(map[string]any)
		name := meta["name"].(string)
		labels := labelMap(meta["labels"])
		if _, exists := f.pods[name]; exists {
			writeStatus(w, http.StatusConflict, "AlreadyExists", "pods \""+name+"\" already exists")
			return
		}
		uid := "uid-" + name
		f.pods[name] = podFixture{name: name, uid: uid, labels: labels}
		_ = json.NewEncoder(w).Encode(podJSON(name, uid, labels))
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/omo-system/pods/"):
		f.getPaths = append(f.getPaths, r.URL.Path)
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/omo-system/pods/")
		p, ok := f.pods[name]
		if !ok {
			writeStatus(w, http.StatusNotFound, "NotFound", "pods \""+name+"\" not found")
			return
		}
		_ = json.NewEncoder(w).Encode(podJSON(p.name, p.uid, p.labels))
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/omo-system/pods/"):
		body, err := io.ReadAll(r.Body)
		if err != nil {
			f.t.Fatalf("read delete body: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(body, &parsed); err != nil {
			f.t.Errorf("delete body is not JSON: %v", err)
		}
		f.deleteB = parsed
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/omo-system/pods/")
		p, ok := f.pods[name]
		if !ok {
			writeStatus(w, http.StatusNotFound, "NotFound", "pods \""+name+"\" not found")
			return
		}
		pre, _ := parsed["preconditions"].(map[string]any)
		if pre == nil || pre["uid"] != p.uid {
			writeStatus(w, http.StatusConflict, "Conflict", "uid precondition mismatch")
			return
		}
		delete(f.pods, name)
		_ = json.NewEncoder(w).Encode(podJSON(p.name, p.uid, p.labels))
	default:
		f.t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func writeStatus(w http.ResponseWriter, code int, reason, message string) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"kind":       "Status",
		"apiVersion": "v1",
		"status":     "Failure",
		"reason":     reason,
		"message":    message,
	})
}

func podJSON(name, uid string, labels map[string]string) map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": map[string]any{
			"name":   name,
			"uid":    uid,
			"labels": labels,
		},
		"spec":   map[string]any{"containers": []any{}},
		"status": map[string]any{"phase": "Pending"},
	}
}

func labelMap(v any) map[string]string {
	m, _ := v.(map[string]any)
	out := map[string]string{}
	for k, val := range m {
		out[k], _ = val.(string)
	}
	return out
}

func testSpec() dispatch.PodSpec {
	return dispatch.BuildHardenedPodSpec(dispatch.PodSpecInput{
		TaskID:    "task-1",
		AttemptID: "att-1",
		Fence:     7,
		Image:     "omo/worker:dev",
	})
}

func TestCreatePodSendsHardenedSpecAndReturnsUID(t *testing.T) {
	f := startFakeAPIServer(t)

	rec, err := f.client().CreatePod(context.Background(), testSpec())
	if err != nil {
		t.Fatalf("CreatePod: %v", err)
	}
	if rec.UID != "uid-"+rec.Name {
		t.Fatalf("UID = %q, want uid-<name>", rec.UID)
	}
	if rec.Name != testSpec().Name {
		t.Fatalf("Name = %q, want %q", rec.Name, testSpec().Name)
	}

	spec, _ := f.createB["spec"].(map[string]any)
	if got := spec["automountServiceAccountToken"]; got != false {
		t.Fatalf("automountServiceAccountToken = %v, want false", got)
	}
	sec, _ := spec["securityContext"].(map[string]any)
	if sec == nil || sec["runAsNonRoot"] != true {
		t.Fatalf("securityContext.runAsNonRoot = %v, want true", sec)
	}
	if sec == nil || sec["readOnlyRootFilesystem"] != nil {
		t.Fatalf("pod securityContext.readOnlyRootFilesystem must be absent (pod-level does not exist), got %v", sec)
	}
	containers, _ := spec["containers"].([]any)
	if len(containers) != 1 {
		t.Fatalf("containers = %v, want one", containers)
	}
	c := containers[0].(map[string]any)
	csec, _ := c["securityContext"].(map[string]any)
	if csec == nil || csec["readOnlyRootFilesystem"] != true {
		t.Fatalf("container securityContext.readOnlyRootFilesystem = %v, want true", csec)
	}
	if csec["allowPrivilegeEscalation"] != false {
		t.Fatalf("container allowPrivilegeEscalation = %v, want false", csec["allowPrivilegeEscalation"])
	}
	if c["name"] != "worker" || c["image"] != "omo/worker:dev" {
		t.Fatalf("container = %v", c)
	}
	var envNames []string
	for _, e := range c["env"].([]any) {
		envNames = append(envNames, e.(map[string]any)["name"].(string))
	}
	want := []string{"OMO_ATTEMPT_ID", "OMO_TASK_ID", "SENPI_RPC_REQUIRE_TOKEN"} // sorted
	if strings.Join(envNames, ",") != strings.Join(want, ",") {
		t.Fatalf("env names = %v, want sorted %v", envNames, want)
	}
	mounts := c["volumeMounts"].([]any)
	m := mounts[0].(map[string]any)
	if m["name"] != "leaf-identity" || m["mountPath"] != "/var/run/omo/leaf-identity" {
		t.Fatalf("volumeMounts = %v", mounts)
	}
	volumes := spec["volumes"].([]any)
	v := volumes[0].(map[string]any)
	if v["name"] != "leaf-identity" || v["secret"].(map[string]any)["secretName"] != "omo-leaf-att-1" {
		t.Fatalf("volumes = %v", volumes)
	}

	// The hardened Pod runs with readOnlyRootFilesystem, so the two directories
	// the worker writes at startup must be backed by writable emptyDir mounts.
	writable := map[string]string{"workspace": "/workspace", "tmp": "/tmp"}
	for _, raw := range mounts {
		m := raw.(map[string]any)
		name, _ := m["name"].(string)
		wantPath, ok := writable[name]
		if !ok {
			continue
		}
		if m["mountPath"] != wantPath {
			t.Fatalf("mount %s path = %v, want %s", name, m["mountPath"], wantPath)
		}
		if m["readOnly"] == true {
			t.Fatalf("mount %s must be writable", name)
		}
		delete(writable, name)
	}
	if len(writable) != 0 {
		t.Fatalf("missing writable mounts: %v (volumeMounts = %v)", writable, mounts)
	}
	for _, raw := range volumes {
		v := raw.(map[string]any)
		name, _ := v["name"].(string)
		if name != "workspace" && name != "tmp" {
			continue
		}
		if v["emptyDir"] == nil {
			t.Fatalf("volume %s must be an emptyDir, got %v", name, v)
		}
		delete(writable, name)
	}
}

func TestCreatePodInjectsWorkerTokenSecretRef(t *testing.T) {
	f := startFakeAPIServer(t)

	spec := testSpec()
	spec.WorkerTokenSecret = &dispatch.SecretKeyRef{SecretName: "omo-controlplane-secrets", SecretKey: "worker-api-token"}
	if _, err := f.client().CreatePod(context.Background(), spec); err != nil {
		t.Fatalf("CreatePod: %v", err)
	}

	ref, ok := findEnvEntry(t, f.createB, "WORKER_API_TOKEN")
	if !ok {
		t.Fatal("no WORKER_API_TOKEN entry in create body")
	}
	if ref["value"] != nil {
		t.Fatalf("WORKER_API_TOKEN must have no plain value, got %v", ref["value"])
	}
	vf, _ := ref["valueFrom"].(map[string]any)
	skr, _ := vf["secretKeyRef"].(map[string]any)
	if skr == nil || skr["name"] != "omo-controlplane-secrets" || skr["key"] != "worker-api-token" {
		t.Fatalf("WORKER_API_TOKEN valueFrom = %v, want secretKeyRef {name: omo-controlplane-secrets key: worker-api-token}", ref)
	}

	// The plain-value entries stay exactly as before, still sorted by name.
	want := []string{"OMO_ATTEMPT_ID", "OMO_TASK_ID", "SENPI_RPC_REQUIRE_TOKEN", "WORKER_API_TOKEN"}
	var names []string
	for _, e := range containerEnv(t, f.createB) {
		names = append(names, e["name"].(string))
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("env names = %v, want sorted %v", names, want)
	}
}

func TestCreatePodWithoutWorkerTokenSecretOmitsEntry(t *testing.T) {
	f := startFakeAPIServer(t)

	if _, err := f.client().CreatePod(context.Background(), testSpec()); err != nil {
		t.Fatalf("CreatePod: %v", err)
	}
	if _, present := findEnvEntry(t, f.createB, "WORKER_API_TOKEN"); present {
		t.Fatal("no WORKER_API_TOKEN entry expected without WorkerTokenSecret")
	}
}

func containerEnv(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	spec, _ := body["spec"].(map[string]any)
	if spec == nil {
		t.Fatal("create body has no spec")
	}
	containers, _ := spec["containers"].([]any)
	if len(containers) != 1 {
		t.Fatalf("containers = %v, want one", containers)
	}
	c, _ := containers[0].(map[string]any)
	if c == nil {
		t.Fatal("container is not an object")
	}
	env, _ := c["env"].([]any)
	out := make([]map[string]any, 0, len(env))
	for _, e := range env {
		m, _ := e.(map[string]any)
		if m == nil {
			t.Fatalf("env entry is not an object: %v", e)
		}
		out = append(out, m)
	}
	return out
}

func findEnvEntry(t *testing.T, body map[string]any, name string) (map[string]any, bool) {
	t.Helper()
	for _, e := range containerEnv(t, body) {
		if e["name"] == name {
			return e, true
		}
	}
	return nil, false
}

func TestGetPodMapsLabelsToRecord(t *testing.T) {
	f := startFakeAPIServer(t, podFixture{
		name: "omo-w-att-1-abc",
		uid:  "uid-1",
		labels: map[string]string{
			"app.kubernetes.io/name": "omo-worker",
			"omo.dev/task-id":        "task-1",
			"omo.dev/attempt-id":     "att-1",
			"omo.dev/fence":          "7",
		},
	})

	rec, found, err := f.client().GetPod(context.Background(), "omo-w-att-1-abc")
	if err != nil || !found {
		t.Fatalf("GetPod: found=%v err=%v", found, err)
	}
	if rec.Name != "omo-w-att-1-abc" || rec.UID != "uid-1" || rec.AttemptID != "att-1" || rec.Fence != 7 {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Labels["app.kubernetes.io/name"] != "omo-worker" {
		t.Fatalf("labels = %v", rec.Labels)
	}
	if len(f.getPaths) != 1 || f.getPaths[0] != "/api/v1/namespaces/omo-system/pods/omo-w-att-1-abc" {
		t.Fatalf("get paths = %v", f.getPaths)
	}
}

func TestDeletePodByUIDSendsPrecondition(t *testing.T) {
	f := startFakeAPIServer(t, podFixture{name: "p", uid: "u-1"})

	// A mismatched UID must surface the API error (409), never nil.
	if err := f.client().DeletePodByUID(context.Background(), "p", "u-stale"); err == nil {
		t.Fatal("DeletePodByUID with stale UID = nil, want API error")
	}
	if _, still := f.pods["p"]; !still {
		t.Fatal("pod deleted despite UID precondition mismatch")
	}

	if err := f.client().DeletePodByUID(context.Background(), "p", "u-1"); err != nil {
		t.Fatalf("DeletePodByUID: %v", err)
	}
	if f.deleteB == nil {
		t.Fatal("no delete body recorded")
	}
	if f.deleteB["kind"] != "DeleteOptions" || f.deleteB["apiVersion"] != "v1" {
		t.Fatalf("delete body = %v", f.deleteB)
	}
	pre, _ := f.deleteB["preconditions"].(map[string]any)
	if pre == nil || pre["uid"] != "u-1" {
		t.Fatalf("preconditions = %v", pre)
	}
	if _, still := f.pods["p"]; still {
		t.Fatal("pod not deleted")
	}
}

func TestCreatePodConflictMapsToAlreadyExists(t *testing.T) {
	spec := testSpec()
	f := startFakeAPIServer(t, podFixture{name: spec.Name, uid: "old"})

	_, err := f.client().CreatePod(context.Background(), spec)
	if err != dispatch.ErrPodAlreadyExists {
		t.Fatalf("err = %v, want dispatch.ErrPodAlreadyExists", err)
	}
}

func TestGetAndDelete404MapToNotFoundAndNilError(t *testing.T) {
	f := startFakeAPIServer(t)

	if _, found, err := f.client().GetPod(context.Background(), "missing"); err != nil || found {
		t.Fatalf("GetPod: found=%v err=%v", found, err)
	}
	if err := f.client().DeletePodByUID(context.Background(), "missing", "u-x"); err != nil {
		t.Fatalf("DeletePodByUID 404: %v", err)
	}
}

func TestRecordFromMapsPodStatusFacts(t *testing.T) {
	rec := recordFrom(podBody{
		Metadata: objectMeta{Name: "p", UID: "u", Labels: map[string]string{"omo.dev/fence": "2"}},
		Status: podStatusBody{
			Phase: "Running",
			PodIP: "10.0.0.9",
			Conditions: []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			}{{Type: "PodScheduled", Status: "True"}},
			ContainerStatuses: []struct {
				Name  string `json:"name"`
				Image string `json:"image"`
				Ready bool   `json:"ready"`
				State struct {
					Waiting *struct {
						Reason string `json:"reason"`
					} `json:"waiting"`
				} `json:"state"`
			}{{Name: "worker", Ready: true}},
		},
	})
	if !rec.Scheduled || !rec.ContainerReady || !rec.ImageReady {
		t.Fatalf("ready pod must report scheduled/container/image readiness: %+v", rec)
	}
	if rec.Phase != "Running" || rec.PodIP != "10.0.0.9" || rec.Fence != 2 {
		t.Fatalf("record = %+v", rec)
	}
}
