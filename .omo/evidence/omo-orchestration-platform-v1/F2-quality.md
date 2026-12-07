# F2 Code quality review — final wave evidence

- Date: 2026-12-05
- Lane: F2 only (one pass, no delegation, bounded)
- Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-final`
- Reviewed commit: `1f744b07b143e9218ed9418faa36c4e4f001e484` (detached HEAD, verified landed)
- Authority for statuses/requirements: `.omo/plans/omo-orchestration-platform-v1.md` in the main checkout (read only)
- Persistent write: this file only. No source, commit, push, merge, secret, container, pod, server, or database was touched.

## 1. What was actually inspected

Exact commands and observed results:

```text
$ git status --porcelain=v1
(empty before this evidence file was written)

$ git log -1 --format='%H %s'
1f744b07b143e9218ed9418faa36c4e4f001e484 Initial local baseline: orchestrator/worker sources, k8s manifests, Docker, tests, and M0 planning docs

$ git worktree list
C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator                       1f744b0 [main]
C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-final  1f744b0 (detached HEAD)
C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1  1f744b0 [ulw/platform-v1-wave1]

$ git ls-tree -r --name-only HEAD | wc -l
31
$ git ls-tree -r --name-only HEAD | grep -c '\.ts$'
12
$ git ls-tree -r --name-only HEAD | grep -c '\.go$'
0
$ git ls-tree -r --name-only HEAD | grep -c '\.tsx$'
0
$ git ls-tree --name-only HEAD
.gitignore  .omo  Dockerfile.orchestrator  Dockerfile.worker  README.md  bun.lock
docker-compose.yml  docker  k8s  package.json  src  test  testdata  tsconfig.json
$ test -d node_modules && echo yes || echo no
no
```

Landed evidence inventory: only `.omo/evidence/omo-orchestration-platform-v1/task-41-m0.md` exists at HEAD. No F1/F2/F3/F4 evidence and no gate evidence is landed.

Plan statuses read from the main checkout:

```text
grep -c '^- \[x\]' -> 1   (task 41 only)
grep -c '^- \[~\]' -> 46  (tasks 1-40, 42-47)
grep -c '^- \[ \]' -> 4   (F1, F2, F3, F4)
```

Quarantine boundary: the wave1 worktree (`platform-v1-wave1`) has untracked `console/`, `controlplane/`, and additional evidence files on top of the same baseline commit. Per this lane's brief these are **not landed and are excluded from every "met" determination below**. They were not read or executed as product code.

## 2. Acceptance labels for each checked item

| Checked item | Actual acceptance |
| --- | --- |
| Platform Go control plane exists in landed state | **NOT MET** — 0 `.go` files, no `controlplane/`, no `go.mod`. |
| Platform console (Vite + React + TS) exists in landed state | **NOT MET** — 0 `.tsx` files, no `console/`. |
| Supabase migrations / 14-table schema exists in landed state | **NOT MET** — no `supabase/` directory in the landed tree. |
| Platform worker-adapter rewrite (attempt binding, observation reporting, no self-declared terminal state, `SENPI_RPC_REQUIRE_TOKEN=1`) exists in landed state | **NOT MET** — landed `src/worker/` is the legacy Bun baseline named by GAP-4/GAP-5; none of the platform contracts are present. |
| Platform tests / gate evidence (M1–M4, F3 route matrix, gates JSON) exist in landed state | **NOT MET** — only the M0 task-41 receipt is landed. |
| Review actual landed Go diffs for the F2 defects | **NOT VERIFIABLE** — there is no Go diff to review. This is a gap, not a green result. |
| Review actual landed console/TSX diffs for the F2 defects | **NOT VERIFIABLE** — there is no console diff to review. |
| Review landed TS (legacy Bun baseline) for duplicated state paths, swallowed errors, dead code, non-failing tests | **COMPLETED AS BASELINE CONTEXT ONLY** — findings in section 3; not an acceptance of platform deliverables. |
| F2 quality acceptance | **NOT MET** — the platform code under review is absent from the verified landed commit. |

This report does not approve F2, any wave gate, or a release.

## 3. Code-quality findings in the only landed product code (legacy Bun baseline)

The landed code is the pre-platform Bun/TS orchestrator and worker (GAP-1, GAP-2, GAP-8 in the plan). Findings are relevant because the platform plan explicitly requires removing these patterns; they are not findings against non-existent Go/console code.

### 3.1 Duplicated state paths

- `src/orchestrator/manager.ts:27-31,49,111,173-175` keeps `InternalTaskEntry { events, subscribers, seq }` in a process-local `Map`, and `src/worker/gateway.ts:7-21,39,103,278-280` independently keeps `WorkerTaskState { events, subscribers, seq }` in another process-local `Map`.
- The same execution stream is materialized twice: the worker accumulates `output`/`thinking` from push events (`src/worker/gateway.ts:171-179`), then the orchestrator parses the worker SSE and accumulates the same fields again (`src/orchestrator/manager.ts:218-244`). The orchestrator then re-emits into its own event log (`src/orchestrator/manager.ts:107-119`) with a second independent sequence authority.
- Terminal-state authority is likewise split: `finishTask` in `src/worker/gateway.ts:111-149` and `finalizeTask` in `src/orchestrator/manager.ts:302-345` can each set a phase from the same underlying turn; the worker also declares completion from `agent_end`/`bash_end` (`src/worker/senpi-rpc-client.ts:176-206`, `src/worker/gateway.ts:180-201`). This is the exact GAP-5/IP-1 class of duplicated state path the platform must replace.
- There is no persistence: both `Map`s die with the process, so the "state path" has no durable authority at all.

### 3.2 Swallowed errors

All of these discard the error without logging or surfacing it, so a real failure and a benign disconnect are indistinguishable:

- `src/orchestrator/manager.ts:441-444` — `destroyPod` sets `podDestroyed=true` and `destroyReason` **before** the Kubernetes delete call, then returns `false` on any exception, discarding the API error and leaving the record claiming a destroyed Pod that may still exist.
- `src/orchestrator/manager.ts:418`, `:463` — worker abort fetch failures are silently ignored.
- `src/orchestrator/manager.ts:487` — the entire orphan-Pod reconciliation list/delete loop is wrapped in a bare `catch {}`.
- `src/orchestrator/server.ts:108` — SSE enqueue exceptions are swallowed; a broken stream looks like a normal stream.
- `src/worker/gateway.ts:370`, `:407` — abort RPC failures and SSE enqueue failures are swallowed.
- `src/worker/senpi-rpc-client.ts:257`, `:268`, `:339`, `:353`, `:357` — malformed NDJSON is dropped, listener exceptions are swallowed, and `close_session` / `host stop` / `kill` failures are ignored.
- `src/shared/sse.ts:53` — an unparseable SSE data block returns `null` and is dropped by the caller; there is no visibility into lost events.

Some of these are intentionally best-effort shutdown paths, but none logs the failure, so post-hoc diagnosis is impossible. This is baseline behavior, not a platform deliverable.

### 3.3 Dead code / unused contract surface

- `src/shared/types.ts:4` — `TaskPhase` includes `"pending"`, which no landed code ever produces or handles (only `scheduling`, `starting`, `running`, terminal phases appear).
- `src/shared/types.ts:97` (`K8sPodSummary.uid`) is populated by `src/orchestrator/k8s-client.ts:47` but never consumed anywhere in the landed manager, server, reaper, or tests. The plan's UID binding requirement is therefore absent, not merely unused.
- `K8sPodSummary.labels` is populated and never read; the reaper reads only `annotations["omo.dev/expires-at"]` (`src/orchestrator/manager.ts:479-486`).
- No exported-but-unused platform contract modules exist because the platform modules do not exist.

### 3.4 Tests that cannot fail / junk tests

- `test/orchestrator-k8s-e2e.test.ts:201` (`setTimeout 700ms`), `:224` (`1100ms`), `:248` (`250ms`) wait on reaper/timing windows rather than subscribing to the exact state transition. These tests can pass or fail by scheduling luck on a loaded machine and violate the project's no-fixed-sleep test discipline.
- The same file tests a mocked K8s API (`mockK8sServer`) against a real senpi daemon and real worker gateway, so it is neither a deterministic unit test nor a real-cluster integration test. It cannot detect K8s API-shape regressions and is not representative of the cluster gate.
- `test/orchestrator-k8s-e2e.test.ts:30` and `test/worker-real-senpi.test.ts:21` use `mkdtempSync("/tmp/...")`; on this Windows workstation that path resolves under the current drive root, not a guaranteed-writable POSIX `/tmp`, so the suite is not portable.
- No landed test covers: orchestrator bearer auth (the e2e server is created without `apiToken`), webhook retry/failure semantics, orphan-Pod reaper deletion, malformed SSE, duplicate task ID rejection, or concurrent submission. `normalizeSenpiPushRecord` is covered by only three branches (`test/worker-real-senpi.test.ts:113-149`).
- Only 6 legacy tests exist in total (3 orchestrator + 3 worker); the "real" worker tests depend on the installed senpi package and its private chunk layout, not on a stable public contract.

## 4. Explicitly not run (and why)

| Case | Status |
| --- | --- |
| `bun test test/` (legacy 6 tests) | **NOT RUN** — worktree has no `node_modules`; no dependency install or external network was performed in this bounded lane. No pass is claimed. |
| `bunx tsc --noEmit` / typecheck | **NOT RUN** — no `node_modules` / `bun-types` in the worktree. |
| `cd console && bun run build` | **IMPOSSIBLE** — no `console/` and 0 `.tsx` files. |
| `cd controlplane && go build ./... && go vet ./... && go test ./...` | **IMPOSSIBLE** — no `controlplane/`, no `go.mod`, 0 `.go` files. |
| Supabase local stack / migrations / `SELECT 1` / per-test schema | **NOT RUN** — no `supabase/` migrations or DB harness landed. |
| Docker image builds (`Dockerfile.controlplane`, new `Dockerfile.worker`) | **NOT RUN** — platform Dockerfiles absent; no build attempted. |
| K8s integration, Pod UID binding, gates 1–7, F3 real QA/browser matrix | **NOT RUN** — no control plane, no console, no gate artifacts. |
| Static review of quarantined wave1 `controlplane/` and `console/` | **EXCLUDED BY BRIEF** — untracked in another worktree; must not be counted as landed. |

## 5. Cleanup / resources

- No servers, containers, Pods, databases, temp directories, or long-running processes were started. Nothing to tear down.
- No secrets were used; no environment variables were read beyond standard `git`/shell operation.
- The only persistent write is this evidence file. Tracked worktree content remains at the verified commit.

## 6. Verdict

**F2: NOT MET — known gap, no pass.** The verified landed state at `1f744b07b143e9218ed9418faa36c4e4f001e484` contains no platform Go control plane, no console, and no Supabase migrations, so the F2 "Go/TS diffs" quality review cannot be satisfied; the legacy Bun baseline that is present shows the duplicated in-memory state paths, swallowed errors, unused contract fields, and sleep-based tests the platform plan is meant to remove. This report is a receipt of that gap, not an approval of F2, a wave gate, or a release.

## 附：任务 1 契约测试的评阅记录

- `controlplane/internal/contract/contract_test.go` 经两轮独立复验均判 false-positive（基准可刷新、转义标识符与 `eval` 可绕静态扫描），第三轮把审阅版模块的 SHA-256 写入测试常量。该改法从结构上封死"刷新基准"路径，但未再获得独立确认，故不计入交付。
- 详见 task-1-recovery-gate-review.md 与 task-1-recovery-gate-review-2.md。
