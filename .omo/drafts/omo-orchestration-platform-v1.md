---
slug: omo-orchestration-platform-v1
status: plan-written
intent: clear
review_required: true
plan_path: .omo/plans/omo-orchestration-platform-v1.md
plan_sha256: eb365a0730493263b98fa21bb6a62d188153eccdfe2ab0d8da5f91dc9294e74d
review_round_id: omo-orchestration-platform-v1-r43-eb365a07
review_round_limit: null
round_status: active
pending-action: none — approved
review:
  plan_reviewer:
    status: approved
    workspace_root: 'C:\Users\Administrator\workspaces\github-tomllt\omo-k8s-orchestrator'
    runtime_home: 'C:\Users\Administrator\.omo\agent'
    target: .omo/plans/omo-orchestration-platform-v1.md
    round_id: omo-orchestration-platform-v1-r43-eb365a07
    plan_sha256: eb365a0730493263b98fa21bb6a62d188153eccdfe2ab0d8da5f91dc9294e74d
    launch_id: st_01a24c06
    session: st_01a24c06
    lane: category deep-high (read-only reviewer contract, not the registered plan-reviewer agent)
    lane_history:
      - launch: st_01a24b9e | agent: oracle | result: failed after 893ms, 0 tool calls | reason: 'OpenAI API error (402)' from the provider, no review produced
      - launch: st_01a24b9f | agent: category deep-high | result: cancelled before verdict - the plan file changed after launch, so the round was bound to a stale digest
      - launch: st_01a24ba2 | agent: category deep-high (zai-coding-cn/glm-5.3) | result: failed after 15m58s, 15 tool calls, 'The operation was aborted.', no verdict
      - launch: st_01a24bb1 | agent: oracle on anthropic/claude-opus-5-5, bounded reading budget | result: completed in 6m27s, [REJECT] with 8 blockers (contract, decomposition, graph, verifiability)
      - launch: st_01a24bc0 | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 7m42s, [REJECT] with 6 blockers (compound red for 73, command recording missing on 23, five not six command edges, 30-vs-159 start segment, 115 baseline and north-star ownership, digest source for the download check)
      - launch: st_01a24bcc | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 6m37s, [REJECT] with 4 blockers (row 15 ran a whole file, 115 contradicted itself, command events missing everywhere, 159 vs 91 trigger set) plus 4 advisory notes
      - launch: st_01a24bd5 | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 5m46s, [REJECT] with 6 blockers (unsigned expires_at column, 409 on the download route, 104 pre-implementing 179, command events without an implementing row, row 52 red with two expectations, wrong SRE authorization source)
      - launch: st_01a24bdd | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 4m10s, [REJECT] with 3 blockers (unsigned internal_error code, 184's red already green after 107, rejection branch still attributed to the wrong rows)
      - launch: st_01a24be2 | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 5m42s, [REJECT] with 4 blockers (101 duplicated 23 and cited a dependent row, 162/185 were test commits that had to implement, 178's red already green after 103, the signed cancel_requested->running edge had no implementing row)
      - launch: st_01a24beb | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 6m6s, [REJECT] with 3 blockers (terminal cancel duplicated across 24/103/178, stop proof contradicted M0 §3, 101 carried two unverified signed behaviours)
      - launch: st_01a24bfa | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 5m23s, [REJECT] with 5 blockers (101 swapped 190/191, cancelled terminal state unowned, 190 and 102 reds could not fail, cleanup-failure recording had no row)
      - launch: st_01a24c02 | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 3m47s, [REJECT] with 1 blocker (row 192 crossed a wave and left both its record location and its read surface unspecified) plus one advisory on the attempt terminal state
      - launch: st_01a24c06 | agent: oracle on anthropic/claude-opus-5-5 | result: completed in 3m0s, [APPROVE] on eb365a07 (192 rows); three non-blocking notes left as follow-ups, no further edits made so the approval stays bound to this digest
    result: '[APPROVE] round 43 on digest eb365a07 — plan approved as written'
approach: 已获准优化计划；本轮仅修订计划与验证记录，不执行产品任务。
---

# Draft: omo-orchestration-platform-v1

## Affected user and ideal state

Affected users: (a) 提交任务的开发工程师 - Web 提交、看时间线、取消、审阅接受; (b) 集群/平台运维 - 部署控制面、观察容量与清理; (c) 下游自动化与 agent - 通过 API 提交、按游标回放事件、下载产物; (d) 仓库所有者 - 关心并发写入是否互相破坏.

- IS-1 | 提交即持久: 任何时刻杀掉控制面进程, 重启后任务仍在, 状态不倒退、不重复执行 | 进程内 Map 的状态在 Pod 生命周期之外不可信
- IS-2 | 事件可续传: 断线重连用 lastEventId 精确续上, 不重不漏, 缺口显式可见 | 时间线是用户判断"还在动还是卡死"的唯一依据
- IS-3 | 状态可解释: 每个 phase 都能说出由谁、基于哪条证据推进, 终态不可被后到的观测覆盖 | 静默覆盖会让失败看起来像成功
- IS-4 | 执行有边界: 排队/启动/运行三段各自有截止时间与失败原因; 集群放不下时显示"排队中"而非"运行中" | 假运行会让人白等并误判容量
- IS-5 | 交付可确认: 产物可下载且可校验, 人工审阅接受后才算交付 | 自动化平台的信任来自可核对的产出
- IS-6 | 权限最小: Pod 内拿不到控制面凭证; 跨项目不可见 | 一次越权就是全库泄露
- IS-7 | 控制台可信: 8 个页面在 1280 与 390 宽度都可用, 弱网下时间线不崩 | 用户就在这里工作

Gaps:
- GAP-1 | 任务与事件状态全在进程内 Map (src/orchestrator/manager.ts:49, src/worker/gateway.ts:39) | 重启即全丢 | T3,T4,T14
- GAP-2 | 事件只有内存 seq 计数 (src/shared/sse.ts:3-4, src/orchestrator/manager.ts:91-121) | 无持久游标, 无法续传 | T5,T6,T15
- GAP-3 | 无 attempt 概念, Pod 名不可在丢失响应后认领 (src/orchestrator/pod-spec.ts:33-36) | 重启即孤儿 Pod | T8,T9
- GAP-4 | 无准入/排队, 超容量直接建 Pod | 假运行、无排队原因 | T10,T11
- GAP-5 | agent_end 直接→completed (src/worker/senpi-rpc-client.ts:170, src/worker/gateway.ts:179) | 取消/重试/压缩续跑语义丢失 | T7
- GAP-6 | 无独立审计账本与对账 | 事件投影错误无法发现 | T16
- GAP-7 | 仓库无任何前端代码 | 无提交/时间线/审阅界面 | T24-T31
- GAP-8 | 控制面是 Bun/TS 单进程 (src/orchestrator/main.ts:1-26) | 无 Go 控制面骨架 | T1,T2
- GAP-9 | 无迁移体系、无 Auth、无 RLS | 表结构不可演进, 无身份 | T1,T20
- GAP-10 | 无产物存储与人工审阅 (PRD FR-51) | 交付不可确认 | T17,T18,T32,T33

## Components (topology ledger)

- C1 state | Go 控制面骨架 + 迁移体系 + Supabase 本地栈 | active | .omo/prd/omo-orchestration-platform-prd.md (13.1)
- C2 store | 持久状态机、状态迁移、围栏、终态不可覆盖 | active | src/orchestrator/manager.ts:133-191
- C3 events | 事件追加、按任务游标分配、有序回放、缺口标注 | active | src/shared/sse.ts:1-8
- C4 dispatch | attempt 生命周期、Pod 认领、reconciler、清理 | active | src/orchestrator/manager.ts:335-488
- C5 gateway | Pod 内 worker 适配层 (保留 Bun/TS), attempt 绑定、观测上报 | active | src/worker/gateway.ts:117-188
- C6 admission | 准入、排队、容量、项目并发与仓库写锁 | active | PRD 6.3, FR-4
- C7 console | 8 页控制台 + SSE 续传客户端 | active | PRD 10.1
- C8 authz | Supabase Auth/JWT、项目成员、最小权限、凭证边界 | active | PRD FR-19, FR-41
- C9 delivery | 产物存储下载、人工审阅接受、审计导出 | active | PRD FR-51, 12.3

## Open assumptions (announced defaults)

- A1 | 新控制面建在 controlplane/ 独立 Go module, 旧 Bun 控制面冻结保留到 M4 门禁通过后删除 | 可回滚, 允许两套并存对照 | 可逆
- A2 | 迁移文件走 supabase/migrations/*.sql, DDL 直接取自 PRD 13.1 | Supabase CLI 是官方演进路径 | 可逆
- A3 | 控制台与 API 同源托管 (Go 侧静态路由 + /v1), 不做独立网关 | 少一层部署 | 可逆
- A4 | 事件不回放给 Supabase Realtime; Realtime/PostgREST 不参与任务写入与时间线 | 它们与 FR-23 有序游标、FR-45 单写路径冲突 | 可逆
- A5 | 人工审阅以"接受/驳回 + 理由"两态落地, 不做多级审批流 | v1.0 只需交付确认 | 可逆
- A6 | 本地开发用 supabase start (Docker), 集成测试连 supabase_db 的 54322 端口 | 与生产同引擎 | 可逆

## Findings (cited)

- F1 worker 侧不可换语言: src/worker/senpi-rpc-client.ts:47-60 拉起 @code-yeongyu/senpi/dist/bundle/cli.js 并通过 Unix socket + HMAC 桥接, 该 SDK 是 JS 契约 → worker 适配层保留 Bun/TS.
- F2 现有控制面状态全进程内: src/orchestrator/manager.ts:49, src/worker/gateway.ts:39.
- F3 现有事件 seq 只是内存计数器: src/orchestrator/manager.ts:91-121, src/shared/sse.ts:3-4.
- F4 现有 Pod 名不含 attempt 身份: src/orchestrator/pod-spec.ts:33-36.
- F5 现有终态由观测直接决定: src/worker/senpi-rpc-client.ts:170-175, src/worker/gateway.ts:179-185, src/orchestrator/manager.ts:250-259.
- F6 现有 E2E mock 按名字覆盖 Pod 且不分配 UID: test/orchestrator-k8s-e2e.test.ts:49-99.
- F7 顾问结论(已核): 必须先冻结 task/attempt/command 身份与公开事件契约再动持久层; 必须"先提交意图再建 Pod", "先提交游标再发布"; 否则恢复路径靠猜、客户端会拿到数据库无法兑现的续传位.

## Decisions (with rationale)

- D1 范围 = 全量 v1.0 (35 条 P0, M1-M4). 理由: 7 条门禁须同时满足才能上线.
- D2 控制台 = 8 页全量. 用户选择.
- D3 测试 = 混合: 状态机/游标/幂等/围栏 TDD; K8s 集成与 UI 先实现后补.
- D4 控制面语言 = Go (net/http + chi 或 stdlib mux, pgx). 理由: client-go/reconciler 主场, 迭代快.
- D5 数据库 = Supabase Postgres, 用 Auth + Storage; 不用 PostgREST 写任务、不用 Realtime 推时间线.
- D6 前端 = Vite + React + TypeScript, 原生 EventSource.
- D7 worker 适配层保留 Bun/TS (F1); 控制面与 worker 之间仍是 HTTP + token.

## Scope IN

Go 控制面 (API/状态机/reconciler/SSE 回放/准入/审计), Supabase 迁移与 Auth 接入, worker 适配层改造 (attempt 绑定、观测上报、终态语义), 8 页控制台, 产物存储与审阅接受, 7 条门禁的可重复测试.

## Scope OUT (Must NOT have)

不改 senpi SDK 与 RPC 协议; 不引入 PostgREST 任务写接口; 不用 Realtime 推送时间线; 不做多级审批流/工单; 不做多集群联邦; 不做模板可视化编辑器 (只做选择与只读详情); 不改 K8s RBAC 之外的集群级资源; 不重写 worker 为 Go.

## Open questions

(none - all forks resolved: D1-D7)

## Approval gate

status: approved
approach: 在 controlplane/ 建 Go 服务, supabase/migrations 承载 14 张表, worker 适配层做 attempt 绑定与观测上报, console/ 建 Vite 应用; 按 M1->M4 分波, 每波结束跑对应门禁.

## Plan-consultant round 1 (2026-12-05)

Findings received: 11 BLOCKER / 20 MAJOR / 3 MINOR. Disposition applied to the plan:
- B1 event count: removed hardcoded 42; contract test asserts set equality with PRD 12.2 table.
- B2 clean-checkout order: task 1 now creates go.mod first; task 3/4 use bunx supabase init/start before reset.
- B3 uniqueness: cursor is PRIMARY KEY(task_id,cursor); artifacts UNIQUE(task_id,attempt_id,kind).
- B4 states/responses: removed submitted; 202 needs_classification/queued; 200 replay; 409 idempotency_conflict; PATCH keeps taskId.
- B5 routes: all /api/v1; added task 41 route inventory + M0 signoff.
- B6 execution ownership: added task 42 (checkout, credential delivery, template dispatch, independent checks).
- B7 adapter contract: task 15 now owns the Go receiver, dedupe, stale-UID rejection, restart test.
- B8 browser auth: added task 45 (fetch streaming; EventSource not the primary path); task 36 depends on it.
- B9 authz: added task 43 (JWT verification, least privilege, direct-access denial).
- B10 milestones/exits: added task 41 M0; gates bound to evidence in task 27/37.
- B11 deploy: added task 44 (Go image, manifests, rollout/rollback) before the drill.
- Majors addressed cheaply: repo_locks atomicity (task 10 note), pod naming from full attempt id, 403 code unification, retention task 46, preflight in Verification strategy, IS-6/IS-7 criteria extended.
- Remaining majors (metric scale, P1 UI conflicts, spend cap) are recorded as open M0 items in task 41, not silently dropped.

Round 1 (session st_01a24591) launched against 288d7c0dc142d509c603871fba31de9ec40d213abb877ccd8109762ae47b6b45 but the plan changed before it read; the round is INCONCLUSIVE by the hash-drift contract. Current plan hash 73f931d556a8b722b4b82692da81b8dc702549e7d41f9c77af6f901e4ce12e14; round 1 must be relaunched fresh.
Round 1 receipt (valid): session st_01a24592, round_id r1, plan_sha256 73f931d556a8b722b4b82692da81b8dc702549e7d41f9c77af6f901e4ce12e14. An earlier session st_01a24591 was spawned against a superseded hash and is void.

Round 1 findings folded (both sessions): stack-before-migration order (task 4 now bootstraps, task 3 depends on it), legal event names for the three clocks (task_rejected/task_failed_start/task_failed with reason), subscribe-before-replay handoff with TestHandoffRace, console fetch-stream scope, first-stream QA in 34 and disconnect QA in 36, 403 project_not_allowed in task 8 QA. New hash d6e473f511d1c33f3900e6b9be94c1caf49e997486636bf3e364657a0bc249a1; round 2 launched.

Fixed a 3/4 dependency cycle (4 bootstraps the stack, 3 applies migrations). Hash 5eaf58f14b3020a368ac55eef53607c01be3b520e2c7b95962878e8abdd374de.

Round 2 receipt: session st_01a24595, round_id r2, plan_sha256 5eaf58f14b3020a368ac55eef53607c01be3b520e2c7b95962878e8abdd374de.

Round 2 findings folded: clock timeouts use only 9.1 states (failed/failed_start with reasons), task 34 decoupled from 45 (seeded render), task 44 smoke uses /healthz shared by both versions. Hash 468586b8cb47c701502d756f509b499990ce608306e9b5eaa6a7914614daf6e4; round 3 launched.

Round 3 findings folded: task 8/9 split (submission 403 owned by 9), upstream gap detected at observation ingress with sourceSeq range, queue-timeout edge added to the M0 signoff and task 5/11 contract. Hash 08302138fa0bfab436f06bf2b3d108d48dba462c5c8ac829afafe08317c143d1.

Round 4 findings folded: 41->1 and 44->37 ordering, FR-35 download recorded as the single v1 scope exception (F1 updated), task 6 crash points split into pre-commit and post-commit. Hash 20e3adb504c6fd248a3f1aa92019282720d80b6fc5e3315fde58f1cb83fe3c62.

Round 5 findings folded: 41->1 enforced in the matrix, task 37 eviction asserts lost/attempt_lost with no auto-replacement (FR-21 deferred), GET project detail/task list/task detail assigned to tasks 8/9 and consumed by 33/34 with real auth data. Hash f83342f3df7f1be1999a755d15e2a1e38c974d70930c4be3d2fe2af21e64c19b.

Round 6 findings folded: 42 decoupled from 22 via fixture template; cursor counter moved to tasks.last_event_cursor (no MAX reuse); FR-49 cancel force-stop recorded as second bounded exception and F1 updated. Hash 7d58a205a459c5cff2496137c1007cb1a90ad59e0ffa0a3105c51a98eb9b7129.

Round 7 findings folded: 45 acceptance narrowed to authenticated streaming, gap detection adds cursor_floor retention check verified through the real SSE endpoint, gate 5 gets an in-pod runtime assertion feeding the baseline. Hash 8d57728e9a0ed7e9b78a71fef116cc77200f016e504532df7489421d18cb493a. Review rounds 1-7 each rejected and each round's blockers are all folded; not yet approved.

User chose option 2 (continue review) on the 7-round report. Round 8 to be launched against 8d57728e9a0ed7e9b78a71fef116cc77200f016e504532df7489421d18cb493a.

Round 8 observed result: REJECT, native session `st_01a245d2`, reviewed digest `8d57728e9a0ed7e9b78a71fef116cc77200f016e504532df7489421d18cb493a`. The task 8/9 issue reopened; task 15/16 had a separate acceptance dependency. Retention with preserved older semantic rows remained unresolved, and `/api/v1` deployment probes were a new blocker. Follow-up changes assign the acceptance checks to tasks 9 and 16, use the maximum pruned cursor and persist the reset in the cleanup transaction, and use root probes on rollout and rollback. Structural self-check of the successor passed: 46 implementation tasks, 4 final verification tasks, 46 matching dependency rows with transitive exclusions, and 35 P0 references. Successor SHA-256: `3198a8b5ef6cb99d17d1289f6e711ff84cf39a903ea933d6f9c30522733dac18`.

Round 9 launch attempt `st_01a245d8` was inconclusive: isolation could not create a worktree because the repository has no `HEAD`. No review ran. The replacement uses the original workspace for the native read-only reviewer, with the same plan digest.

Round 9 result: REJECT, session `st_01a245f4`, launch `omo-platform-v1-r9-3198a8b5-launch-2`, verified digest `3198a8b5ef6cb99d17d1289f6e711ff84cf39a903ea933d6f9c30522733dac18`. New blockers: M0 cancellation/download contract; rehearsal before the release image contains metrics and retention; missing authenticated eight-route, two-width browser evidence.

Round 9 changes folded: tasks 23 and 25 follow the task 41 cancellation and download contract; tasks 38 and 46 precede image build 44, while task 37 collects the baseline and exercises retention on the same image; F3 owns 16 browser cases and links them to IS-7. Structural and targeted plan checks passed: 46 implementation tasks, 4 final checks, 46 matching dependency rows, no cycles, and 16 planned browser cases. Successor digest: `a67c456909610812e5554cabbe4bc4d1e6e6a8e027834b2dd9cdb2a9b1ba3405`.

Round 10 result: REJECT, session `st_01a245f7`, launch `omo-platform-v1-r10-a67c4569-launch-1`, verified digest `a67c456909610812e5554cabbe4bc4d1e6e6a8e027834b2dd9cdb2a9b1ba3405`. New blockers: the published release omitted the Worker image, task 19 required downstream paths before they existed and webhook ownership was missing, and IS-3 lacked durable transition provenance and a query-based QA.

Round 10 changes folded: task 44 pins and rolls back both runtime images, and task 37 proves actual Worker observations and downloadable hashed artifacts. Task 19 owns storage-boundary redaction, task 20 validates project callback configuration, task 26 delivers sanitized terminal callbacks, and F3 verifies each real external payload is present and clean. Tasks 5 and 29 persist and expose transition evidence, proved against a real task by F3 and mapped to IS-3. Self-check passed for 50 rows and 46 matching dependency records with no cycles. Successor digest: `8daa7065bccffac0471b7c3aaf7e0f57618f352c33eb9bf46dad1c552ce411d7`.

Round 11 result: REJECT, session `st_01a245fb`, launch `omo-platform-v1-r11-8daa7065-launch-1`, verified digest `8daa7065bccffac0471b7c3aaf7e0f57618f352c33eb9bf46dad1c552ce411d7`. New blocker groups: no owner for cluster-capacity queue/resume; premature override and JWT HTTP QA; contradictory concurrent idempotency status codes.

Round 11 changes folded: task 16 owns capacity observation, pending Pod cleanup and same-attempt resume; task 37 verifies them through the real task API with UID evidence; task 20 owns the override rejection test, task 45 runs the real expired-JWT check after task 43, and task 21 now distinguishes 200 replay from 409 conflict and verifies there is no second attempt. Self-check passed for 50 rows, all 46 dependency records and the three targeted contracts. Successor digest: `2fc554be3621fe02613f693df1a9794b8187389d4262543b2605eecf35b666a8`.

Round 12 result: REJECT, session `st_01a245ff`, launch `omo-platform-v1-r12-2fc554be-launch-1`, verified digest `2fc554be3621fe02613f693df1a9794b8187389d4262543b2605eecf35b666a8`. The clean-checkout bootstrap issue reopened; unsigned `missing_idempotency_key` and use of a pre-release Worker result for gate 5 are new blockers.

Round 12 changes folded: task 4 initializes and checks the local DB before task 2 uses it; M0 explicitly signs the missing-key response against the PRD mandatory-header rule and task 1 freezes that supplement; task 37 reruns gate 5 inside a running Worker with the published digest and links the new record to the baseline and IS-6. Plan self-check passed for 50 task rows and 46 matching, acyclic dependency records. Successor digest: `99e564a298a0a92700694e2dc46726026084436ad343e6a8b9252c31a49a7301`.

Round 13 result: REJECT, session `st_01a24603`, launch `omo-platform-v1-r13-99e564a2-launch-1`, verified digest `99e564a298a0a92700694e2dc46726026084436ad343e6a8b9252c31a49a7301`. New blockers: classification timeout conflicts with the template constraint; rejection has no next execution path; M1 runtime gates were scheduled after some M2 work.

Round 13 changes folded: M0, schema and state tasks agree on the null-template classification timeout exception; task 31 enables an authorized, linked follow-up submission and tests original-state preservation and real Worker input; task 14 records real M1 gates 1, 2 and 5 before all Wave 3 paths and task 27 reuses fixtures in M2. Self-check passed for 50 tasks and 46 matching dependency records. Successor digest: `96c1d74a9720bc3241469ff5e9a7e3e3a24b5f2530c82af8457952f6ecc3c2e4`.

Round 14 result: REJECT, session `st_01a24607`, launch `omo-platform-v1-r14-96c1d74a-launch-1`, verified digest `96c1d74a9720bc3241469ff5e9a7e3e3a24b5f2530c82af8457952f6ecc3c2e4`. New blockers: subscription-local sequence collision and unknowable gap bounds; a state transaction QA that depended on a later append implementation; and an unsigned 401 API error envelope.

Round 14 changes folded: task 15 uses stable delivery receipts, per-subscription source sequence and nullable gap bounds, and QA covers reused source sequences and redelivery; task 5 provides transactional append and task 6 reuses it for concurrency, replay and notification; M0 signs `401 unauthenticated`, task 1 freezes its shape, and tasks 43/45 test actual HTTP responses. Plan self-check passed for 50 tasks, 46 dependency records and the three targeted contracts. Successor digest: `06c8bd8d8b4393c3e3e87ee2c986cb83ab1ac677e9a41ae2017d7c702f4a1597`.

Round 15 result: REJECT, session `st_01a2460b`, launch `omo-platform-v1-r15-06c8bd8d-launch-1`, verified digest `06c8bd8d8b4393c3e3e87ee2c986cb83ab1ac677e9a41ae2017d7c702f4a1597`. New blockers: Worker acceptance without a saved control-plane receipt; live SSE based on unordered notifications; missing ownership and QA for attempts and events query routes.

Round 15 changes folded: tasks 16/42 define fenced execution receipts and task 27 proves actual one-time startup after control-plane loss; task 7 reads ordered committed events on wake and tests reversed notification order across reconnect; task 30 owns both query routes, task 41 signs their contract, and F3 checks data and project rejection with real JWTs. Self-check passed for 50 tasks, 46 dependency records and all three targeted contracts. Successor digest: `a073dd683a510ddc713a4f10b66c30403541df94e58b95cf363e1fa3753cf181`.

Round 16 result: REJECT, session `st_01a2460f`, verified digest `a073dd683a510ddc713a4f10b66c30403541df94e58b95cf363e1fa3753cf181`. New blockers: Worker had no acknowledgement/replay responsibility during Go downtime; PRD did not contain the DDL names required by task 3; task 42 lacked a template source independent of task 22.

Round 16 changes folded: worker retains observations until commit acknowledgement; task 27 proves a real outage-period observation appears exactly once in the DB and SSE. Task 3 names the actual DDL checks and assigns runtime assertions to their owners. M0 signs the shared v3 schema, task 42 creates its fixture, and task 27 integrates the task 22 API. Self-check passed for 50 tasks and 46 consistent dependency rows. Successor digest: `2a8fcbda5a648508c8decda6d2d82257bb3cb5e6b97a7386caa80d60b07b8fce`.

Round 17 result: REJECT, session `st_01a24613`, verified digest `2a8fcbda5a648508c8decda6d2d82257bb3cb5e6b97a7386caa80d60b07b8fce`. New blockers: no signed Worker identity contract, queue expiry depended on an attempt, and clean deployment had no platform administrator source.

Round 17 changes folded: M0 defines mutually authenticated Worker traffic and scoped leaf identity; the release drill proves real observation acceptance, cross-attempt rejection and credential separation. Queue deadline is stored when the task first queues and tested across a restart with zero attempts. M0 and task 43 define and verify administrator bootstrap using verified Auth subjects and a trusted allowlist; F3 tests platform settings. Self-check passed for 50 tasks and 46 dependency rows. Successor digest: `f9e7e76805beddab2486350045ebf582f6fe0a7d7ebc05ebf6fe18406d5c4efb`.

Round 18 result: REJECT, session `st_01a24617`, verified digest `f9e7e76805beddab2486350045ebf582f6fe0a7d7ebc05ebf6fe18406d5c4efb`. New eligible findings: an accepted submission could not be rebuilt before dispatch (recoverable execution and data-loss risk, IS-1); the release allowlist made the normal model-backed artifact flow unreachable (IS-5, gate 6); an empty project could not bootstrap membership through the owner-only endpoint (broken authorization flow, IS-7).

Round 18 changes folded: tasks 3/9/16/22/41 persist input and submission fingerprint before 202 and rebuild from storage, with task 27 requiring one real start after a zero-attempt restart. Tasks 13/41/42/44 define the approved model relay and credential boundary, with task 37 checking model success and denied egress in the artifact-producing Pod. Tasks 8/28/41/43 specify and exercise atomic first-owner creation and real JWT grants. Self-check passed for 50 tasks and 46 dependency rows. Successor digest: `91a81edc83223f73a95e2094bf0908582f8dabf18137dc4972d96d72e3dc8dd0`.

Round 19 result: REJECT, session `st_01a2461b`, verified digest `91a81edc83223f73a95e2094bf0908582f8dabf18137dc4972d96d72e3dc8dd0`. New eligible findings: contract generation excluded the newly signed first-owner error (broken flow, IS-7); the FR-8 scope guard excluded baseline checkout required by recovery (conflicting acceptance, IS-1); the release baseline required gates 4/7 without a production-like M3 producer (unreachable evidence, IS-3/IS-6).

Round 19 changes folded: tasks 1/8/41 use PRD 11.6 plus all signed M0 extensions and assert the real 422 initial-owner response. Scope and F1 admit only FR-8 baseline intake, persistence and checkout; tasks 9/41/42 specify normalized checkout and task 27 verifies recovery. Task 35 owns M3 gates 4/7 on deployed API, real JWTs and database; M4 blocks until both pass and task 37 links the evidence. Self-check passed for 50 tasks, 46 dependency rows and the gate's transitive ordering. Successor digest: `b68eac555e6f4d06bf5c21a6504daca6c768108a2627439ecb76e835432a819e`.

Round 20 result: REJECT, session `st_01a2461e`, verified digest `b68eac555e6f4d06bf5c21a6504daca6c768108a2627439ecb76e835432a819e`. The sole new blocker is a regression in the M3 fix: task 28's HTTP test required routes and JWT wiring supplied by downstream tasks 30/43, and used a non-existent cancel route (unreachable gate 4, IS-6).

Round 20 changes folded: task 28 tests the authorization logic with a local caller context and shares role/action fixtures. Task 35 runs all 12 cases against the deployed API after tasks 23/28/29/30/43, uses the PRD's commands endpoint and cancel body, checks 403 with no cancel effect, and verifies all denial audit records. Self-check passed for 50 tasks, 46 dependency records, and the relevant prerequisite chain. Successor digest: `e01f927bd7723e1e5d6551081ba9ea198da9aaea7436d90fd416dde4d3fc7404`.

Round 21 result: REJECT, session `st_01a24621`, verified digest `e01f927bd7723e1e5d6551081ba9ea198da9aaea7436d90fd416dde4d3fc7404`. New eligible findings: the required legacy integration test used incompatible Bearer and terminal-state contracts; late classification could bypass template limits (IS-4); merged state and event evidence was undefined for a bound Pod that scheduled later (IS-3).

Round 21 changes folded: task 15 migrates the real Senpi integration test, task 42 covers authenticated execution ingress, task 27 asserts Go-owned terminal outcomes, and task 44 pairs pinned compatible legacy images. Tasks 9/20/22/41 split template validation between submit and atomic late classification, including a 202-then-422 fixture. Tasks 1/5/16/41 and F3 use a typed transition payload on existing events and verify bind, scheduling and execution evidence independently. Self-check passed for 50 tasks and 46 dependency records. Successor digest: `138113941afd714a31c9dea19d2c89c4edc04d39c0a8927e9abc30fa88d59d34`.

Round 22 result: REJECT, session `st_01a24624`, verified digest `138113941afd714a31c9dea19d2c89c4edc04d39c0a8927e9abc30fa88d59d34`. New eligible findings: the template validation fix introduced a hidden dependency from task 9 to task 20; the pinned legacy deployment did not protect the still-required orchestrator regression test; task 17's cancel fixture violated the signed state machine.

Round 22 changes folded: task 9 delivers the shared validator, task 20 validates the deployed submission behavior, and task 22 explicitly depends on task 9 and reuses the validator. Task 15 captures the pre-change Worker image and runs the old E2E against that pinned image, which task 44 reuses. Tasks 17 and 41 require a committed cancel request before cancelled and verify unsolicited abort separately. Self-check passed for 50 tasks, 46 dependency records, and the three targeted prerequisite and acceptance paths. Successor digest: `facc26cbbc468ab4c2a15d2d26e72c302c385eb2296cea5023b7e30e92887d02`.

Round 23 result: REJECT, session `st_01a24627`, verified digest `facc26cbbc468ab4c2a15d2d26e72c302c385eb2296cea5023b7e30e92887d02`. New eligible findings: FR-18 and zero-attempt recovery required incompatible transaction boundaries (IS-1); timeout stopped the task state but had no workload stop owner (IS-4); authenticated task diagnostics lacked a UI deliverable required by F3 (IS-7).

Round 23 changes folded: tasks 9/12/41 specify separate submission and admission transactions, with an explicit FR-18 override and no Pod call before durable intent. Tasks 10/11/16/27/41 preserve capacity and the repository lock until confirmed cleanup of the original timed-out Pod, with a real-Pod restart scenario. Task 34 consumes the diagnostics API and F3 compares the data on both widths under real Auth. Self-check passed for 50 tasks, 46 dependency records and the three targeted paths. Successor digest: `d7910a43e7071ddbd6fcfd4398f5b7f084fda2713c941215c1b76abb9f6483c4`.

Round 24 result: REJECT, session `st_01a2462b`, verified digest `d7910a43e7071ddbd6fcfd4398f5b7f084fda2713c941215c1b76abb9f6483c4`. New eligible findings: FR-43's original response-time assertion conflicted with staged dispatch (IS-1); startup timeout could leave the bound Worker running after a lost receipt (IS-4); the legacy Dockerfile would break when its source was removed (GAP-8).

Round 24 changes folded: tasks 9/21/41 explicitly override FR-43's timing and assert the same task before admission and one attempt/Pod after it. Tasks 10/11/16/27/41 retain the lease until original-UID cleanup and test a real lost execution receipt across timeout and restart. Task 39 retires the obsolete Dockerfile and requires both supported images to build, with rollback using task 44's verified legacy digest pair. Self-check passed for 50 tasks, 46 dependency records, and the three targeted paths. Successor digest: `d2221e4e775c2b8a633e3315109d0127cbffffdd5d2d7a204933768d14f6406f`.

Round 25 result: REJECT, session `st_01a2462f`, verified digest `d2221e4e775c2b8a633e3315109d0127cbffffdd5d2d7a204933768d14f6406f`. New eligible findings: late refs verification could demand a second terminal state (IS-3); `image_pending` and `queuePosition` had no delivery or acceptance path (IS-4/GAP-4); cancellation did not define the pre-request and in-flight Pod windows (regression of the dispatch contract).

Round 25 changes folded: tasks 5/26/41 define guarded terminal arbitration, late refs diffs recorded only as audit, with two real race fixtures. Tasks 9/10/16/33/41 implement evidence-driven `image_pending` and scoped, recomputed `queuePosition`, with API and UI acceptance. Tasks 12/23/27/41 define dispatch intent, `createSentAt` reconciliation and cancel windows. Self-check passed for 50 tasks, 46 dependency records and all targeted contracts. Successor digest: `6d2f7c379681051094af1fb67213825e2fcb1b7403c1a2264ff78d37fa205fa1`.

Round 26 result: REJECT, session `st_01a24638`, verified digest `6d2f7c379681051094af1fb67213825e2fcb1b7403c1a2264ff78d37fa205fa1`. New eligible findings: `createSentAt` was treated as proof the request was sent, contradicting the crash-recreates-one-Pod acceptance (IS-1); cancel-before-send required incompatible attempt states across tasks 12/27/41 (state-machine conflict); `queued→starting` had two competing triggers and hence two start-clock origins (IS-4).

Round 26 changes folded: tasks 12/41 define `createSentAt` as may-have-sent, allowing one same-name resend with `AlreadyExists` adoption when still dispatchable and zero creation once cancelled, with unit and real-cluster fixtures. Tasks 12/27/41 use the single PRD 9.2 transition `launching→launch_failed` with `dispatch_cancelled`, and only `planned` may supersede. Tasks 16/41 and F3 make same-UID image-or-ready evidence the sole `queued→starting` trigger and start-clock origin. Self-check passed for 50 tasks and 46 dependency records. Successor digest: `93ac4f975553b08aabdc73081e3a0040a2b5b308c979bc57d6a7c220932f5902`.

Round 27 result: REJECT, session `st_01a2463d`, verified digest `93ac4f975553b08aabdc73081e3a0040a2b5b308c979bc57d6a7c220932f5902`. New eligible findings: cancel could still commit between `createSentAt` and the actual create request (IS-1/IS-4); image pull failure had no diagnostic path with image name and reason (IS-4).

Round 27 changes folded: tasks 12/41 serialize send against revocation by re-checking under the same task row lock and sending before release, with task 27's barrier after `createSentAt` commit and before send. Tasks 5/16/30/41 sign `queued→failed_start(image_pull_failed)`, persist image/container/redacted reason, and verify a real unpullable image through the diagnostics API. Self-check passed for 50 tasks and 46 dependency records. Successor digest: `44854382ba0ca0535c60e03d961e77ddc1ed1fc43957358dcde19e95ea914645`.

## 2026-12-06 细化修订（任务分类与再拆分）

用户指令：`优化.omo/plans/omo-orchestration-platform-v1.md计划，更新计划已完成的任务，对未完成的任务进行细化，原计划未遵循TDD的最小可测试单元拆分原则，导致单个任务范围过大，子智能体处理时间过长，而deep-low的模型无法应对。`

### 已完成与部分完成（本次会话实跑或 ledger 在案）

| 任务 | 判定 | 证据 |
| --- | --- | --- |
| 41 | 完成 | `bun .omo/plans/check-m0.mjs` 退出 0：7 节、33 处行号引用、2 个基线摘要 |
| 1 | 完成 | ledger #37 confirmed（3 个验证者）；`go test ./internal/contract -run TestContractFrozen` 绿 |
| 2 | 完成 | ledger #48 confirmed；`go build ./...` 退出 0；`go test ./cmd/...` 绿 |
| 4 | 完成 | ledger #47 confirmed；`go test ./internal/testdb` 绿（须设 `TEST_DATABASE_URL`） |
| 32 | 完成 | ledger #43 confirmed；`bun run build` 退出 0；33 个前端测试绿 |
| 3 | 部分 | 15 张表、SQLite 夹具、平价比较器已落地且 `go test ./internal/testdb` 绿；缺 `tasks.terminal_reason`、`tasks.queued_deadline`、`execution_input`、`submission_fingerprint`、`submitted_by`、`retries_review_id`；`tasks_template_binding_check` 只约束单向；无独立验收裁决 |
| 4b | 未开始 | `scripts/db-test.sh` 显式拒绝 postgres URL，`internal/testdb` 拒绝 Postgres |
| 其余 40 项 | 未开始 | 无实现文件、无证据 |

### 再拆分规则（本次修订的硬约束）

1. 一个单元 = 一个行为 = 一条先红后绿的测试。单元卡必须写出：首条会红的命令、红时的首行断言、让其转绿的最小实现。
2. 单次派发预期 ≤ 20 分钟、≤ 60 次工具调用、命令不超过 3 条；超出即再拆。
3. 不跨语言、不跨子系统、不跨方言：Go 与 Bun 分开，SQLite 与 Postgres 分开。
4. 类别默认下调：常规 API/CRUD/前端页 `deep-low` 或 `unspecified-low`，机械改动 `quick`；只有 5/6/7/16/17 的核心不变式保留 `ultrabrain`，12/15/42/43 的跨进程契约保留 `deep-high`。
5. 编号策略：任务 1–46 保持原号（M0 签收的路由主管任务、跨引用与 `计划:` 行号引用都按号定位），新单元从 47 起，紧跟所属原任务之后、按依赖顺序编号。

### 影响拆分的实证发现

- `controlplane/internal/testdb/testdb.go:237` 的 `SetMaxOpenConns(1)` 让并发测试退化为串行：所有竞争类单元必须用独立连接打开同一个测试库，否则测不出竞争。
- 当前 `tasks` DDL 缺 5 个已签收列（见上表），是 5/9/10/11 单元的前置；不在 Wave 1 补齐，竞争类测试只能得到编译错误而非行为红。
- 控制台 8 页目前均为 `PendingPanel` 占位（`console/src/pages/ProjectsPage.tsx`），真实数据接入未开始，33/34/35 必须按页拆。
- 代码全部未提交，只存在于 wave-1 工作树；主检出没有 `controlplane/`、`console/`、`db/`。

### 审批门

status: awaiting-approval
approach: 保留任务 1–46 的编号与已签收契约文字；把 40 个未开始任务按「一个行为一条测试」再拆为约 110 个单元（编号 47 起），每个单元给出首红命令、断言、最小实现、证据路径与执行类别；同步修正任务 3 的 5 个缺失列、删除不合法的 `4b` 行、更新依赖矩阵与 P0 索引；改写后重算计划摘要并更新 m0-signoff 第 7 节的修订记录（不新增第 8 节，否则 check-m0 失败）。
## v1.1.2 重切（2026-12-06 执行结果）

- 计划已就地重写：148 行实现行（5 行已完成 + 143 行待做）+ 4 个终验器，最大编号 148，编号连续无缺。
- 原非法行 `4b` 已改为 52–55 四个整数单元；原任务 1–46 的编号与路由归属全部保留。
- 每行固定十字段：`Do`/`Red`/`Min`/`Closes`/`Dep`/`Blocks`/`Ref`/`QA`/`Commit`/`Category`；`Blocks` 由 `Dep` 反推生成（`bun .omo/drafts/assemble.mjs`），杜绝 v1.0 手写两份造成的不一致。
- 计划一致性自检（`bun .omo/drafts/check-plan.mjs`）：148 行、升序、无重号、字段齐备、`Blocks` 为 `Dep` 的精确逆、无环、无前向波次依赖。
- M0 门禁：`bun .omo/plans/check-m0.mjs` 退出 0（7 节、25 路由 + 4 认证路由、41 事件、22 错误码、15 张表、模板 v3 schema）。
- 签收：m0-signoff 第 7 节追加 v1.1.2 记录（未新增第 8 节），新工程基线摘要 `6b2c2a0faa9e5d3889630512c6d53ab8b69ca3626247e72b7895e5235bb05b1a`。
- 类别调整：按协议，任务 1 与 3/47–51（按签收列补全）统一改为 `deep-high`。
- 卡片质量审计（`bun .omo/drafts/audit-cards.mjs`）：144 张未完成卡片，`Closes` 均在 GAP-1..GAP-10、QA 同时含 happy 与 failure、`Min` 非空、`Red` 无重复命令，0 问题。

## r29 评审结果与折叠（plan-reviewer st_01a24b85，REJECT）

1. **任务 3 无可改迁移基线** → 已在 Verification strategy 增加「实现基线（v1.1.2）」段，写明五个已完成单元的产物在 `omo-k8s-orchestrator-wt/platform-v1-wave1` 工作树内是 50 个未跟踪文件、主检出没有，执行前须先提交成实现基线；单元 3 的 `Do`/`Min` 也改为指向该工作树。
2. **单元 111 把重复派发写成通过条件** → 拆为两个分支：111 断言 Worker 仍在时接管原 attempt（attempt/fence/UID/回执不变、执行计数 1）；新增 149 断言 Worker 已丢失且无法确认时按签收失败、不启动替代执行、计数不增。114 与 111 的 `Dep`/`Blocks` 同步。
3. **单元 28/31/120/121 与 M0 审阅契约冲突** → 28 改用签收角色词表 `owner/submitter/reviewer` 与签收码 403 `forbidden`（删掉 `admin/member/viewer` 与 `insufficient_role`）；31 改为只对 `succeeded` 任务、限本项目 `reviewer`、不引入 `awaiting_review`；120 改为「新键 + `retriesReviewId` 创建关联新任务」，原任务 ID/终态/审阅记录不变（不再在同任务开新 attempt）；121 改为能力信息与驳回原因可见；127 同步为 `succeeded` + `reviewer`。另修正 116 的 409 码为签收的 `state_conflict`，并清除 31/121/127 对 FR-46（模板影响面）的错指。
- 重跑：`validate-units` / `assemble` / `check-plan` / `audit-cards` 全绿，`check-m0` 退出 0；新工程基线摘要 `1d2daf4e932d5f3f5531e7fe28ab9a0fe22ec899275986900d0920d8349137ea`，共 149 行实现行。
- 下一步：对完整计划跑第二轮 plan-reviewer（r30）。

## r30 结果与 r31 复审输入

r30 收到 `REJECT`（`st_01a24b8c`）。三项依据：候选镜像→演练→放行的文字顺序与依赖冲突；真实 F1–F4 证据无法在单元 144 验收时取得；旧基线清单漏掉 `scripts/db-test.sh` 调用的 `scripts/db-test.ts` 及其入口。

- 修订：候选镜像包含指标与保留期实现；145/146 验证后以候选双摘要运行一次演练；140 出报告后 142/147 判停，39 再退役。144 用临时 PASS/缺失/非 PASS 证据验收；真实判定留到 F1–F4 全部批准以后。
- 本轮预检：从 `git archive 1f744b0` 干净导出，仅加入两个候选脚本，无 `node_modules`。`TEST_DATABASE_URL=sqlite:./.tmp/base.db bash scripts/db-test.sh` 输出 `SELECT 1 -> 1`，退出 0。未创建提交或生产发布。
- 成品校验：149 行（144 待做、5 已完成），F1–F4 四个终验器；依赖图无环，第六波顺序与直接依赖一致。M0 退出 0。本次评审绑定完整文件 SHA-256 `5052cb0a03f68766551ad372032b49f5afdc68cc264a31867bf63d930de2b69c`；M0 使用不同的勾选归一化 SHA-256 `22bec65db797a5e8896784bbcb30a1bb50edf58ab74f0d9087ca4ea48a0a84a6`。
