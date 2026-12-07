package dispatch

import "testing"

// The dispatched Worker Pod must carry the two values it needs to report
// observations back to the control plane: the control-plane URL as plain env
// and the worker token as a secret reference. Unconfigured dispatchers must
// emit no half-configured Pod.
func TestHardenedPodCarriesObservationReportingEnv(t *testing.T) {
	cpURL := "http://omo-controlplane.omo-system.svc"
	tokenRef := &SecretKeyRef{SecretName: "omo-controlplane-secrets", SecretKey: "worker-api-token"}

	spec := BuildHardenedPodSpec(PodSpecInput{
		TaskID:            "tsk_obs",
		AttemptID:         "att_obs",
		Fence:             1,
		Image:             "omo-worker:v1",
		ControlPlaneURL:   cpURL,
		WorkerTokenSecret: tokenRef,
	})
	if got := spec.Env["CONTROL_PLANE_URL"]; got != cpURL {
		t.Fatalf("Env[CONTROL_PLANE_URL] = %q, want %q", got, cpURL)
	}
	if spec.WorkerTokenSecret == nil || *spec.WorkerTokenSecret != *tokenRef {
		t.Fatalf("WorkerTokenSecret = %+v, want %+v", spec.WorkerTokenSecret, tokenRef)
	}
	// The existing hardened guarantees still hold.
	if spec.Env["SENPI_RPC_REQUIRE_TOKEN"] != "1" {
		t.Fatalf("SENPI_RPC_REQUIRE_TOKEN must be 1, got %q", spec.Env["SENPI_RPC_REQUIRE_TOKEN"])
	}
	assertNoCredentialEnv(t, spec.Env)

	// Zero configuration emits neither the URL nor the token ref.
	bare := BuildHardenedPodSpec(PodSpecInput{
		TaskID:    "tsk_obs",
		AttemptID: "att_obs",
		Fence:     1,
		Image:     "omo-worker:v1",
	})
	if _, present := bare.Env["CONTROL_PLANE_URL"]; present {
		t.Fatalf("unconfigured dispatcher must not emit CONTROL_PLANE_URL, got %q", bare.Env["CONTROL_PLANE_URL"])
	}
	if bare.WorkerTokenSecret != nil {
		t.Fatalf("unconfigured dispatcher must not emit WorkerTokenSecret, got %+v", bare.WorkerTokenSecret)
	}
	if bare.Env["SENPI_RPC_REQUIRE_TOKEN"] != "1" {
		t.Fatalf("SENPI_RPC_REQUIRE_TOKEN must be 1, got %q", bare.Env["SENPI_RPC_REQUIRE_TOKEN"])
	}
	assertNoCredentialEnv(t, bare.Env)
}

func assertNoCredentialEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, forbidden := range []string{"DATABASE_URL", "CONTROL_PLANE_SECRET", "ADMIN_TOKEN", "SESSION_SECRET", "KUBECONFIG"} {
		if _, leaked := env[forbidden]; leaked {
			t.Fatalf("control-plane credential %s leaked into PodSpec env", forbidden)
		}
	}
}
