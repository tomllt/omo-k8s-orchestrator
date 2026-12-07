# Legacy Bun Control Plane Retirement & Migration Guide

## Entry Point Replacement
- **Retired**: `src/orchestrator/main.ts` (Bun HTTP control plane) — no longer starts a control-plane server.
- **Active Replacement**: `controlplane/cmd/controld` (Go control plane).
- **Unchanged**: `src/worker/` (Bun/TypeScript Worker and `@code-yeongyu/senpi` RPC integration remain active).

## Contract Mapping (Legacy vs. Frozen v1.0)
| Area | Legacy Bun Control Plane | Frozen Go Control Plane (v1.0) |
| --- | --- | --- |
| Task persistence | In-memory `TaskOrchestratorManager` map | PostgreSQL 15-table schema (`tasks`, `attempts`, `task_events`, `commands`, `artifacts`, `task_reviews`, `audit_log`) |
| Event vocabulary | Ad-hoc log lines / unstructured status updates | 41 frozen `EventType` envelopes (`v: 1`, monotonic `cursor`, `retention_reset` / `source_gap`) |
| Streaming SSE | Unauthenticated or query-token stream | `GET /api/v1/tasks/{taskId}/stream` with `Authorization: Bearer` header and `Last-Event-ID` resume |
| Auth & RBAC | Static `ORCHESTRATOR_API_TOKEN` | Argon2id + short-lived JWT + HttpOnly refresh cookie + project `owner`/`submitter`/`reviewer` RBAC |

## Compatibility Window
- During the M4 rollout window, the Go control plane maintains backward-compatible Worker observation ingestion with the pinned legacy Worker image (`registry.local/omo/worker:legacy-pinned`) as verified by `scripts/skew-verify.sh`.
- Once M4 exit gates pass and all Worker pods run `registry.local/omo/worker:v1.0.0-m4`, the legacy Bun control plane entrypoint remains permanently disabled.

## Non-Migratable Items
The following legacy artifacts cannot be migrated automatically and are intentionally left behind:
1. **In-memory active task state**: Ephemeral in-memory task maps from `src/orchestrator/manager.ts` have no durable cursor or fencing token and must drain before cutover.
2. **Legacy static bearer tokens (`ORCHESTRATOR_API_TOKEN`)**: Cannot be converted to Argon2id user credentials or project memberships; operators must provision users and project roles via the new auth/RBAC endpoints.
3. **Unverified legacy stdout logs**: Free-form legacy pod logs without structured `TaskEvent` envelopes or SHA-256 artifact manifests are not backfilled into `task_events` or `artifacts`.
