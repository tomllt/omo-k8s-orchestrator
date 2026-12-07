# OMO Orchestration Platform — Deployment, Migration, Rollback & Capacity Runbook

## Deploy

### 1. Pre-flight Contract & Schema Verification
Verify the frozen M0 contract and idempotent database schema before starting rollout.

```bash
bun .omo/plans/check-m0.mjs
```
Expected output: `PASS signoff`, `PASS API`, `PASS vocabulary`, `PASS schema`.

### 2. Build & Register Reproducible Dual Images
Build and verify the reproducible digests for both `controlplane` and `worker`.

```bash
IMAGE_TAG=v1.0.0-m4 bash scripts/build-images.sh
```
Expected output: `build-images: OK` with `reproducible: true` and both `sha256:` digests written to `images-manifest.json`.

### 3. Apply Idempotent Database Migrations (Expand-Only Pre-Rollout)
Apply `db/migrations/0001_init.sql` inside a transactional migration runner. Re-running on an already-migrated schema is idempotent.

```bash
ls -la db/migrations/0001_init.sql db/migrations/sqlite/0001_init.sql
```
Expected output: Both migration files present and synchronized.

### 4. Rolling Upgrade & Stop-Point Verification
Upgrade `controlplane` first (backward-compatible with pinned Worker), then roll `worker` to `registry.local/omo/worker:v1.0.0-m4`. If any error rate, migration, or drill gate fails, halt immediately without mutating terminal task rows.

```bash
bash scripts/rollout-verify.sh controlplane
bash scripts/rollout-verify.sh worker
```
The verifier reads each Deployment using the current `kubectl` context and namespace.
For a different name or namespace, save `kubectl get deployment ... -o json` and
pass that file as the second argument. Set `IMAGES_MANIFEST_OUT` to a manifest
with the digests of the published images. Expect `rollout-verify: PASS` only when
the Deployment pins the expected image digest and all desired replicas of the
current rollout are ready.

## Rollback

### 1. Halt Rollout & Preserve Terminal State
Before rolling back images, run the rollback gate to verify trigger conditions and freeze active rollout without deleting terminal tasks or audit rows.

```bash
bash scripts/rollback-gate.sh
```
Expected output: `rollback-gate: PASS`.

### 2. Dual-Image Rollback Order (Worker First, Then Control Plane)
Roll back `registry.local/omo/worker:v1.0.0-m4` to the pinned legacy image `registry.local/omo/worker:legacy-pinned` first, verify version skew compatibility, then roll back `registry.local/omo/controlplane:v1.0.0-m4` if required. Irreversible additive schema migrations remain forward-compatible and are never dropped in-place.

```bash
bash scripts/skew-verify.sh
```
Expected output: `skew-verify: PASS`.

### 3. Capacity Watermarks & Scaling Procedure
Monitor `GET /api/v1/metrics/north-star` guardrails (`queueP95Ms`, `successRate`, `recoveryDrillPassRate`) against `ops/metric-thresholds.json`. When `queue_reason = cluster_capacity` persists above 60s, add worker node pool capacity and verify queued tasks drain in FIFO order via the capacity drill.

```bash
cat ops/metric-thresholds.json
```
Expected output: JSON document with `"maxFailureRate": 0.05` and `"maxQueueP95Ms": 30000`.
