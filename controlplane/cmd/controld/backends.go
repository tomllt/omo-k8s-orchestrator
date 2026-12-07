package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/kube"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/objstore"
)

// noopPodClient is the no-Kubernetes fallback: every dispatch launch must
// fail loudly instead of pretending a Pod exists, while the probe and delete
// paths answer "not found" so the plane still starts and serves.
type noopPodClient struct{}

var _ dispatch.PodClient = noopPodClient{}

// errNoKube names the missing configuration so an operator can fix the
// deployment without reading source.
var errNoKube = errors.New("no kubernetes API configured; set K8S_API_SERVER or run in-cluster")

func (noopPodClient) CreatePod(context.Context, dispatch.PodSpec) (dispatch.PodRecord, error) {
	return dispatch.PodRecord{}, errNoKube
}

func (noopPodClient) GetPod(context.Context, string) (dispatch.PodRecord, bool, error) {
	return dispatch.PodRecord{}, false, nil
}

func (noopPodClient) DeletePodByUID(context.Context, string, string) error {
	return nil
}

// newPodClient resolves the Pod backend from the environment: the real kube
// client when a Kubernetes API server is configured, otherwise the noop
// client whose CreatePod fails loudly.
func newPodClient() (dispatch.PodClient, error) {
	cfg, ok, err := kube.ConfigFromEnv()
	if err != nil {
		return nil, err
	}
	if !ok {
		return noopPodClient{}, nil
	}
	return kube.New(cfg)
}

// newObjectStore resolves the artifact backend from the environment: the S3
// store when fully configured, otherwise the in-memory store so the plane
// still starts (with a warning that artifacts do not survive the process).
func newObjectStore() api.ObjectStore {
	cfg, ok := objstore.ConfigFromEnv()
	if !ok {
		slog.Warn("no S3 configuration; artifacts are stored in memory and do not survive restart")
		return api.NewMemoryObjectStore()
	}
	store, err := objstore.New(cfg)
	if err != nil {
		slog.Warn("invalid S3 configuration; artifacts are stored in memory and do not survive restart", "err", err)
		return api.NewMemoryObjectStore()
	}
	return store
}
