# Local environment: what the audit could not exercise

Six capabilities the 2026-12-07 wave6 code audit marked as unverified, each proven on its
real surface in this session. Every file next to this README is raw captured output.

| # | Capability | Evidence | Result |
|---|---|---|---|
| 1 | `go test -race ./...` | `c1-race-suite.txt` | 17 packages `ok`, exit 0 (Linux Go container with cgo) |
| 2 | Real cluster: controld + Postgres + S3 | `c2-cluster-ready.txt` | `readyz` 200, healthz 200, AUTO_MIGRATE created 15 tables |
| 3 | In-cluster submit to a hardened Pod | `c3-cluster-e2e.txt`, `c3b-hardened-pod.txt`, `c3c-leaf-secret.txt` | Pod `1/1 Running`, 0 restarts; leaf Secret created before the Pod |
| 4 | Worker observation on the authed SSE stream | `c4-worker-observations.txt` | 5 observations (cursors 4-8) visible over SSE; unauthenticated 401 |
| 5 | Artifact through the S3 client, back via the product route | `c5-artifact-s3.txt` | upload registered, list 200, presigned download 200 (63 bytes), unauthenticated 401 |
| 6 | Root Bun suite against a real senpi daemon | `c6-bun-baseline.txt` and the suite run | `worker-real-senpi.test.ts` 3/3 pass |

## Product defects this environment exposed and fixed

1. `Dockerfile.controlplane` never copied `db/`, so in-cluster AUTO_MIGRATE died with
   `open db/migrations/0001_init.sql: no such file or directory`.
2. The Pod mounts Secret `omo-leaf-<attempt>` but nothing created it (`reconcile.LeafIssuer`
   existed only in tests), so every worker Pod hung in `ContainerCreating`. Fixed with
   `dispatch.SecretClient` + `WithLeafIdentity`, create-before-CreatePod ordering, reuse on an
   attempt-owned collision, and delete on both cleanup paths.
3. `Dockerfile.worker` shipped `USER bun`; the hardened Pod sets `runAsNonRoot`, and kubelet
   cannot verify a named user: `Error: container has runAsNonRoot and image has non-numeric
   user (bun)`. Fixed to `USER 1000:1000`.
4. The Pod spec put `readOnlyRootFilesystem` in the *pod* securityContext, where the field does
   not exist, so the API server silently dropped it and the root filesystem stayed writable
   while the worker crashed on `mkdir '/workspace'`. Fixed by moving it (plus
   `allowPrivilegeEscalation: false`) to the container securityContext and mounting writable
   `emptyDir`s at `/workspace` and `/tmp` (senpi's host daemon needs `mkdtemp('/tmp/senpi-bind-*')`).

## Worker/senpi client fixes

- `ensureAndConnect` hardcoded `timeout: 20_000` on `senpi host ensure` against a measured cold
  start of 68029 ms, so `spawnSync` killed it and returned `exit=null`. Now configurable via
  `ensureTimeoutMs` (default 180000) and the error names the signal.
- On win32 senpi listens on a named pipe; the old chunk scan imported the first chunk containing
  `connectAuthenticatedRpcSocket`, which does *not* resolve the transport address, so the client
  dialled `C:\...\rpc.sock` and got `ENOENT`. Now uses `connectRpcClientSocket`, which resolves
  the pipe and performs the secret handshake, and issues `get_protocol_info` itself.
- Test fixtures used literal `/tmp/...` paths (Bun's `mkdtempSync` puts them under `C:\tmp`,
  where git's `clone` dies with `failed to iterate over .../.git/objects/`); both now use
  `join(tmpdir(), ...)` and give their hooks an explicit bound.


### Cold-connect race

`senpi host ensure` can answer before the host's per-attempt key record is readable, so the
first connect fails with `host_identity_unproven` and the worker exits — this is the
`CrashLoopBackOff` restart the cluster showed. The client now re-runs ensure once and
reconnects; any other connect failure is rethrown unchanged.

## Verification wave (this session)

| Check | Result |
|---|---|
| `go build ./...` / `go vet ./...` | ok (see `c7-go-full-suite.txt`) |
| `TEST_DATABASE_URL=sqlite:... go test ./...` | all 16 packages ok, exit 0 |
| `cd console && bun test` | 62 pass, 0 fail |
| `bun test test/` (root) | 28 pass, 0 fail |
| `bun .omo/plans/check-m0.mjs` | exit 0, 4 PASS lines |

## Cleanup (`c8-teardown.txt`)

All workloads, services, the s3-init job, the control-plane configmap and every attempt
Secret were deleted from `omo-system`; the read-back shows only the auto-created
`kube-root-ca.crt` configmap. The namespace and the cluster itself were left usable
(`docker-desktop` node Ready), and the `omo-gomod` build volume plus every temporary probe
was removed.
