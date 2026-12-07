# F3 Real Manual QA — UNAVAILABLE / NOT EXECUTABLE (known gap, not a pass)

- Lane: F3 "Real manual QA" (final verification wave), evidence lane only.
- Task: `st_01a24772`; parent session `01a24690-e96e-70ae-82fa-74cb3370858b`.
- Date: 2026-12-05.
- Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-final`
- Landed commit: `1f744b07b143e9218ed9418faa36c4e4f001e484` (detached HEAD verified).
- Authoritative plan read from main checkout only: `.omo/plans/omo-orchestration-platform-v1.md`, F3 card at "Final verification wave".
- **Report verdict: F3 ACCEPTANCE NOT MET — NOT EXECUTABLE.** Documented unavailable/known gap only; this is not an F3 pass, not a gate approval, and not a release approval.

## Constraints honored

- No source edits, commits, pushes, merges, or secrets.
- No Docker/daemon start, no remote environment, no cluster mutation.
- No fake pages, screenshots, fixtures, or substituted payloads.
- No external or offensive workflow exercised.
- No runtime resources created (no containers, pods, databases, servers, browsers, or test accounts).
- Single persistent write: this file.
- Bounded to one pass; no broad probes beyond the exact checks recorded below.

## Verified landed state (commands and results)

Executed in the dedicated final worktree.

| # | Command | Result |
| --- | --- | --- |
| 1 | `git rev-parse HEAD` | `1f744b07b143e9218ed9418faa36c4e4f001e484` — matches the verified landed commit. |
| 2 | `git status --porcelain` | Empty — clean tree before this evidence write. |
| 3 | `for d in controlplane console supabase scripts .omo; do [ -e "$d" ] && echo "PRESENT $d" \|\| echo "ABSENT $d"; done` | `ABSENT controlplane`; `ABSENT console`; `ABSENT supabase`; `ABSENT scripts`; `PRESENT .omo`. |
| 4 | `node -e "require('./package.json').scripts"` (key listing) | `start:worker,start:orchestrator,test` — no `db:cli`, no migration or QA entrypoint. |
| 5 | `ls -1` (top level) | `Dockerfile.orchestrator`, `Dockerfile.worker`, `README.md`, `bun.lock`, `docker`, `docker-compose.yml`, `k8s`, `package.json`, `src`, `test`, `testdata`, `tsconfig.json`. |
| 6 | `ls -1 k8s` | `namespace.yaml`, `orchestrator-deployment.yaml`, `rbac.yaml`, `worker-networkpolicy.yaml` (legacy Bun control-plane manifests only; no delivered v1 platform surface). |
| 7 | `ls -1 src` | `orchestrator`, `shared`, `worker` (legacy Bun sources; no v1 Go service or console app). |
| 8 | `ls -1 test` | `orchestrator-k8s-e2e.test.ts`, `worker-real-senpi.test.ts` (legacy tests). |
| 9 | `ls -R .omo/evidence` | Only `omo-orchestration-platform-v1/task-41-m0.md` exists. No prior F3 artifacts; no `F3-qa` content existed before this file. |
| 10 | `go version` | `go version go1.27.1 windows/amd64` (toolchain present). |
| 11 | `bun --version` | `1.4.2` (toolchain present). |
| 12 | `docker --version` | `Docker version 29.9.2, build a82e528` (client present; daemon/cluster never contacted). |

Planned implementation status corroboration: in the authoritative plan, implementation todos are marked `[~]` (not complete) and no F3 evidence directory/artifacts were landed. The landed commit is the initial local baseline, not the platform v1 delivery.

## Required apps and entrypoints — availability checks

Every check below was run directly in the final worktree; the negative result is the evidence.

| F3 requirement | Exact check | Observed result | Acceptance met? |
| --- | --- | --- | --- |
| Task-4 locked `db:cli` entrypoint | `scripts/db-test.sh` existence; `package.json` scripts listing | `bash: scripts/db-test.sh: No such file or directory`; scripts are `start:worker,start:orchestrator,test` | NO |
| Local Supabase stack + migrations (`supabase/migrations`, 14 tables) | `ls supabase/migrations` | `ls: cannot access 'supabase/migrations': No such file or directory` | NO |
| Go control plane (`controlplane/`, `cmd/controld`, `/healthz`, `/readyz`, `/api/v1/...`) | `cd controlplane`; `cd controlplane && go build ./...` | `cd: controlplane: No such file or directory` (both) | NO |
| Console app (8 routes, 1280/390 layouts) | `cd console && bun run dev` | `cd: console: No such file or directory` | NO |
| Real Auth/JWT role login (admin/owner/submitter/reviewer) | Derived from Supabase + control plane absence; no app exists to authenticate against | No Auth deployment, no JWT-issuing surface, no role fixtures | NO |
| Real task submission, timeline, restart-resume | Governed by the absent Go API/SSE/DB entrypoints above | No endpoint to submit or stream; no DB to persist | NO |
| Real K8s execution (attempt binding, Pod UID, terminal states) | `ls k8s` | Only legacy manifests; no v1 dispatch/reconciler/worker-adapter delivery in this tree | NO |
| Webhook test receiver delivery | Requires todos 20/26 delivery | No webhook delivery code/endpoint present | NO |
| Signed artifact download (patch/report) | Requires task 25 delivery | No artifact service or storage present | NO |
| Platform settings API + audit search | Requires tasks 29/30 delivery | No `/api/v1/platform/settings` or `/api/v1/audit` implementation present | NO |

Tool availability (Go, Bun, Docker client) does not change any row above: the deliverable applications and their entrypoints are absent from the landed tree.

## F3 scenario inventory — status per card item

Legend: `NOT EXECUTABLE` = required apps/entrypoints absent from the landed tree; no substitute fixtures were used, because the card forbids fake pages/fixtures and there is no delivered app or database to exercise.

### 1. QA baseline boot + submit + restart resume — NOT EXECUTABLE
Required: real Supabase via the task-4 `db:cli` entry, Go control plane, console, role login, real task submission, timeline observation, stop/restart mid-run, resume by original cursor.
Blocked by: no `supabase/`, no `controlplane/`, no `console/`, no `db:cli`, no database, no Auth.
Acceptance met: NO.

### 2. Eight pages x two widths = 16 route cases — 0/16 EXECUTABLE, 0/16 ACCEPTED
Required per case: main content visible, listed actions usable, `scrollWidth <= clientWidth`, primary buttons not clipped; at least 16 identified screenshots; `route-matrix.json` with 16 passing records each linked to route/role/width/content+action assertions/screenshot.

| # | Route (page) | Role | Width | Status |
| --- | --- | --- | --- | --- |
| 1 | Project list (项目列表) | project member | 1280px | NOT EXECUTABLE |
| 2 | Project list (项目列表) | project member | 390px | NOT EXECUTABLE |
| 3 | Project overview (项目概览) | project member | 1280px | NOT EXECUTABLE |
| 4 | Project overview (项目概览) | project member | 390px | NOT EXECUTABLE |
| 5 | Task list (任务列表) | project member | 1280px | NOT EXECUTABLE |
| 6 | Task list (任务列表) | project member | 390px | NOT EXECUTABLE |
| 7 | Task submit (任务提交) | submitter | 1280px | NOT EXECUTABLE |
| 8 | Task submit (任务提交) | submitter | 390px | NOT EXECUTABLE |
| 9 | Task detail (任务详情) | submitter + reviewer permissions | 1280px | NOT EXECUTABLE |
| 10 | Task detail (任务详情) | submitter + reviewer permissions | 390px | NOT EXECUTABLE |
| 11 | Template detail (模板详情) | project member | 1280px | NOT EXECUTABLE |
| 12 | Template detail (模板详情) | project member | 390px | NOT EXECUTABLE |
| 13 | Approval center (审批中心) | reviewer | 1280px | NOT EXECUTABLE |
| 14 | Approval center (审批中心) | reviewer | 390px | NOT EXECUTABLE |
| 15 | Platform settings (平台设置) | platform admin | 1280px | NOT EXECUTABLE |
| 16 | Platform settings (平台设置) | platform admin | 390px | NOT EXECUTABLE |

`route-matrix.json`: absent by design; 16 passing records cannot exist. No screenshots were taken (would be fabricated).
Acceptance met: NO (0 of 16).

### 3. Full-chain redaction across events/audit/diagnostics/SSE/webhook/artifacts — NOT EXECUTABLE
Required: a real task producing deterministic patch/report, injected sentinels and simulated secrets in prompt/tool output, then per-surface non-empty checks (same-task events and audit, diagnostics and task detail 200 with body, SSE receipt, non-empty webhook body captured by a whitelist receiver, downloadable non-empty patch/report), then zero hits of both test strings and raw reasoning fields.
Blocked by: no tasks/events/audit DB, no SSE endpoint, no webhook delivery, no artifact store/download, no diagnostics API.
Acceptance met: NO.

### 4. Transition evidence in a real cluster — NOT EXECUTABLE
Required: block scheduling so Pod UID binds while task stays `queued`; release capacity; same UID schedules; image-ready evidence; accept and run to terminal; query `/api/v1/audit` for `state_transition`; assert `attempt_bound` unmarked, earlier `progress_note` for `queued→starting`, later `task_started` for `starting→running` with different task versions/cursors; verify trigger identity and evidence references.
Blocked by: no control plane, dispatch/reconciler, cluster deployment for v1, audit API, or event store.
Acceptance met: NO.

### 5. Query routes: attempts + events, cross-project isolation — NOT EXECUTABLE
Required: member JWT on real attempts route compared with bound Pod name/UID; two consecutive events pages via exclusive `after` + `limit` compared by cursor; a second project's JWT receives 403 with no try/event data for both identical URLs.
Blocked by: no JWT, no routes, no Pods, no events.
Acceptance met: NO.

### 6. Diagnostics browser acceptance — NOT EXECUTABLE
Required: real member login; open completed and start-failed task details at 1280px and 390px; record actual diagnostic requests and 200 responses; compare UI four-segment timings/failure point; start-failure shows run segment as "did not occur"; screenshots linked to that width's task-detail acceptance; no JWT recorded.
Blocked by: no console, no detail page, no diagnostics API, no task data.
Acceptance met: NO.

### 7. Admin acceptance — NOT EXECUTABLE
Required: real platform-admin JWT creates the first project on an empty DB; browser platform settings shows authorized data; ordinary project member is denied the same page and data API; evidence records requests, status codes, roles, no JWT.
Blocked by: no Auth, no first-project creation flow, no platform settings page/API, no audit search.
Acceptance met: NO.

## Evidence artifacts required by F3

The following were not produced, because producing them without the delivered apps would require fabricated pages/screenshots/fixtures, which this lane explicitly forbids:

- `route-matrix.json` (16 passing records) — absent.
- At least 16 page/width screenshots — none.
- Restart-resume record — none.
- `redaction-surfaces.json` — absent.
- `transition-evidence.json` — absent.
- `task-queries.json` — absent.
- `task-diagnostics.json` — absent.
- `platform-admin.json` — absent.

## What was not run (precise)

- Not run: Supabase stack init/start, migration apply/reset, `SELECT 1`.
- Not run: `go run ./cmd/controld`, `go build ./...` in `controlplane`, `go test ./...` (no Go module/app in tree).
- Not run: `cd console && bun run dev|build` (no console directory).
- Not run: `scripts/db-test.sh`, any `db:cli` command (entrypoint absent).
- Not run: real task submission, SSE stream, restart-resume, timeline observation.
- Not run: any browser session, any 1280px/390px rendering, any screenshot.
- Not run: any cluster deployment, Pod creation, attempt binding, schedule block/release, or terminal-state observation.
- Not run: Auth login, JWT issuance, role grant/revoke, cross-project 403 probes.
- Not run: webhook receiver capture, artifact checksum/download verification, diagnostics API comparison.
- Not run: Docker daemon interaction or remote environment (prohibited).
- 16 of 16 route cases not executable; 0 of 16 accepted.

## Resources and cleanup

- Runtime resources created: none (no containers, Pods, DBs, servers, browser profiles, accounts, queues, or files other than this evidence file).
- Nothing to clean up. If a daemon/stack already existed on the host, it was not started or modified by this lane.
- Worktree remains detached at `1f744b07b143e9218ed9418faa36c4e4f001e484`; this lane added only this untracked evidence file. During final status verification, `.omo/evidence/omo-orchestration-platform-v1/F2-quality.md` appeared concurrently from another lane; it was not created or modified by this lane.

## Verdict

**F3 NOT PASSED — UNAVAILABLE / NOT EXECUTABLE in the landed tree.** The verified landed commit contains only the legacy Bun baseline and M0 planning evidence; every app, entrypoint, database, Auth surface, cluster delivery, and evidence artifact required by the F3 card is absent. No F3 acceptance criterion was met. Nothing in this report constitutes gate approval, release approval, or a substitute for re-running F3 after the platform implementation lands.
