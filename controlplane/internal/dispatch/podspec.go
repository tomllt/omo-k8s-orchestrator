package dispatch

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// SecretKeyRef points at one key of a Kubernetes Secret.
type SecretKeyRef struct {
	SecretName string
	SecretKey  string
}

// PodSpecInput holds the immutable attempt identity used to derive a hardened Pod spec.
type PodSpecInput struct {
	TaskID    string
	AttemptID string
	Fence     int64
	Image     string

	// ControlPlaneURL, when set, is exposed to the Worker as
	// CONTROL_PLANE_URL so it can report observations to the control plane.
	ControlPlaneURL string
	// WorkerTokenSecret, when set, is exposed as a WORKER_API_TOKEN env
	// referencing this secret key (never a plain credential value).
	WorkerTokenSecret *SecretKeyRef
}

// PodSpec is the hardened Worker Pod specification (Task 13, PRD FR-19).
type PodSpec struct {
	Name                         string            `json:"name"`
	Labels                       map[string]string `json:"labels"`
	AutomountServiceAccountToken bool              `json:"automountServiceAccountToken"`
	RunAsNonRoot                 bool              `json:"runAsNonRoot"`
	ReadOnlyRootFilesystem       bool              `json:"readOnlyRootFilesystem"`
	Image                        string            `json:"image"`
	Env                          map[string]string `json:"env"`
	WorkerTokenSecret            *SecretKeyRef     `json:"workerTokenSecret,omitempty"`
	LeafIdentityMountPath        string            `json:"leafIdentityMountPath"`
	LeafIdentitySecretName       string            `json:"leafIdentitySecretName"`
}

// DeterministicPodName derives a DNS-1123 compliant Pod name (<= 63 chars)
// from the complete attempt identity (taskID, attemptID, fence).
func DeterministicPodName(taskID, attemptID string, fence int64) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", taskID, attemptID, fence)))
	digest := hex.EncodeToString(h[:8]) // 16 hex chars
	prefix := sanitizeDNSLabel(attemptID)
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	name := fmt.Sprintf("omo-w-%s-%s", prefix, digest)
	if len(name) > 63 {
		name = name[:63]
	}
	return strings.TrimRight(name, "-")
}

func sanitizeDNSLabel(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "att"
	}
	return res
}

// LeafIdentitySecretName is shared by the volume and attempt cleanup.
func LeafIdentitySecretName(attemptID string) string {
	return "omo-leaf-" + sanitizeDNSLabel(attemptID)
}

// BuildHardenedPodSpec builds the FR-19 hardened Worker Pod spec:
//   - automountServiceAccountToken = false
//   - runAsNonRoot = true
//   - readOnlyRootFilesystem = true
//   - SENPI_RPC_REQUIRE_TOKEN = "1"
//   - per-attempt leaf identity mount (never control-plane or DB credentials)
//   - CONTROL_PLANE_URL only when a control-plane URL is configured
func BuildHardenedPodSpec(in PodSpecInput) PodSpec {
	name := DeterministicPodName(in.TaskID, in.AttemptID, in.Fence)
	env := map[string]string{
		"SENPI_RPC_REQUIRE_TOKEN": "1",
		"OMO_TASK_ID":             in.TaskID,
		"OMO_ATTEMPT_ID":          in.AttemptID,
	}
	if in.ControlPlaneURL != "" {
		env["CONTROL_PLANE_URL"] = in.ControlPlaneURL
	}
	return PodSpec{
		Name: name,
		Labels: map[string]string{
			"app.kubernetes.io/name": "omo-worker",
			"omo.dev/task-id":        in.TaskID,
			"omo.dev/attempt-id":     in.AttemptID,
			"omo.dev/fence":          fmt.Sprintf("%d", in.Fence),
		},
		AutomountServiceAccountToken: false,
		RunAsNonRoot:                 true,
		ReadOnlyRootFilesystem:       true,
		Image:                        in.Image,
		Env:                          env,
		WorkerTokenSecret:            in.WorkerTokenSecret,
		LeafIdentityMountPath:        "/var/run/omo/leaf-identity",
		LeafIdentitySecretName:       LeafIdentitySecretName(in.AttemptID),
	}
}
