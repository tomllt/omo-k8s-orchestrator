# F4 - Ideal-state fidelity (omo-orchestration-platform-v1)

- Date: 2026-12-06
- Lane: final evidence, one pass, no delegation, no source edits, no commit/push/merge, no secrets.
- Dedicated worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-final`
- Verified commit: `1f744b07b143e9218ed9418faa36c4e4f001e484` (detached HEAD, `platform-v1-final`)
- Worktree state at start: clean (`git status --porcelain=v1` empty).
- Authoritative plan: read in the main checkout only to identify statuses and requirements; every command and every code reference below was produced in the final worktree.
- Only persistent write from this lane: this file.

## Verdict

**VERDICT: NOT ACCEPTED.** Actual acceptance is met by **0 of 7** ideal-state rows (IS-1..IS-7) and **0 of 4** milestone exit criteria (M1..M4). The landed commit contains only the legacy Bun baseline and the M0 documentation/contract assets; none of the v1 platform modules, persistence, API, console, gates, or required evidence files are landed. **Release approval is not granted and is not implied by this report.**

## What is actually landed

`git show --stat --oneline HEAD` reports 31 files / 5605 insertions. Top-level tracked directories are `.omo`, `docker`, `k8s`, `src`, `test`, `testdata`. The only evidence file in the tree is `.omo/evidence/omo-orchestration-platform-v1/task-41-m0.md`.

Landed assets relevant to v1 are limited to:

- M0 contract documents: `.omo/plans/m0-signoff.md`, `.omo/plans/omo-orchestration-platform-v1.md`, `.omo/prd/omo-orchestration-platform-prd.md`, `.omo/plans/check-m0.mjs`, `.omo/evidence/omo-orchestration-platform-v1/task-41-m0.md`.
- One contract fixture: `testdata/contracts/template-v3.schema.json`.
- The legacy Bun implementation and its demo surface: `src/orchestrator/*`, `src/worker/*`, `src/shared/*`, `K8s` manifests, `Dockerfile.orchestrator`, `Dockerfile.worker`, `test/*`, `docker-compose.yml`.

Not present at all: `controlplane/`, `supabase/`, `console/`, any `go.mod`/`*.go`, `Dockerfile.controlplane`, `scripts/gates-m1.sh`, `scripts/drill.sh`, `scripts/db-test.sh`, and every required gate/QA evidence file except the M0 receipt.

Quarantine handling: the authoritative plan in the main checkout marks the implementation todos as in progress (`[~]` for 1-40 and 42-47) and task 41 as `[x]`; the landed plan still shows all implementation items unchecked. Those uncommitted plan statuses and any wave-1 artifacts outside this worktree are **not** counted as landed. This report counts only files reachable from `1f744b07b143e9218ed9418faa36c4e4f001e484`.

During this pass another final-wave lane created the untracked file `.omo/evidence/omo-orchestration-platform-v1/F2-quality.md` in this worktree. It is not authored by this lane, is not reachable from the verified commit, and is not counted as evidence here.

## Ideal state 1:1 (IS-1..IS-7)

Each row below uses the delivering todos and proving-evidence paths defined in the plan's `Success criteria` table and `Scope > Affected user and ideal state` section. "Landed behavior" is what the verified commit actually contains.

| Row | Delivering todos | Required proof (plan) | Landed behavior and evidence | Actual acceptance |
| --- | --- | --- | --- | --- |
| IS-1 Submit is persistent; kill/restart keeps the task, no state regression, no duplicate execution | 3, 5, 9, 12, 14, 16, 21, 27, 42 | `gates-m1.json`, `gates-m2.json`, `task-21-idem.txt` | Only legacy in-memory state exists: `src/orchestrator/manager.ts:49` (`new Map<string, InternalTaskEntry>()`), task inserted into the Map at `:177`, and the Pod is created synchronously inside submit at `:180`. There is no Postgres/Supabase schema, no attempt/intent persistence, no restart adoption, and no duplicate-execution guard. A full-text search for `postgres|pgx|database|supabase` in `src`, `test`, Dockerfiles and `k8s` returns nothing. | **NOT MET** - no persistence at all; all required proof files missing |
| IS-2 Events resume exactly by `lastEventId`; gaps are explicit | 5, 6, 7, 15, 18, 27, 36, 37, 46 | `task-15-worker.txt`, `gates-m2.json`, `task-37-release-sse.txt` | Events use a process-local counter: `src/shared/sse.ts:3-4` formats `id: ${event.seq}`, `src/orchestrator/manager.ts:111` assigns `seq: ++entry.seq`, and `manager.ts:88-105` replays from the in-memory `entry.events` array. `grep -rni 'last-event-id' src test` returns nothing; there is no durable cursor, replay table, retention waterline, or gap event. | **NOT MET** - no durable cursor or resume path |
| IS-3 State is explainable (actor plus evidence per phase); terminal state cannot be overwritten by late observations | 5, 16, 17, 29, F3 | `F3-qa/transition-evidence.json`, `task-17-terminal.txt` | Phase is a mutable in-memory field: `src/orchestrator/manager.ts:158` (`phase: "scheduling"`), `:203` (`starting`), `:223` (`running`), `:342` (`record.phase = phase`). There is no `audit_log`, no transition evidence, no task-version/fence guard, and no terminal immutability. `grep -rni 'audit' src test` returns nothing. | **NOT MET** - no actor/evidence trail and no terminal guard |
| IS-4 Execution is bounded by separate queue/start/run deadlines; capacity shortage is visible as queueing | 3, 9, 10, 11, 16, 22, 27, 30, 37 | `task-11-clocks.txt`, `gates-m2.json`, `task-37-drill.json` | Submit goes straight to `scheduling` and awaits `createPod` (`src/orchestrator/manager.ts:158`, `:180`); only a single execution deadline/idle timer exists. `grep -rniE 'queued_deadline|start_deadline|run_deadline|queue_reason' src test` returns nothing, and there is no queue-position or capacity-observation path. | **NOT MET** - no three clocks and no queue-reason model |
| IS-5 Delivery is confirmable: artifacts downloadable and verifiable; delivery counts only after human review acceptance | 13, 25, 26, 31, 37, 42, 44 | `task-37-drill.json`, `task-25-artifacts.txt`, `task-31-review.txt` | No artifact, object-storage, delivery-contract, review, or acceptance code exists. `grep -rniE 'artifact|review' src test` returns nothing; the Worker returns output in the in-memory event stream (`src/worker/gateway.ts:117-145`). | **NOT MET** - no artifacts, checks-report index, or review workflow |
| IS-6 Least privilege: in-Pod code cannot obtain control-plane credentials; cross-project data is invisible | 13, 15, 16, 20, 28, 37, 41, 42, 43, 44 | `task-37-release-gate5.json`, `task-20-tighten.txt`, `task-43-jwt.txt` | The legacy design contradicts the target: `src/orchestrator/pod-spec.ts:33-35` injects `WORKER_API_TOKEN` into the Worker env; `src/orchestrator/server.ts:45` accepts a single shared Bearer token; `k8s/worker-networkpolicy.yaml:10-19` declares Ingress only with no Egress allowlist; `grep -rn 'automountServiceAccountToken|Egress' src k8s` finds no declaration. There is no project membership, JWT verification, or per-attempt identity. | **NOT MET** - legacy shared token and default service-account posture remain |
| IS-7 Console is trustworthy: 8 pages usable at 1280 and 390; timeline survives weak network | 8, 28, 30, 32, 33, 34, 35, 36, 43, 45, F3 | `F3-qa/route-matrix.json`, `F3-qa/task-diagnostics.json`, `task-45-fetchstream.txt`, `task-36-stream.txt` | `console/` does not exist in the verified commit. There is no page, authenticated fetch stream, resumable client, or screenshot evidence. | **NOT MET** - no frontend at all |

## Milestone exit criteria (M1..M4)

Criteria are taken from PRD section 15.2 (lines 941-947) and section 16 (lines 972-980), plus the plan's milestone exit sections.

| Milestone | Exit criteria | Required evidence | Landed evidence | Actual acceptance |
| --- | --- | --- | --- | --- |
| M0 (prerequisite) | M0 decision record and frozen version | `.omo/plans/m0-signoff.md` with version, signatories, six sections; `task-41-m0.md` | Signed record `v1.0-M0.1` (2026-12-05) and M0 receipt are landed. Blob SHA-256 for the signoff (`2bee2685...`) and template schema (`e625aed4...`) match the receipt; PRD blob (`9d60796a...`) and the checkbox-normalized plan blob (`5fe689c2...`) match the signoff. The automated checker was **not re-run** because `node_modules` is absent and installing dependencies is outside this lane's write boundary; with `--no-install` it exits 1 with `Cannot find package 'ajv'`. | **MET as signed documentation**; checker runtime **NOT REPRODUCED** |
| M1 | Persistent loop and admission delivered; **gates 1, 2, 5 pass** in a real environment | `gates-m1.json` with runtime, Pod UID/attempt snapshots, cursor sequences; task 14 and wave-1 code | `controlplane/`, migrations, scripts and all gate code are absent. `gates-m1.json` is missing; task 14 is open. No real-environment drill exists. | **NOT MET** - M1 not entered |
| M2 | Execution semantics delivered; **gate 3 passes** (abort is never reported as success) | `gates-m2.json`; `go test ./internal/gates/ -count=1` | No `internal/gates`, no template execution, no terminal decision, no sanitization/cancel/artifact code. `gates-m2.json` is missing; task 27 is open. Only the M0 input schema `testdata/contracts/template-v3.schema.json` is landed, which is not an implementation. | **NOT MET** - M2 not entered |
| M3 | Authz, audit, review, diagnostics delivered; **gates 4 and 7 pass** (cross-project denial with audit; write visible in audit within 60s) | `gates-m3.json`; `TestM3Gate4`, `TestM3Gate7` on real Auth and DB | No Auth integration, membership model, audit API, diagnostics API, or review API. `gates-m3.json` is missing; tasks 35 and 43 are open. | **NOT MET** - M3 not entered |
| M4 | Real drill: two whitelisted projects, 20 real tasks including one capacity shortage and one eviction; north-star and guardrail baseline; published pinned images; legacy retirement and ops guide | `baseline.json`, `task-37-drill.json`, `task-37-release-gate5.json`, release records, `task-39-retire.txt`, `task-40-ops.md`; gate 6 | No drill scripts, cluster evidence, metrics endpoint, images, retirement, or operations guide. `baseline.json` is missing; tasks 37, 38, 39, 40 and 44 are open. | **NOT MET** - M4 not entered |

Milestone entry rules also fail: M2 requires an M1 exit record, M3 requires M2, and M4 requires M3 (PRD line 980: every milestone needs a real-environment drill, not unit tests alone). None of those records exist.

## Known gaps ledger

All shortfalls above are already owned by open implementation todos in the authoritative plan. Open implementation IDs: **1-40 and 42-47** (46 open IDs). Task 41 is complete and its M0 documents are landed; task 47 is the separate task-1 harness follow-up and remains open. F1-F3 are also open and their evidence files are missing, but they belong to other final-wave lanes and are not adjudicated here.

This report deliberately adds **no new `- [ ] N.` rows**: every IS/M shortfall maps to an existing open todo above, and this lane's brief forbids re-queueing those same IDs. The gap ledger is therefore the existing open-ID set, not a duplicate task list.

## Commands run and observed results

All commands were run in the dedicated final worktree.

| Command | Observed result | Use |
| --- | --- | --- |
| `git rev-parse HEAD` | `1f744b07b143e9218ed9418faa36c4e4f001e484` | Commit identity |
| `git status --porcelain=v1` | empty (exit 0), before this lane's report write | Clean start |
| `git worktree list` | final worktree at `1f744b0 (detached HEAD)` | Dedicated worktree confirmed |
| `git show --stat --oneline HEAD` | 31 files, 5605 insertions | Landed scope |
| `git ls-tree -d --name-only HEAD` | `.omo docker k8s src test testdata` | No new module directories |
| `git ls-tree -r --name-only HEAD \| grep -E '^(controlplane\|supabase\|console)/'` | `(none)` | No v1 modules landed |
| `for d in controlplane supabase console node_modules; do ...; done` | `ABSENT` for all four | No implementation and no installed deps |
| `find . -name 'go.mod' -o -name '*.go' -o -name 'Dockerfile.controlplane'` | no output | No Go module or v1 image build |
| `find .omo/evidence -type f` | only `task-41-m0.md` | No gate/QA evidence |
| existence loop over 27 required files (`gates-m1.json`, `gates-m2.json`, `gates-m3.json`, `baseline.json`, `task-15-worker.txt`, `task-17-terminal.txt`, `task-20-tighten.txt`, `task-21-idem.txt`, `task-25-artifacts.txt`, `task-31-review.txt`, `task-36-stream.txt`, `task-37-drill.json`, `task-37-release-gate5.json`, `task-37-release-sse.txt`, `task-39-retire.txt`, `task-40-ops.md`, `task-43-jwt.txt`, `task-45-fetchstream.txt`, `task-11-clocks.txt`, `F3-qa/*.json`, `F1-compliance.md`, `F2-quality.md`) | `MISSING` for every listed file | Proving evidence absent |
| `git show HEAD:<path> \| sha256sum` for signoff/schema/PRD/plan | signoff `2bee2685...`, schema `e625aed4...`, PRD `9d60796a...`; plan raw `4a384b7d...`, checkbox-normalized `5fe689c2...` | Signed-content integrity verified (normalization matches the M0 checker's own rule) |
| `bun --no-install .omo/plans/check-m0.mjs` | exit 1: `Cannot find package 'ajv'` | M0 checker runtime not reproducible without installing deps |
| `bun --no-install test test/` | 0 pass, 2 fail: `Unable to locate @code-yeongyu/senpi dist/bundle/cli.js` | Legacy tests could not run cleanly; this is dependency absence, not acceptance evidence |
| `grep -rni 'last-event-id' src test` | `(none)` | IS-2 absent |
| `grep -rniE 'postgres\|pgx\|database\|supabase' src test Dockerfile.* k8s` | `(none)` | IS-1 absent |
| `grep -rni 'audit' src test` | `(none)` | IS-3 absent |
| `grep -rniE 'artifact\|review' src test` | `(none)` | IS-5 absent |
| `grep -rniE 'queued_deadline\|start_deadline\|run_deadline\|queue_reason' src test` | `(none)` | IS-4 absent |
| `grep -rn 'automountServiceAccountToken\|Egress' src k8s` | `(no automountServiceAccountToken/Egress declarations)` | IS-6 absent |
| `git tag -l` | empty | No `m1-persist`, `m2-execute`, `m3-authz`, or `m4-drill` tag |
| `bun --version` / `go version` / `docker --version` | Bun 1.4.2; go1.27.1 windows/amd64; Docker 29.9.2 | Toolchain observed, not exercised |

## Could not run (precise reasons)

- Go contract, store, events, SSE, API, authz, audit, gates and server tests (`go test ./... -count=1`, `go build ./...`, `go vet ./...`): **not run - zero Go files and no `go.mod` in the verified tree.**
- Migration application and DB fixture checks (`bash scripts/db-test.sh`, `db:cli`, `TEST_DATABASE_URL` checks): **not run - no `supabase/`, no scripts, no test database configured.**
- Console build/tests/screenshots (`cd console && bun run build`, `bun test src/lib/stream.test.ts`, 1280/390 captures): **not run - no `console/` directory.**
- M1/M2/M3/M4 gate suites and drills (`scripts/gates-m1.sh`, `go test ./internal/gates/`, `scripts/drill.sh`): **not run - scripts, suites, cluster evidence and the implementation they exercise are absent.**
- Image builds and rollout checks (`Dockerfile.controlplane`, pinned images, `kubectl rollout status`): **not run - no v1 Dockerfiles, no published images, no release records.**
- Real HTTP/SSE probes (`curl -N -H 'Last-Event-ID: ...'`), Supabase/Auth flows, cross-project JWT matrix, browser QA: **not run - no running control plane, database, Auth environment, or console.**
- M0 checker with dependencies installed: **not run** - the clean worktree has no `node_modules`; the allowed write boundary is this evidence file, so no install was performed. Independent digest verification did pass.

No cluster, database, Auth endpoint, or network service was contacted; no credentials or secrets were used.

## Resources and cleanup

No containers, Pods, databases, servers, PTYs, or background processes were started by this lane. So there is nothing to tear down. The only repository write is this report; the pre-existing untracked `F2-quality.md` belongs to a concurrent lane and was neither modified nor counted. The temporary plan dump used for the digest recomputation was removed (`/tmp/plan-head.md`).

## Final verdict

**NOT ACCEPTED.** The landed state satisfies only the M0 documentation prerequisite, with its automated checker not reproduced in this clean worktree. All seven ideal-state rows and all four milestone exits are unmet, every required gate/QA artifact is missing, and the only executable legacy behaviors directly contradict the target ideal state (in-memory state, process-local event sequence, shared token, no queue deadlines, no artifacts/review, no console). Release approval remains withheld.
