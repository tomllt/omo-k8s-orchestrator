// Package kube implements a minimal Kubernetes API server client for the
// dispatcher's Pod and Secret lifecycle needs, using net/http only (no
// client-go, no new Go dependencies).
package kube

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
)

const (
	inClusterTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	inClusterCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	inClusterNSPath    = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

	// defaultNamespace is used when no namespace is configured.
	defaultNamespace = "omo-system"

	requestTimeout = 10 * time.Second
)

// Config carries the API server endpoint and credentials for a Client.
type Config struct {
	APIServer string // e.g. https://127.0.0.1:6443
	Token     string // bearer token (may be empty for unauthenticated dev servers)
	CAFile    string // PEM bundle of cluster CAs; empty means system roots
	Namespace string // pod namespace
}

// ConfigFromEnv resolves Config preferring in-cluster service-account values
// and falling back to K8S_API_SERVER / K8S_TOKEN / K8S_CA_FILE / K8S_NAMESPACE.
// It returns ok=false when no API server is configured.
func ConfigFromEnv() (Config, bool, error) {
	if host := os.Getenv("KUBERNETES_SERVICE_HOST"); host != "" {
		port := os.Getenv("KUBERNETES_SERVICE_PORT")
		if port == "" {
			port = "443"
		}
		cfg := Config{
			APIServer: "https://" + joinHostPort(host, port),
			Token:     readFileOrEmpty(inClusterTokenPath),
			CAFile:    inClusterCAPath,
			Namespace: readFileOrEmpty(inClusterNSPath),
		}
		if cfg.Namespace == "" {
			cfg.Namespace = defaultNamespace
		}
		if cfg.Token == "" {
			return Config{}, false, fmt.Errorf("kube: in-cluster config but no token at %s", inClusterTokenPath)
		}
		if _, err := os.Stat(cfg.CAFile); err != nil {
			return Config{}, false, fmt.Errorf("kube: in-cluster CA bundle %s unavailable: %w", cfg.CAFile, err)
		}
		return cfg, true, nil
	}

	apiServer := os.Getenv("K8S_API_SERVER")
	if apiServer == "" {
		return Config{}, false, nil
	}
	cfg := Config{
		APIServer: apiServer,
		Token:     os.Getenv("K8S_TOKEN"),
		CAFile:    os.Getenv("K8S_CA_FILE"),
		Namespace: os.Getenv("K8S_NAMESPACE"),
	}
	if cfg.Namespace == "" {
		cfg.Namespace = defaultNamespace
	}
	return cfg, true, nil
}

func readFileOrEmpty(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(bytes.TrimSpace(b))
}

func joinHostPort(host, port string) string {
	if bytes.Contains([]byte(host), []byte(":")) {
		return "[" + host + "]:" + port
	}
	return host + ":" + port
}

// Client talks to the Kubernetes API server for Pod and Secret lifecycle calls.
type Client struct {
	http      *http.Client
	apiServer *url.URL
	token     string
	namespace string
}

var (
	_ dispatch.PodClient    = (*Client)(nil)
	_ dispatch.SecretClient = (*Client)(nil)
)

// New builds a Client from Config. The underlying *http.Client uses the CA
// bundle from CAFile when given and a 10s per-request timeout.
func New(cfg Config) (*Client, error) {
	if cfg.APIServer == "" {
		return nil, errors.New("kube: empty API server")
	}
	base, err := url.Parse(cfg.APIServer)
	if err != nil {
		return nil, fmt.Errorf("kube: parse API server URL: %w", err)
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("kube: read CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("kube: no certificates parsed from %s", cfg.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	ns := cfg.Namespace
	if ns == "" {
		ns = defaultNamespace
	}
	return &Client{
		http:      &http.Client{Timeout: requestTimeout, Transport: &http.Transport{TLSClientConfig: tlsCfg}},
		apiServer: base,
		token:     cfg.Token,
		namespace: ns,
	}, nil
}

// CreatePod posts a hardened corev1 Pod (FR-19) for the attempt and maps the
// created object to a dispatch.PodRecord. HTTP 409 maps to
// dispatch.ErrPodAlreadyExists.
func (c *Client) CreatePod(ctx context.Context, spec dispatch.PodSpec) (dispatch.PodRecord, error) {
	body := podBody{
		APIVersion: "v1",
		Kind:       "Pod",
		Metadata:   objectMeta{Name: spec.Name, Labels: spec.Labels},
		Spec: podSpecBody{
			AutomountServiceAccountToken: spec.AutomountServiceAccountToken,
			SecurityContext: &podSecurityContext{
				RunAsNonRoot: boolPtr(spec.RunAsNonRoot),
			},
			Containers: []containerBody{{
				Name:            "worker",
				Image:           spec.Image,
				Env:             envVarBodies(spec),
				SecurityContext: &containerSecurityContext{ReadOnlyRootFilesystem: boolPtr(spec.ReadOnlyRootFilesystem), AllowPrivilegeEscalation: boolPtr(false)},
				VolumeMounts: []volumeMountBody{
					{
						Name:      "leaf-identity",
						MountPath: spec.LeafIdentityMountPath,
						ReadOnly:  true,
					},
					{Name: "workspace", MountPath: "/workspace"},
					{Name: "tmp", MountPath: "/tmp"},
				},
			}},
			Volumes: []volumeBody{
				{
					Name:   "leaf-identity",
					Secret: &secretVolumeSource{SecretName: spec.LeafIdentitySecretName},
				},
				{Name: "workspace", EmptyDir: &emptyDirVolumeSource{}},
				{Name: "tmp", EmptyDir: &emptyDirVolumeSource{}},
			},
		},
	}
	var created podBody
	if err := c.do(ctx, http.MethodPost, c.podsURL(""), body, &created); err != nil {
		if apiErr := (*apiError)(nil); errors.As(err, &apiErr) && apiErr.code == http.StatusConflict {
			return dispatch.PodRecord{}, dispatch.ErrPodAlreadyExists
		}
		return dispatch.PodRecord{}, err
	}
	return recordFrom(created), nil
}

// GetPod fetches a Pod by name. A missing Pod maps to (record{}, false, nil).
func (c *Client) GetPod(ctx context.Context, name string) (dispatch.PodRecord, bool, error) {
	var pod podBody
	if err := c.do(ctx, http.MethodGet, c.podsURL(name), nil, &pod); err != nil {
		if apiErr := (*apiError)(nil); errors.As(err, &apiErr) && apiErr.code == http.StatusNotFound {
			return dispatch.PodRecord{}, false, nil
		}
		return dispatch.PodRecord{}, false, err
	}
	return recordFrom(pod), true, nil
}

// DeletePodByUID deletes a Pod with a UID precondition so a same-named
// replacement is never touched, then deletes its attempt Secret.
func (c *Client) DeletePodByUID(ctx context.Context, name, uid string) error {
	pod, _, err := c.GetPod(ctx, name)
	if err != nil {
		return err
	}
	if pod.UID == uid && pod.AttemptID != "" {
		return c.DeleteAttemptPodByUID(ctx, pod)
	}
	return c.deleteByUID(ctx, c.podsURL(name), uid)
}

// DeleteAttemptPodByUID keeps the known attempt identity so callers can retry
// Secret cleanup even after the Pod is gone.
func (c *Client) DeleteAttemptPodByUID(ctx context.Context, pod dispatch.PodRecord) error {
	if err := c.deleteByUID(ctx, c.podsURL(pod.Name), pod.UID); err != nil {
		return err
	}
	return c.DeleteSecret(ctx, dispatch.LeafIdentitySecretName(pod.AttemptID), pod.AttemptID)
}

// CreateSecret creates an opaque Secret or reports that a reusable one already
// belongs to the same attempt. A name collision alone is not ownership proof.
func (c *Client) CreateSecret(ctx context.Context, name, attemptID string, data map[string][]byte) error {
	body := secretBody{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata:   objectMeta{Name: name, Labels: map[string]string{"omo.dev/attempt-id": attemptID}},
		Type:       "Opaque",
		Data:       data,
	}
	err := c.do(ctx, http.MethodPost, c.secretsURL(""), body, nil)
	if !hasStatus(err, http.StatusConflict) {
		return err
	}
	existing, err := c.getAttemptSecret(ctx, name, attemptID)
	if err != nil {
		return err
	}
	if len(existing.Data) != len(data) {
		return fmt.Errorf("kube: unexpected data fields on existing secret %s", name)
	}
	for key := range data {
		if len(existing.Data[key]) == 0 {
			return fmt.Errorf("kube: existing secret %s is missing field %s", name, key)
		}
	}
	return dispatch.ErrSecretAlreadyExists
}

// DeleteSecret deletes only a Secret owned by the given attempt.
func (c *Client) DeleteSecret(ctx context.Context, name, attemptID string) error {
	existing, err := c.getAttemptSecret(ctx, name, attemptID)
	if hasStatus(err, http.StatusNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.deleteByUID(ctx, c.secretsURL(name), existing.Metadata.UID)
}

func (c *Client) getAttemptSecret(ctx context.Context, name, attemptID string) (secretBody, error) {
	var secret secretBody
	if err := c.do(ctx, http.MethodGet, c.secretsURL(name), nil, &secret); err != nil {
		return secretBody{}, err
	}
	if secret.Metadata.Labels["omo.dev/attempt-id"] != attemptID {
		return secretBody{}, fmt.Errorf("kube: secret %s does not belong to attempt %s", name, attemptID)
	}
	return secret, nil
}

func (c *Client) deleteByUID(ctx context.Context, resourceURL, uid string) error {
	opts := deleteOptionsBody{
		APIVersion:    "v1",
		Kind:          "DeleteOptions",
		Preconditions: &preconditionsBody{UID: uid},
	}
	err := c.do(ctx, http.MethodDelete, resourceURL, opts, nil)
	if hasStatus(err, http.StatusNotFound) {
		return nil // object is already gone
	}
	return err
}

func (c *Client) secretsURL(name string) string {
	u := *c.apiServer
	u.Path = fmt.Sprintf("/api/v1/namespaces/%s/secrets", c.namespace)
	if name != "" {
		u.Path += "/" + name
	}
	return u.String()
}

// ProxyRequest forwards a request through the Kubernetes API server's Pod
// proxy to the Worker gateway. Every control plane uses this path so the
// delivery works whether the control plane runs in the cluster or on a host
// that cannot dial Pod IPs directly.
func (c *Client) ProxyRequest(ctx context.Context, method, podName string, port int, path string, body any, headers map[string]string) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("kube: marshal proxy body: %w", err)
		}
		reader = bytes.NewReader(payload)
	}
	u := *c.apiServer
	u.Path = fmt.Sprintf("/api/v1/namespaces/%s/pods/%s:%d/proxy%s", c.namespace, podName, port, path)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, nil
}

func (c *Client) podsURL(name string) string {
	u := *c.apiServer
	u.Path = fmt.Sprintf("/api/v1/namespaces/%s/pods", c.namespace)
	if name != "" {
		u.Path += "/" + name
	}
	return u.String()
}

func (c *Client) do(ctx context.Context, method, rawURL string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("kube: marshal request: %w", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return fmt.Errorf("kube: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("kube: %s %s: %w", method, rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return newAPIError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("kube: decode %s response: %w", method, err)
	}
	return nil
}

type apiError struct {
	code    int
	reason  string
	message string
}

func hasStatus(err error, code int) bool {
	var status *apiError
	return errors.As(err, &status) && status.code == code
}

func newAPIError(resp *http.Response) *apiError {
	apiErr := &apiError{code: resp.StatusCode}
	var status struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err == nil {
		apiErr.reason, apiErr.message = status.Reason, status.Message
	}
	return apiErr
}

func (e *apiError) Error() string {
	if e.reason != "" {
		return fmt.Sprintf("kube: API server %d %s: %s", e.code, e.reason, e.message)
	}
	return fmt.Sprintf("kube: API server status %d", e.code)
}

func recordFrom(pod podBody) dispatch.PodRecord {
	fence, _ := strconv.ParseInt(pod.Metadata.Labels["omo.dev/fence"], 10, 64)
	rec := dispatch.PodRecord{
		Name:      pod.Metadata.Name,
		UID:       pod.Metadata.UID,
		Labels:    pod.Metadata.Labels,
		AttemptID: pod.Metadata.Labels["omo.dev/attempt-id"],
		Fence:     fence,
		Phase:     pod.Status.Phase,
		PodIP:     pod.Status.PodIP,
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == "PodScheduled" && c.Status == "True" {
			rec.Scheduled = true
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Ready {
			rec.ContainerReady = true
			rec.ImageReady = true
		}
		if w := cs.State.Waiting; w != nil {
			switch w.Reason {
			case "ErrImagePull", "InvalidImageName":
				rec.ImagePullError = w.Reason
			case "ContainerCreating", "ImagePullBackOff", "PodInitializing":
				rec.ImagePulling = true
			}
		}
	}
	return rec
}

func boolPtr(b bool) *bool { return &b }

// envVarBodies serializes the spec's plain env values plus the optional
// WORKER_API_TOKEN secret reference, sorted by name. Plain values keep the
// same representation as before.
func envVarBodies(spec dispatch.PodSpec) []envVarBody {
	if len(spec.Env) == 0 && spec.WorkerTokenSecret == nil {
		return nil
	}
	names := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		names = append(names, k)
	}
	if spec.WorkerTokenSecret != nil {
		names = append(names, "WORKER_API_TOKEN")
	}
	sort.Strings(names)
	out := make([]envVarBody, 0, len(names))
	for _, k := range names {
		if k == "WORKER_API_TOKEN" && spec.WorkerTokenSecret != nil {
			out = append(out, envVarBody{
				Name:      "WORKER_API_TOKEN",
				ValueFrom: &envVarSourceBody{SecretKeyRef: secretKeyRefBody{Name: spec.WorkerTokenSecret.SecretName, Key: spec.WorkerTokenSecret.SecretKey}},
			})
			continue
		}
		out = append(out, envVarBody{Name: k, Value: spec.Env[k]})
	}
	return out
}

// Wire shapes mirroring the corev1 JSON the API server accepts.

type secretBody struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   objectMeta        `json:"metadata"`
	Type       string            `json:"type"`
	Data       map[string][]byte `json:"data"`
}

type podBody struct {
	APIVersion string        `json:"apiVersion"`
	Kind       string        `json:"kind"`
	Metadata   objectMeta    `json:"metadata"`
	Spec       podSpecBody   `json:"spec"`
	Status     podStatusBody `json:"status"`
}

type podStatusBody struct {
	Phase      string `json:"phase"`
	PodIP      string `json:"podIP"`
	Conditions []struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	} `json:"conditions"`
	ContainerStatuses []struct {
		Name  string `json:"name"`
		Image string `json:"image"`
		Ready bool   `json:"ready"`
		State struct {
			Waiting *struct {
				Reason string `json:"reason"`
			} `json:"waiting"`
		} `json:"state"`
	} `json:"containerStatuses"`
}

type objectMeta struct {
	Name   string            `json:"name,omitempty"`
	UID    string            `json:"uid,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

type podSpecBody struct {
	AutomountServiceAccountToken bool                `json:"automountServiceAccountToken"`
	SecurityContext              *podSecurityContext `json:"securityContext,omitempty"`
	Containers                   []containerBody     `json:"containers"`
	Volumes                      []volumeBody        `json:"volumes,omitempty"`
}

type podSecurityContext struct {
	RunAsNonRoot *bool `json:"runAsNonRoot,omitempty"`
}

type containerSecurityContext struct {
	ReadOnlyRootFilesystem   *bool `json:"readOnlyRootFilesystem,omitempty"`
	AllowPrivilegeEscalation *bool `json:"allowPrivilegeEscalation,omitempty"`
}

type containerBody struct {
	Name            string                    `json:"name"`
	Image           string                    `json:"image"`
	Env             []envVarBody              `json:"env,omitempty"`
	SecurityContext *containerSecurityContext `json:"securityContext,omitempty"`
	VolumeMounts    []volumeMountBody         `json:"volumeMounts,omitempty"`
}

type envVarBody struct {
	Name      string            `json:"name"`
	Value     string            `json:"value,omitempty"`
	ValueFrom *envVarSourceBody `json:"valueFrom,omitempty"`
}

type envVarSourceBody struct {
	SecretKeyRef secretKeyRefBody `json:"secretKeyRef"`
}

type secretKeyRefBody struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

type volumeMountBody struct {
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

type volumeBody struct {
	Name     string                `json:"name"`
	Secret   *secretVolumeSource   `json:"secret,omitempty"`
	EmptyDir *emptyDirVolumeSource `json:"emptyDir,omitempty"`
}

type emptyDirVolumeSource struct{}

type secretVolumeSource struct {
	SecretName string `json:"secretName"`
}

type deleteOptionsBody struct {
	APIVersion    string             `json:"apiVersion"`
	Kind          string             `json:"kind"`
	Preconditions *preconditionsBody `json:"preconditions,omitempty"`
}

type preconditionsBody struct {
	UID string `json:"uid"`
}
