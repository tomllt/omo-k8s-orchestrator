# omo-orchestration-platform-v1 - Work Plan

## TL;DR (For humans)

**Who this is for and what changes for them:** 工程师提交后可以断线续看。数据库保存任务、事件及产物索引，对象存储保存补丁和报告；运维能解释任务为什么在等，审阅者接受已验证任务后才计为交付。

**What you'll get:** 一个 Go 写的持久化控制面（提交、排队、调度、取消、产物、审计、审阅），一套 Supabase 迁移与身份鉴权，一个由 Pod 内适配层上报观测的执行边界，以及一个八页的 Web 控制台。

**Why this approach:** 先把身份与事件契约冻结，再动持久层——顺序反了就要返工；控制面用 Go 是因为它的重心是 Kubernetes 控制器与持久状态机，而 Pod 内适配层必须留在 Bun/TS，因为它拉起的是 JS 版 senpi CLI 并通过 Unix socket 桥接。

**What it will NOT do:** 不改 senpi 的 RPC 协议；不自动合并代码；不做多集群联邦、多级审批流和模板可视化编辑器。

**Effort:** XL
**Risk:** High - 前端从零起步，且游标并发与终态不可覆盖两处一旦写错是静默丢事件。
**Decisions to sanity-check:** 新控制面与旧 Bun 控制面并存到 M4 后才删；Supabase 只当 Postgres+Auth+Storage 用，时间线自建 SSE。

执行入口是 M0（任务 41）：由产品与工程负责人确认下文列明的 PRD 差异并留下签收记录，再进入实现。计划审核不代替这次签收。

---

> TL;DR (machine): XL effort, high risk; 46 impl todos + 4 final verifiers; Go control plane + Supabase migrations + Bun worker adapter + 8-page React console; 35 P0 FRs, gates 1-7.

## Scope

### Affected user and ideal state

**Affected user:** 提交任务的工程师（Web 提交、看时间线、取消、审阅）、平台/集群运维（部署、容量、清理）、下游自动化与 agent（API 提交、按游标回放、下载产物）、仓库所有者（并发写入安全）。

| Row | Statement | Reason |
| --- | --- | --- |
| IS-1 | 提交即持久：任何时刻杀掉控制面进程，重启后任务仍在，状态不倒退、不重复执行 | 进程内 Map 的状态在 Pod 生命周期之外不可信 |
| IS-2 | 事件可续传：断线重连用 lastEventId 精确续上，不重不漏，缺口显式可见 | 时间线是判断「还在动还是卡死」的唯一依据 |
| IS-3 | 状态可解释：每个 phase 能说出由谁、基于哪条证据推进，终态不可被后到观测覆盖 | 静默覆盖会让失败看起来像成功 |
| IS-4 | 执行有边界：排队/启动/运行三段各有截止时间与失败原因；集群放不下时显示「排队中」 | 假运行让人白等并误判容量 |
| IS-5 | 交付可确认：产物可下载可校验，人工审阅接受后才算交付 | 自动化平台的信任来自可核对的产出 |
| IS-6 | 权限最小：Pod 内拿不到控制面凭证；跨项目不可见 | 一次越权就是全库泄露 |
| IS-7 | 控制台可信：8 页在 1280 与 390 宽度都可用，弱网下时间线不崩 | 用户就在这里工作 |
| GAP-1 | 任务与事件状态全在进程内 Map（`src/orchestrator/manager.ts:49`、`src/worker/gateway.ts:39`） | 重启即全丢 |
| GAP-2 | 事件只有内存 seq 计数（`src/shared/sse.ts:3-4`、`src/orchestrator/manager.ts:91-121`） | 无持久游标，无法续传 |
| GAP-3 | Pod 名由截短的 taskId 派生（`src/orchestrator/pod-spec.ts:14-25`）；创建前只有内存记录（`src/orchestrator/manager.ts:171-181`），无持久化 attempt、意图或 UID 供重启认领 | 丢失创建响应后不能证明 Pod 归属 |
| GAP-4 | 提交处理直接等待 `createPod`（`src/orchestrator/manager.ts:156-180`），状态为 `scheduling`，没有业务排队原因 | 用户不能区分配额阻塞与集群容量不足 |
| GAP-5 | `agent_end` 被归一化为 `result` 后判 `completed`；任意 `bash_end` 也按退出码结束整个任务（`src/worker/senpi-rpc-client.ts:170-175`、`src/worker/gateway.ts:167-181`） | 单次工具或回合结束不能证明整项任务交付 |
| GAP-6 | 无独立审计账本与对账 | 事件投影错误无法发现 |
| GAP-7 | 仓库无任何前端代码 | 无提交/时间线/审阅界面 |
| GAP-8 | 控制面是 Bun/TS 单进程（`src/orchestrator/main.ts:5-26`） | 无 Go 控制面骨架 |
| GAP-9 | 旧控制面可检查配置的 Bearer 令牌（`src/orchestrator/server.ts:43-51`）；没有平台业务表迁移、项目成员身份或行级隔离 | 共享令牌不能表达项目授权 |
| GAP-10 | 无产物存储与人工审阅（FR-51） | 交付不可确认 |

### Must have

- `controlplane/` 独立 Go module：HTTP API、持久状态机、事件追加与游标、SSE 回放、准入与调度、reconciler、审计、审阅。
- `supabase/migrations/*.sql`：PRD 13.1 的 14 张表与 13.2 的约束；Supabase Auth 提供控制台身份，Storage 存放产物。
- `console/` Vite + React + TS：PRD 10.1 的 8 个页面，时间线用**带 Authorization 的 fetch 流式**（任务 45），不用设不了请求头的 `EventSource`。
- worker 适配层改造（保留 Bun/TS）：attempt 绑定、观测上报、不再自行判定终态、强制 `SENPI_RPC_REQUIRE_TOKEN=1`。
- 保留可选终态 webhook：只投递到平台预先为项目配置的目标，发送脱敏的终态摘要（任务 20 校验，26 投递，F3 验证）。
- 门槛 1–7 的可重复测试与 M4 真实演练。

### Must NOT have (guardrails, anti-slop, scope boundaries)

- 不改 `@code-yeongyu/senpi` 的 RPC 协议与事件形状；不重写 worker 为 Go。
- 客户端不能绕过 Go 改任务表；时间线从已提交事件按任务游标回放（FR-22/23）。FR-45 约束的是仓库交付，不是数据库写入路径。
- 不做多集群联邦、多级审批流、工单系统、模板可视化编辑器。
- P1/P2 需求延期，v1.0 仅交付三个受限例外：① FR-35 的产物受控下载（签名链接及跨项目拒绝）随 FR-33/45 交付；② FR-49 的取消路径强制终止（取消超时后删除 Pod 并记原因）；③ FR-8 的 `baseCommit` 接收、持久化及按该提交检出，用于提交后重启恢复。FR-8 的提交者路径白名单和自带验收命令仍延期；验收命令继续由钉住的模板定义。
- 不推送分支、不自动合并（FR-45）。
- 不删除旧 Bun 控制面，直到 M4 门禁通过（任务 39）。

## Verification strategy

- Test decision: 混合。状态机、游标分配、幂等、围栏、终态不可覆盖用 TDD（先写失败测试再实现）；K8s 集成与前端用 tests-after。
- Go 单元/集成：从 `controlplane/` 运行任务卡中的 Go 检查，完整套件为 `go test ./... -count=1`；调用方显式设置 `TEST_DATABASE_URL` 指向隔离测试库，未设即失败。控制台命令从 `console/` 运行；Bun Worker 测试从仓库根运行。
- 迁移：任务 4 建立仓库级 `db:cli` 入口并锁定经验证的 CLI 精确版本；任务 3、环境演练和 F3 都用同一入口。重置仅用于可丢弃的本地测试库，表、键和 CHECK 的语义由任务 3 验证。
- 前置环境以执行时的版本与连通性记录为准：需 Go、Bun、Docker、数据库客户端、真实浏览器及支持隔离策略的测试集群。M1/M2 尚无任务 43 的用户 JWT 集成，仅在隔离测试环境注入已认证调用者；正式监听不得采用测试身份。
- 前端：`cd console && bun run build` 必须 0 error；页面用 `bun run dev` + 无头浏览器截图，桌面 1280 与移动 390 两档。
- 环境预检：实现前检查 Docker daemon 可起容器、浏览器可启动、现有 Worker 可完成一次本地握手。全新工作区的 Supabase 初始化、启动和 `SELECT 1` 连通检查归任务 4，必须在任务 2 启动 Go 控制面前通过。任何检查失败均记录并停止依赖该检查的任务。
- 事件与契约：用独立期望样本核对 PRD 12.1 信封、12.2 事件集合及 M0 补充；对新增可选字段做旧客户端兼容测试（NFR-9）。
- Evidence: 均以任务卡给出的路径为准，根目录为 `.omo/evidence/omo-orchestration-platform-v1/`。

## Execution strategy

### Parallel execution waves

- Wave 1（M0 签收、M1a 契约与事件地基）：41 先签收，按 1 → 4 → 2 → 3 → 5 → 6 → 7 推进
- Wave 2（M1b 准入与调度闭环）：8–14；任务 14 在真实环境完成门槛 1、2、5，三项均通过才结束 M1
- Wave 3（M2a 执行语义）：15–21、42；仅在任务 14 留存 M1 通过记录后开始
- Wave 4（M2b 模板/命令/产物）：22–27
- Wave 5（M3 权限、审计、审阅、控制台）：28–36、43、45；任务 35 在任务 28、29、30、43 的服务端接入完成后，在真实 API 与数据库上通过门槛 4、7 并保存证据，才结束 M3。
- Wave 6（M4 试运行与收口）：仅在 M3 两项门槛都通过后开始；38、46 实现完后由 44 发布并验证控制面和 Worker 镜像，37 用这对镜像演练并汇集包括 M3 在内的七项门槛证据，再执行 39、40。

### Dependency matrix

先完成上一波及其退出门槛，再执行下一波；表与任务卡列出额外的直接依赖。并行列只允许同波且彼此无传递依赖的任务，不能用于跳过 M1、M2 或 M3 门禁。

| Todo | Depends on | Blocks | Can parallelize with |
| --- | --- | --- | --- |
| 1 | 41 | 4,32 | — |
| 2 | 4 | 3 | — |
| 3 | 2 | 5,6,8,22 | — |
| 4 | 1 | 2,15 | — |
| 5 | 3 | 6,9,12,17,23,24,29 | — |
| 6 | 3,5 | 7,19,46 | — |
| 7 | 6 | 14,18,34,46 | — |
| 8 | 3 | 9,28,33,43 | — |
| 9 | 5,8 | 10,20,21,22,33 | — |
| 10 | 9 | 11 | — |
| 11 | 10 | 12,23,30 | — |
| 12 | 5,11 | 13,14,15,23 | — |
| 13 | 12 | 14,16,42 | — |
| 14 | 7,12,13 | 15,18,20,27,30,37 | — |
| 15 | 4,12,14 | 16,17,42 | 18,20 |
| 16 | 13,15 | 17,21,23,30 | 18,20,42 |
| 17 | 5,15,16 | 19,22,25,27,34 | 18,20,21,42 |
| 18 | 7,14 | 27,36 | 15,16,17,19,20,21,42 |
| 19 | 6,17 | 25,31 | 18,20,21,42 |
| 20 | 9,14 | 26,27 | 15,16,17,18,19,21,42 |
| 21 | 9,16 | 27 | 17,18,19,20,42 |
| 22 | 3,9,17,42 | 26,35 | 23,24,25 |
| 23 | 5,11,12,16 | 24,27 | 22,25,26 |
| 24 | 5,23 | 27,28 | 22,25,26 |
| 25 | 17,19,42 | 26,31 | 22,23,24 |
| 26 | 20,22,25 | 27 | 23,24 |
| 27 | 14,17,18,20,21,23,24,26 | 31,37,44 | — |
| 28 | 8,24 | 29,43 | 32 |
| 29 | 5,28 | 30,31,38 | 32,33,43 |
| 30 | 11,14,16,29 | 34,35 | 31,32,33,43 |
| 31 | 19,25,27,29 | 35,38 | 30,32,33,34,36,43,45 |
| 32 | 1 | 33,34,35,36,45 | 28,29,30,31,43 |
| 33 | 8,9,32,43 | 34,35 | 29,30,31 |
| 34 | 7,17,30,32,33 | 35,36,45 | 31 |
| 35 | 22,30,31,32,33,34 | 38,44 | 36,45 |
| 36 | 18,32,34,45 | 37,44 | 31,35 |
| 37 | 14,27,36,44 | 39,40 | — |
| 38 | 29,31,35 | 44 | 46 |
| 39 | 37 | 40 | — |
| 40 | 37,39 | — | — |
| 41 | — | 1 | — |
| 42 | 13,15 | 22,25 | 16,17,18,19,20,21 |
| 43 | 8,28 | 33,45 | 29,30,31,32 |
| 44 | 27,35,36,38,46 | 37 | — |
| 45 | 32,34,43 | 36 | 31,35 |
| 46 | 6,7 | 44 | 38 |











### P0 需求验收索引

端点、存储和事件以 PRD 20.4 为基础；差异须由任务 41 签收。主责列指实现任务，最后一列指要实际观察的结果，不表示门槛已经通过。

| P0 需求 | 主责任务 | 证明任务与关键断言 |
| --- | --- | --- |
| FR-1 | 8 | 9：非白名单提交 403、拒绝审计、无任务 |
| FR-2 | 28 | 43/35：角色授予与收回、同项目与跨项目拒绝 |
| FR-3 | 8 | 42/43：项目凭证只写不回显，仅目标 Worker 获授权凭证 |
| FR-4 | 8 | 8/10：第三个活动项目 422；并发满时 202 排队 |
| FR-5 | 9 | 10/14：202 后 5 秒内首次队列事件 |
| FR-6 | 9 | 21：同内容同键只创建一个任务 |
| FR-7 | 9 | 14/22：补分类绑定同一任务，过期版本与超限均无副作用 |
| FR-9 | 22 | 27：发布新版本后旧任务仍执行已钉住版本 |
| FR-10 | 17 | 42/27：非零检查即验证失败，不能由模型宣告成功 |
| FR-13 | 10 | 12：不同任务争同一写锁只有一个获准，排队事件标持有者 |
| FR-14 | 16 | 37：真实容量受限及同 UID 恢复 |
| FR-15 | 11 | 9/27/30：独立截止时间，排队不扣运行预算 |
| FR-17 | 13 | 16/27：一个 attempt、原 Pod UID |
| FR-18 | 12 | 14/27：两段持久事务按 M0 签收；丢失回执接管 |
| FR-19 | 13 | 14/37：无集群令牌且只可达白名单 |
| FR-20 | 17 | 23/27：中止不变成功，取消须有停止证据 |
| FR-22 | 5 | 6/27：回滚不发布、提交后可回放 |
| FR-23 | 7 | 14/36：按最后游标有序补齐且不重复 |
| FR-24 | 7 | 15/46/37：区分上游缺口与保留期重置 |
| FR-25 | 18 | 18：无游标心跳，十分钟空闲连接保持 |
| FR-26 | 19 | 25/F3：脱敏摘要与超长输出引用 |
| FR-28 | 23 | 27/35：确认停止后取消、失败保持处理中 |
| FR-29 | 24 | 24：六态事件、过期绑定冲突、重放不产生副作用 |
| FR-33 | 25 | 37：实际下载、事件与对象校验和一致 |
| FR-34 | 25 | 42/27：失败检查可定位到文件与行 |
| FR-36 | 30 | 34/F3：四段耗时与镜像失败点可见 |
| FR-37 | 29 | 35：写操作在 60 秒内可检索；拒绝留审计 |
| FR-39 | 14 | 27/37：重启接管，孤儿清理，终态不变 |
| FR-40 | 14 | 14/27：停机前已接收观测可按游标恢复 |
| FR-41 | 9 | 20/22：请求只可收紧，补分类也重验 |
| FR-42 | 9 | 20/26：拒绝安全覆盖及非白名单回调 |
| FR-43 | 21 | 21：20 路同键，受阻零 attempt，准入后仅一个 |
| FR-44 | 19 | F3：实际数据库及各外部载荷非空且哨兵零命中 |
| FR-45 | 26 | 25/37：成功交付仅补丁、报告，远端 refs 不变 |
| FR-51 | 31 | 31/38：跨审阅者只计一次，驳回原因传给关联新任务 |

## Todos

> Implementation + Test = ONE todo. Never separate.

- [ ] 1. 冻结平台契约并生成 Go/TS 双端类型
  What to do: 用 `go mod init github.com/tomllt/omo-k8s-orchestrator/controlplane` 建 `controlplane/go.mod`；把 PRD 12.1 信封、12.2 事件名、9.1/9.2/9.3 状态枚举与签收后的错误码写成 `controlplane/internal/contract/contract.go` 的常量与结构体，并生成 `console/src/lib/contract.ts`。错误码集合等于 PRD 11.6 与任务 41 在 M0 签收的全部补充码的并集；契约测试对照 PRD 和 M0 记录验证两端输出，并核对 401 与 `422 invalid_initial_owner` 错误体样本。Must NOT: 增删事件名、改字段名、加入未经签收的错误码、把枚举写成裸字符串。
  Closes: GAP-8
  Parallelization: Wave 1 | Blocked by: 41 | Blocks: 4,32
  References: `.omo/prd/omo-orchestration-platform-prd.md` 12.1–12.3、11.6、9.1–9.3；现有形状 `src/shared/types.ts:3-64`、`src/shared/sse.ts:1-8`。
  Acceptance criteria: `cd controlplane && go test ./internal/contract/ -run TestContractFrozen -count=1` 通过；`events.json` 与 PRD 12.2 集合相同；`envelope.json` 必填/可选/可空字段集合等于 PRD 12.1 表；Go 与 TypeScript 的错误码均等于 PRD 11.6 与 M0 已签收补充的并集。
  Transition payload: Go 与 TypeScript 同步生成任务 41 签收的 `payload.transition` 字段约定与示例，验证带标记的 `progress_note` 能区分状态迁移和普通摘要；不新增事件名，也不把事件类型单独当成任务状态。
  QA scenarios: happy - `go test ./internal/contract/`；failure - 手工删一个事件名后该测试必须失败（记录失败输出到证据）。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-1-contract.txt`
  Commit: Y | `feat(contract): freeze platform envelope, events and error codes`
  Recommended task executor category: deep-low — 契约是全局约束，需要精确对照文档而不是创造力。

- [ ] 2. 建 `controlplane/` Go module 与运行骨架
  What to do: 在任务 1 建立的 Go module 中写 `cmd/controld/main.go`（env 配置、`/healthz`、`/readyz`、结构化 `slog`、SIGTERM 优雅停机）；把任务 4 已验证的本地连接设为 `SUPABASE_DB_URL` 建 pgx 池。骨架就绪检查依赖数据库连通，不查询任务 3 尚未创建的业务表。Must NOT: 引入 web 框架重依赖（用 `net/http` + 手写路由或 `chi`）、把配置散落在包级全局。
  Closes: GAP-8
  Parallelization: Wave 1 | Blocked by: 4 | Blocks: 3
  References: `src/orchestrator/main.ts:1-26`（现有装配方式）、`src/orchestrator/server.ts:55`（根路径探针）、`k8s/orchestrator-deployment.yaml:69-80`（就绪与存活探针）。
  Acceptance criteria: `cd controlplane && go build ./... && go vet ./...` 通过；`go test ./cmd/... -run TestHealth -count=1` 对健康且就绪的进程断言 `/healthz`、`/readyz` 均返回 200、对未知路径断言 404。
  QA scenarios: happy - 用任务 4 的本地连接启动 `go run ./cmd/controld`，在尚未应用业务迁移时 `/healthz` 与 `/readyz` 均返回 200；failure - 删掉 `SUPABASE_DB_URL`，启动非零退出并打印缺失变量名。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-2-boot.txt`
  Commit: Y | `feat(controlplane): scaffold Go service with health and graceful shutdown`
  Recommended task executor category: unspecified-low — 标准服务骨架。

- [ ] 3. `supabase/migrations`：14 张表与 PRD 13.2 约束
  What to do: 写 `supabase/migrations/0001_init.sql`，逐表落地 PRD 13.1（`projects`、`project_repos`、`project_members`、`project_credentials`、`project_template_map`、`templates`、`tasks`、`attempts`、`commands`、`task_events`、`artifacts`、`repo_locks`、`task_reviews`、`audit_log`），含 PRD 13.2 的唯一键、CHECK、外键与「按任务行锁」的索引；`tasks.last_event_cursor`（已分配的最大游标）与 `tasks.retention_pruned_through`（已因保留期删除的最大游标，初值 0）；`PRIMARY KEY (task_id, cursor)`；`attempts` 三段截止时间与 `launch_intent`、`core_seconds`。Must NOT: 改列名、省略 CHECK、把枚举写成 text 无约束、让游标依赖 `MAX()`。
  Closes: GAP-9
  Parallelization: Wave 1 | Blocked by: 2 | Blocks: 5,6,8,22
  Schema contract: 按任务 41 签收补充 `tasks.terminal_reason`。`needs_classification` 与 `rejected/classification_timeout` 保持模板 ID 和版本同为空，其余任务必须同时绑定两项；CHECK 明确处理空原因，禁止 SQL NULL 绕过约束。添加 `retries_review_id`，外键指向原 `task_reviews` 主键，默认空，任务 31 对照项目和审阅决定授权创建关联任务。
  Queue deadline schema: `tasks.queued_deadline` 是排队截止时间的唯一判定依据；为 `status=queued` 的非空截止时间建立扫描索引。PRD 的 `attempts.queued_deadline` 在创建尝试时仅复制原截止时间用于历史记录。
  Durable submission schema: 持久化 `tasks.execution_input`、原始请求的 `tasks.submission_fingerprint` 及来自已验证身份的 `tasks.submitted_by`。模板 ID、版本与 hash 同时为空或同时绑定；未分类及其超时终态可为空，任务 9 补分类后不改指纹。项目行保存 `version` 与允许的资源档位，仓库登记保存 `allowed`，以便任务 8/9 的并发更新和白名单判断可在重启后复现。
  Write boundaries: 平台名额核验和开通/恢复项目串行；按项目串行核验配额及预留，单写仓库不能同时存在两份未释放租约。一个任务最多一条 accepted 审阅，不按审阅者分别计数。业务表自建表起拒绝客户端直接写入；任务 43 用真实登录身份验证。对这些跨行约束用两个独立事务争用同一名额、锁或接受记录，不能只测顺序请求。
  References: PRD 13.1 表定义、13.2 约束、9.1–9.3 枚举；`src/shared/types.ts:3-64`。
  Acceptance criteria: 用任务 4 锁定的 CLI 在隔离本地库重置并应用迁移；核对 14 张初始业务表、`task_events_pkey`（`task_id,cursor`）、`tasks_project_idempotency_key`、`attempts_task_fence_key`、`artifacts_task_attempt_kind_key` 及 `tasks_template_binding_check` 的实际列和约束行为。额外迁移由所属任务验证；5/6 验证事务与游标，15/16 验证上报及 UID，19 验脱敏，25 验重复产物，46 验保留期。事件与命令只有在尚无尝试时可不绑定 attempt。
  QA scenarios: happy - 应用迁移后建一条未分类任务，更新为 `rejected/classification_timeout` 时模板仍可为空；failure - 未绑定模板进入 `queued`、只填一项模板字段、或无原因地进入 `rejected` 且未绑定模板，均被 CHECK 拒绝；重复 `(task_id,cursor)` 被唯一键拒绝。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-3-migrations.txt`
  Commit: Y | `feat(db): add v1.0 schema with constraints from PRD 13`
  Recommended task executor category: deep-low — DDL 与约束必须与文档逐字对齐。

- [ ] 4. Supabase 本地栈与集成测试夹具
  What to do: 锁定本地 CLI 版本并提供根目录 `db:cli` 入口；配置缺失时初始化，再启动本地栈。调用方在当前环境显式设置 `TEST_DATABASE_URL`，用 `SELECT 1` 核对连通，任务 2 用同一库地址作 `SUPABASE_DB_URL`。提供 `scripts/db-test.sh` 和每测试独立 schema 的 Go 夹具；脚本不负责向父进程导出变量，任务 4 不依赖尚未创建的业务表。Must NOT: 跳过数据库测试、共享测试 schema、把连接串写死进代码、要求全局 CLI。
  Closes: GAP-9
  Parallelization: Wave 1 | Blocked by: 1 | Blocks: 2,15
  References: PRD 13.3 保留与容量；`.omo/prd/evidence/gate-summary.json`（既有验证风格）。
  Acceptance criteria: 全新配置初始化后 `SELECT 1` 成功，任务 2 可以复用该地址；`bash scripts/db-test.sh && cd controlplane && go test ./internal/testdb/ -count=1` 通过；未设 `TEST_DATABASE_URL` 时必须失败并打印变量名。
  QA scenarios: happy - 跑 `scripts/db-test.sh` 后 `go test ./internal/testdb/`；failure - `TEST_DATABASE_URL=` 置空运行，断言退出码非 0 且输出含 `TEST_DATABASE_URL`。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-4-testdb.txt`
  Commit: Y | `test(db): add local supabase stack and per-test schema fixture`
  Recommended task executor category: quick — 脚本与夹具。

- [ ] 5. 状态机核心：迁移守卫、终态不可覆盖、围栏（TDD）
  What to do: 先写失败测试，再实现 `controlplane/internal/store/machine.go`：状态迁移表（PRD 9.1 任务态、9.2 尝试态、9.3 命令回执；含任务 41 M0 签收的 `queued→failed(queue_timeout)` 与 `queued→failed_start(image_pull_failed)`）、非法迁移返回 `ErrIllegalTransition`、终态集合不可再迁移、`fence` 单调递增且旧 fence 写入被拒。创建初态与每次任务状态迁移必须提供触发者和证据；状态、对应事件与 `audit_log` 的迁移记录在同一事务提交。审计存起止状态、任务版本、事件游标、可用的 attempt ID、真实触发者（用户或服务/控制器）及可追溯触发证据（命令 ID、保留的观察/验证引用，或在审计行保存必要的脱敏事实和时间）。Must NOT: 覆盖终态、将迁移事件本身当成唯一触发依据、写入未经脱敏的观测、在事务外写审计。
  Terminal arbitration: 按任务 41 的终态仲裁，所有终态写入都用任务行锁、当前版本和截止/取消状态守卫；已有终态不改写。超时、取消与交付校验的先后由守卫决定，迟到的 refs 差异只追加审计，不产生第二终态。
  Closes: GAP-1
  Parallelization: Wave 1 | Blocked by: 3 | Blocks: 6,9,12,17,23,24,29
  Transactional append: 本任务在 `controlplane/internal/events/append.go` 交付共享 `Append(tx, taskID, type, payload)`：用调用方事务锁定任务行，递增 `tasks.last_event_cursor`、插入同一游标的事件并返回游标，不在内部提交或推送。状态机用返回的游标写审计；真实数据库测试在插入事件后注入回滚，验证状态、计数器、事件及审计全部还原。任务 6 复用此入口验证并发并增加回放及提交后通知。
  References: PRD 9.1–9.3、7.4 迁移表、13.2；`src/orchestrator/manager.ts:133-191`（现有 phase 赋值点）。
  Acceptance criteria: `cd controlplane && go test ./internal/store/ -run 'TestTransition|TestTransitionEvidence|TestTerminalImmutable|TestFence' -count=1` 全绿；拒绝缺触发者或证据的迁移；证明初态、用户操作、系统推进和取消的已提交记录各有一条可按任务版本对应的迁移审计。
  Transition event mapping: 严格按任务 41 的「迁移→事件」表提交，写入 `payload.transition` 并让审计记录引用同一游标。测试先独立提交 `attempt_bound`（任务仍 `queued`），再按同 UID 的镜像可用或就绪证据提交 `queued→starting` 的 `progress_note`（启动截止时间自此起算），最后按 Worker 接单证据提交 `starting→running` 的 `task_started`；比较三个游标和两个任务版本，验证普通摘要与绑定事件不写任务版本。
  QA scenarios: happy - 在真实数据库核对状态版本、事件游标、触发者和证据；未分类 TTL 到期时提交 `needs_classification→rejected`、`terminal_reason=classification_timeout` 和 `task_rejected`，模板仍为空且无 attempt；failure - 禁止未绑定模板进入 `queued`，回滚或迟到观测不新增成功迁移审计。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-5-machine.txt`
  Commit: Y | `feat(store): durable task state machine with terminal immutability and fences`
  Recommended task executor category: ultrabrain — 不变式集中在迁移表与围栏，错一处就是静默覆盖。

- [ ] 6. 事件追加并发验收、回放与提交后通知
  What to do: 复用任务 5 的 `Append(tx, taskID, type, payload)`，先用真实数据库测试并发 50 次写入仍能分配连续且不重复的任务内游标；实现 `Replay(taskID, afterCursor)` 和提交后通知，状态与观测的写入方只在事务成功提交后通知订阅者，重启后可回放已提交事件。Must NOT: 另写游标分配器、用全局序列、先发布后提交、从 `MAX(cursor)` 推导游标。
  Closes: GAP-2
  Parallelization: Wave 1 | Blocked by: 3,5 | Blocks: 7,19,46
  References: PRD FR-22（先落库再推送）、FR-23（平台游标）、12.1 信封、12.3 不可变性、13.2 第 3 条；`src/orchestrator/manager.ts:91-121`（现有 seq 逻辑）。
  Acceptance criteria: `go test ./internal/events/ -run 'TestCursorConcurrent|TestCursorGap' -count=1` 通过；并发测试断言 `[]int` 等于 `1..50` 且无空洞。
  QA scenarios: happy - 并发写入后 `Replay(0)` 返回 50 条升序；failure-A - 提交前崩溃（tx rollback），断言事件未落库、游标不变、订阅者未收到；failure-B - 提交后通知前崩溃，断言事件已持久化、重连后按原游标恰好收到一次。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-6-cursor.txt`
  Commit: Y | `feat(events): replay and post-commit notification`
  Recommended task executor category: ultrabrain — 提交顺序等于游标顺序是本项目最易错的不变式。

- [ ] 7. SSE 回放服务：Last-Event-ID、缺口事件
  What to do: 实现 `controlplane/internal/sse/handler.go`：`GET /api/v1/tasks/{taskId}/stream`，先订阅，再从同一数据库快照读取清理水位和 `Last-Event-ID` 之后的保留事件，按游标顺序回放、去重后接实时流。正数恢复游标小于等于 `tasks.retention_pruned_through` 时，回放必须包含任务 46 清理时落库的 `retention_reset`；不把起点跳到水位，仍回放请求游标之后的保留语义事件。未带游标的首次连接从 0 回放保留历史；`source_gap` 只转发任务 15 在观测入口持久化的上游缺口。`Cache-Control: no-cache`、`X-Accel-Buffering: no`、不得设 `Connection` 头。Must NOT: 先回放再订阅、从平台游标断号推断上游缺口、为每次重连另建重置事件、在 HTTP/2 下设连接级头。
  Closes: GAP-2
  Parallelization: Wave 1 | Blocked by: 6 | Blocks: 14,18,34,46
  Live ordering: 订阅通知只唤醒读取，不直接发送通知中的事件或推进游标。回放结束后，每条 SSE 连接仍由单一发送循环，从上次实际发送的游标通过任务 6 的回放入口按数据库游标升序读取已提交事件；先排空可读批次再等待下一次唤醒。只有发送事件后才推进连接游标，延迟或重复通知不会跳过已提交记录。
  漏通知验收：数据库追读有独立的有界唤醒间隔；唯一新事件提交后丢失通知，已有连接仍须在约定间隔内收到它，无需后续事件或重新连接。任务 18 的注释心跳不能替代追读。
  Ordering QA: 用真实数据库提交游标 N、N+1，先通知 N+1、暂扣 N 的通知；让真实 SSE 客户端在收到首条后立刻断线，按其最后游标重连，断言中断前后合并为 N、N+1 且各一次。释放迟到的 N 通知后仍不重复。记录实际收到的序列和重连请求头到任务 7 证据。
  References: PRD 11.4、FR-23（游标续传）、FR-24（缺口显式化）；`src/shared/sse.ts:1-8`、`src/orchestrator/server.ts:88-114`。
  Acceptance criteria: `go test ./internal/sse/ -run 'TestReplayFromCursor|TestHandoffRace|TestGapEvent' -count=1` 通过；`TestHandoffRace` 在回放与订阅交界处并发写入唯一事件，断言当前连接收到且只收到一次。
  QA scenarios: happy - `curl -N -H 'Last-Event-ID: 4'` 只收到 5 起；failure - 交界处写入一条事件，断言只收到一次；用数据库夹具保留游标 4、清理游标 5 并写入水位 5 和已持久化的重置事件，携带游标 5 重连时必须收到 `retention_reset`。真实清理作业联调归任务 46。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-7-sse.txt`
  Commit: Y | `feat(sse): resumable task stream with explicit gap events`
  Recommended task executor category: deep-low — 协议与重放边界清楚，但需要精确。

- [ ] 8. 项目接入、配额、凭证、模板映射 API + 审计写入
  What to do: 实现 `controlplane/internal/api/projects.go`：`POST /api/v1/projects`、`GET /api/v1/projects/{id}`、`PATCH /api/v1/projects/{id}`、`PUT /api/v1/projects/{id}/credentials`、`POST/GET /api/v1/projects/{id}/templates`、`GET /api/v1/projects`；每个写操作在同一事务内写 `audit_log`；不提供凭证读取路由（只写，读返回 405）；注册未白名单仓库时标记 `allowed=false` 并记录注册审计，供任务 9 的提交校验使用。Must NOT: 回显凭证、允许 `max_concurrency` 超过平台上限、跳过审计。
  Closes: GAP-1, GAP-10
  Parallelization: Wave 2 | Blocked by: 3 | Blocks: 9,28,33,43
  References: PRD 8.1、8.3、11.2、11.6、FR-1/FR-3/FR-4/FR-7。
  Project creation authorization: `POST /api/v1/projects` 要求平台管理员并提供 `initialOwnerUserId`。校验该账号已在本环境 Auth 注册后，在同一事务写项目、该账号的 `project_members` 负责人记录和审计；未知账号按任务 41 的错误契约拒绝，不创建项目或负责人。任务 8 用已认证角色上下文和测试账号目录验证事务、拒绝及同键重放；真实 JWT 和账号目录由任务 43 接入，不提供免鉴权入口。
  项目名额与写入：平台默认最多开通 2 个活动项目，与单项目 max_concurrency 分开。创建和恢复停用项目共同核验名额；两个请求争最后一席，恰一个成功，另一个 422 `project_limit_reached`，无多余负责人或活动项目。负责人可改本项目配额、资源档位与状态；提交者同请求 403。PATCH 用 `If-Match` 比较项目版本，过期返回 409 且不改行。创建与模板发布分别以作用域、幂等键和指纹持久判重；同内容不重复业务写入，不同内容 409。任务 8 拥有项目路由及模板映射存取，任务 22 完成同一发布路由的 v3 校验。
  Acceptance criteria: `go test ./internal/api/ -run TestProjects -count=1` 通过；断言凭证响应体不含密钥、未白名单仓库注册后 `allowed=false`、每次项目写操作 `audit_log` 增 1 行。
  QA scenarios: happy - `curl -X POST /api/v1/projects` 传入有效 `initialOwnerUserId`，返回 201 且 `GET` 回读一致；failure - 对同一路由分别发送缺失、格式错误和不存在的负责人标识，均返回 422、`error.code=invalid_initial_owner` 和非空 `requestId`，项目及成员行数不变；注册未白名单仓库留审计且返回 201、`allowed=false`。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-8-projects.txt`
  Commit: Y | `feat(api): project admission, quota, credentials and template mapping`
  Recommended task executor category: deep-low — 标准 CRUD，但审计与不回显是硬约束。

- [ ] 9. 提交 API 与幂等键
  What to do: 实现 `POST /api/v1/projects/{id}/tasks`、`GET /api/v1/projects/{id}/tasks`（按状态/分类/时间筛选、分页）、`GET /api/v1/tasks/{id}`（状态、排队原因、预计位置、模板版本、阶段）：提交前校验项目状态、仓库白名单与分类；未白名单时写入拒绝审计，返回 403 `project_not_allowed`，不创建任务；通过校验后写 `tasks`（`UNIQUE(project_id, idempotency_key)`），同键同内容返回 200 + 既有任务 + `Idempotent-Replay: true`；同键不同内容返回 409 `idempotency_conflict`；初始状态由状态机置为 `needs_classification`（分类无映射）或 `queued`（已映射），并返回 202。Must NOT: 在请求线程里建 Pod、用内存 Map 判重、把同键同内容当成 409、引入文档里没有的 `submitted` 态。
  Closes: GAP-1
  Parallelization: Wave 2 | Blocked by: 5,8 | Blocks: 10,20,21,22,33
  References: PRD 8.2、11.3、FR-1/FR-5/FR-6/FR-43；`src/orchestrator/server.ts:43-81`。
  Queue deadline: 创建 `queued` 任务时在初态事务写入绝对 `tasks.queued_deadline`；本任务同时交付 `PATCH /api/v1/tasks/{taskId}`，按 `If-Match` 比较任务版本，在同一事务补分类、绑定模板并首次设置截止时间。未分类时截止为空；原因变化与幂等重放不延长时间。过期版本返回 409，无迁移、事件或派发。M1 用已发布模板夹具走真实路由；任务 22 联调正式模板。
  Queue position: 由同一队列查询按 `created_at, id` 稳定排序，位置从 1 计数，只在活动且同作用域的 `queued` 任务间计算：`project_concurrency` 与 `repo_write_lock` 按项目，`cluster_capacity` 与 `image_pending` 按集群。查询时计算，不持久化为权威值；每次重新计算，避免删除或恢复后位置漂移。无阻塞时 `queuePosition` 为 null。
  Durable submission: `202` 只能在同一事务提交规范化执行输入、提交指纹、模板绑定（未分类除外）、排队截止时间（如已排队）和首批事件后返回。规范化输入含实际执行所需的任务描述与不可变基线；只保存引用和数值，不保存令牌或密钥。已有任务的同键重试比较原始提交指纹，返回同一任务，不重新解析当前默认配置或模板。
  Submission boundary: 按任务 41 的 FR-18 覆盖条款，提交事务不创建 attempt、不写启动意图。任务 12 只在提交完成、准入允许后写派发事务；已返回 `202` 的任务可以尚无 attempt。
  Idempotent response boundary: 按任务 41 的 FR-43 验收覆盖条款，`202` 与同内容重放的 `200` 均返回同一 `taskId`；不要求提交响应提供 `attemptId`。冲突仍返回 409。
  Baseline input: 接受 PRD 11.3 的可选 `baseCommit`，仅在项目允许的仓库中解析并持久化完整提交标识；显式值不可解析时按 M0 错误契约拒绝，未提供时固化仓库默认分支当时的提交。提交者不能提供路径白名单或自带验收命令。
  Template limit timing: 本任务交付共享服务端校验器，对照已选模板拒绝超出超时、资源或工具白名单上限的请求（422 `exceeds_template_limit`）。已有映射的提交在钉住模板并入列前使用校验器；测试从任务 3 的迁移写入符合 M0 规格的模板和映射夹具，无需等待模板发布 API。无映射时保存待验证额度，返回 `202 needs_classification`，由本任务的补分类路由复用校验器后决定是否入列，任务 22 验证正式模板。
  Request security: 有无模板均校验输入结构，拒绝覆盖 Worker 令牌、端口或指定非项目白名单回调目标（422 `invalid_security_override`）。可选 `callbackUrl` 只接受项目预配置 HTTPS 白名单目标，持久化目标标识，由任务 26 在服务器侧解析。任务 20 验收已交付的真实提交 API。
  Acceptance criteria: `go test ./internal/api/ -run 'TestSubmitIdempotent|TestSubmitProjectAllowlist' -count=1` 通过；同键两次提交返回同一 `taskId` 且 `tasks` 只有一行；未白名单提交返回 403 `project_not_allowed`、留下拒绝审计且不新增任务；`queued` 任务的提交响应与查询均返回与活动排队一致的非空 `queuePosition`，无阻塞时为 null。
  QA scenarios: happy - 双击提交只产生一个任务；failure - 缺 `Idempotency-Key` 返回 400 `missing_idempotency_key`；向真实提交端点发送未白名单项目的请求，校验 403、错误码、拒绝审计和任务行数。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-9-submit.txt`
  Commit: Y | `feat(api): idempotent task submission without inline pod creation`
  Recommended task executor category: deep-low。

- [ ] 10. 业务准入与可解释排队
  What to do: 实现 `controlplane/internal/admission/`：检查项目并发上限、`repo_locks` 仓库写锁、项目状态、重复任务；项目配额或写锁阻塞时保持 `queued`，分别写 `project_concurrency` 或 `repo_write_lock`。提供在同一事务更新排队原因并在原因变化时追加 `task_queued` 的入口，供任务 16 写入真实调度观察得到的 `cluster_capacity`。Must NOT: 把排队当错误返回 4xx（仅挂起/鉴权/非法请求用 4xx）、编造未在枚举内的原因。
  Queue position contract: `queuePosition` 只在 `queued` 状态存在，取同作用域活动排队任务按 `created_at, id` 的稳定序号（从 1 开始）；进入别的状态或删除后重算，项目级原因不跨项目混排。任务 9 的 API 返回当前值，任务 16 的容量与镜像等待也复用同一查询。任务 10 测试重复读取一致、插入和离开后重算。
  Closes: GAP-4
  Parallelization: Wave 2 | Blocked by: 9 | Blocks: 11
  References: PRD 6.1、8.4、9.1、FR-4/FR-13/FR-14；`src/orchestrator/manager.ts:158`。
  准入事务：把原因判断接入任务 9 的提交事务，首次 202 就反映已有配额或写锁阻塞。写锁阻塞时初始 `task_queued` 含实际持锁 taskId；已映射的合法提交在 5 秒内可从 SSE 读到首条排队事件。按项目串行核验名额，预留与 attempt 同事务取得；普通排队任务不占名额，已预留的 attempt 不重复扣减。任务 12 用两个不同任务争最后一个名额及同一单写仓库，两项独立测试均只有一个胜者。正常完成、失败与取消后关闭 attempt 并释放名额和写锁；仍可能执行的 Worker 未证实停止前不得放锁。
  Timeout admission: `failed_start` 的启动超时任务若仍有 `bound` attempt，或 `failed/execution_timeout` 仍有 `active` attempt，准入仍计入该 attempt 的项目并发占用并保留仓库写锁，直至任务 16 确认停止并提交清理。防止超时但仍在运行的 Worker 与后来者同时写仓库。
  Acceptance criteria: `go test ./internal/admission/ -run 'TestQuotaQueue|TestRepoLockQueue' -count=1` 通过；配额场景用不同仓库，写锁场景留出配额。分别核对 202 的原因与数据库事件，写锁事件指向真实持有者。
  QA scenarios: happy - 并发上限 1 时第二任务 `queued` 且有原因；failure - 项目 `suspended` 时提交断言 403 `project_suspended` 而不是排队。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-10-admission.txt`
  Commit: Y | `feat(admission): business admission with explicit queue reasons`
  Recommended task executor category: deep-low。

- [ ] 11. 三层时钟与调度推进
  What to do: 实现 `controlplane/internal/admission/clock.go`：`queued_deadline`、`start_deadline`、`run_deadline` 三个独立截止时间；到期只用 9.1/7.4 已定义或经任务 41 M0 签收**补入**的迁移：排队超时 → `failed`（原因 `queue_timeout`，事件 `task_failed`；此边 9.1 未画，任务 41 必须写入契约，任务 5 的迁移表同步加入并由本任务测试）、启动超时 → `failed_start`（`task_failed_start`）、运行超时 → `failed`（`execution_timeout`，`task_failed`）。不得发明 9.1 之外的状态（如 `timed_out`）或 12.2 之外的事件名。Must NOT: 用一个超时覆盖三段、把排队时间计入运行预算、新增事件名。
  Closes: GAP-4
  Parallelization: Wave 2 | Blocked by: 10 | Blocks: 12,23,30
  References: PRD 8.4、FR-15、NFR-3。
  Classification TTL: 同一时钟扫描使用 `created_at` 与配置的未分类 TTL；超期仍未分类时调用任务 5 的迁移守卫。真实数据库验证超期转 `rejected/classification_timeout`、未超期不变、并发补分类不被覆盖。
  Queue expiry without an attempt: 扫描 `tasks` 的 `queued` 记录，不依赖 `attempts` 联表。以原绝对截止时间及任务版本提交 `failed/queue_timeout` 与 `task_failed`，与派发互斥。真实数据库测试用项目配额或仓库写锁阻止目标任务创建 attempt，在截止前停止 Go、截止后以同一数据库重启；目标按原截止时间收敛并仅新增一条失败事件，重启前后尝试数都为零。
  Timeout handoff: 启动超时事务以 `starting` 与当前 `bound` attempt 为守卫，提交 `failed_start`（原因 `start_timeout`）及 `task_failed_start`，保留 attempt 和租约；运行超时对应 `failed/execution_timeout`、`task_failed` 和保留的 `active` attempt。两种任务状态与 attempt 状态的组合是任务 16 可在重启后重新发现的停止条件；同事务撤销派发资格，不在事务中操作 Pod，也不先释放仓库写锁。迟到接单回执不得推进终态任务。
  Acceptance criteria: `go test ./internal/admission/ -run TestThreeClocks -count=1` 通过；断言排队 1ms 后 `queued_deadline` 触发而 `run_deadline` 未动。
  QA scenarios: happy - 三段各自到期产生 `task_failed`(queue_timeout)/`task_failed_start`/`task_failed`(execution_timeout)，状态分别为 `failed`/`failed_start`/`failed`；failure - 把 `run_deadline` 设为已过期而任务仍在 `queued`，断言不判运行失败。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-11-clocks.txt`
  Commit: Y | `feat(admission): separate queued, start and run deadlines`
  Recommended task executor category: deep-low。

- [ ] 12. attempt 生命周期与「先提交意图再建 Pod」
  What to do: 实现 `controlplane/internal/dispatch/attempt.go`：同一事务写 `attempts`（含 `launch_intent`）与 `attempt_launching` 事件，提交后才调用 K8s；丢失响应重启后按 `launch_intent` 恢复；`fence` 每次新尝试递增。Must NOT: 先建 Pod 再落库、把 attempt 存在内存、用 `taskId` 当 attempt 身份。
  Closes: GAP-3
  Parallelization: Wave 2 | Blocked by: 5,11 | Blocks: 13,14,15,23
  References: PRD 8.5、FR-18、FR-43、13.2；`src/orchestrator/manager.ts:171-181`。
  Dispatch boundary: 按任务 41 对 FR-18 的覆盖条款，在任务 9 已提交的基础上，锁任务行并在准入事务内重验排队状态、配额、仓库写锁和截止时间；同事务取得准入资格、写唯一 attempt、其启动意图和 `attempt_launching`。提交后才发出创建 Pod 请求；准入不通过时不写 attempt 或意图。
  Launch dispatch guard: 先提交 `launch_intent.createSentAt`，它只表示“可能已发出”。实际发送前重新取得任务行锁并重验任务、版本、当前 attempt/fence 和派发资格；重验与发出请求之间不能插入撤销，等待回执不占该锁。撤销先提交则不发送；发送先发生则撤销后禁止执行。恢复时按确定名查询，存在时验证意图、标签和 UID（若已绑定），不能仅凭 `AlreadyExists` 认领；仍可派发且未找到时只用原意图和原名提交。资格已撤销则绝不重发；未绑定的 launching 按 M0 记 launch_failed，已绑定的按原 UID 清理。单次未找到对象不能排除迟到创建：持续对账发现晚到 Pod 时核对原意图、禁止接单并清理，不改终态、不产生新尝试。
  Acceptance criteria: `go test ./internal/dispatch/ -run 'TestIntentBeforeCreate|TestResumeFromIntent' -count=1` 通过；测试注入「提交后、建 Pod 前崩溃」，重启后断言只建 1 个 Pod。另覆盖 `createSentAt` 已提交但请求未发出：任务仍 `queued` 时重启后按同名重发并恰好得到 1 个 Pod；同窗口下先取消则重启后零创建请求、零 Pod。
  QA scenarios: happy - 正常路径产生 1 attempt + 1 Pod；failure - 崩溃恢复路径断言 attempt 数不增、Pod 数不增；另用 `TestCreateSentWithoutPod` 分别验证仍可派发时同名重发只得到一个 Pod（`AlreadyExists` 时认领）与取消后零创建。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-12-intent.txt`
  Commit: Y | `feat(dispatch): persist launch intent before creating a pod`
  Recommended task executor category: deep-high — 跨进程与数据库的恢复边界。

- [ ] 13. Pod 规格：attempt 派生名、无服务账号令牌、出向白名单
  What to do: 在 `controlplane/internal/dispatch/podspec.go` 生成 Pod：名 `worker-<attemptId 全量转小写并哈希缩短到 40 字符内>`（不得只取前缀），配置 `automountServiceAccountToken: false`、`runAsNonRoot`、`seccompProfile: RuntimeDefault`，不注入旧可选 token，强制 `SENPI_RPC_REQUIRE_TOKEN=1`。`k8s/worker-networkpolicy.yaml` 出向只允许 DNS、目标仓库、对象存储、控制面和任务 41 签收的模型代理；代理只开放指定命名空间、Pod 标签和 TLS 端口。M1 白名单夹具使用同标签、端口的代理替身，不依赖发布环境。Must NOT: 用 taskId 命名、把控制面凭证放进 env、保留任意出向或开放模型供应商公网地址。
  Closes: GAP-3
  Parallelization: Wave 2 | Blocked by: 12 | Blocks: 14,16,42
  References: PRD 8.5、FR-17/FR-19/FR-41/FR-42、R11；`src/orchestrator/pod-spec.ts:14-25`、`:62-71`、`k8s/worker-networkpolicy.yaml:11`。
  Worker identity mount: Pod 规格只挂载本 attempt 的短期身份和公开信任链；通过 Pod 元数据注入 UID，不挂载签发私钥、控制面证书、服务账号令牌或平台数据库及 Auth 凭证。任务 16 负责绑定后签发；任务 13 早期门槛使用同形测试证书，独立于任务 15/16/42。
  部署顺序：创建 Pod 时先声明按 attempt 派生的专用凭证挂载名；控制面看到该 Pod UID 即可绑定并签发，不等待 Worker Ready 才创建凭证。任务 16 的隔离集群夹具提供限定命名空间的签发、续期与清理权限，任务 44 发布时复用。无凭证不得接单；故意暂缓签发时能观察到未就绪，补齐后同 UID 完成握手。
  Acceptance criteria: `go test ./internal/dispatch/ -run TestPodSpec -count=1` 通过（断言同一完整 attemptId 稳定派生同名，长公共前缀的不同 ID 派生不同名、`AutomountServiceAccountToken==false`、env 含 `SENPI_RPC_REQUIRE_TOKEN=1`、NetworkPolicy 出向仅白名单）；门槛 5 早期验收：用可用测试镜像生成真实 Pod，检查服务账号令牌未挂载、受控白名单目标可达、受控非白名单目标被拒。保存检查夹具和结果供任务 37 复用；早期结果不作为发布基线证据。
  QA scenarios: happy - 渲染出的 YAML 与 golden 文件逐字相等；failure - Pod 规格测试注入用户提供的令牌同名值，断言实际规格仍只使用服务端配置。真实提交 API 的 422 由任务 20 验收。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-13-podspec.yaml`
  Commit: Y | `feat(dispatch): attempt-derived pod spec with no cluster credentials`
  Recommended task executor category: deep-low。

- [ ] 14. 启动对账与优雅停机
  What to do: 实现 `controlplane/internal/reconcile/`：启动时接管运行中 attempt、清理无主 Pod（`attempt_lost`/`attempt_abandoned`）、终态不被覆盖；SIGTERM 时停止接收、flush 未落库事件、断开订阅、退出。Must NOT: 启动时覆盖终态、把 pod 删除当成功、停机时丢事件。
  Closes: GAP-1, GAP-6
  Parallelization: Wave 2 | Blocked by: 7,12,13 | Blocks: 15,18,20,27,30,37
  M1 exit: 交付 `scripts/gates-m1.sh` 及仅供测试的夹具，运行真实 Go 进程、任务 4 的真实数据库和隔离测试集群。夹具以预先存在的模板记录为任务入参，调用任务 12 的意图写入和任务 13 的 Pod 生成路径启动可持续运行的测试容器；门槛 1 在 Pod 创建后、响应确认前强制终止控制面并重启，核对原 UID 与 attempt 被接管、无第二份工作负载、独立终态样本不变。门槛 2 夹具用任务 6 的事件追加入口写入可核对序列，经任务 7 的真实 SSE 端点中途断开，期间继续写入，携带中断前游标重连并对照完整事件序列。门槛 5 复用任务 13 的真实 Pod 隔离夹具。前两项不调用 M2 观测接收器、模板执行或心跳；不以模拟集群或数据库作通过证据。
  M1 契约夹具还须经真实提交和补分类 HTTP 路由验证 FR-7，并用已持久化缺口样本验证 FR-24 的回放；上游缺口生产者归 M2、实际保留期作业归 M4。SIGTERM 前提交带唯一标识的观测批次，停止接收后等待处理完成，核对已接收条数与已落库条数相等，重启回放游标不重复。此时用事件入口夹具，不假设 M2 Worker 已就绪。
  References: PRD FR-39/FR-40、8.10；`src/orchestrator/manager.ts:335-369`、`:436`（非原子清理）。
  Acceptance criteria: `go test ./internal/reconcile/ -run 'TestAdoptOnStart|TestAbandonOrphan|TestShutdownFlush' -count=1` 通过；断言启动后终态任务的行与事件数不变。
  Gate evidence: `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json` 必须分别记录门槛 1、2、5 通过以及运行时间、Pod UID/attempt 快照、断线前后游标与隔离断言的证据；任一失败即不进入 Wave 3。
  QA scenarios: happy - 造一个运行中 attempt 后重启，断言被接管；failure - 造一个终态 attempt 与孤儿 Pod，断言终态不变且 Pod 被清理。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-14-reconcile.txt`
  Commit: Y | `feat(reconcile): startup adoption and graceful shutdown`
  Recommended task executor category: deep-high — 恢复路径与终态不可覆盖交汇。

- [ ] 15. worker 适配层：attempt 绑定与观测上报
  What to do: 改 `src/worker/gateway.ts` 并实现 Go 观测端点 `/api/v1/internal/attempts/{id}/observations`。每次上游订阅生成新的 `subscriptionId`，观测携带该标识、`attemptId`、`fence` 和可用的 `sourceSeq`。Worker 在首次接收观测时分配 `deliveryId`，重投复用原 ID，即使其间更换了上游订阅；Go 鉴权后在同一事务按 `(attemptId, deliveryId)` 写唯一收据和事件。收据独立于摘要保留期，按尝试保留，由本任务附加迁移交付。保留 `agent_end` 的 `aborted`/`willRetry` 证据。Worker 报告上游断线、会话丢失及同订阅跳号，Go 将缺口通知持久化为 `source_gap`：记录观测时间及已知的订阅与序号，未知起止边界用 `null`，仅在同订阅已知跳号时记录精确缺失区间。Worker 不自行决定终态；启动自检失败退出非零。Must NOT: 修改 senpi RPC、按源序号跨订阅去重、用平台游标断号推断上游缺口、在日志打印 token、用 mock 代替真实观测端点。
  Closes: GAP-5
  Parallelization: Wave 3 | Blocked by: 4,12,14 | Blocks: 16,17,42
  Acknowledgement and replay: Worker 在发送前把待确认观测及 `deliveryId` 放入同一进程内的有界待发队列；Go 仅在收据和事件事务提交后确认，已提交收据的重投返回同一确认。Go 不可达、响应丢失或返回可重试错误时，Worker 保留原记录并退避重投，收到对应确认后才出队。队列达到上限时暂停拉取并保留已接收记录；若上游不支持背压而断流，复用 `source_gap` 报告实际中断，不丢弃尚未确认的记录。过期 fence 或无效载荷等明确的永久拒绝结束该投递并记入诊断，不循环重投。该保证针对 Worker 仍存活时的 Go 停机；Worker 本身失联走 M0 失联规则。
  References: PRD 8.5、FR-17/FR-20、R11；`src/worker/gateway.ts:117-188`、`src/worker/senpi-rpc-client.ts:160-175`。
  Observation authentication: 用任务 41 签收的双向 TLS，校验 Worker 证书角色和绑定的 attempt/fence；任务 15 用测试签发方验收缺失、无效或其他 attempt 的身份被拒，不写收据或事件。任务 16 接入已绑定 Pod UID 的校验和真实签发。Worker 证书不作为用户 JWT 或控制面出站身份接受。
  Real Senpi test migration: 本任务迁移 `test/worker-real-senpi.test.ts`。用真实 Senpi daemon、Worker RPC 客户端及新观测适配层执行原有 bash 夹具，校验实际输出、退出码、顺序及断开后的重投；用双向 TLS 向真实 Go 观测端点验收合法和拒绝身份。使用测试驱动直接启动 Senpi RPC 会话，不等待任务 42 的执行路由。删除的是新版测试中的旧 Bearer 提交流程、Worker `phase=completed`、Worker `result` 和旧 NDJSON 路由断言；以真实观测重放、去重和 Go SSE 回放替代旧流覆盖。整条执行入口与 Go 终态归任务 42、27。
  Legacy regression fixture: 修改 Worker 源码前，从本任务前的工作区快照用旧 `Dockerfile.worker` 构建并保存兼容 Worker 镜像到测试与演练可拉取的仓库；将固定的 `repo@sha256`、源码快照标识和构建结果记入 `task-15-legacy-worker.json`，供任务 44 复用。在本任务迁移 `test/orchestrator-k8s-e2e.test.ts`，删除对当前 Worker 与 Senpi 启动代码的直接导入，改为启动并清理该固定摘要的真实容器：用测试 Bearer 配置并映射到本地临时端口，以实际健康探针等就绪；把该端口及镜像引用交给既有旧控制面夹具。保持原 mock K8s API 及旧流 `result`、旧终态、回调和回收断言；改造前后均运行 `bun test test/orchestrator-k8s-e2e.test.ts`，记录实际容器镜像标识和通过结果。缺失固定镜像或容器启动失败须报错，不跳过、不替换为新版 Worker。
  Acceptance criteria: `bun test test/worker-real-senpi.test.ts test/worker-observation.test.ts` 通过；真实 Bun→Go POST 经数据库验证新订阅复用源序号仍追加新游标，同一 `deliveryId` 的重投只记一次，控制面重启后收据仍生效，且 Worker 无 `completed` 终态上报。旧 UID 拒绝归任务 16。
  工具结束回归：同一会话中先上报一个成功 bash_end，随后继续执行第二步；核对首步退出码已公开为脱敏摘要，但没有任务终态、Worker 没有停止会话。实际检查或会话停止后才由 Go 仲裁。
  QA scenarios: happy - 真实 senpi 会话跑只读任务，控制面收到观测；failure - 断开并重开实际推送连接，在可控上游夹具中令两个订阅复用 `sourceSeq`，确认新旧观测各入库一次、断线前观测同 ID 重发不新增行、SSE 收到一条 `source_gap` 且未知边界为 `null`；另用同订阅跳号验证已知区间。缺 `SENPI_RPC_REQUIRE_TOKEN` 时启动退出码非零。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-15-worker.txt`
  Commit: Y | `feat(worker): bind observations to attempt identity`
  Recommended task executor category: deep-high — 跨语言/跨进程契约，且要保住既有 senpi 行为。

- [ ] 16. Pod UID 绑定、容量等待与终态证据
  What to do: 在 reconciler 中按当前 `launch_intent` 与 fence 绑定 Pod UID 并发 `attempt_bound`，监听调度、镜像、就绪、驱逐和失败；拒绝旧 UID 观测并写 `stale_observation`。Pod 尚未获得调度时任务保持 `queued`；对应 UID 的容量不足证据写 `queue_reason=cluster_capacity`，镜像仍拉取时写 `image_pending`；镜像拉取失败（`ErrImagePull`/`ImagePullBackOff`/`InvalidImageName`）不是排队也不是成功，写 `failed_start`（原因 `image_pull_failed`）与 `task_failed_start`，并把镜像名、容器名和脱敏错误摘要持久化到诊断证据（截断到 512 字符，不含凭证）；前两种排队原因均调用任务 10 的事务入口并只在原因变化时发 `task_queued`。拉取失败则同事务提交终态与证据，并由对账按任务 12 的原 UID 规则清理 Pod。保留同一 attempt/Pod；只有镜像可用或容器就绪证据到达且当前 fence 仍有效时，才原子清除原因并进入 `starting`，随后由就绪证据推进并下发执行。启动截止时间从进入 `starting` 计算；等待调度只消耗排队预算。重启继续观察原 UID；排队超时或取消任务先撤销派发；若已发出创建请求，按任务 12 的 `launch_intent.createSentAt` 认领可能存在的 Pod 并禁止执行；清理对应 Pod 并按签收契约收敛尝试。Must NOT: 只按名字认领、接受旧 UID、容量不足时创建替代尝试、把驱逐当成功。
  Closes: GAP-3
  Parallelization: Wave 3 | Blocked by: 13,15 | Blocks: 17,21,23,30
  Dispatch recovery: 调度端从已绑定 Pod 的鉴权就绪握手读取 Worker 进程启动标识，再在发请求前持久化 attempt、fence、Pod UID、进程标识和本次不可变执行输入。未保存接单确认时，对同一 UID 和同一进程重发原请求，由任务 42 返回既有执行回执；控制面保存回执后接管该会话，不开新会话。进程已替换且接单状态无法确认时，按 M0 的执行丢失规则收敛，不向新进程或新 Pod 重发。任务 16 用协议夹具验收恢复分支，真实 Worker 联调归任务 27。
  References: PRD FR-14、FR-17、FR-39、9.1–9.2、13.2；任务 10–12、41；`src/orchestrator/k8s-client.ts:88-137`。
  Dispatch from storage: 启动对账主动扫描未派发的 `queued` 任务并交给正常准入。按任务持久化执行输入和已钉住模板恢复执行请求；仓库凭证按引用从受控存储取得。Worker 就绪时登记的 attempt 执行请求与指纹从此组数据构建，不依赖收到 POST 的进程、重试 POST 或变化后的项目默认值。
  Scheduling evidence: Pod UID 可在排队时先绑定并发 `attempt_bound`，该事件不代表任务迁移。调度证据只绑定 UID 并记录调度时间，不触发迁移；只有同 UID 的镜像可用或容器就绪证据到达时，才在 `queued→starting` 事务中发带迁移标记的 `progress_note`，启动截止时间从该迁移起算。收到同 attempt 的 Worker 执行接单证据时，在 `starting→running` 事务中发 `task_started`。重启及迟到、重复观测不得重发已提交的迁移。
  Queue reason by evidence: 调度证据与镜像或就绪证据分开处理。已调度但镜像尚未可用时保持 `queued` 和 `image_pending`；仅收到 UID 的 Pod 已创建不能清除原因或进入 `starting`。容量受限和镜像等待的查询结果都包含任务 10 的 `queuePosition`，据此判断排在最前的可满足任务。
  Timeout cleanup: 本任务持续扫描 `failed_start/start_timeout` 与 `bound`、`failed/execution_timeout` 与 `active` 两种组合，包括启动对账；对已绑定的原 Pod UID 发带 UID 前置条件的正常删除，拒绝同名异 UID，不重新派发，也不因缺少接单回执假定 Worker 没在运行。删除请求被接受不算停止；观察同 UID 的 Worker 已终止或在正常删除后确认原 Pod 消失，才在同一事务关闭 attempt、追加对应事件并释放并发占用与仓库写锁。启动超时走 `bound→abandoned` 和 `attempt_abandoned`，运行超时走 `active→aborted` 和 `attempt_aborted`。暂时无法确认时保持待清理并记录审计；后续对账继续处理，不改写任务终态。任务 27 用真实 Pod 复验两种情况。
  Issuance: 仅在持久化意图对应的 Pod UID 绑定后，给 `(attemptId, fence, Pod UID)` 签发短期 Worker 叶证书并完成该 Pod 专用凭证挂载；过期、UID/fence 改变或回收后不接受新观测。控制面使用独立的出站身份验证 Worker 握手并派发执行，绝不把该私钥挂入 Worker。对账时只在当前绑定有效期内重续，回收时删除专用凭证。
  正常收口：任务终态仲裁与 attempt 完成/失败/中止、对应 attempt 事件同事务记录；停止确认后按原 UID 幂等回收 Pod、归还预留与写锁。数据库先记待清理，不以删除请求被接受作为已回收。成功、检查失败、取消分别注入收口后停机再启动，验证无泄漏、无重复终态、下一任务可准入。
  Acceptance criteria: `go test ./internal/reconcile/ -run 'TestBindUID|TestIgnoreStaleObservation|TestCapacityQueueResume' -count=1` 通过；同一 Pod 重复报告容量不足只追加一次排队原因事件，恢复调度后同一 attempt 推进；重启不重复建 Pod，排队超时后迟到调度证据不得开始执行。另用 `TestImagePendingQueue` 覆盖已调度但镜像未就绪的 Pod：任务仍为 `queued`、原因 `image_pending`、`queuePosition` 与活动排队查询一致，镜像可用后才以同一 UID 进入 `starting`。
  QA scenarios: happy - 查询 `GET /api/v1/tasks/{id}` 看到 `queued` 与 `queueReason=cluster_capacity`，释放容量后观察到同一 attempt 的 Pod UID 推进至 `starting` 与 `running`；failure - 真实观测端点拒收旧 UID 并审计；排队超时后清理待调度 Pod，迟到观察不改终态。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-16-uid.txt`
  Commit: Y | `feat(reconcile): bind pod uid and ignore stale observations`
  Recommended task executor category: deep-low。

- [ ] 17. 终态判定：期望输入成功 + 静默窗口 + 产物校验
  What to do: 实现 `controlplane/internal/store/terminal.go`：成功需三者同时成立——期望输入的成功结果、新的静默证据、产物验证通过；识别 `aborted`、`willRetry`、压缩续跑与排队续跑，任一存在则不得判成功；取消竞态下由状态机串行裁决。Must NOT: 以 `agent_end` 单事件判成功、把 `aborted` 归一化为 `result`、用超时兜底当成功。
  Closes: GAP-5
  Parallelization: Wave 3 | Blocked by: 5,15,16 | Blocks: 19,22,25,27,34
  References: PRD FR-20、8.6、R12；`src/worker/senpi-rpc-client.ts:170-175`、`src/worker/gateway.ts:179-185`、`src/orchestrator/manager.ts:250-259`。
  Abort handling: 经证实已停止且不再继续的 `aborted` 执行，只有任务处于 `cancel_requested` 时才能收敛为 `cancelled`；未请求取消则从 `running` 收敛为 `failed`，原因 `aborted`。仍有重试或续跑时，不把 `agent_end` 当成停止证据。
  Acceptance criteria: `go test ./internal/store/ -run 'TestTerminalRequiresEvidence|TestAbortedNotSuccess|TestCancelAfterStopEvidence' -count=1` 通过；断言有 `willRetry` 时保持 `running`，任何 `aborted` 观察都不会被当作成功证据。
  QA scenarios: happy - 成功所需三项证据齐备才 `succeeded`；另用任务 5 的真实迁移接口在夹具中先提交 `running→cancel_requested`（含命令引用和审计），确认未终态，再注入同 attempt 的 `aborted`、`agent_end` 和已停止且无续跑证据，断言 `cancelled` 且无 `task_succeeded`。failure - 对另一条 `running` 任务不提交取消请求，注入同等停止证据，断言 `failed/aborted`、无 `task_cancelled` 和 `task_succeeded`。任务 17 不等待任务 23 的 HTTP 端点。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-17-terminal.txt`
  Commit: Y | `feat(store): terminal decision from evidence, not from stream end`
  Recommended task executor category: ultrabrain — 竞态与语义交织，最容易写成“看起来对”。

- [ ] 18. SSE 心跳与保活
  What to do: 空闲 15s 发送 `: heartbeat` 注释行（不分配游标、不落库），并在可配置间隔内保持连接；补 `Last-Event-ID` 与心跳共存测试。Must NOT: 给心跳分配游标、把心跳写进事件表。
  Closes: GAP-2
  Parallelization: Wave 3 | Blocked by: 7,14 | Blocks: 27,36
  References: PRD FR-25、11.4。
  Acceptance criteria: `go test ./internal/sse/ -run TestHeartbeatNoCursor -count=1` 通过；断言 3 次心跳后 `task_events` 行数不变。
  FR-25：在真实流上保持 10 分钟无业务事件，记录每次注释及时间戳；相邻保活间隔按 15 秒配置，连接未断、无 Connection 响应头、事件行数及游标不变。
  QA scenarios: happy - `curl -N` 30s 内看到 ≥1 行 `: heartbeat`；failure - 长思考 60s 连接未断。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-18-heartbeat.txt`
  Commit: Y | `feat(sse): comment-line heartbeats without cursors`
  Recommended task executor category: quick。

- [ ] 19. 落库前脱敏与数据库哨兵测试
  What to do: 在观测落库入口实现归一化管线：只保留阶段、工具名、耗时、脱敏结果摘要与用户可见摘要；不落库原始推理、完整工具参数与完整输出。查询真实数据库以验证，再由 F3 在诊断、webhook 和产物都交付后验证对外路径。Must NOT: 在落库后再脱敏、把原始 payload 留在 `audit_log`。
  Closes: GAP-6
  Parallelization: Wave 3 | Blocked by: 6,17 | Blocks: 25,31
  References: PRD FR-26/FR-44、12.3；`src/orchestrator/manager.ts:351`、`:385`。
  Acceptance criteria: `go test ./internal/events/ -run TestSentinelAbsent -count=1` 通过；断言测例发出的观测确实落库，并查询 `task_events` 与 `audit_log` 证明两处均不含哨兵。
  落库契约从任务 15 的第一版接收器起只接受允许的元数据和脱敏摘要；19 补全规则与哨兵测试，不能先保留原始载荷再迁移。Task 25 接入超长输出的制品引用及校验和。
  QA scenarios: happy - 准许的事件摘要实际入库；failure - 在原始工具参数和输出中注入哨兵及模拟密钥，断言数据库保留对应事件但无哨兵、模拟密钥或原始字段。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-19-sanitize.txt`
  Commit: Y | `feat(events): sanitize before persist with sentinel proof`
  Recommended task executor category: unspecified-high。

- [ ] 20. 请求只能收紧 + 安全参数不可改写
  What to do: 在 M1 通过后，用任务 9 的真实提交 API 和数据库模板夹具验收请求收紧、超限拒绝、安全参数覆盖拒绝及回调白名单，不另写校验器或等待任务 22 的模板发布。断言合法请求写实际收紧值和回调目标标识，越界或非法覆盖请求不写任务也不生成 Pod。Must NOT: 以替身代替服务端校验、接受静默截断、直接投递到客户端给出的 URL。
  Closes: GAP-4
  Parallelization: Wave 3 | Blocked by: 9,14 | Blocks: 26,27
  References: PRD FR-41/FR-42；`src/orchestrator/pod-spec.ts:33`、`:36`、`src/shared/types.ts:27`。
  Acceptance criteria: `go test ./internal/api/ -run TestTightenOnly -count=1` 通过；断言 4 个越界用例全部 422 且错误码精确。
  QA scenarios: happy - 收紧请求被接受，`run_budget_sec` 等于请求值，白名单回调只持久化目标标识；failure - 用真实提交 API 请求覆盖 `WORKER_API_TOKEN`，断言 422 `invalid_security_override`、任务和 Pod 行为均未发生；放宽到模板上限+1 或传入白名单外 `callbackUrl` 同样返回各自的 422。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-20-tighten.txt`
  Commit: Y | `feat(api): reject widened or security-overriding requests`
  Recommended task executor category: deep-low。

- [ ] 21. 并发幂等只产生一个尝试
  What to do: 复用任务 9 的项目级幂等键唯一约束和请求指纹比较：同键同内容的胜出请求返回 202，其余返回 200 与同一任务（`Idempotent-Replay: true`）；同键不同内容的胜出请求返回 202，冲突请求返回 409 `idempotency_conflict`。调度在任务行锁下只为胜出的任务派发一个初始 attempt，并保留 `UNIQUE(task_id, fence)` 数据库约束。Must NOT: 用进程内判重、对同键同内容返回 409、为冲突请求新建任务或 attempt。
  Closes: GAP-1
  Parallelization: Wave 3 | Blocked by: 9,16 | Blocks: 27
  References: PRD FR-43、13.2。
  Acceptance criteria: `go test ./internal/dispatch/ -run 'TestConcurrentIdempotent|TestConcurrentIdempotencyConflict' -count=1` 通过；两组均通过真实提交端点并发请求，先占满配额。所有 `202` 和同内容重放的 `200` 指向同一 `taskId`，冲突返回 409；收到全部响应后，按任务 ID 核对恰一条任务、零 attempt、零 Pod。释放配额后，等待该任务完成派发，核对恰一个初始 attempt、一个同 UID 的真实 Pod，且无额外派发。
  QA scenarios: happy - 同键同内容并发 20 次，恰一条 202，其他全为带重放标头的 200 且任务 ID 相同；failure - 用同一新键并发提交两种内容，允许任一内容先胜出，断言输掉的内容收到 409 `idempotency_conflict`，且没有创建额外任务或第二个 attempt；无幂等键返回 M0 签收的 400 `missing_idempotency_key`。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-21-idem.txt`
  Commit: Y | `feat(dispatch): single attempt per idempotency key under concurrency`
  Recommended task executor category: deep-low。

- [ ] 22. 模板 v3、分类映射与版本钉住
  What to do: 实现模板结构（步骤、每步工具白名单、资源、超时、验收条件、失败策略）、版本号与 `project_template_map`；任务提交时钉住 `template_id/version/hash`；验收条件必须机器可判（命令 + 期望退出码/断言）。Must NOT: 允许模板无版本、允许任务漂移到最新版本、接受“模型自述完成”作为验收。
  Closes: GAP-10
  Parallelization: Wave 4 | Blocked by: 3,9,17,42 | Blocks: 26,35
  References: PRD FR-9/FR-10、8.3。
  Shared template contract: Go API 验证并保存任务 41 冻结的 v3 `spec`，使用任务 42 提供的 `testdata/template-v3.json` 作契约夹具；发布版本后，按已钉住的版本及 hash 向 Worker 发送同形 `spec`，不另建执行侧格式。
  Queue deadline: 用正式发布模板联调任务 9 的补分类路由，核对绑定与首次入列截止时间同事务提交，不另写迁移路径。
  Classification input: 通过任务 9 已交付的补分类事务及同一个校验器对新选定模板版本和持久化请求限制重新校验，通过后才补齐 `tasks.execution_input` 分类、绑定模板并进入 `queued`。保留首次提交的其他执行字段及 `tasks.submission_fingerprint`；超限返回 422 `exceeds_template_limit`，任务仍为 `needs_classification`，模板和排队截止时间仍为空，无派发。
  Acceptance criteria: `go test ./internal/api/ -run TestTemplatePin -count=1` 通过；断言发布新版本后既有任务仍指向旧 hash。
  QA scenarios: happy - 未分类任务返回 202，随后 `PATCH /api/v1/tasks/{id}` 绑定额度足够的模板，同一 taskId 进入 `queued` 并返回钉住的版本和 hash；failure - 提交未分类任务请求预算为目标模板上限加一，先断言 202，补分类时断言 422 `exceeds_template_limit`；查询与数据库均确认仍未分类、无模板绑定、无排队截止时间、无队列事件及 attempt。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-22-template.txt`
  Commit: Y | `feat(api): versioned templates with machine-checkable acceptance`
  Recommended task executor category: unspecified-high。

- [ ] 23. 取消：排队直接终止，运行等待停止证据
  What to do: `POST /api/v1/tasks/{id}/commands` 按 M0 签收和 PRD 9.1 分支：`queued` 原子转为 `cancelled` 并退出队列，并先撤销派发资格：尚未发出的创建请求之后不得再发，已发出而回执未到的由任务 16 按意图与真实对象认领并清理，不发送停止命令。`running` 先转为 `cancel_requested`，只有确认停止后才转为 `cancelled`。运行取消超时则删除 Pod 并记原因（FR-49 的**受限例外**），删除请求成功不算停止证据；清理失败时保持 `cancel_requested` 并记错误。终态下取消返回既有状态。Must NOT: 无停止证据就把运行任务标成已取消、在取消路径产生 `task_succeeded`、把例外扩展为通用超时重试。
  Closes: GAP-5
  Parallelization: Wave 4 | Blocked by: 5,11,12,16 | Blocks: 24,27
  References: 任务 41；PRD 8.7、9.1、FR-28、FR-49（仅取消路径）。
  取消权限：任务 9 从已认证调用者写 `tasks.submitted_by`，不得由客户端代填。提交者仅能取消自己的任务，负责人可取消本项目任一任务；同项目另一提交者、审阅者和仅有平台角色者均为 403，只记拒绝审计。排队尚无 attempt 时允许空期望绑定，运行中要求匹配当前 attempt 与回合。未分类和 starting 不支持发起取消，返回 M0 签收的状态冲突；终态重放返回现状，不再次停止。
  Acceptance criteria: `go test ./internal/api/ -run 'TestCancelQueued|TestCancelPath|TestCancelTerminal' -count=1` 通过；分别验证排队立即取消、运行等待停止证据、终态保持不变；另用任务 12 的派发屏障分别覆盖意图已提交但创建未发、创建已发而回执丢失两个窗口。前者断言零创建请求；后者释放回执并断言至多一个已认领、未执行的 Pod 被清理，任务仍为 `cancelled` 且无新 attempt。
  QA scenarios: happy - 分别取消无 Pod 和有待调度 Pod 的排队任务，立即查到 `cancelled`、无新 attempt/Pod，已有待调度 Pod 被清理且无执行派发；取消运行任务，先可查到 `cancel_requested`，确认停止后才为 `cancelled`；failure - 注入运行中取消的清理失败，状态保持 `cancel_requested` 且有错误原因；已完成任务取消返回原终态且不新增事件。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-23-cancel.txt`
  Commit: Y | `feat(api): cancel through cancel_requested with forced-stop fallback`
  Recommended task executor category: deep-low。

- [ ] 24. 命令六态回执
  What to do: 命令表与回执：`recorded/accepted/applied/completed/rejected/unknown` 六态，命令 ID 固定、绑定 attempt/会话/期望回合；重复命令返回既有回执。Must NOT: 新增第七态、用 HTTP 状态码代替回执状态。
  Closes: GAP-1
  Parallelization: Wave 4 | Blocked by: 5,23 | Blocks: 27,28
  References: PRD FR-29、9.3、11.5。
  Acceptance criteria: `go test ./internal/api/ -run TestCommandReceipts -count=1` 通过；断言六态迁移合法、其余返回 `ErrIllegalTransition`。
  命令边界：先核验调用者与目标任务；已授权的同 ID、同内容重放已有回执，不再校验已经推进的旧回合。新命令期望 attempt/turn 不符或同 ID 异内容返回 409 `command_conflict`，无新命令事件或停止动作。数据库/Worker 夹具分别覆盖六种回执及其同名事件；无法确认的命令进对账，不盲目重发。
  QA scenarios: happy - 命令从 recorded 走到 completed；failure - 重复命令断言返回同一 commandId 且事件数不增。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-24-commands.txt`
  Commit: Y | `feat(api): idempotent command receipts with six states`
  Recommended task executor category: deep-low。

- [ ] 25. 产物采集、报告结构与对象存储
  What to do: 产物写 Supabase Storage（`taskId/attemptId/...`），`artifacts` 表记 kind/路径/大小/hash/`attempt_id`；报告只收录脱敏的检查结果、失败位置及耗时，不复制原始工具输出；含已知凭证的产物在存储前拒绝。`GET /api/v1/tasks/{taskId}/artifacts` 列产物；`GET /api/v1/artifacts/{artifactId}/download` 从产物查所属项目并核验访问权限，只向授权成员签发短期链接。Must NOT: 把产物存进数据库大字段、返回永久公开 URL、以客户端传入的项目作为授权依据。
  Closes: GAP-10
  Parallelization: Wave 4 | Blocked by: 17,19,42 | Blocks: 26,31
  References: 任务 41；PRD FR-33/FR-34/FR-35（仅受控下载）、8.8、11.2、13.3。
  Acceptance criteria: `go test ./internal/api/ -run TestArtifacts -count=1` 通过；断言 `attempt_id` 非空；`UNIQUE (task_id, attempt_id, kind)` 允许同一次尝试各存一条 patch 与 report，重复同类被拒、签名链接 TTL ≤ 15m。
  产物一致性：在当前 attempt 身份下上传私有对象，Go 校验实际字节、大小、SHA-256 后，原子登记索引并发 `artifact_ready`；检查结果发 `verification_finished`。相同 task/attempt/kind 重复登记返回 409，不替换已发布内容；上传后登记失败不得使对象可下载。失败报告测试含一项实际失败检查的文件路径、行号、耗时和退出码；下载字节、索引和事件三方 hash 必须相等。超长输出只生成脱敏摘要引用，不保存原始工具输出。
  QA scenarios: happy - 授权成员用 `GET /api/v1/artifacts/{artifactId}/download` 取得签名链接，下载内容 hash 与上传记录相同；failure - 他项目成员请求同一路径返回 403、无签名链接且有拒绝审计；任务嵌套下载路径返回 404。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-25-artifacts.txt`
  Commit: Y | `feat(artifacts): collect artifacts with structured check reports`
  Recommended task executor category: unspecified-high。

- [ ] 26. 交付契约：补丁不合并、终态回调
  What to do: 保存任务开始和结束的远端 refs 校验，差异持久化为 `delivery_contract_violated` 审计，并按任务 41 的优先级裁决；只有仍有交付资格的运行任务进入 `failed_verification`。成功交付清单严格为 `patch` 和 `report`；FR-33 的日志摘要归入报告，或作为受控诊断引用，不列为第三项成功交付物。在终态事务提交后由 Go 控制面投递可选 webhook，从任务 20 校验过的项目目标标识查询当前服务端白名单，只向匹配目标发送含任务 ID、终态、完成时间的字段白名单 JSON；不允许重定向，无匹配目标不发送。记录脱敏的投递结果，投递结果不得反写任务终态。Must NOT: 推送分支、自动合并、把 refs 变化当成功、在 webhook 发送原始推理、工具参数或输出。
  Closes: GAP-10
  Parallelization: Wave 4 | Blocked by: 20,22,25 | Blocks: 27
  References: PRD FR-42/FR-44/FR-45、8.8；`src/orchestrator/manager.ts:370-398`（旧版回调）；任务 20。
  Acceptance criteria: `go test ./internal/api/ -run 'TestDeliveryContract|TestTerminalWebhook' -count=1` 通过；仍可交付时 refs 变化产生唯一 `task_failed_verification`。分别在最终比对等待期间提交执行超时或运行取消终态，再释放含差异的比对结果；断言仍为原终态、仅新增关联 `delivery_contract_violated` 审计，无第二终态事件、无成功交付或第二次终态回调。另测超时已到但定时器未提交时，refs 比对也不能提交交付终态。测试接收器收到的终态摘要符合字段契约。
  QA scenarios: happy - 正常任务 refs 前后一致，白名单接收器在终态提交后实际收到任务 ID 和终态；failure - refs 变化时任务失败；目标被移出白名单或返回重定向时，不向未配置目的地投递，终态不变。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-26-delivery.txt`
  Commit: Y | `feat(delivery): patch-only contract with ref immutability check`
  Recommended task executor category: deep-low。

- [ ] 27. M2 退出：门槛 1/2/3 回归套件
  What to do: 校验任务 14 已留下 M1 三项通过记录；在完整 M2 环境复跑其门槛 1、2 夹具，新增门槛 3（中止语义），统一从 Go 测试套件 `controlplane/internal/gates/` 调用。用任务 22 的 API 固定模板版本，验证任务 42 实际按该版本执行并记录版本与检查报告。Must NOT: 用 mock 替掉真实 Postgres、把第一次 M1 验收拖到此任务。
  Closes: GAP-1, GAP-2, GAP-5
  Parallelization: Wave 4 | Blocked by: 14,17,18,20,21,23,24,26 | Blocks: 31,37,44
  References: PRD 15.2 门槛 1–3。
  Restart before dispatch: 真实数据库和集群中用已占用的配额阻止创建 attempt；提交含独特描述、明确基线、模板版本和预算的任务，收到 `202` 后确认该任务有持久化输入且无 attempt，随即强制终止 Go。重启期间不重提原请求；释放配额后，同一任务以原描述、基线、模板和预算执行，新增一个 attempt，独立启动计数为一。将重启前零 attempt、前后 task ID、真实 Worker 接单输入与启动次数写入 `gates-m2.json` 门槛 1，敏感字段只记断言结果。
  Worker terminal authority: 通过任务 42 的真实鉴权执行入口启动 Worker；完成的 Senpi 会话与验收只上报观察和结果证据。用 Go 任务 API 与数据库断言依据证据落下相应终态、SSE 可从游标回放；实际失败或中止的执行不得被报告为成功。
  Running timeout QA: 在真实集群使用短运行预算和持续运行的 Worker 夹具，证实截止前同一 Pod 的容器实际在运行。以测试屏障在 `failed/execution_timeout` 提交后、请求删 Pod 前终止 Go，确认写锁仍归原任务；重启后无需人工清理，观察原 UID 的容器停止或原 Pod 正常删除后消失。核对原 attempt 最终为 `aborted`、释放写锁、仅一次 `task_failed` 与 `attempt_aborted`、无新 attempt/Pod。将截止时间、停机与重启时间、Pod UID 和停止证据记录到 `gates-m2.json` 的门槛 1。
  Startup timeout QA: 在真实 Pod 中让 Worker 接单并运行长任务，丢弃执行接单回执并阻止回执恢复直至启动截止；通过 Worker 侧证据确认实际只启动一次，Go 仍为 `starting`、attempt 仍为 `bound`。待 `failed_start/start_timeout` 提交后、删 Pod 前终止 Go，确认写锁仍被占用；重启后按原 UID 确认 Worker 已停，才释放写锁并原子记录 `bound→abandoned`。核对迟到回执不会推进 `running`，且只有一条 `task_failed_start`、一条 `attempt_abandoned`，无新 attempt 或 Pod。证据与运行超时分别写入 `gates-m2.json`。
  Cancel versus dispatch QA: 真实集群和提交 API 分别注入两个排队取消窗口。其一，在任务 12 写入 `createSentAt` 并提交后、实际发送创建请求前注入取消并释放屏障；查询断言 `cancelled`、零 Pod 创建请求、`launching→launch_failed`（原因 `dispatch_cancelled`）。其二，在创建请求发出后、响应到达前注入取消并丢弃回执；重启后对账按确定名认领至多一个 Pod，断言其未执行、被清理，任务仍为 `cancelled`，无第二次创建请求、无新 attempt。两项写入 `gates-m2.json` 与 Task 23 证据。
  Restart after acceptance: 用真实 Go、数据库、集群和任务 42 的 Worker，在 Worker 接单并启动会话、Go 尚未提交回执时强制终止控制面。重启后重发原请求取回原执行回执，核对原 Senpi 会话继续，原 Pod UID 与 attempt 未变；用夹具内会话首次执行步骤向独立接收器记录实际启动次数，必须恰为一次。保存前后会话 ID、回执及启动次数到 `gates-m2.json` 的门槛 1。
  验证失败夹具：独立检查产生带文件、行号的非零退出码，下载报告核对失败项，Go 最终为 failed_verification 且回放恰有一个 task_failed_verification。
  Observations across downtime: 门槛 2 另跑真实 Worker 路径。先确认 Go 已停止，再释放 Worker 夹具中的阻塞点，使同一 Worker 产生带独特安全标识的观测；确认数据库此时没有该观测且原 Worker 保留待确认投递。重启 Go 并用停机前的游标重连真实 SSE；按 attempt 与 `deliveryId` 核对数据库只有一条收据和事件、SSE 恰收到一次且游标一致。将停机与产生观测的顺序、重投和重连证据写入 `gates-m2.json`。禁止直接插入事件代替 Worker 路径。
  Acceptance criteria: `cd controlplane && go test ./internal/gates/ -count=1` 全绿；输出 `.omo/evidence/omo-orchestration-platform-v1/gates-m2.json` 每条含 `name/ok/evidence`。
  QA scenarios: happy - 三门槛全过；failure - 人为破坏终态不可覆盖（改一行状态机）断言门槛 1 失败并指出任务号。Evidence `.omo/evidence/omo-orchestration-platform-v1/gates-m2.json`
  Commit: Y | `test(gates): reproducible restart, resume and abort gates`
  Recommended task executor category: unspecified-high。

- [ ] 28. 成员角色与跨项目拒绝矩阵
  What to do: 启用 `project_members` API 与角色（提交者/审阅者/负责人）；实现共享的项目授权判定和拒绝审计，供路由调用。交付角色授权逻辑和测试夹具：四种动作（读取任务、读取尝试、读取事件、取消）× 三种角色。Must NOT: 以前端隐藏代替服务端拒绝，或仅凭角色放行跨项目写操作。
  Closes: GAP-1
  Parallelization: Wave 5 | Blocked by: 8,24 | Blocks: 29,43
  References: PRD FR-2、8.1、15.2 门槛 4。
  Role boundary: 项目成员关系只授予该项目的权限，项目负责人也不会成为平台管理员。平台角色从任务 43 验证过的身份上下文取得；按资源归属的访问检查仍由服务端执行。
  Authorization fixture: 两个不同项目、三个来源项目角色、同一目标任务和四种动作；测试在服务端直接传入已认证调用者上下文，断言授权结果及拒绝审计。不调用尚未接入的真实 JWT 或任务 30 查询路由；真实 HTTP 的 12 项矩阵只由任务 35 执行。
  Member grants: `POST /api/v1/projects/{projectId}/members` 检查调用者确为该项目已有负责人；任务 8 创建项目时写入的首位负责人可用此接口为现有账号授予提交者或审阅者身份。平台管理员若不是项目负责人，也不能通过成员接口授予角色。
  成员生命周期：交付 `GET /api/v1/projects/{projectId}/members` 和 `DELETE /api/v1/projects/{projectId}/members/{userId}`。负责人可授予包括 owner 在内的三种角色并收回成员资格；不给最后一位负责人造成无人管理的项目。项目成员能列本项目成员；撤权后旧的有效 JWT 再读该项目立即 403。以真实 API 验证授权/撤权各一条审计、非负责人不能写，拒绝无副作用。真实 JWT 验收由任务 43 接入后执行。
  Acceptance criteria: `go test ./internal/authz/ -run TestCrossProjectMatrix -count=1` 通过；直接调用授权层的 12 个跨项目判定均拒绝，并由测试审计记录逐项确认。
  QA scenarios: happy - 授权判定允许同项目角色执行其获准动作；failure - 跨项目角色读任务的授权判定返回拒绝并产生审计，不依赖网络请求。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-28-authz.json`
  Commit: Y | `feat(authz): project roles with cross-project denial matrix`
  Recommended task executor category: deep-low。

- [ ] 29. 审计日志与检索
  What to do: `audit_log` 记录谁/何时/对哪个对象/做了什么/结果；`GET /api/v1/audit` 支持按项目、任务、操作者、时间范围与动作过滤。授权运维按任务筛选 `action=state_transition` 时，按任务版本返回任务 5 的逐条迁移记录、触发者及可核对的证据引用或脱敏事实；可复用既有事件回放核对游标，清理过程摘要不能抹掉迁移依据。写操作 1 分钟内可查。Must NOT: 修改或删除审计行、将审计与业务写分离、为此扩建延期的 FR-50 阶段历史端点。
  Gate 7 fixture: 为任务 35 提供审计查询断言，按本次真实写入的操作者、项目、动作及时间范围筛选，并核对目标和结果；使用请求标识或唯一夹具标识排除历史记录。
  Closes: GAP-6
  Parallelization: Wave 5 | Blocked by: 5,28 | Blocks: 30,31,38
  References: PRD FR-37、8.9、15.2 门槛 7。
  Acceptance criteria: `go test ./internal/audit/ -run 'TestAppendOnly|TestQueryUnderMinute|TestTransitionEvidenceQuery' -count=1` 通过；以真实迁移记录断言状态、操作者和证据查询一一对应，并验证 `UPDATE audit_log` 被拒。
  QA scenarios: happy - 写操作后立即查询，按任务版本读取迁移并核对引用；failure - 修改审计行被拒，未授权项目查询不得返回证据。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-29-audit.txt`
  Commit: Y | `feat(audit): append-only audit log with query API`
  Recommended task executor category: unspecified-low。

- [ ] 30. 诊断视图：四段耗时
  What to do: `GET /api/v1/tasks/{id}/diagnostics` 返回排队/启动/运行/外部依赖四段耗时与失败点，时间戳单调不减；缺段显示 null 而非 0。失败点包含失败阶段（`queue`/`start`/`run`/`dependency`）和脱敏原因码；启动失败若因镜像拉取，额外返回 `image`、`container` 与脱敏 `reason`，均从任务 16 持久化证据读取。Must NOT: 用 0 代替缺失、把排队计入运行、在诊断中回显未脱敏的集群错误或凭据。
  Closes: GAP-4
  Parallelization: Wave 5 | Blocked by: 11,14,16,29 | Blocks: 34,35
  References: PRD FR-36、FR-50（P1 阶段数组，仅实现为诊断内部结构）、8.9。
  Query routes (PRD 11.2): 实现 `GET /api/v1/tasks/{taskId}/attempts`，按任务返回尝试列表，包含 Pod 名与已绑定的 UID；实现 `GET /api/v1/tasks/{taskId}/events?after={cursor}&limit={n}`，复用任务 6 的有序回放查询，按排他游标和 M0 签收的页大小返回已提交事件。两条路由先按任务归属检查项目成员权限。用真实数据库夹具验证 Pod 名及 UID、两页 `after/limit` 边界与游标升序；F3 在任务 43 完成后用实际 JWT 验证项目间拒绝。
  Acceptance criteria: `go test ./internal/api/ -run TestDiagnostics -count=1` 通过；断言四键存在且单调，并确认失败点字段的枚举与脱敏规则。
  QA scenarios: happy - 正常任务四段都有值，失败点为空；failure - 启动失败任务 `runtime_sec` 为 null；另用改动过程中不可拉取的测试镜像产生真实 `failed_start/image_pull_failed`，断言诊断 `failedStage=start`、`image` 与 Pod 规格一致、`reason` 非空且不含凭据。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-30-diagnostics.json`
  Commit: Y | `feat(api): four-segment diagnostics view`
  Recommended task executor category: unspecified-low。

- [ ] 31. 人工审阅、交付接受与驳回后再执行
  What to do: `POST /api/v1/tasks/{id}/review` 由审阅者接受或驳回；驳回必填原因，持久化审阅记录并返回其 ID。具备项目提交权限的用户可通过任务 9 的既有 `POST /api/v1/projects/{projectId}/tasks` 提交新任务，携带新幂等键和 `retriesReviewId`；服务端核验该记录确为同项目原任务的驳回，持久化关联并将已存原因作为正常调度的 Worker 输入。该字段纳入请求指纹；北极星按接受记录计数。Must NOT: 重新排队或修改原任务终态、信任客户端给出的驳回原因、在驳回时自动执行、把自动通过当接受。
  Closes: GAP-10
  Parallelization: Wave 5 | Blocked by: 19,25,27,29 | Blocks: 35,38
  References: PRD FR-51、15.1 北极星。
  Acceptance criteria: `go test ./internal/api/ -run 'TestReview|TestSubmitAfterRejection' -count=1` 通过；缺原因 422，非审阅者 403，接受或驳回可回放 `review_recorded`。
  用两名审阅者并发接受同一 `succeeded` 任务：全项目只产生一条 accepted 记录及对应事件，另一请求 409；未验证成功的任务不得计入北极星。任务 31 用数据库按任务去重核对，度量端点在任务 38 验收。
  QA scenarios: happy - 接受记录使北极星计数 +1；实际驳回一条已验证任务，由授权提交者经真实提交端点按审阅 ID 创建新任务，真 Worker 的受控检查证据证明收到存档原因，新任务关联该审阅且原 `succeeded`、原 `finished_at` 和原尝试数不变；failure - 跨项目引用或引用接受记录无法创建任务；重复接受返回 409 且计数不变。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-31-review.txt`
  Commit: Y | `feat(api): human review and delivery acceptance`
  Recommended task executor category: quick。

- [ ] 32. 控制台骨架：Vite + React + TS + Auth + 类型复用
  What to do: 建 `console/`（`bun create vite` 等价手写），配路由、Supabase Auth 登录态、`src/lib/api.ts`（Bearer JWT）、`src/lib/contract.ts` 由任务 1 生成；构建产物由 Go 静态路由托管到 `/`。Must NOT: 引入第二套状态库、在前端复制事件枚举、把 service role key 打进包。
  Closes: GAP-7
  Parallelization: Wave 5 | Blocked by: 1 | Blocks: 33,34,35,36,45
  References: PRD 10.1、10.3。
  Acceptance criteria: `cd console && bun run build` 0 error；`go test ./internal/api/ -run TestStaticHosting -count=1` 通过；包内 grep `service_role` 命中 0。
  QA scenarios: happy - `bun run dev` 打开 `/` 显示登录页；failure - 仅在客户端测试中注入 401 响应，验证清理会话并跳回登录页。带过期 JWT 访问真实受保护接口的浏览器联调归任务 45。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-32-console.png`
  Commit: Y | `feat(console): scaffold vite app with auth and generated contract types`
  Recommended task executor category: unspecified-high。

- [ ] 33. 页面：项目列表 / 项目概览 / 任务列表
  What to do: L1 项目列表（可见项目、运行中任务数、配额使用）、L2 项目概览（配额、模板版本、成员、最近任务）、L2 任务列表（按状态/分类/时间筛选，显示排队原因和预计位置）。Must NOT: 在列表页展示原始推理、把排队原因藏在 tooltip 里。
  Closes: GAP-7
  Parallelization: Wave 5 | Blocked by: 8,9,32,43 | Blocks: 34,35
  References: PRD 10.1、10.3。
  Acceptance criteria: `cd console && bun run build` 0 error；三个页面用**真实鉴权数据**渲染（项目概览的配额与最近任务、任务列表的筛选、排队原因与预计位置），1280/390 两档截图 `scrollWidth == clientWidth`。
  QA scenarios: happy - 两个宽度截图并记录尺寸断言；failure - 无项目账号看到空态文案而非错误页。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-33-pages.png`
  Commit: Y | `feat(console): project list, overview and task list`
  Recommended task executor category: visual-engineering。

- [ ] 34. 页面：任务提交向导 / 任务详情（状态条 + 时间线）
  What to do: L3 提交向导（项目、分类、描述、基线、资源档位、幂等键，客户端生成 UUID）；L3 任务详情按 10.2 自上而下：状态条（含排队原因、运行预算、取消按钮）→ 当前步骤卡 → 时间线（分组、缺口显式、暂停自动滚动、点开摘要、无原始推理入口）。Must NOT: 提供原始推理展开、时间线缺口静默跳过。
  Closes: GAP-7, GAP-2
  Parallelization: Wave 5 | Blocked by: 7,17,30,32,33 | Blocks: 35,36,45
  References: PRD 10.2、10.3、FR-23/FR-24、FR-36；任务 30 的诊断接口。
  Task diagnostics: 在任务详情的时间线下加入「诊断」，沿用已登录请求层访问 `GET /api/v1/tasks/{taskId}/diagnostics`。按排队、启动、运行、外部依赖显示四段耗时，`null` 展示「未发生」而不是 `0`；同时展示 API 返回的失败阶段及脱敏原因，不根据耗时推测失败原因。
  审计区：沿用任务 29 的授权查询，以当前 taskId 限定结果。仅负责人或获准的审计角色显示审计记录；普通提交者不能读同项目的受限审计。真实页面测试比对操作者、动作及时间，并断言无权限时不披露记录。
  Acceptance criteria: `bun run build` 0 error；用**真实鉴权数据**打开任务详情，渲染状态条、当前步骤卡、时间线和诊断；浏览器中四段耗时及失败点与任务 30 的实际响应一致（真实流由任务 45 验收）。
  QA scenarios: happy - 用项目成员真实登录，核对正常任务诊断的四段耗时；failure - 打开启动失败的真实任务，断言失败点可见且运行段标记为「未发生」，无诊断数据时渲染空态。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-34-detail.png`、`.omo/evidence/omo-orchestration-platform-v1/task-34-diagnostics.json`
  Commit: Y | `feat(console): submission wizard and task detail timeline`
  Recommended task executor category: visual-engineering。

- [ ] 35. 页面：模板详情 / 审批中心 / 平台设置 + 产物与审阅区
  What to do: 模板详情（步骤、工具白名单、验收、版本历史，只读）；审批中心（待我审批动作，含影响范围与 TTL；v1.0 只接线不新增审批流）；平台设置（集群接入、资源档位、全局策略、审计检索）；任务详情内产物区与接受/驳回操作。Must NOT: 做模板编辑器、做多级审批、允许改全局策略不写审计。
  Closes: GAP-7, GAP-10
  Parallelization: Wave 5 | Blocked by: 22,30,31,32,33,34 | Blocks: 38,44
  References: PRD 10.1、10.3、FR-51。
  Platform settings: 用任务 43 配置的真实平台管理员登录并访问平台设置。平台设置的管理数据和操作由服务端按平台角色授权，普通项目成员直接请求也被拒绝；前端只显示已有权限，不能授予权限。
  数据来源：在本任务交付管理员只读平台配置视图 `GET /api/v1/platform/settings`，数据来自部署配置，输出仅含集群标识、资源档位、策略摘要；审计检索复用任务 29。审批中心从服务端取得 v1.0 审批能力关闭的状态，展示解释性空态；不声称有待办或创建 v1.1 审批流。F3 验证真实数据及禁用状态。
  M3 exit gates: 从 `controlplane` 执行 `go test ./internal/gates/ -run 'TestM3Gate4|TestM3Gate7' -count=1`，连接演练环境已部署的 Go API、真实 Auth 和持久数据库，禁用测试鉴权替身。门槛 4 在任务 30、43 完成后，使用真实 JWT 及任务 28 的角色和项目夹具，分别以提交者、审阅者、负责人身份访问另一项目同一真实任务的 `GET /api/v1/tasks/{taskId}`、`GET /api/v1/tasks/{taskId}/attempts`、`GET /api/v1/tasks/{taskId}/events` 和 `POST /api/v1/tasks/{taskId}/commands`。每个取消请求按 PRD 11.5 提供 `type: "cancel"`、唯一 `commandId`、当前 `expectedAttemptId`、`expectedTurnId` 和 `reason`。12 项均须返回 403、无目标数据泄露；拒绝的 `commandId` 不生成命令、不触发停止，不写取消迁移或事件。平台管理员经 `GET /api/v1/audit` 逐项核对 12 条拒绝记录。门槛 7 以真实负责人 JWT 调成员 API 授予审阅者角色，在写请求开始后 60 秒内以已授权管理员 JWT 经审计 API 查到对应成功记录，核对操作者、动作、项目与结果。保存两项通过时间、环境、请求标识和脱敏结果到 `.omo/evidence/omo-orchestration-platform-v1/gates-m3.json`；任何失败都阻止 M4 开始。
  Acceptance criteria: `bun run build` 0 error；八个路由都存在且渲染（路由清单测试）。
  QA scenarios: happy - 依次访问 8 条路由全部 200 且有标题；failure - 无权限角色访问平台设置断言跳转并提示。八页实机双宽度与操作验收统一归 F3。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-35-pages.png`
  Commit: Y | `feat(console): template detail, approval center and platform settings`
  Recommended task executor category: visual-engineering。

- [ ] 36. SSE 客户端：续传、缺口、弱网
  What to do: 在任务 45 的 fetch 流之上封装续传：记录最后游标、重连带 `Last-Event-ID`、缺口事件渲染、暂停自动滚动、重连退避；与服务端心跳协作。Must NOT: 用轮询代替流、在重连时丢弃本地已渲染事件。
  Closes: GAP-2
  Parallelization: Wave 5 | Blocked by: 18,32,34,45 | Blocks: 37,44
  References: PRD 10.2、11.4、FR-23/FR-24/FR-25。
  Acceptance criteria: `cd console && bun test src/lib/stream.test.ts` 通过；断言服务端仍持有事件时断线后全部补齐。
  刷新恢复：游标和用于恢复的已渲染历史须一致，按已认证用户、项目、任务隔离；刷新或关闭重开后先从授权历史端点重建前缀，再衔接实时流。只有游标而无前缀时不能直接续尾；换用户、撤权或历史已清理时不显示旧缓存。验收对比刷新前后的条目 ID、顺序和条数，并验证换账号不泄露旧时间线。
  QA scenarios: happy - 用真实浏览器在流中途刷新，断言请求带刷新前最后收到的 `Last-Event-ID`，服务端仍保留的事件按序恢复；再模拟 3 次普通断线，断言无重复也无丢失；failure - 服务端返回 `source_gap`/`retention_reset` 时断言界面出现一次缺口标记，且普通断线不产生缺口。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-36-stream.txt`
  Commit: Y | `feat(console): resumable stream client with gap rendering`
  Recommended task executor category: deep-low。

- [ ] 37. M4 演练与基线：20 个任务、容量不足和驱逐
  What to do: 用任务 44 固定的控制面与 Worker 镜像运行 `scripts/drill.sh` 与 Go 驱动。记录实际控制面和每个已启动 Worker Pod 的镜像引用及 `status.containerStatuses[].imageID`，对照发布记录。向两个白名单项目提交 20 个真实任务，制造一次资源不足与一次驱逐；至少一个正常任务以本次 Worker 的 attempt/Pod UID 证明真实上报观测，并用签名接口实际下载非空补丁与检查报告、校验 hash。对同一部署复跑任务 46 的清理与真实 SSE 重连夹具，采集真实北极星与护栏数值，并在这次调度出的真实 Worker Pod 内重跑任务 13 的门槛 5 检查。`baseline.json` 记录双摘要、七个门槛的通过时间与证据链接及实测数值；门槛 5 只引用本轮匹配发布摘要的 Pod 内结果。Must NOT: 用 mock K8s、跳过驱逐、用另一对镜像取证、把估算值写成实测值。
  Closes: GAP-4, GAP-6
  Parallelization: Wave 6 | Blocked by: 14,27,36,44 | Blocks: 39,40
  References: PRD 15.2 门槛 6、16 章 M4。
  Release identity QA: 对匹配任务 44 摘要的真实 Worker Pod 验证控制面通过鉴权握手完成执行且该 Worker 的观测真实落库；仅用同一 Worker 身份向隔离夹具的另一个 attempt 提交测试观测，断言拒绝且无收据或事件写入。用该身份访问用户 API 也必须拒绝。核对 Pod 有效环境变量名和实际挂载项仅含本 attempt 叶身份与信任链，不含签发私钥、控制面客户端凭证、服务账号令牌或平台数据库及 Auth 凭证。检查与结果记入 `task-37-release-gate5.json`，证据不得输出凭证值。
  Release model QA: 对产出非空补丁和报告的同一发布版 Worker Pod，通过代理记录对批准模型的成功调用，将请求标识关联到原 attempt/Pod UID；同 Pod 访问受控非白名单目标须失败。核对证据与任务 44 的两个发布镜像标识，写入 `task-37-drill.json` 和 `task-37-release-gate5.json`，不记录输入、输出或密钥正文。
  Gate evidence intake: 从任务 35 的 `gates-m3.json` 引用门槛 4、7 的通过时间和证据写入发布基线；缺记录、失败或只有替身环境记录时不得签收基线。
  基线采样：20 个任务中安排已验证任务的人工接受和驳回、可核对的取消与恢复。每个指标保存统计窗口、分子/分母或样本数、实测值及数据来源；未观察到的分母标 null，不把无样本当 0 或 100%。小样本演练不能证明月度可用性或吞吐目标。
  Acceptance criteria: 演练报告含 20 条终态任务、资源不足排队与驱逐收敛记录；运行中的控制面与 Worker 镜像匹配任务 44 的双摘要；报告含归属该 Worker 的已落库观测、同 attempt 的可下载补丁/报告与匹配的 hash；基线包含度量响应、真实 SSE 重置和七个门槛证据。门槛 5 记录须包含发布版 Worker 的 UID、镜像摘要和三项实测结果：服务账号令牌未挂载、白名单目标可达、非白名单目标被拒。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-37-release-gate5.json`
  NFR 证据：分开记录 NFR-2 实际接管时长与事件缺失窗口、NFR-3 两项 p95；用独立负载场景测 NFR-4 的 50 运行/200 排队，不计入门槛 6 的 20 项。NFR-8 触发并确认一次告警，NFR-10 用批准的第二模型档位演练切换。NFR-1 月度可用性由任务 40 交付采样和月报口径，完整月未到标未测。依 PRD 第 14 章记录阈值偏差及负责人决定，不把设计目标写成实测达标。
  QA scenarios: happy - 20/20 有终态，演练后读取 `/api/v1/metrics/north-star` 与护栏数值；failure - 用隔离演练工作负载耗尽容量，通过实际 `GET /api/v1/tasks/{id}` 捕获 `queued` 和 `queueReason=cluster_capacity`，记录关联的调度证据；释放容量后从 API 验证同一 attempt 推进且清除容量原因，按 Pod UID 核对未重建。驱逐后旧 attempt 为 `lost` 且有 `attempt_lost`，不自动新建 attempt，任务收敛为 `failed`（`reason=evicted`）。用独立老化夹具触发清理，携带被删除最高游标重连，真实 SSE 收到 `retention_reset` 后续传。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-37-drill.json`、`.omo/evidence/omo-orchestration-platform-v1/baseline.json`、`.omo/evidence/omo-orchestration-platform-v1/task-37-release-sse.txt`
  Commit: Y | `test(drill): real-cluster 20-task drill with capacity shortage and eviction`
  Recommended task executor category: deep-high — 真实集群、多故障注入。

- [ ] 38. 实现北极星与护栏度量端点
  What to do: 在发布前实现授权的 `/api/v1/metrics/north-star`。按审阅时间窗口统计每周人工接受的已验证任务数（每任务一次）。逐项交付 PRD 15.1 护栏 1–7：成功率、人工介入率、误报完成率、排队 p95、首次可用时间 p95（扣除该区间实际排队时间）、恢复演练通过率、跨项目拒绝率；失败原因及纯运行时长不能替代首次事件延迟。任务与审阅查库，恢复/隔离演练按本次证据计数并标来源。15.3 的取消时延、续传缺口、重复尝试、泄漏、越权、人工解锁、重启丢失由任务 37 记录；两项依赖 FR-47 的成本指标延期。
  Closes: GAP-6
  Parallelization: Wave 6 | Blocked by: 29,31,35 | Blocks: 44
  References: PRD 15.1、NFR-3、Q6。
  Acceptance criteria: `go test ./internal/api/ -run TestNorthStar -count=1` 通过；集成测试从真实端点取得与数据库夹具一致的北极星与护栏值。
  用跨周与未接受样本检验北极星窗口；对七项护栏给定不同的分子/分母或时长，逐项核对真实值及无样本语义。任务 37 用独立计数对照端点，不用实现自身输出作期望值。
  QA scenarios: happy - 接受一个任务后端点计数 +1；failure - 排队 10s 的任务其运行时长不含该 10s。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-38-metrics.json`
  Commit: Y | `feat(metrics): expose north-star and guardrail queries`
  Recommended task executor category: unspecified-low。

- [ ] 39. 旧 Bun 控制面退役与迁移说明
  What to do: 在同一交付中删除 `src/orchestrator/{manager,server,pod-spec,k8s-client,main}.ts`、对应旧控制面测试和 `Dockerfile.orchestrator`（保留 `src/worker/*`、`src/shared/sse.ts`），清理由该 Dockerfile 驱动的构建入口与部署、CI、文档中的旧调用。更新 `package.json` 脚本与 README；在 `docs/archive/bun-controlplane.md` 记录任务 44 已验证的旧控制面与旧 Worker 镜像摘要及成对回滚步骤，回滚直接拉取固定镜像。Must NOT: 删除 worker 代码、删除 `k8s/` 清单、依赖从退役后的源码重建旧镜像、在没有 M4 通过前提前执行本任务。
  Closes: GAP-8
  Parallelization: Wave 6 | Blocked by: 37 | Blocks: 40
  References: `src/orchestrator/main.ts`、`Dockerfile.orchestrator:11`、`:28`、`package.json:6-12`、PRD 7.3、任务 44。
  Acceptance criteria: `bun test test/` 全绿（仅剩 worker 测试）；`cd controlplane && go build ./...` 与 `cd console && bun run build` 均退出 0。退役后从仓库根目录实跑 `docker build -f Dockerfile.controlplane .` 和 `docker build -f Dockerfile.worker .`，两条均退出 0；旧 Dockerfile 不存在，现行脚本、清单、CI 与使用文档无调用旧构建入口或源码入口，归档说明中的历史引用允许保留。
  QA scenarios: happy - 记录全仓库测试与两条镜像构建的退出状态，归档回滚点与任务 44 已验证的两个旧镜像摘要一致；failure - 构建仍引用退役路径则修正引用；Worker 因共享类型缺失失败则恢复共享类型，不删测试。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-39-retire.txt`
  Commit: Y | `refactor(orchestrator): retire legacy bun control plane after M4`
  Recommended task executor category: quick。

- [ ] 40. 运维手册：部署、迁移、回滚、容量
  What to do: 写 `docs/operations.md`：控制面部署清单（Deployment、RBAC、Supabase 环境变量、Storage 桶）、迁移执行顺序与回滚策略、保留期与容量估算（事件表增长、产物清理）、常见告警与处置。Must NOT: 写成含明文密钥的示例、省略回滚步骤。
  Closes: GAP-9
  Parallelization: Wave 6 | Blocked by: 37,39 | Blocks: —
  References: PRD 13.3、8.10、17 章风险、`k8s/orchestrator-deployment.yaml`。
  Acceptance criteria: 文档含四节且每节有可执行命令；`rg -n "password|secret" docs/operations.md` 只命中占位符说明。
  QA scenarios: 在隔离环境按手册部署，从备份恢复到独立库并核对任务、事件游标、产物索引与审计计数；应用回滚使用任务 44 已验证的镜像对。不得用清空重建代替带数据恢复，也不能假设每条迁移都提供可逆的 down 命令。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-40-ops.md`
  Commit: Y | `docs(ops): deployment, migration, rollback and capacity guide`
  Recommended task executor category: writing。

- [x] 41. M0：契约签收、路线清单与状态/响应冻结
  What to do: 产出 M0 签收记录（`.omo/plans/m0-signoff.md`）：基础路径 `/api/v1` 的全量路由清单（标注主管任务与 401/403/409 测试；任务 25 下载只能走 `GET /api/v1/artifacts/{artifactId}/download`）、状态机（无 `submitted`；任务 23 按 `queued → cancelled` 与 `running → cancel_requested → cancelled` 分支，运行取消须有停止证据；钉住 `queued→failed(queue_timeout)`、`queued→failed_start(image_pull_failed)`、`starting→failed_start`、`running→failed(execution_timeout)`）、幂等响应矩阵（同键同内容 200、不同内容 409 `idempotency_conflict`、配额满 202、未分类 202）、事件名集合（PRD 12.2）、错误码集合。每项标注 PRD 行号与签收记录。Must NOT: 用实现代码反推契约、签收前写业务代码。
  Closes: GAP-8
  Parallelization: Wave 1 | Blocked by: — | Blocks: 1
  References: PRD 11.1–11.6、9.1–9.3、12.1–12.2、16 章 M0 行。
  Acceptance criteria: 文件存在且含 6 个小节；`grep -c '^## ' .omo/plans/m0-signoff.md` == 6；每节行号引用可解析；脚本核对两条取消分支和唯一下载路径与任务 23、25 验收一致。错误码小节列出全部签收补充码的 HTTP 状态、代码和响应样本，供任务 1 与 PRD 11.6 求并集；包含 400 `missing_idempotency_key`、401 `unauthenticated`、422 `invalid_initial_owner` 及 422 `invalid_base_commit`。
  签收必须记录 PRD 版本、差异、产品/工程签收人及日期；缺任一不得开始任务 1。路由表逐条指定实现任务、权限、写入副作用和验收，含成员列表/撤权、平台只读设置、度量。PRD 20.4 将 FR-15 指向 FR-50 的 stages 路由，而 FR-50 为 P1：M0 须签收由任务 9 详情公开三个截止时间或 null、30 诊断给出分段耗时，验排队不扣运行预算，v1.0 不发布阶段历史端点。另记录项目及任务版本冲突响应、Q5 取消权、无尝试命令的空绑定、FR-33/45 成功清单和受限日志摘要。
  Contract details: 提交契约记录任务 20 的项目级回调白名单和任务 26 的终态回调字段。状态契约记录任务 5 的迁移证据与任务 29 的授权查询方式；Pod 未调度时公开态保持 `queued`，仅收到容量不足证据时写 `cluster_capacity`；镜像未就绪保持 `image_pending`，同一 Pod 的镜像可用或容器就绪证据才进入 `starting` 并起算启动截止时间；排队超时或取消先撤销派发，再清理待调度 Pod。对已无派发资格的尝试按 PRD 9.2 的当前尝试态收敛（`planned→superseded`、`launching→launch_failed`（原因 `dispatch_cancelled`）、`bound→abandoned`），不得因此改写任务终态。
  Transition event contract: 对 PRD 12.2 的「一一对应」在 M0 明确以迁移标记与游标对照，无需状态各有唯一事件名。每次实际任务迁移同事务写恰好一条含 `payload.transition={from,to,taskVersion}` 的既有事件；初态 `from` 为空。初态未分类用 `task_classification_required`，进入排队用 `task_queued`，`queued→starting` 由同 UID 的镜像可用或就绪证据触发、用 `progress_note`，`starting→running` 用 `task_started`，进入 `cancel_requested` 与取消失败回退用 `progress_note`，终态按 PRD 9.1 对应的生命周期事件。不支持的审批迁移保留在状态表但 v1.0 不发；`attempt_bound` 及不改变状态的普通摘要或排队原因更新不带迁移标记。记录字段和两次推进的 JSON 样本由任务 1、5、16 实现，F3 验证。
  Abort contract: 签收无主动取消时的中止收敛：收到已停止且无续跑的 `aborted` 证据，`running→failed`，原因 `aborted`，同事务发 `task_failed`。运行中主动取消仍须先提交 `cancel_requested`，再凭停止证据完成 `cancelled`；任务 17 用状态机夹具对照两条路径。
  Contract supplement: 按 PRD 11.1 的 JSON 错误体、11.2/11.3 的请求约束签收两个补充错误。提交请求缺少或提供空 `Idempotency-Key` 时返回 HTTP 400 `missing_idempotency_key`，不写任务或尝试。受保护用户端点缺少、无效或过期 Bearer 凭证时，在任何流数据之前返回 HTTP 401 及 `{"error":{"code":"unauthenticated","message":"Authentication required","details":{},"requestId":"<本请求 ID>"}}`；已认证但无权访问保持 403。任务 1 冻结 Go/TS 集合和错误体样本，任务 9/21 验证缺键，任务 43/45 验证 401。记录签收方与 PRD 实际行号。
  Classification contract: 以 PRD 9.1 的分类 TTL 终态为准，签收 PRD 13.2 的模板绑定例外：`needs_classification` 与由其超时转入的 `rejected/classification_timeout` 允许两项模板字段同为空，`queued` 及所有可执行状态必须绑定模板 ID 与版本。任务 3、5、11 使用同一规则。
  Review contract: 依据 PRD FR-51，签收 `retriesReviewId` 为既有提交端点的可选字段，指向同项目原任务的驳回记录；授权提交者创建关联的新任务及其正常尝试，Worker 使用服务端存档原因，原任务不重入队、不改终态。
  Execution recovery contract: 依据 PRD FR-18/FR-19 与门槛 1 签收执行回执及绑定方式：仅同 Pod UID、同 Worker 进程、同 attempt/fence 和同输入可重放既有回执。执行进程丢失且无法确认时不自动启动；若任务仍为 `starting`，其 `bound` 尝试进入 `abandoned`，任务进入 `failed_start`；若已 `running`，则 `active` 尝试进入 `lost`，任务进入 `failed`。任务 27 验证控制面重启不会重新执行。
  FR-18 override: 在 M0 签收记录中明确覆盖 PRD FR-18 的「提交、尝试与启动意图在同一事务」一句。v1.0 执行两段事务：任务 9 先提交任务、执行输入、幂等指纹及初始事件，提交后才返回 `202`，不创建 attempt；准入允许后，任务 12 在第二个事务中原子提交 attempt、启动意图及派发事件，提交后才创建 Pod。PRD 的防重复创建验收保留；任务 12 覆盖意图已提交后恢复，任务 27 覆盖已收到 `202` 但尚无 attempt 的恢复。
  FR-43 acceptance override: 在 M0 签收记录中覆盖 PRD FR-43 要求并发请求返回时已经指向同一 `attemptId` 且已有 Pod 的时点。并发受理和同内容重放必须指向同一 `taskId`；不同内容仍为 409。准入被阻挡期间恰一条任务、零 attempt、零 Pod；准入后恰一个初始 attempt 和一个匹配绑定 UID 的 Pod。任务 21 用真实提交请求分别在两处核对。
  Queue and dispatch contract: 依据 PRD FR-14 与 FR-36 签收两点：`image_pending` 归排队（Pod 已调度但镜像仍拉取），期间任务保持 `queued`、消耗排队预算，只有镜像可用或容器就绪证据才进入 `starting`；镜像拉取失败（`ErrImagePull`/`ImagePullBackOff`/`InvalidImageName`）不属于排队，签收 `queued→failed_start`（原因 `image_pull_failed`）与 `task_failed_start`，并把镜像名、容器名和脱敏错误摘要持久化为诊断证据供任务 30 读取；`queuePosition` 由活动 `queued` 任务按 `created_at, id` 稳定排序，查询时计算，作用域按任务 10 的原因区分：项目级原因限本项目，集群级原因限本集群。另签收取消与派发的窗口：`createSentAt` 只是“可能已发出”的标记，不是成功证据；发送与撤销资格在同一任务行上串行，撤销先提交则零创建请求，发送先提交则由取消路径认领并清理；任务仍可派发且 fence 匹配时，重启后用同一确定名重发创建至多一次，`AlreadyExists` 即认领既有 Pod；任务已取消、超时或终态时不得再发，若已存在则认领、禁止执行并清理。任何路径都不产生第二个 Pod。任务 9、10、16、23 交付，任务 12 单测、任务 27 实机验证。
  Query route ownership: PRD 11.2 的 `GET /api/v1/tasks/{taskId}/attempts` 与 `GET /api/v1/tasks/{taskId}/events` 均由任务 30 实现；签收两条路由仅供项目成员访问，events 的 `after` 为排他游标（缺省 0），`limit` 范围 1–500（缺省 100）。F3 验收真实客户端读取及跨项目 403。
  Template v3 contract: 依据 PRD FR-9/FR-10、8.3、13.1，在任务 41 将 Go API 与 Worker 共用的模板 `spec` 签收为 `testdata/contracts/template-v3.schema.json`。根字段 `schemaVersion=3`、`steps`；步骤按数组顺序执行，具有唯一 `id`、`toolAllowlist`、`resources`（CPU 毫核与内存 MiB）、`timeoutSec`、机器可判的 `checks`（命令与预期退出码）、`failurePolicy`。M0 明确必填性、边界、失败策略白名单及非法输入，模板 ID、版本和内容 hash 属外层发布记录。任务 42 从此文件创建执行夹具，任务 22 验证同一个 `spec`，任务 27 验真实 API 到 Worker。
  Worker identity contract: 依 PRD FR-17/FR-19 与门槛 5 签收内部 HTTP 双向 TLS。平台受控签发方签发控制面服务端/出站身份与 Worker 叶身份，签发与控制面私钥均不进入 Worker。Worker 证书只绑定当前 attempt、fence、Pod UID，有效期不超过该尝试预算；Go 对上报核对证书身份、路径 ID 与持久化绑定。Worker 对就绪、执行和控制命令只接受经验证的控制面客户端身份并校验请求绑定；Worker 身份无权访问用户接口、其他 attempt 或控制面凭证。签收角色、绑定、更新和撤销规则；13 定义挂载，15/16 接入上报和签发校验，42 接入 Worker 鉴权，37 在发布版复验。
  Queue deadline contract: 依据 PRD FR-15 与 9.1 补充签收：排队截止时间在任务首次进入 `queued` 时持久化，以 `tasks.queued_deadline` 为准；不要求已存在 attempt，重启与排队原因变化不重置时钟。尝试仅复制该时间供历史查询，任务 11 验证无 attempt 的超时。
  Timeout cleanup contract: 按 PRD FR-15 与 7.4，任务 11 判定启动和运行超时。`failed_start/start_timeout` 与 `bound`、`failed/execution_timeout` 与 `active` 分别标记可重启恢复的停机待办。任务 16 停止原绑定 Pod，凭停止证据将两种 attempt 分别收敛为 `abandoned`、`aborted` 后才释放准入占用。任务 27 验证真实 Pod、接单回执丢失及重启。此路径不创建用户取消命令，也不引入 FR-49 的通用重试机制。
  Terminal arbitration: PRD FR-20/FR-45 由任务 5、11、17、23、26 共用任务行锁与当前版本守卫裁决。只有仍为 `running`、未过 `run_deadline` 且未接受取消的任务可落交付终态：refs 相同是成功的必要条件，差异阻止成功并提交 `failed_verification`。已到运行截止按超时分支；`cancel_requested` 只走取消对账。已有终态始终保留；迟到的 refs 差异仍按任务和 attempt 去重记录 `delivery_contract_violated`、脱敏差异和当时状态，不再发终态事件或回调。任务 26 验证两个竞态顺序。
  Template limit timing contract: 签收 PRD FR-7/FR-41 的两处校验点：任务 9 交付校验器，有模板的提交在受理前校验，未绑定时可返回 `202 needs_classification`，但任务 9 的补分类路由必须在同一事务内复用校验器，按最终选定模板版本校验后再入列。超限返回 422 `exceeds_template_limit`，未分类状态及原输入保持不变，不创建 attempt；与模板无关的安全校验不延期。任务 20 只验收真实提交接口。
  Durable submission contract: 依据 PRD 11.3，签收 `tasks.execution_input` 形状和 `tasks.submission_fingerprint`；区分规范化的输入快照与对原始提交（按固定 JSON 字段顺序和规范化编码）的指纹。快照固定项目仓库标识、基线提交、描述、分类、档位、预算与获准选项，与模板绑定和首批事件同提交。分类后允许补齐分类和模板，不变更原指纹；恢复派发仅使用持久化数据。任务 3、9、16、22 交付，任务 27 实机验证。
  Baseline input contract: FR-8 受限例外只开放 `baseCommit`，允许 PRD 11.3 所示简写但需唯一解析为获准仓库内的完整提交标识；无效或歧义的提交在受理前返回 422 `invalid_base_commit`，列入 M0 补充码。任务 42 按持久化完整标识检出，验收读取实际检出标识并与任务快照比较。
  Model access contract: 依 PRD FR-19、NFR-10 和门槛 6，Worker 的 Senpi 只经集群内模型代理使用部署批准的模型。模板 v3 schema 增加必填 `modelProfile`，只接受服务端已配置的模型档位标识；任务 42 的测试夹具选用测试档位。Worker 用自身短期叶身份认证，代理验证有效 attempt 并限制到模板已选模型和预算。签收代理服务名、Pod 标签、TLS 端口及兼容 Senpi 的请求与流式响应，以及服务器侧上游端点、模型映射和凭证引用；请求不能覆盖路由或密钥。任务 13 落地网络策略，42 接通 Senpi，44 部署代理和凭证引用，37 用真实模型验收。
  Platform administrator contract: 依据 PRD 11.2 与 10.3，平台运维在可信控制面配置中提供 `PLATFORM_ADMIN_USER_IDS`，内容是已在该环境 Auth 中创建的用户 `sub` 标识。仅当任务 43 验证 JWT 的签名、发行者、受众、有效期后，且 `sub` 命中列表，才授予平台管理员；空列表不授权，项目角色、前端属性或用户可写元数据不可提权。首次配置不需要项目或成员记录；用有权限账号登录创建首个项目。运营手册记录首次配置、变更和取消授权方式。
  First project owner contract: 签收 `POST /api/v1/projects` 的必填 `initialOwnerUserId`，由平台管理员指定同环境已存在账号的 `sub`；字段缺失、格式错误或账号不存在统一返回 422 `invalid_initial_owner`。在任务 8 的创建事务中持久化唯一首位负责人及审计，不自动把平台管理员加入项目。任务 28 仅允许已授权负责人经成员接口授予项目角色；任务 43 用真实 Auth 验证空库端到端流程。
  QA scenarios: happy - 6 节齐全且行号全部命中；failure - 删掉一节后脚本断言失败。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-41-m0.md`
  Commit: Y | `docs(plan): freeze M0 contract, route inventory and response matrix`
  Recommended task executor category: deep-low。

- [ ] 42. 执行编排：仓库检出、凭证投递、模板步骤分发与独立检查
  What to do: 先依据任务 41 冻结的 schema 创建并验证 `testdata/template-v3.json`，作为本任务交付并随 Worker 执行测试提交，不依赖任务 22 启动。实现 Worker 从项目凭证检出受控基线，按夹具模板逐步分发工具、执行验收命令并记录退出码和失败项、产出 patch 与 report。控制面只接收结果；任务 27 用任务 22 的真实 API 发布并执行同形 `spec`，核对钉住的版本与 hash。Must NOT: 用模型自述代替检查、把凭证写进日志、允许步骤越出工具白名单。
  Closes: GAP-5, GAP-10
  Parallelization: Wave 3 | Blocked by: 13,15 | Blocks: 22,25
  References: PRD 8.5、8.8、FR-10/FR-20/FR-33；`src/worker/gateway.ts:117-188`。
  Worker inbound authentication: 新版就绪握手、执行和控制命令使用 41 签收的双向 TLS 与当前 attempt 绑定。缺少受信控制面身份时拒绝，不沿用未配置旧 token 即放行的路径。真实 Worker 测试用合法控制面身份完成握手并拒绝匿名或 Worker 身份；Senpi 本地 RPC 的令牌保护独立保留。
  Execution test ownership: 使用任务 15 的真实 Senpi 夹具，从新版双向 TLS 执行入口验证合法控制面身份可启动、拒绝身份不可启动、真实检查输出可回放；Worker 只提供执行回执与观测。任务 27 通过 Go 断言最终任务态。
  Baseline checkout: 按执行请求中固化的完整 `baseCommit` 检出并统计实际提交标识；取不到该提交则按既有启动失败路径收敛，禁止转用当前默认分支。任务 27 在重启场景核对实际检出标识与原任务快照一致。
  Model configuration: Worker 在受控启动配置中把 Senpi 模型访问指向任务 41 的代理，使用当前 attempt 的短期身份；模板仅选允许的模型标识，任务输入不能覆写端点或认证。测试使用本任务提供的同接口测试代理与测试身份，不依赖任务 44；发布时替换为任务 44 的真实代理。
  Execution receipt: Worker 每次进程启动生成新标识，并在成功的鉴权就绪握手返回标识。对同一 `(attemptId, fence, Pod UID, Worker 进程启动标识)`，首次提交以输入指纹原子登记执行回执及唯一会话句柄，再启动一次执行。同输入重发返回既有回执和同一会话，输入冲突返回 409 `idempotency_conflict`，绑定标识不匹配不执行。回执在同一 Worker 进程中保留到 attempt 回收，完成执行后仍可回放。真实 Worker 测试验证并发提交只启动一次，并验证改输入或改进程标识不会启动。
  Acceptance criteria: `bun test test/worker-execution.test.ts` 通过；一次性仓库跑通「检出→执行→patch+report」，检查失败时上报退出码和失败项作为证据，由 Go 判定 `failed_verification`。
  QA scenarios: happy - 一次性仓库产生可用 patch 与 report；failure - 注入非零检查退出码，真实 Worker 上报退出码和定位证据且不自行写终态；Go 的 `failed_verification` 与对应事件由任务 27 在联调时验证。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-42-exec.txt`
  Commit: Y | `feat(worker): checkout, credential delivery and independent check execution`
  Recommended task executor category: deep-high。

- [ ] 43. 控制面鉴权：Supabase JWT 验证、最小权限与直连拒绝
  What to do: Go 侧校验 Supabase JWT（JWKS/密钥轮换）并映射到 `project_members`；服务端只用最小权限角色，匿名与跨项目角色无法直接读写表或 Storage；写测试证明绕过 Go 直连 Supabase 被拒。Must NOT: 只在前端隐藏、把 service_role 给客户端、跳过过期校验。
  Closes: GAP-9, GAP-1
  Parallelization: Wave 5 | Blocked by: 8,28 | Blocks: 33,45
  References: PRD FR-2/FR-3、8.1、10.3、13.3。
  Clean environment bootstrap: 用真实 Auth 创建分离的管理员、负责人、提交者、审阅者账号。运维只将管理员 `sub` 写入服务端 `PLATFORM_ADMIN_USER_IDS`，为任务 8 接入服务端的受控账号存在性查询。从空项目和成员表开始，管理员用真实 JWT 创建首项目并指定 `initialOwnerUserId`，核对项目、首位负责人和审计一起提交。负责人用自己的真实 JWT 调用任务 28 的成员接口，分别授予提交者和审阅者；核对两条成员和审计记录，并验证两人只能用各自角色操作，不能授权或创建项目。没有项目成员身份的管理员不得调用成员接口。任务 35/F3 验证平台设置。
  Gate identity fixtures: 提供任务 35 可复用的真实 Auth 登录夹具。在两个隔离项目建立真实成员和目标任务，门槛 4 的三个角色各有来源项目成员关系，但在目标项目没有成员记录；管理员账号按 M0 授权审计检索。证据不打印 JWT。
  Acceptance criteria: `go test ./internal/authz/ -run 'TestJWKS|TestDirectAccessDenied' -count=1` 通过；匿名直连 `/rest/v1/tasks` 与 Storage 对象均被拒。
  直连矩阵须再覆盖本项目有效 JWT：即使能经 Go 查任务，也不能在直连路径修改状态、事件、审计或覆盖私有产物。跨项目有效 JWT 不能读行或对象。断言未泄露数据且存储不变，不以匿名测试替代成员场景。
  QA scenarios: happy - 合法 JWT 通过且角色正确；failure - 用真实受保护 API 和 SSE 路由验证缺失、无效和过期 JWT 均返回 401 及 M0 签收的 `error.code=unauthenticated`、非空 `requestId` 与无凭证信息的错误体，SSE 不发送流数据；跨项目 JWT 返回 403。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-43-jwt.txt`
  Commit: Y | `feat(authz): verify supabase jwt and deny direct database access`
  Recommended task executor category: deep-high。

- [ ] 44. 发布控制面和 Worker 双镜像并验证滚动回滚
  What to do: 等度量（38）和保留期作业（46）接入 Go 服务后，在同一源码版本构建 `Dockerfile.controlplane`（含控制台）和 `Dockerfile.worker`（含任务 15、42 的适配层），发布到演练集群可拉取的仓库。固定 Go `image` 与 `WORKER_IMAGE` 为各自 `repo@sha256:…`，确认调度器原样写入 Worker Pod 镜像字段；记录两个发布摘要及集群架构对应的运行镜像标识。部署和回滚用根路径 `/readyz`、`/healthz`，RBAC 保持最小；保存旧控制面和 Worker 的配置对，回滚时一并恢复，然后重新部署同一对新镜像供任务 37 使用。Must NOT: 使用 `latest` 作为演练镜像标识、只回滚其中一个镜像、给探针加 `/api/v1` 前缀、把密钥写进 manifest。
  Closes: GAP-8
  Parallelization: Wave 6 | Blocked by: 27,35,36,38,46 | Blocks: 37
  References: PRD 8.10；任务 2、15、42；`Dockerfile.worker:18`、`src/orchestrator/server.ts:55`、`k8s/orchestrator-deployment.yaml:9`、`:69-80`。
  Internal identity rollout: 发布环境预置签发信任材料，并仅向控制面挂载其私有身份。内部双向 TLS 监听与公开 Bearer API、根路径探针分开，公开监听不暴露内部观测路由。控制面角色仅获 Worker 专用命名空间内所需的凭证创建与清理权限。验证 Worker Pod 无控制面身份、签发材料或凭证管理权限，回滚时恢复旧配置并清理新版专用凭证。
  Legacy compatibility: 并存期间旧 Bun 控制面复用任务 15 固定并实测的旧 Worker 镜像，控制面和 Worker 均固定摘要；从 `task-15-legacy-worker.json` 核对旧 Worker 版本。记录旧版配对和实测凭据；回滚同时恢复两者及旧配置，跑一次旧链路真实执行和流回放后，再切回新版镜像对。新版 Worker 不兼容旧入口。
  Release model proxy: 在控制面镜像内交付只接受 Worker 短期身份的代理入口，作为独立部署以专用 Pod 标签和 TLS 端口暴露，避免增加发布镜像。代理通过内部控制面验证 attempt 绑定及模型预算，由运维配置部署已批准的固定 HTTPS 上游和模型映射；上游密钥通过代理专用凭证引用注入，不挂入 Worker。代理策略只允许批准的上游且不跟随重定向。部署记录代理配置和凭证引用，验收失败时不放宽 Worker 出向。
  Acceptance criteria: 两个 Dockerfile 构建和发布成功；部署、回滚和恢复均通过 `kubectl rollout status`，且 `/healthz`、`/readyz` 返回 200；发布记录可将实际 Go 与 Worker Pod 的运行镜像标识对应到两个固定摘要。
  QA scenarios: happy - 新控制面响应鉴权接口、实际 Worker Pod 使用发布记录中的固定镜像；failure - 用测试工作负载触发失败部署，确认回滚恢复旧控制面与旧 Worker 配置，之后恢复固定的新版镜像对。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-44-rollout.txt`
  Commit: Y | `build(deploy): pin controlplane and worker images with rollback smoke`
  Recommended task executor category: deep-low。

- [ ] 45. 浏览器鉴权流：fetch 流式替代 EventSource
  What to do: 控制台时间线改用带 `Authorization` 的 fetch 流式读取（`ReadableStream` + 手写 SSE 解析），覆盖首次连接、再次打开流、JWT 过期与跨项目令牌；游标持久化与页面刷新后的恢复由任务 36 实现和验收。Must NOT: 用 `EventSource` 当主路径、把 token 放 query string。
  Closes: GAP-2, GAP-7
  Parallelization: Wave 5 | Blocked by: 32,34,43 | Blocks: 36
  References: PRD 10.2、11.4、FR-23/FR-24；任务 36 的续传逻辑。
  Acceptance criteria: `cd console && bun test src/lib/stream.test.ts` 通过；真实浏览器断言首次连接与重连**都带 Bearer**、流式解析正确、JWT 过期返回 401 并提示重新登录（刷新后按游标续传的验收归任务 36）。
  QA scenarios: happy - 首次连接与重连均带 Bearer；failure - 真实浏览器携带过期 JWT 请求任务 43 的 SSE 端点，记录实际 401 JSON 及 `error.code=unauthenticated`，断言没有流数据且页面回到登录入口并提示重新登录。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-45-fetchstream.txt`
  Commit: Y | `feat(console): authenticated fetch streaming for the timeline`
  Recommended task executor category: deep-low。

- [ ] 46. 保留期清理作业与老化夹具
  What to do: 仅清理已终态且 `finished_at` 超过配置保留期（默认 30 天）的任务中的普通过程摘要。事件即使名为 `progress_note`，只要带 `payload.transition` 就是语义事件，必须与生命周期、尝试、命令、审阅、产物、缺口长期保留。每任务在同一事务内锁行、删除符合条件的摘要、单调推进 `retention_pruned_through` 至已删除最大游标，再按现有分配器追加 `retention_reset`；无删除不写重置。任务 7 从同一快照回放，37 复用真实夹具。Must NOT: 按事件年龄清理仍在运行的任务、仅按 type 清理带迁移的摘要、重用游标。
  Closes: GAP-2
  Parallelization: Wave 6 | Blocked by: 6,7 | Blocks: 44
  References: PRD 13.3、FR-24、Q6。
  Acceptance criteria: `go test ./internal/events/ -run TestRetention -count=1` 通过；老化夹具断言删除/保留行数符合配置，且新游标 > 历史最大值。
  回归：同批造仍在运行、刚结束和结束超过 30 天的任务，三者均有旧摘要。仅第三个丢失普通摘要；其带迁移标记的 `progress_note`、`review_recorded` 和对应审计游标仍可回放，并能重建全部状态版本。
  QA scenarios: happy - 水位之后的有效游标正常续传，已看过的重置事件不重复回放；failure - 运行真实清理作业，删除最高游标 `N` 的过期摘要并保留较早的语义事件；通过真实 SSE 端点带 `Last-Event-ID: N` 重连，断言实际收到持久化的 `retention_reset`（`through_cursor=N`），随后追加的事件按序到达，所有新游标严格大于 `N`。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-46-retention-sse.txt`
  Commit: Y | `feat(events): retention job with monotonic cursors`
  Recommended task executor category: deep-low。

## Final verification wave

> Runs in parallel after ALL todos. ALL must APPROVE. Surface results and wait for the user's explicit okay before declaring complete.

- [ ] F1. Plan compliance audit
  Verify every todo 1–46 is implemented, every GAP-1…GAP-10 closed by the named todo, and no Must-NOT violated. Allow only the three recorded P1/P2 exceptions: FR-35 controlled download, FR-49 cancel force-stop, and FR-8 `baseCommit` intake, persistence and checkout. Confirm FR-8 does not accept caller-supplied path allowlists or verification commands. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F1-compliance.md`. Recommended task executor category: unspecified-high.
- [ ] F2. Code quality review
  Review Go/TS diffs for duplicated state paths, swallowed errors, dead code, and test that cannot fail. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F2-quality.md`. Recommended task executor category: deep-low.
- [ ] F3. Real manual QA
  在隔离 QA 环境启动真实 Supabase（任务 4 锁定的 `db:cli` 入口）、Go 控制面和控制台，用对应角色登录。先提交真实任务，观察时间线，运行中停止并重启控制面，验证按原游标续传。随后在真实浏览器中对以下八个页面逐个执行 1280px 和 390px 两档检查：
  - 项目列表（项目成员）：只见有权限的项目，可打开项目。
  - 项目概览（项目成员）：配额、模板版本、成员和最近任务可读，可跳转任务列表。
  - 任务列表（项目成员）：状态、分类、时间筛选生效，排队原因可读。
  - 任务提交（提交者）：必填表单可操作，能够提交或看到相应字段校验。
  - 任务详情（提交者、审阅者各验权限内的操作）：状态、步骤、时间线、产物和诊断可读；可暂停滚动、展开摘要，打开取消或审阅确认；产物下载可用。
  - 模板详情（项目成员）：可查看步骤、验收和版本历史。
  - 审批中心（审阅者）：导航可用，服务端确认该版本未启用审批时展示明确空态；不要求 v1 新增审批动作。
  - 平台设置（平台管理员）：能查看集群、资源档位与策略并使用审计检索；普通项目成员访问被拒。
  每个页面在两档宽度都断言主要内容可见、上述操作可用、页面 `scrollWidth <= clientWidth` 且主要按钮未被裁切。保存至少 16 张有页面与宽度标识的截图；`route-matrix.json` 必须有 16 条通过记录，逐条关联路由、角色、宽度、内容与操作断言及截图。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/route-matrix.json` 和同目录截图、重启续传记录。Recommended task executor category: unspecified-high.
  全链路脱敏：任务 19、25、26、30 交付后，用白名单测试接收器提交可确定生成补丁和报告的真实任务，在原始提示与工具输出注入独立哨兵及模拟密钥。先逐项确认相同任务 ID 的事件与审计记录非空、诊断与任务详情返回 200 且有正文、SSE 实际收到该任务事件、接收器捕获非空终态 webhook 请求体、签名接口可下载非空补丁与报告；再断言各载荷中两种测试串和原始推理字段均为零命中。任一载荷缺失即失败。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/redaction-surfaces.json`。
  阶段证据：在真实集群先阻住调度，使 Pod UID 已绑定但任务仍为 `queued`，再放开容量让同一 UID 调度并等到镜像可用或就绪证据，随后接单、运行至终态。以授权运维账号调用 `/api/v1/audit` 查询 `state_transition`，按任务版本和游标核对事件回放中的 `payload.transition`。断言 `attempt_bound` 不带迁移标记、早于 `queued→starting` 的 `progress_note`，其后 `starting→running` 的 `task_started` 使用不同任务版本和游标。逐条确认起止状态相接、真实触发者有稳定标识、命令/观察/验证报告或持久化的脱敏事实能指回同一任务。记录缺失、证据串任务或迟到观察改写终态均失败。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/transition-evidence.json`。
  查询路由：任务 30、43 完成后，以本项目成员的 JWT 请求真实 attempts 路由，将返回的 Pod 名和 UID 与实际已绑定 Pod 对照；用 `after/limit` 对真实 events 路由连续取两页，与已知事件按游标比对。再以无目标项目成员资格的另一项目 JWT 请求两个相同 URL，均返回 403，响应无尝试或事件数据。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-queries.json`。
  诊断浏览器验收：真实项目成员登录，在 1280px 和 390px 分别打开已完成任务与启动失败任务的详情。记录浏览器实际发出的诊断请求及 200 响应，逐项比对 UI 四段耗时与失败点；启动失败时运行段显示「未发生」。截图及脱敏 API/UI 对照关联到该宽度的任务详情验收，不记录 JWT。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-diagnostics.json`。
  管理员验收：用真实 Auth 的平台管理员 JWT 完成空库首项目创建后，浏览器打开平台设置并取得授权数据；普通项目成员访问相同页面及其数据接口被拒。证据记录发出的请求、状态码及角色，不记录 JWT。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/platform-admin.json`。
- [ ] F4. Ideal-state fidelity
  Check each IS-1…IS-7 against delivered behavior 1:1; any shortfall becomes a new `- [ ] N.` row, never a note. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F4-ideal-state.md`. Recommended task executor category: deep-low.

## Commit strategy

- 每个任务一个原子提交，提交信息按每个 todo 的 `Commit:` 行。
- 迁移文件单独提交（任务 3、4），不与业务代码混合。
- 任务 39 的删除必须独立成一个提交，便于回滚。
- 波次结束时打 tag：`m1-persist`、`m2-execute`、`m3-authz`、`m4-drill`。
- 实现时先检查工作树和历史。无基线提交时也只暂存本次获授权的文件，不把整棵工作树作为首次提交；提交、打标签及发布另按当次执行授权办理。

## Success criteria

> One row per IS row. The plan is complete only when every IS row has a delivering todo and a proving QA scenario; F4 checks the delivered behavior against these rows 1:1, and a shortfall becomes new `- [ ] N.` rows, never a note.

| IS | Delivering todo(s) | Proving QA scenario | Evidence |
| --- | --- | --- | --- |
| IS-1 | 3, 5, 9, 12, 14, 16, 21, 27, 42 | M1 验证 Pod 创建确认丢失；任务 27 门槛 1 验证收到 202 后无 attempt 重启仍按原输入执行且仅启动一次，以及接单确认丢失后复用原会话；任务 21 验证同内容重放与不同内容冲突 | `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`、`.omo/evidence/omo-orchestration-platform-v1/gates-m2.json`、`.omo/evidence/omo-orchestration-platform-v1/task-21-idem.txt` |
| IS-2 | 5, 6, 7, 15, 18, 27, 36, 37, 46 | 任务 15 验证跨订阅序号复用、重投去重和缺口；任务 27 验证真实 Worker 在 Go 停机期间产生的观测恢复后恰好入库并在 SSE 出现一次；任务 7/36 验证有序续传；任务 46/37 验证保留期重置 | `.omo/evidence/omo-orchestration-platform-v1/task-15-worker.txt`、`.omo/evidence/omo-orchestration-platform-v1/gates-m2.json`、`.omo/evidence/omo-orchestration-platform-v1/task-37-release-sse.txt` |
| IS-3 | 5, 16, 17, 29, F3 | 任务 5 原子写迁移证据；F3 用授权审计查询与回放逐条核对真实任务每次阶段推进的触发者和证据；任务 17 与门槛 3 验证中止不判成功 | `.omo/evidence/omo-orchestration-platform-v1/F3-qa/transition-evidence.json`、`.omo/evidence/omo-orchestration-platform-v1/task-17-terminal.txt` |
| IS-4 | 3, 9, 10, 11, 16, 22, 27, 30, 37 | 任务 11 验证无 attempt 的排队任务重启后按原截止时间超时；任务 27 验证运行超时且 Go 重启后原 Worker 仍被停掉；任务 16/37 验证真实容量排队及原 UID 恢复；任务 30 验证耗时 | `.omo/evidence/omo-orchestration-platform-v1/task-11-clocks.txt`、`.omo/evidence/omo-orchestration-platform-v1/gates-m2.json`、`.omo/evidence/omo-orchestration-platform-v1/task-37-drill.json` |
| IS-5 | 13, 25, 26, 31, 37, 42, 44 | 任务 37 核对发布版 Worker 的真实模型调用及非空产物；产物 hash 一致；人工接受计数 +1；驳回后的关联任务收到存档原因且原终态不变 | `.omo/evidence/omo-orchestration-platform-v1/task-37-drill.json`、`.omo/evidence/omo-orchestration-platform-v1/task-25-artifacts.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-31-review.txt` |
| IS-6 | 13, 15, 16, 20, 28, 37, 41, 42, 43, 44 | 任务 37 在发布版 Worker 验证可上报本 attempt、无法跨 attempt 或访问用户接口，且未注入控制面凭证；任务 13/37 验证 Pod 隔离；任务 20/28/43 验证令牌覆盖及跨项目拒绝 | `.omo/evidence/omo-orchestration-platform-v1/task-37-release-gate5.json`、`.omo/evidence/omo-orchestration-platform-v1/task-20-tighten.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-43-jwt.txt` |
| IS-7 | 8, 28, 30, 32, 33, 34, 35, 36, 43, 45, F3 | 任务 43 从空库创建项目及首位负责人，实测负责人授予提交和审阅权限；任务 34 接入四段诊断，F3 按真实角色验收八页 × 1280/390 并比对诊断页面和真实响应；任务 45 验证过期 JWT，任务 36 验证断线续传 | `.omo/evidence/omo-orchestration-platform-v1/task-43-jwt.txt`、`.omo/evidence/omo-orchestration-platform-v1/F3-qa/route-matrix.json`、`.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-diagnostics.json`、`.omo/evidence/omo-orchestration-platform-v1/task-45-fetchstream.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-36-stream.txt` |
