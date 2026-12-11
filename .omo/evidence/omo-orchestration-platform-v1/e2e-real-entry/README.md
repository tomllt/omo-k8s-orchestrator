# Real-entry e2e (this machine)

Run: `bun run scripts/e2e-real-entry.ts`
Evidence: `summary.json` (35 checks), `transcript.txt` (full run log), `controld.log`.

What it exercises, with no test-only wiring:

| Layer | Real surface |
| --- | --- |
| Control plane | the built `controld` binary serving the signed HTTP API, SSE stream and internal worker routes |
| Database | `sqlite:./.tmp/e2e/e2e.db`, schema applied by `AUTO_MIGRATE=1` from `db/migrations/sqlite/0001_init.sql` |
| Kubernetes | the docker-desktop API server at `https://kubernetes.docker.internal:6443`, authenticated with a real `omo-orchestrator` service-account token |
| Worker | the dispatched `omo-worker:default` Pod; the control plane delivers the task through the Kubernetes Pod proxy and the Worker reports observations back to the control plane |

Covered: health/readiness, unauthenticated 401s, JWT login with the `PLATFORM_ADMIN_USER_IDS` allowlist, project creation plus quota, task submission with idempotency replay/conflict, hardened Pod and leaf Secret, attempts/events routes, authenticated SSE, `queued -> starting -> running` driven by the control plane from real Pod facts and the Worker receipt, the Worker executing through its own Senpi bridge, Worker observations on the control plane and the SSE stream, control-plane restart with `Last-Event-ID` resume, cross-project 403, admin-only settings, audit authorization, artifact index, and queued cancel (attempt abandoned and Pod deleted).

## Product fixes this run forced

1. `PLATFORM_ADMIN_USER_IDS` was never read, so no user could be a platform admin and no project could be created through the real entry. It is parsed into `authz.Config.PlatformAdminIDs`.
2. The SQLite handle opened without `busy_timeout`, WAL or foreign keys: a second request during the dispatch write failed immediately with `SQLITE_BUSY` ("Idempotency lookup failed"). The DSN now sets `foreign_keys(1)`, `busy_timeout(5000)` and `journal_mode(WAL)`.
3. Cancelling a queued task never revoked an already-committed attempt, so the dispatched Worker Pod and leaf Secret leaked. The queued cancel now hands the attempt to the dispatcher, which fences it and deletes the Pod by UID; a cancel that lands mid-launch is compensated at bind time.
4. `Dockerfile.worker` shipped BusyBox `ps`, which rejects the `ps -o stat=,lstart= -p <pid>` probe Senpi's host supervisor uses on Linux, so the Worker died before binding :8080. The image now installs `procps`.
5. The serving process never advanced a bound task past `queued`. `controld` now runs a reconcile loop that reads real Pod facts into `reconcile.AttemptController.ObservePodFacts` (`queued -> starting`, image-pull failures, queue reasons).
6. The control plane never delivered the persisted `execution_input` to the Worker. The same loop POSTs it to the Worker gateway through the API-server Pod proxy (route `pods/proxy` added to RBAC) and accepts the returned execution receipt (`starting -> running`, `run_deadline` set).
7. The signed M0 observation route is `/api/v1/internal/...`; the server now mounts it there (the legacy `/internal/...` mount stays for the Worker client).

## Remaining gaps

- Terminal convergence is not wired: the Worker's result observations persist as events, but nothing transitions a `running` task to `succeeded`/`failed`, and artifact verification is not performed by the serving process.
