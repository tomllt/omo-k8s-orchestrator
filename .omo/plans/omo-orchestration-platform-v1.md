# omo-orchestration-platform-v1 - Work Plan

## TL;DR (For humans)

**Who this is for and what changes for them:** 工程师提交后可以断线续看。数据库保存任务、事件及产物索引，对象存储保存补丁和报告；运维能解释任务为什么在等，审阅者接受已验证任务后才计为交付。

**What you'll get:** 一个 Go 写的持久化控制面（提交、排队、调度、取消、产物、审计、审阅），一套 Postgres 迁移与派生 SQLite 测试夹具、控制面自签身份，一个由 Pod 内适配层上报观测的执行边界，以及一个八页的 Web 控制台。

**Why this approach:** 先把身份与事件契约冻结，再动持久层——顺序反了就要返工；控制面用 Go 是因为它的重心是 Kubernetes 控制器与持久状态机，而 Pod 内适配层必须留在 Bun/TS，因为它拉起的是 JS 版 senpi CLI 并通过 Unix socket 桥接。

**What it will NOT do:** 不改 senpi 的 RPC 协议；不自动合并代码；不做多集群联邦、多级审批流和模板可视化编辑器。

**Effort:** XL
**Risk:** High - 前端从零起步，且游标并发与终态不可覆盖两处一旦写错是静默丢事件；单元过粗会让单个子智能体一次改八到十六个子契约，这也是 v1.1.2 重切的原因。
**Decisions to sanity-check:** 新控制面与旧 Bun 控制面并存到 M4 后才删；生产用 Postgres、本地与测试用 SQLite，控制面自签 JWT，产物走 S3 兼容存储（本地 MinIO），时间线自建 SSE。

执行入口是 M0（任务 41）：由产品与工程负责人确认下文列明的 PRD 差异并留下签收记录，再进入实现。计划审核不代替这次签收。

---

> TL;DR (machine): XL effort, high risk; 192 impl todos + 4 final verifiers; every impl todo is one behavior proven by one first-red command; Go control plane + Postgres DDL with derived SQLite fixture + control-plane JWT auth + S3-compatible storage + Bun worker adapter + 8-page React console; 35 P0 FRs, gates 1-7.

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
- `db/migrations/0001_init.sql`：PRD 13.1 的 15 张表（含 `users`）与 13.2 的约束；`db/migrations/sqlite/` 保存由该 Postgres DDL 派生的 SQLite 夹具。控制面自签 JWT 提供身份，S3 兼容存储（本地 MinIO）存放产物。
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
- Go 单元/集成：从 `controlplane/` 运行任务卡中的 Go 检查，完整套件为 `go test ./... -count=1`；调用方显式设置 `TEST_DATABASE_URL`（SQLite 文件或隔离 Postgres），未设即失败。控制台命令从 `console/` 运行；Bun Worker 测试从仓库根运行。
- 迁移：任务 3 提供唯一的 Postgres DDL `db/migrations/0001_init.sql` 与派生 SQLite 夹具；任务 4 提供 `scripts/db-test.sh`，schema 平价由测试/CI 比较表、列、主键、外键与 CHECK。任务 3、环境演练和 F3 都从同一 DDL 创建两种方言。重置仅用于可丢弃的本地/测试库。
- 前置环境以执行时的版本与连通性记录为准：需 Go、Bun、Docker、数据库客户端、真实浏览器及支持隔离策略的测试集群。M1/M2 尚无任务 43 的用户 JWT 集成，仅在隔离测试环境注入已认证调用者；正式监听不得采用测试身份。
- 前端：`cd console && bun run build` 必须 0 error；页面用 `bun run dev` + 无头浏览器截图，桌面 1280 与移动 390 两档。
- 环境预检：实现前检查 Docker daemon 可起容器、浏览器可启动、现有 Worker 可完成一次本地握手。全新工作区的 SQLite 测试库与可选本地 Postgres 容器初始化、`SELECT 1` 连通检查归任务 4，必须在任务 2 启动 Go 控制面前通过。任何检查失败均记录并停止依赖该检查的任务。
- 事件与契约：用独立期望样本核对 PRD 12.1 信封、12.2 事件集合及 M0 补充；对新增可选字段做旧客户端兼容测试（NFR-9）。
- Evidence: 均以任务卡给出的路径为准，根目录为 `.omo/evidence/omo-orchestration-platform-v1/`。
- **实现基线（v1.1.2）。** 任务 41 的签收在主检出；任务 1、2、4、32 的实现与任务 3 的部分迁移在相邻 `omo-k8s-orchestrator-wt/platform-v1-wave1` 工作树，不能仅检出 `1f744b0`。落地基线需要单独授权：清单为 `controlplane/`、`db/migrations/`、`console/` 中的源文件与夹具、`scripts/db-test.sh`、`scripts/db-test.ts` 与这五项的证据；排除依赖缓存、构建输出、临时数据库、密钥和不相关证据，不整树暂存。两个脚本须保持同目录。本轮在 `1f744b0` 的干净导出仅补入这两个文件，用 `TEST_DATABASE_URL=sqlite:./.tmp/base.db bash scripts/db-test.sh` 实测 `SELECT 1 -> 1`；这是预检入口验证，不是已提交实现基线的证明。正式基线落地后记录提交 SHA 并在其全新检出复跑同一命令，未通过不得派发 3/52。

## Execution strategy

### Parallel execution waves

**切分规则（v1.1.2）：** 一行一行为。每行只描述一个可观察行为，每张卡的 `Red:` 是该行为的第一个测试：先只写这一个测试（不写实现），运行并把卡上给出的那行失败输出留在证据里，再写 `Min:` 的最小实现让它变绿；`Red:` 行同时是“测试确实能失败”的证明，写不出失败输出就说明该行粒度还是太粗。任何需要两个独立断言才能验收的行为必须拆成两行。行号即任务号：原 1–46 全部保留（41 是 M0 入口），原非法行 `4b` 改为 52–55，其余新增单元从 47 起连续编号到 192（149 是评审后补入的重启失败分支，150 是平台设置读取端点，151–192 是评审要求“一行一个测试”后从复合卡拆出的单测试行，`Parent:` 标明被拆原卡）。每行必须同时具备 `Do`、`Red`、`Min`、`Closes`、`Dep`、`Blocks`、`Ref`、`QA`、`Commit`、`Category`；`Blocks` 由 `Dep` 反推生成，手工两边各写一次是 v1.0 出现 31 行不一致的原因，本版不再重复该错误。

- Wave 1（M0 签收、M1a 契约与事件地基）：41 先签收 → 1 → 4 → 2 → 3 → 47–51 → 52–55 → 5 → 56–60 → 6 → 61–62 → 7 → 63–64
- Wave 2（M1b 准入与调度闭环）：8、65–67；9、68–72；10、73–74；11、75–76；12、77–78；13、79；14、80–82；20（提交时的收紧与安全覆盖校验，依赖 9、69，因此从原卡片的第 3 波前移）。任务 14 的 81/82 必须在真实环境跑门槛 1、2、5，三项都留下证据才结束 M1
- Wave 3（M2a 执行语义）：15、83–87；16、88–93；17、94–95；18；19；21；42、96–99。仅在任务 14 留存 M1 通过记录后开始
- Wave 4（M2b 模板/命令/产物）：22、100；23、101–103；24、104；25、105–107；26、108–109；27、110–114、149。27 的四个门槛驱动逐个可独立运行，其中 111/149 是重启的两个分支：Worker 仍在时接管原执行，无法确认时按签收失败且不重跑
- Wave 5（M3 权限、审计、审阅、控制台）：28、115–116；29、117；30、118–119；31、120–121；33、122–123；34、124–126；35、127–130、150；36、131；43、132–136；45、137。任务 35 在 28、29、30、43 的服务端接入完成后，在真实 API 与数据库上通过门槛 4、7 并保存证据，才结束 M3
- Wave 6（M4 试运行与收口）：M3 门槛 4/7 通过后，38/141（指标）与 46/148（保留期）先进入 44 构建的候选镜像；145/146 验证升级、回滚、兼容性后恢复候选双摘要。用该版本执行 37/138/139 的一批 20 项真实演练，140 出报告，142/147 再用报告判定阈值和停点，之后才可执行 39。40 可独立准备手册；143 使用已取得的回滚与演练证据；144 只验门禁夹具。候选镜像不是生产放行，真实发布判定见 Final verification wave。

**波次与顺序：** 波次只表示同一批可以并行推进的单元集合；波内谁先谁后完全由各行 `Dep` 决定，本节的条目按所属任务分组，不表示先后顺序。任何“某单元必须先于同波另一单元”的主张都必须写进后者 `Dep`，写不进去就是依赖写错了。

### Dependency matrix

按原任务聚合显示跨波依赖；同一波内单元之间的前后置关系只写在任务卡的 `Dep` 行，不在此表重复，因为聚合到任务粒度时同一任务的不同单元可能既在前又在后。先完成上一波及其退出门槛，再执行下一波；同一波内彼此无传递依赖的单元可并行派发。

| 任务 | 单元 | 依赖（跨波） | 阻塞（跨波） | 波次 |
| --- | --- | --- | --- | --- |
| 1 | 1 | — | 32 | 1 |
| 2 | 2 | — | 15, 39, 40 | 1 |
| 3 | 3、47、48、49、50、51、160 | — | 8, 9, 10, 14, 22, 24, 25, 28, 29, 31, 43 | 1 |
| 4 | 4 | — | — | 1 |
| 52–55（原 4b） | 52、53、54、55、161 | — | 27, 40 | 1 |
| 5 | 5、56、57、58、59、60、162 | — | 9, 12, 15, 16, 17, 23, 24, 28, 29 | 1 |
| 6 | 6、61、62、151 | — | 15 | 1 |
| 7 | 7、63、64、163 | — | 14, 18, 27, 34, 36, 45, 46 | 1 |
| 8 | 8、65、66、67、152、164、165 | 3 | 22, 28, 33 | 2 |
| 9 | 9、68、69、70、71、72、166、167、168、169 | 3, 5 | 15, 21, 25, 26, 27, 30, 31, 33, 34, 42 | 2 |
| 10 | 10、73、74、153、186 | 3 | 16, 21, 23 | 2 |
| 11 | 11、75、76、170、187 | — | 16, 17, 27, 30 | 2 |
| 12 | 12、77、78、171 | 5 | 15, 16, 21, 23, 27 | 2 |
| 13 | 13、79 | — | 16, 42, 44 | 2 |
| 14 | 14、80、81、82、154、172、173 | 3, 7 | 15, 16, 27, 44 | 2 |
| 15 | 15、83、84、85、86、87、174 | 2, 5, 6, 9, 12, 14 | 27, 44 | 3 |
| 16 | 16、88、89、90、91、92、93、175、176、177 | 5, 10, 11, 12, 13, 14 | 27, 29, 30, 37 | 3 |
| 17 | 17、94、95 | 5, 11 | 23, 26, 31, 38 | 3 |
| 18 | 18 | 7 | 27 | 3 |
| 19 | 19 | — | 30 | 3 |
| 20 | 20、155、156 | — | 34 | 2 |
| 21 | 21 | 9, 10, 12 | 27 | 3 |
| 22 | 22、100 | 3, 8 | 35 | 4 |
| 23 | 23、101、102、103、178、190、191、192 | 5, 10, 12, 17 | 30 | 4 |
| 24 | 24、104、179、188、189 | 3, 5 | — | 4 |
| 25 | 25、105、106、107、182、183、184、185 | 3, 9 | 28, 35, 44, 46 | 4 |
| 26 | 26、108、109 | 9, 17 | 37 | 4 |
| 27 | 27、110、111、112、113、114、149 | 7, 9, 11, 12, 14, 15, 16, 18, 21, 52–55（原 4b） | 37, 40 | 4 |
| 28 | 28、115、116 | 3, 5, 8, 25 | — | 5 |
| 29 | 29、117 | 3, 5, 16 | 46 | 5 |
| 30 | 30、118、119、157、158、159 | 9, 11, 16, 19, 23 | — | 5 |
| 31 | 31、120、121 | 3, 9, 17 | 38 | 5 |
| 32 | 32 | 1 | 39, 44 | 5 |
| 33 | 33、122、123 | 8, 9 | — | 5 |
| 34 | 34、124、125、126 | 7, 9, 20 | — | 5 |
| 35 | 35、127、128、129、130、150 | 22, 25 | 38 | 5 |
| 36 | 36、131 | 7 | 38 | 5 |
| 37 | 37、138、139、140 | 16, 26, 27 | — | 6 |
| 38 | 38、141、142 | 17, 31, 35, 36, 43, 45 | — | 6 |
| 39 | 39 | 2, 32 | — | 6 |
| 40 | 40、143、144 | 2, 27, 52–55（原 4b） | — | 6 |
| 41 | 41 | — | — | 1 |
| 42 | 42、96、97、98、99 | 9, 13 | — | 3 |
| 43 | 43、132、133、134、135、136、180、181 | 3 | 38 | 5 |
| 44 | 44、145、146、147 | 13, 14, 15, 25, 32 | — | 6 |
| 45 | 45、137 | 7 | 38 | 5 |
| 46 | 46、148 | 7, 25, 29 | — | 6 |

### P0 需求验收索引

端点、存储和事件以 PRD 20.4 为基础；差异须由任务 41 签收。主责列指实现任务，最后一列指要实际观察的结果，不表示门槛已经通过；证明列给出单元号。

| P0 需求 | 主责任务 | 证明单元与关键断言 |
| --- | --- | --- |
| FR-1 | 8 | 65/69：未知首负责人 422 且零残留；非白名单 403、拒绝审计、无任务 |
| FR-2 | 28 | 28/115/116：角色矩阵、跨项目拒绝矩阵、最后一位负责人保护 |
| FR-3 | 8 | 67/128：凭证只写不回显；设置页版本守卫 |
| FR-4 | 8 | 65/10/70/75：第三个活动项目 422；并发满时 202 排队；位置 FIFO；排队超时跨重启 |
| FR-5 | 9 | 9/73：202 后首次队列事件在 5 秒内且原因不变不重发 |
| FR-6 | 9 | 68/21：同内容同键只创建一个任务 |
| FR-7 | 9 | 72/11：补分类绑定后重校验；分类超时先到者胜 |
| FR-9 | 22 | 100：发布新版本后旧任务仍执行已钉住版本 |
| FR-10 | 22 | 22/98：模板 v3 校验；非零检查即验证失败 |
| FR-13 | 10 | 10/73：不同任务争同一写锁只有一个获准，排队事件标持有者 |
| FR-14 | 16 | 90/37：真实容量受限排队及同 UID 恢复 |
| FR-15 | 11 | 16/92/75/76/119：同一就绪 Pod 在有效接单前的运行截止为 null；从接单起算运行预算 |
| FR-17 | 13 | 13/89：一个 attempt、原 Pod UID、只发本 attempt 叶身份 |
| FR-18 | 12 | 12/77：两段持久事务按 M0 签收；丢失回执接管 |
| FR-19 | 13 | 79/86/89：无集群令牌且只可达白名单 |
| FR-20 | 17 | 17/94：中止不变成功，取消须有停止证据 |
| FR-22 | 5 | 5/62：回滚不发布、提交后可回放 |
| FR-23 | 7 | 7/61：按最后游标有序补齐且不重复 |
| FR-24 | 7 | 64/148：区分上游缺口与保留期重置 |
| FR-25 | 18 | 18：无游标心跳，十分钟空闲连接保持 |
| FR-26 | 19 | 19/84：落库前脱敏与超长输出引用 |
| FR-28 | 23 | 23/101/102/178/190/191/192：确认停止后取消；未确认时保持处理中、禁新 attempt 与交付；已终态只回原状态；清理失败留下可查记录 |
| FR-29 | 24 | 24/104/162/179：六态边表、未确认转 `unknown`、拒绝回执与重放不产生副作用 |
| FR-33 | 25 | 25/105/107/129：按任务列索引，获准成员取得限时链接；从私有对象存储取到的字节与索引、事件 SHA-256 一致 |
| FR-34 | 25 | 106/99：失败检查可定位到文件与行；报告结构 v1 |
| FR-36 | 30 | 30/157/158/159/118/119：四段耗时、分页、镜像拉取失败归启动段且带镜像名与原因，均不含凭证 |
| FR-37 | 29 | 29/117/128/F3：`GET /api/v1/audit` 在 60 秒内查到对应写入或拒绝；负责人和获准非成员只见授权域，普通成员无权 |
| FR-39 | 14 | 14/16：重启接管，孤儿清理，终态不变 |
| FR-40 | 14 | 80/84：停机前已接收观测可按游标恢复 |
| FR-41 | 9 | 20/72：请求只可收紧，补分类也重验 |
| FR-42 | 9 | 20/108：拒绝安全覆盖及非白名单回调 |
| FR-43 | 21 | 21/68：20 路同键，受阻零 attempt，准入后仅一个 |
| FR-44 | 19 | 19/118/F3：实际数据库及各外部载荷非空且哨兵零命中 |
| FR-45 | 26 | 26/109：成功交付仅补丁、报告，远端 refs 不变 |
| FR-51 | 31 | 31/160/120/121：跨审阅者只计一次，驳回原因传给关联新任务（GAP-10 由 31、120、121 在 M3 关闭） |

## Todos

> Implementation + Test = ONE todo. Never separate.

- [x] 1. 冻结平台契约并生成 Go/TS 双端类型
  What to do: 用 `go mod init github.com/tomllt/omo-k8s-orchestrator/controlplane` 建 `controlplane/go.mod`；把 PRD 12.1 信封、12.2 事件名、9.1/9.2/9.3 状态枚举与签收后的错误码写成 `controlplane/internal/contract/contract.go` 的常量与结构体，并生成 `console/src/lib/contract.ts`。错误码集合等于 PRD 11.6 与任务 41 在 M0 签收的全部补充码的并集；契约测试对照 PRD 和 M0 记录验证两端输出，并核对 401 与 `422 invalid_initial_owner` 错误体样本。Must NOT: 增删事件名、改字段名、加入未经签收的错误码、把枚举写成裸字符串。
  Closes: GAP-8
  Parallelization: Wave 1 | Dep: 41 | Blocks: 4,32
  References: `.omo/prd/omo-orchestration-platform-prd.md` 12.1–12.3、11.6、9.1–9.3；现有形状 `src/shared/types.ts:3-64`、`src/shared/sse.ts:1-8`。
  Acceptance criteria: `cd controlplane && go test ./internal/contract/ -run TestContractFrozen -count=1` 通过；`events.json` 与 PRD 12.2 集合相同；`envelope.json` 必填/可选/可空字段集合等于 PRD 12.1 表；Go 与 TypeScript 的错误码均等于 PRD 11.6 与 M0 已签收补充的并集。
  Transition payload: Go 与 TypeScript 同步生成任务 41 签收的 `payload.transition` 字段约定与示例，验证带标记的 `progress_note` 能区分状态迁移和普通摘要；不新增事件名，也不把事件类型单独当成任务状态。
  QA scenarios: happy - `go test ./internal/contract/`；failure - 手工删一个事件名后该测试必须失败（记录失败输出到证据）。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-1-contract.txt`
  Commit: Y | `feat(contract): freeze platform envelope, events and error codes`
  Recommended task executor category: deep-high — 契约是全局约束，按协议使用 deep-high 通道。

- [x] 2. 建 `controlplane/` Go module 与运行骨架
  What to do: 在任务 1 建立的 Go module 中写 `cmd/controld/main.go`（env 配置、`/healthz`、`/readyz`、结构化 `slog`、SIGTERM 优雅停机）；把任务 4 已验证的本地连接设为 `DATABASE_URL`，按 scheme 选择 Postgres（pgx）或 SQLite 驱动；生产只接受 Postgres。骨架就绪检查依赖数据库连通，不查询任务 3 尚未创建的业务表。Must NOT: 引入 web 框架重依赖（用 `net/http` + 手写路由或 `chi`）、把配置散落在包级全局、使用外部托管数据库的专用环境变量。
  Closes: GAP-8
  Parallelization: Wave 1 | Dep: 4 | Blocks: 15,39,40
  References: `src/orchestrator/main.ts:1-26`（现有装配方式）、`src/orchestrator/server.ts:55`（根路径探针）、`k8s/orchestrator-deployment.yaml:69-80`（就绪与存活探针）。
  Acceptance criteria: `cd controlplane && go build ./... && go vet ./...` 通过；`go test ./cmd/... -run TestHealth -count=1` 对健康且就绪的进程断言 `/healthz`、`/readyz` 均返回 200、对未知路径断言 404。
  QA scenarios: happy - 用任务 4 的本地连接启动 `go run ./cmd/controld`，在尚未应用业务迁移时 `/healthz` 与 `/readyz` 均返回 200；failure - 删掉 `DATABASE_URL`，启动非零退出并打印缺失变量名。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-2-boot.txt`
  Commit: Y | `feat(controlplane): scaffold Go service with health and graceful shutdown`
  Recommended task executor category: unspecified-low — 标准服务骨架。

- [ ] 3. `db/migrations/0001_init.sql`：`tasks` 补齐 6 个已签收字段
  Do: 在已落地的 `tasks` 表上补 `terminal_reason`、`queued_deadline`、`execution_input`（jsonb）、`submission_fingerprint`、`submitted_by`（REFERENCES users）、`retries_review_id`（REFERENCES task_reviews），两份方言 DDL 同步。先通过 Verification strategy 的「实现基线」预检；不要把仅含旧代码的 `1f744b0` 当成已含迁移的提交。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestTasksCarrySignedSubmissionColumns$' -count=1` → `tasks.submission_fingerprint missing in postgres DDL`
  Min: 改工作树 `omo-k8s-orchestrator-wt/platform-v1-wave1` 的 `db/migrations/0001_init.sql` 与 `db/migrations/sqlite/0001_init.sql`；`internal/testdb/columns_test.go` 的期望列集加入这 6 列（现期望集缺它们，所以旧测试会绿）。
  Closes: GAP-1 | Dep: — | Blocks: 5,8,9,25,28,29,43,47,48,49,50,51
  Ref: M0 §4（提交、幂等响应与交付）；PRD:721-742；`db/migrations/0001_init.sql:101-131`
  QA: + 15 表列集与 M0 §4 逐列一致且负向插入被拒；- 从夹具临时删一列，断言测试变红并报出列名。Ev `.omo/evidence/omo-orchestration-platform-v1/task-3-columns.txt`
  Commit: `feat(db): add signed task submission and deadline columns`
  Recommended task executor category: deep-high — 一份 DDL 加一张列测试，按协议改用 deep-high 通道。

- [x] 4. 本地 SQLite 测试库、可选 Postgres 容器与集成测试夹具
  What to do: 提供 `scripts/db-test.sh`：调用方设置 `TEST_DATABASE_URL`（SQLite 文件或隔离 Postgres），脚本用 `SELECT 1` 核对连通，失败时打印变量名。默认本地/测试路径使用 SQLite；需要 Postgres 语义时用容器启动同版本 Postgres，作为可选路径。提供每测试独立库的 Go 夹具：Postgres 每个测试建独立 schema，SQLite 每个测试建临时数据库文件；夹具为任务 3 的迁移预留应用入口，并先用一对最小合成 schema 验证表/列/主键/外键/CHECK 平价比较器。任务 2 可用同一地址作 `DATABASE_URL`。Must NOT: 跳过数据库测试、共享测试 schema/数据库、把连接串写死进代码、要求全局 CLI、让 SQLite 成为生产依赖。
  Closes: GAP-9
  Parallelization: Wave 1 | Dep: 1 | Blocks: 2,52
  References: PRD 13.1–13.3（表、约束与保留容量）；任务 3 的 DDL 与派生夹具；`.omo/prd/evidence/gate-summary.json`（既有验证风格）。
  Acceptance criteria: 全新配置初始化后 `SELECT 1` 成功，任务 2 可以复用该地址；`bash scripts/db-test.sh && cd controlplane && go test ./internal/testdb/ -count=1` 通过；未设 `TEST_DATABASE_URL` 时必须失败并打印变量名；SQLite 与可选 Postgres 两种方言都用合成 schema 对运行同一平价比较器，不得静默跳过已配置的 Postgres；任务 3 再用真实 15 张表复跑，作为迁移验收。
  QA scenarios: happy - 只配 SQLite 文件跑 `scripts/db-test.sh` 与 `go test ./internal/testdb/`，再启动可选 Postgres 容器复跑同一套件；failure - `TEST_DATABASE_URL=` 置空运行，断言退出码非 0 且输出含 `TEST_DATABASE_URL`；Postgres 已配置但不可达时测试失败而不是回退到 SQLite；合成 schema 只改一列或一项 CHECK 时平价比较器失败。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-4-testdb.txt`
  Commit: Y | `test(db): add local SQLite test database and per-test fixtures`
  Recommended task executor category: quick — 脚本与夹具。

- [ ] 5. 调用方事务内 `Append` 与游标分配
  Do: `internal/events.Append(tx, ev)` 在调用方事务内 `UPDATE tasks SET last_event_cursor = last_event_cursor + 1 RETURNING last_event_cursor` 取游标并插入事件；不提交、不通知。信封必含 `v/type/taskId/attemptId(可空)/cursor/at/payload`。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/events -run '^TestAppendUsesTaskCounter$' -count=1` → `Append must allocate from tasks.last_event_cursor`
  Min: `internal/events/append.go`，`task_events` 主键 `(task_id, cursor)` 已存在。
  Closes: GAP-2 | Dep: 3 | Blocks: 6,9,56,59,83
  Ref: M0 §5；PRD 12.1；`db/migrations/0001_init.sql:98-100,171-181`
  QA: + 同一事务两次 Append 得连续游标；- 事务回滚后事件与计数都不存在。Ev `.omo/evidence/omo-orchestration-platform-v1/task-5-append.txt`
  Commit: `feat(events): caller-owned append with task-row cursor`
  Recommended task executor category: deep-low — 一个函数加一张事务测试。

- [ ] 6. 并发游标连续
  Do: 两个独立连接并发追加同一任务事件，提交游标为 1..2 无空洞；夹具必须用独立连接，`testdb` 的 `SetMaxOpenConns(1)` 会让竞争退化为串行。50 写者版本由 151 承接。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/events -run '^TestCursorConcurrentTwoWriters$' -count=1` → `two appends must commit cursors [1 2] and leave the gap list empty`
  Min: 复用 5 的 Append，不动实现。
  Closes: GAP-2 | Dep: 5 | Blocks: 61,62,151
  Ref: M0 §5；`controlplane/internal/testdb/testdb.go:225-241`
  QA: + 两写者游标连续；- 换成共享单连接夹具后断言不再能探测竞争（记录为反例）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-6-cursor.txt`
  Commit: `test(events): contiguous cursors under real contention`
  Recommended task executor category: deep-low。

- [ ] 7. 真实 SSE 响应 + 先订阅后快照
  Do: `GET /api/v1/tasks/{id}/stream`：先建立订阅、再读水位与保留行、单发送循环按库序发送；`Last-Event-ID` 排他续传；响应无 `Connection` 头且 `no-cache`。
  Red: `go test ./internal/sse -run '^TestHandoffRaceReconnectUsesLastDeliveredCursor$' -count=1` → `handoff and reconnect must deliver client cursors [5 6] exactly once`
  Min: `internal/sse` 单发送循环 + 真实 `httptest` 流；不得用通知携带事件。
  Closes: GAP-2 | Dep: 61,62 | Blocks: 18,36,63,64,80,137
  Ref: M0 §5；PRD 11.4、FR-23
  QA: + 快照边界后提交的 5/6 恰好各一次；- 把事件挂在通知上时，收到 6 后重连会永久丢 5（记录为反例断言）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-7-sse.txt`
  Commit: `feat(sse): subscribe-before-replay with single sender`
  Recommended task executor category: deep-low。

- [ ] 8. 项目读取面：列表与详情
  Do: `GET /api/v1/projects` 返回调用者可见项目、各自运行中任务数与配额；不可见项目不出现。项目详情由 152。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/api -run '^TestProjectList$' -count=1` → `the project list must only contain projects the caller can see`
  Min: `internal/api/projects.go` 两条只读路由 + 授权调用（任务 28 的授权层由夹具注入）。
  Closes: GAP-1 | Dep: 3,49 | Blocks: 28,33,65,66,67,152
  Ref: M0 §2（`GET /projects`、`GET /projects/{projectId}`）；PRD 8.1
  QA: + 列表只含可见项目且计数与种子数据一致；- 不可见项目出现在列表时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-8-read.txt`
  Commit: `feat(api): project list and member-only detail`
  Recommended task executor category: deep-low — 两条只读路由加一张表测试。

- [ ] 9. 提交事务：指纹 + 快照 + 首次事件 + 202
  Do: `POST /api/v1/projects/{projectId}/tasks` 在一个事务内写任务（`execution_input`、`submission_fingerprint`、`submitted_by` 来自已认证调用者）、首个事件、`queued_deadline`（首次入列）、`category` 为空时置 `needs_classification`；返回 202。**不创建 attempt**（FR-18 双事务覆盖）。
  Red: `go test ./internal/api -run '^TestSubmitCreatesDurableSnapshot$' -count=1` → `accepted submission must persist execution_input and fingerprint`
  Min: 提交事务复用 5 的 Append；配额/锁判定留给准入事务（10/12）。
  Closes: GAP-1 | Dep: 3,5,47 | Blocks: 10,11,20,25,34,42,68,69,71,72,87,120,121
  Ref: M0 §4（提交与幂等）、§3（队列截止时间）；PRD FR-18
  QA: + 202 后数据库任务含输入/指纹/提交者/首事件且零 attempt；- 事务内任一步失败则无任务无事件。Ev `.omo/evidence/omo-orchestration-platform-v1/task-9-submit.txt`
  Commit: `feat(api): atomic task submission with durable snapshot`
  Recommended task executor category: deep-low。

- [ ] 10. 准入决策与可解释排队
  Do: 准入事务内按项目并发配额决定排队原因 `project_concurrency`；配额未满不排队。仓库写锁原因由 153，容量原因由 90、175。
  Red: `go test ./internal/admission -run '^TestQueueReasonByQuota$' -count=1` → `a busy project must queue with project_concurrency`
  Min: 判定函数 + `admission` 包；原因与位置读接口复用 71。
  Closes: GAP-4 | Dep: 9,66,71 | Blocks: 12,70,73,74,153
  Ref: M0 §3；PRD 6.3、FR-4
  QA: + 配额用尽的任务排队且原因精确；- 超配额仍建 Pod 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-10-admission.txt`
  Commit: `feat(admission): explainable queue decisions`
  Recommended task executor category: deep-low。

- [ ] 11. 分类 TTL
  Do: `needs_classification` 超过模板分类截止时间后原子转 `rejected`（reason `classification_timeout`）并发 `task_rejected`。与并发补分类的竞争由 187 断言。
  Red: `go test ./internal/admission -run '^TestClassificationTTL$' -count=1` → `classification timeout must reject the task and emit task_rejected`
  Min: 扫描器 + 任务行锁；复用 72 的事务。
  Closes: GAP-1 | Dep: 9,72 | Blocks: 75,187
  Ref: M0 §3、§5；PRD FR-7
  QA: + TTL 到期进入 `rejected`、原因精确且恰一条 `task_rejected`；- 到期仍停在 `needs_classification` 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-11-ttl.txt`
  Commit: `feat(admission): classification TTL`
  Recommended task executor category: deep-low。

- [ ] 12. 准入事务：配额 + attempt + fence + 意图 + 事件
  Do: 准入事务内预留配额/写锁、插入 attempt、分配递增 fence、写 `launch_intent`（含 `createSentAt` 语义位）并发 `attempt_launching`；同一事务提交后才允许创建 Pod。
  Red: `go test ./internal/dispatch -run '^TestAdmissionCommitsIntentBeforeCreate$' -count=1` → `an attempt must be committed before any create request`
  Min: 单事务；`UNIQUE(task_id, fence)` 已存在。
  Closes: GAP-3 | Dep: 10,58,73 | Blocks: 13,14,21,77,78,87
  Ref: M0 §3（派发窗口）、§4；PRD FR-16
  QA: + 提交后才有创建请求；- 先创建后提交断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-12-admit.txt`
  Commit: `feat(dispatch): commit intent before creating the pod`
  Recommended task executor category: deep-low。

- [ ] 13. Pod 规格：attempt 派生名与硬化
  Do: Pod 名由完整 attempt 身份派生（确定性、≤63 字符）；无服务账号令牌、非 root、只读根文件系统、挂载本 attempt 叶身份；`SENPI_RPC_REQUIRE_TOKEN=1`。
  Red: `go test ./internal/dispatch -run '^TestPodSpecHardened$' -count=1` → `automountServiceAccountToken must be false`
  Min: `pod-spec` 生成器 + golden YAML。
  Closes: GAP-3 | Dep: 12 | Blocks: 14,42,44,79,89,97
  Ref: M0 §2（凭证边界）；PRD FR-19
  QA: + golden 断言逐项通过；- 打开 SA token 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-13-podspec.txt`
  Commit: `feat(dispatch): attempt-derived hardened pod spec`
  Recommended task executor category: deep-low。

- [ ] 14. 启动接管与孤儿清理
  Do: 启动时接管仍归本实例的 running attempt，不重复启动、不重写已提交终态。孤儿清理由 154。
  Red: `go test ./internal/reconcile -run '^TestStartupAdoptsRunning$' -count=1` → `startup must adopt a running attempt without starting it twice`
  Min: 启动扫描 + UID 前置删除。
  Closes: GAP-3 | Dep: 12,13 | Blocks: 16,80,81,87,154
  Ref: M0 §3；PRD FR-21
  QA: + 接管后零次重复启动；- 重启后再派发一次时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-14-adopt.txt`
  Commit: `feat(reconcile): startup adoption and orphan cleanup`
  Recommended task executor category: deep-low。

- [ ] 15. 钉住变更前 Worker 镜像并迁移旧回归
  Do: 记录变更前 Worker 镜像摘要，把现有 `test/orchestrator-k8s-e2e.test.ts` 改为对钉住镜像运行并通过；该镜像与摘要供任务 44 的回滚对使用。
  Red: `bun test test/legacy-image-pin.test.ts` → `legacy image pin missing`
  Min: 新增只含一条断言的钉住测试 `test/legacy-image-pin.test.ts`（断言钉住的镜像摘要存在且 `orchestrator-k8s-e2e.test.ts` 的镜像来源指向它），再把 e2e 的镜像来源改为该钉住值；不改产品代码。
  Closes: GAP-3 | Dep: 2 | Blocks: 83,86,145
  Ref: PRD 7.3；`test/orchestrator-k8s-e2e.test.ts:49-99`
  QA: + 钉住测试绿、e2e 三个既有用例在该镜像上全绿并记录摘要；- 镜像摘要变化时钉住测试失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-15-legacy.txt`
  Commit: `test(worker): pin pre-change image for legacy regression`
  Recommended task executor category: unspecified-low。

- [ ] 16. 只采信当前 Pod 的调度、镜像与就绪证据
  Do: 对账读取已绑定 UID 对应的调度、镜像和容器就绪事实；只绑定、只调度都不能进入 `starting`。镜像可用或容器就绪可触发 `queued→starting`，不能证明 Worker 已接单，也不能启动运行时钟。
  Red: `go test ./internal/reconcile -run '^TestReadyPodIsNotExecutionReceipt$' -count=1` → `ready pod without an execution receipt must stay starting with no run deadline`
  Min: 对当前绑定核对 UID；就绪分支只提交启动迁移与启动截止时间。接单回执由 92 处理。
  Closes: GAP-3 | Dep: 14 | Blocks: 88,90,91,92
  Ref: M0 §3；PRD FR-21
  QA: + 对当前 UID 暂扣回执，记录就绪后 `starting`、启动截止已设、运行截止为 null；- 输入其他 UID 的就绪事实，当前任务的状态、版本和两个截止时间不变。Ev `.omo/evidence/omo-orchestration-platform-v1/task-16-facts.txt`
  Commit: `feat(reconcile): scope pod evidence to scheduling and readiness`
  Recommended task executor category: deep-low。

- [ ] 17. 终态证据：期望输入 + 新静默 + 产物校验
  Do: 成功需三项同时成立：期望输入的成功结果、新的静默证据、产物校验通过；`agent_end` 单事件不足以判成功。
  Red: `go test ./internal/store -run '^TestTerminalRequiresEvidence$' -count=1` → `agent_end alone must not decide success`
  Min: 在 60 的仲裁之上加证据聚合。
  Closes: GAP-5 | Dep: 60,83 | Blocks: 26,38,94,95
  Ref: PRD FR-20、8.6；`src/worker/senpi-rpc-client.ts:170-175`、`src/worker/gateway.ts:179-185`
  QA: + 三证齐备才 `succeeded`；- 缺静默证据断言不成功。Ev `.omo/evidence/omo-orchestration-platform-v1/task-17-terminal.txt`
  Commit: `feat(store): terminal decision from evidence, not stream end`
  Recommended task executor category: ultrabrain。

- [ ] 18. SSE 心跳（无游标）
  Do: 空闲 15s 发 `: heartbeat` 注释行，不分配游标、不落库；真实流上保持 10 分钟无业务事件且连接不断。
  Red: `go test ./internal/sse -run '^TestHeartbeatNoCursor$' -count=1` → `a heartbeat must not allocate a cursor`
  Min: 发送循环定时写注释行。
  Closes: GAP-2 | Dep: 7 | Blocks: 110
  Ref: M0 §5；PRD FR-25
  QA: + 3 次心跳后 `task_events` 行数不变；- 10 分钟空闲连接保持且无 `Connection` 头。Ev `.omo/evidence/omo-orchestration-platform-v1/task-18-heartbeat.txt`
  Commit: `feat(sse): cursorless heartbeats`
  Recommended task executor category: quick。

- [ ] 19. 脱敏规则与数据库哨兵
  Do: 归一化管线只保留阶段、工具名、耗时、脱敏摘要与用户可见摘要；查询真实数据库证明既有正向事件、又无哨兵与模拟密钥、无原始推理/完整工具参数。
  Red: `go test ./internal/events -run '^TestSentinelAbsent$' -count=1` → `the observation must be persisted before the sentinel check`
  Min: 复用 83 的落库入口，补规则与哨兵用例。
  Closes: GAP-6 | Dep: 83 | Blocks: 118
  Ref: PRD FR-26/FR-44、12.3；`src/orchestrator/manager.ts:351,385`
  QA: + 正向事件入库、哨兵缺席；- 注入哨兵后查询命中则断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-19-sanitize.txt`
  Commit: `feat(events): sanitize before persist with sentinel proof`
  Recommended task executor category: unspecified-high。

- [ ] 20. 请求只能收紧 + 安全参数不可改写
  Do: 用真实提交端点验收：请求只能收紧模板上限，越界返回 422 `exceeds_template_limit` 且不写任务不建 Pod；合法请求持久化实际收紧值。安全参数覆盖与回调白名单由 155、156。
  Red: `go test ./internal/api -run '^TestTightenOnly$' -count=1` → `a widened budget must return exceeds_template_limit`
  Min: 共享校验器（22/72 复用同一实现，不另写）。
  Closes: GAP-4 | Dep: 9,69 | Blocks: 34,72,155,156
  Ref: M0 §6；PRD FR-41/FR-42；`src/orchestrator/pod-spec.ts:33-36`
  QA: + 收紧被接受且值等于请求值；- 放宽被接受时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-20-tighten.txt`
  Commit: `feat(api): reject widened and security-overriding requests`
  Recommended task executor category: deep-low。

- [ ] 21. 并发幂等只产生一个尝试
  Do: 同键同内容并发：一条 202、其余 200 且同一 taskId；配额满时零 attempt；释放配额后恰一个初始 attempt 与一个 Pod；同键不同内容一条 409 `idempotency_conflict`。
  Red: `go test ./internal/dispatch -run '^TestConcurrentIdempotentOneTaskAcrossAdmission$' -count=1` → `one submission key must have one task, zero attempts before admission and one after`
  Min: 复用 68 的幂等语义与 12 的准入事务，不新增逻辑。
  Closes: GAP-1 | Dep: 68,12,73 | Blocks: 113
  Ref: M0 §4（幂等矩阵）；PRD FR-43
  QA: + 两个观测点都成立（阻塞期零 attempt、释放后恰一）；- 按返回主键计数会漏检重复提交（记录为反例）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-21-idem.txt`
  Commit: `test(dispatch): one attempt per idempotency key under concurrency`
  Recommended task executor category: deep-low。

- [ ] 22. 模板 v3 校验与版本钉住
  Do: 只接受已校验的 v3 模板（`spec` 结构、`varSchema`、`tools`、`limits`），未通过校验的模板不能绑定；绑定写入 `template_id`、`template_version`、`template_hash` 三列。
  Red: `go test ./internal/api -run '^TestTemplateV3Validation$' -count=1` → `an invalid v3 spec must not be bindable`
  Min: 校验器 + 绑定写入；复用 67 的两条路由。
  Closes: GAP-10 | Dep: 67 | Blocks: 35,100
  Ref: M0 §6（模板 schema）；PRD FR-10
  QA: + 合法 v3 绑定三列齐备；- 缺 `limits` 的模板被拒且无绑定行。Ev `.omo/evidence/omo-orchestration-platform-v1/task-22-template.txt`
  Commit: `feat(api): validate v3 templates and pin bindings`
  Recommended task executor category: deep-low。

- [ ] 23. 取消排队任务：直接终止、零 attempt
  Do: `POST /api/v1/tasks/{taskId}/commands` 带 `type=cancel`：以空期望绑定记录命令，对 `queued` 任务在同一事务内原子转 `cancelled`（释放预留、发 `task_cancelled`），返回带 `commandId` 与状态的回执，审计行带同一 `commandId`；attempt 数前后都为 0。对 `needs_classification` 与 `starting` 返回 409 `state_conflict`，不写终态、不发事件。
  Cancellation contract（本组三个单元共同满足，逐条由各自断言验收）：`queued` 原子转为 `cancelled`（本单元）；`running` 先转为 `cancel_requested`（单元 101）；`cancel_requested` 只有确认停止后才转为 `cancelled`（单元 102）。
  Red: `go test ./internal/api -run '^TestCancelQueuedViaCommand$' -count=1` → `cancelling a queued task must go through the commands route and create no attempt`
  Min: 复用 59 的事务与 60 的仲裁。
  Closes: GAP-4 | Dep: 24,59,73,188 | Blocks: 101
  Ref: M0 §2（`POST /tasks/{taskId}/commands`，`type=cancel`）、§3；PRD FR-29、FR-28。
  QA: + 回执含 `commandId` 与终态、审计行同一 `commandId`、零 attempt，且事件序列恰为 `command_recorded→command_accepted→command_applied→command_completed` 加一条 `task_cancelled`；- 未分类与启动中返回 409 且无命令记录、无终态写入。Ev `.omo/evidence/omo-orchestration-platform-v1/task-23-cancel-queued.txt`
  Commit: `feat(api): cancel a queued task through the command route`
  Recommended task executor category: deep-low。

- [ ] 24. 命令六态与幂等回执
  Do: `POST /api/v1/tasks/{taskId}/commands` 只走签收的五条边（`recorded→accepted`、`accepted→applied`、`applied→completed`、`applied→unknown`、`accepted→rejected`），同 `commandId` 重放返回同一回执；未知任务 404、跨项目 403。命令确认期限由签收列 `updated_at` 加代码常量 `commandConfirmWindow`（默认 60 秒，不写库、不进回执）计算，104 消费同一常量；对已终态任务的取消短路由 178 负责；边的完整性、同名事件与重放回执以外的语义分别由 162、188 负责。
  Red: `go test ./internal/api -run '^TestCommandSixStates$' -count=1` → `a replayed commandId must return the original receipt`
  Min: 复用 57 的 command 边表与 50 的关联约束。
  Closes: GAP-3 | Dep: 57,50 | Blocks: 23,104,188
  Ref: M0 §2（`POST /commands`）、§3（命令五态边：`recorded→accepted`、`accepted→applied`、`applied→completed`、`applied→unknown`、`accepted→rejected`）；PRD FR-29。
  QA: + 同 `commandId` 重放得到逐字段相同的回执；- 重放产生第二条回执或新命令记录时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-24-commands.txt`
  Commit: `feat(api): command lifecycle with idempotent receipts`
  Recommended task executor category: deep-low。

- [ ] 25. 只列出指定任务的产物索引
  Do: 项目成员调用 `GET /api/v1/tasks/{taskId}/artifacts`，取得本任务的产物 ID、类型、字节数与 SHA-256；列表不返回私有对象地址或签名链接。路由归属 25；本组另一个签收入口 `GET /api/v1/artifacts/{artifactId}/download` 的鉴权和签发由单元 107 实现。
  Red: `go test ./internal/api -run '^TestArtifactIndexIsTaskScoped$' -count=1` → `task A index must not contain an artifact from task B in the same project`
  Min: 从任务确定所属项目，校验成员资格后按 taskId 读索引；不用列桶权限。
  Closes: GAP-10 | Dep: 3,9 | Blocks: 105,106,107,115,129
  Ref: M0 §2（两条产物路由）；PRD FR-33
  QA: + 给同项目 A/B 两任务存不同索引，查 A 只得到 A 且摘要与种子数据一致；- 另一项目成员查 A 得 403，不返回产物 ID、对象引用或摘要。Ev `.omo/evidence/omo-orchestration-platform-v1/task-25-artifacts.txt`
  Commit: `feat(api): list artifact metadata by task`
  Recommended task executor category: deep-low。

- [ ] 26. 交付契约：不合并、不推送、终态回调
  Do: 交付只返回补丁与报告，不自动合并、不推送分支；webhook 仅在终态决策提交后触发一次，携带 `taskId`、终态、`terminal_reason`、产物摘要与事件游标。
  Red: `go test ./internal/api -run '^TestDeliveryDoesNotMergeOrPush$' -count=1` → `delivery must not push or merge`
  Min: 复用 95 的交付判定与 60 的仲裁。
  Closes: GAP-5 | Dep: 95,17 | Blocks: 108,109
  Ref: PRD FR-35/FR-42；M0 §3
  QA: + 无推送无合并、终态后一次回调；- 提前回调断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-26-delivery.txt`
  Commit: `feat(api): delivery without merge or push`
  Recommended task executor category: deep-low。

- [ ] 27. M2 回归：门槛 1 创建回执丢失
  Do: 在真实集群风格夹具上注入「创建回执丢失」，断言同一 attempt 名重发恰产生一个 Pod、零二次执行、任务进入正确终态。
  Red: `go test ./internal/gates -run '^TestGate1LostCreateReceipt$' -count=1` → `a lost create receipt must still yield exactly one pod`
  Min: 复用 78 的恢复与 81 的驱动骨架。
  Closes: GAP-3 | Dep: 81,78 | Blocks: 114
  Ref: PRD 15.2 门槛 1
  QA: + 恰一个 Pod、零二次执行；- 两个 Pod 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/gate1.json`
  Commit: `test(gates): gate 1 lost create receipt`
  Recommended task executor category: unspecified-high。

- [ ] 28. 角色矩阵落地
  Do: `GET/POST/DELETE /api/v1/projects/{projectId}/members` 按签收词表 `owner / submitter / reviewer` 执行权限：成员管理（增删改角色）需 `owner`；`submitter` 与 `reviewer` 无成员管理权；越权返回签收码 403 `forbidden` 并写拒绝审计；平台管理员无该项目负责人身份时不能代授。
  Red: `go test ./internal/api -run '^TestMemberRoleMatrix$' -count=1` → `a submitter must not manage project members`
  Min: 授权层 + 三条成员路由（由夹具注入身份）。
  Closes: GAP-9 | Dep: 3,8 | Blocks: 29,115,116,121
  Ref: M0 §2（成员路由，角色词表 owner/submitter/reviewer）；PRD:669、PRD:767；M0 §6（403 `forbidden`）
  QA: + 三个签收角色各自允许/拒绝正确；- `submitter` 或 `reviewer` 成员管理成功断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-28-roles.txt`
  Commit: `feat(api): member role matrix`
  Recommended task executor category: deep-low。

- [ ] 29. 按调用者授权域检索审计记录
  Do: 唯一检索入口 `GET /api/v1/audit`。负责人限自己负责的项目；平台管理员和部署授权的合规只读身份限其授权域，无须成为目标项目成员。普通 `submitter`/`reviewer` 没有审计读取权。项目、任务、操作者、时间、动作过滤和游标分页只能缩小授权域。
  Red: `go test ./internal/api -run '^TestAuditQueryStaysInAuthorizedScope$' -count=1` → `authorized compliance reader without membership must receive only in-scope audit rows`
  Min: 复用 28 的负责人判断和可信部署授权，先确定可读项目集合，再查 59 的只增账本；无身份 401，无读取权或显式请求域外项目 403 `forbidden`。
  Closes: GAP-6 | Dep: 59,3,28 | Blocks: 46,115,117,128,135
  Ref: M0 §1（可信部署身份）、§2（`GET /audit`）；PRD FR-37。
  QA: + 在 A/B 各写一条已知审计：负责人 A 只见 A；无项目成员身份但获准查 B 的管理员或合规身份只见 B；- 普通成员查本项目与负责人查域外项目均 403，响应无记录，拒绝审计可由获准身份检索。Ev `.omo/evidence/omo-orchestration-platform-v1/task-29-audit.txt`
  Commit: `feat(api): query audit within the caller's authorized scope`
  Recommended task executor category: deep-low。

- [ ] 30. 诊断视图：四段耗时
  Do: `GET /api/v1/tasks/{taskId}/diagnostics` 返回排队段、启动段、运行段、外部依赖段四段耗时（未发生的段为 null，不得用 0 代替）、最近失败原因与 Pod 摘要（不含凭证）；只读面，允许项目成员与获准的平台 SRE 读取其授权范围。
  Red: `go test ./internal/api -run '^TestDiagnosticsFourSegments$' -count=1` → `a never-started task must report a null start segment`
  Min: 只读查询；耗时由已提交时间戳相减，缺失段输出 null；`/attempts` 与 `/events` 的分页由 157、158 两行分别实现；获准 SRE 的授权判定取自 M0 §1 的可信部署身份，与 29、150 同源，复用 134 注入的主体。
  Closes: GAP-4 | Dep: 71,92,134 | Blocks: 115,118,119,123,157,158,159
  Ref: M0 §2（`/diagnostics`）；PRD FR-36。
  QA: + 四段名称与签收一致、缺失段为 null；无项目成员身份但获准的平台 SRE 得到 200，授权域外得到 403；- 用 0 代替 null、或普通成员读到其他项目的诊断时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-30-diagnostics.txt`
  Commit: `feat(api): four-segment task diagnostics`
  Recommended task executor category: deep-low。

- [ ] 31. 人工审阅：对已验证成功任务接受或驳回
  Do: `POST /api/v1/tasks/{taskId}/review` 只对 `succeeded` 任务可用（M0 §2：对已验证成功任务接受或驳回），角色限本项目 `reviewer`；`accepted` 无需理由，`rejected` 必填原因；同一任务只能有一条 `accepted`；每次决策写一条 `task_reviews` 并追加 `review_recorded` 事件与审计。
  Red: `go test ./internal/api -run '^TestReviewOnlyOnSucceeded$' -count=1` → `a queued task must not be reviewable`
  Min: 复用 48 的唯一索引与 59 的事务；不引入 `awaiting_review` 状态（PRD 9.1 规则 6：v1.0 不产生该进入路径）。
  Closes: GAP-10 | Dep: 48,95 | Blocks: 38,115,117,120,121,127
  Ref: M0 §2（review 路由：已验证成功任务、本项目审阅者）；PRD:424-425（FR-51 验收）
  QA: + `succeeded` 任务可接受且只计一次，驳回写入必填原因与 `review_recorded`；- 非 `succeeded` 任务可审阅或非 `reviewer` 可审阅断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-31-review.txt`
  Commit: `feat(api): reviewer decision on verified successes`
  Recommended task executor category: deep-low。

- [x] 32. 控制台骨架：Vite + React + TS + 控制面登录 + 类型复用
  What to do: 建 `console/`（`bun create vite` 等价手写），配路由、控制面登录态（登录/刷新/登出；access JWT 仅存内存，refresh token 不落长期明文）、`src/lib/api.ts`（Bearer JWT）、`src/lib/contract.ts` 由任务 1 生成；构建产物由 Go 静态路由托管到 `/`。Must NOT: 引入第二套状态库、在前端复制事件枚举、把数据库连接串、JWT 签名密钥或默认凭证打进包。
  Closes: GAP-7
  Parallelization: Wave 5 | Dep: 1 | Blocks: 33,34,39,44,45,128
  References: PRD 10.1、10.3、11.7。
  Acceptance criteria: `cd console && bun run build` 0 error；`go test ./internal/api/ -run TestStaticHosting -count=1` 通过；构建产物 grep `DATABASE_URL|JWT_SECRET|PRIVATE_KEY` 命中 0。
  QA scenarios: happy - `bun run dev` 打开 `/` 显示登录页；failure - 仅在客户端测试中注入 401 响应，验证清理会话并跳回登录页。带过期 JWT 访问真实受保护接口的浏览器联调归任务 45。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-32-console.png`
  Commit: Y | `feat(console): scaffold vite app with auth and generated contract types`
  Recommended task executor category: unspecified-high。

- [ ] 33. 页面：项目列表与项目概览
  Do: 项目列表（真实 API、空/加载/错误三态、配额与运行中数量）与项目概览（模板版本、成员、最近任务）；无 `PendingPanel` 占位。
  Red: `bun test console/src/pages/projects.test.tsx` → `ProjectsPage must render real project rows from the API`
  Min: 复用 32 的类型与请求层；组件测试注入 mock 客户端。
  Closes: GAP-7 | Dep: 32,8 | Blocks: 35,122,123
  Ref: PRD 10.1；M0 §2
  QA: + 三态与真实字段渲染；- 接口失败时显示错误而非空白。Ev `.omo/evidence/omo-orchestration-platform-v1/task-33-projects.png`
  Commit: `feat(console): project list and overview`
  Recommended task executor category: visual-engineering。

- [ ] 34. 页面：任务提交向导
  Do: 选择项目与模板、填分类与输入、展示实际生效上限（只收紧），提交后跳转任务详情并显示 202 与幂等键；越界在客户端先拦一次、服务端 422 时精确回显字段。
  Red: `bun test console/src/pages/submit-wizard.test.tsx` → `the wizard must show the effective tightened limits`
  Min: 复用 20 的校验器契约与 9 的提交接口。
  Closes: GAP-7 | Dep: 32,9,20 | Blocks: 124
  Ref: PRD 10.2
  QA: + 上限展示与 422 回显正确；- 提交按钮在越界时仍可用断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-34-wizard.png`
  Commit: `feat(console): task submission wizard`
  Recommended task executor category: visual-engineering。

- [ ] 35. 页面：模板详情
  Do: 模板详情页展示 v3 `spec`、`varSchema`、`tools`、`limits` 与已绑定任务数；未通过校验的模板标红并给出字段路径。
  Red: `bun test console/src/pages/template-detail.test.tsx` → `an invalid template must show its field path`
  Min: 复用 22 的校验输出。
  Closes: GAP-7 | Dep: 33,22 | Blocks: 127,129
  Ref: PRD 10.3；M0 §2 归属任务 35 的平台设置读取端点由本组 150 实现，128 消费。
  QA: + 合法/非法模板渲染正确；- 非法模板无提示断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-35-template.png`
  Commit: `feat(console): template detail page`
  Recommended task executor category: visual-engineering。

- [ ] 36. SSE 客户端：续传与游标持久化
  Do: 用 `fetch` 流式读取替代 `EventSource`（浏览器鉴权头），持久化最后游标并在重连时以 `Last-Event-ID` 续传；同一任务只允许一个活动订阅。
  Red: `bun test console/src/lib/sse.test.ts` → `the client must resume from the persisted cursor`
  Min: 复用 7 的语义；解析 SSE 帧含注释行心跳。
  Closes: GAP-2 | Dep: 43,7 | Blocks: 125,131,137
  Ref: PRD 11.4、FR-23；M0 §5
  QA: + 断线重连无重无漏、单一订阅；- 心跳被当作事件断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-36-sse.txt`
  Commit: `feat(console): fetch-based resumable SSE client`
  Recommended task executor category: deep-low。

- [ ] 37. M4 演练：20 个并发任务基线
  Do: 在真实测试集群恢复 44 的候选镜像对并核对运行时 imageID。对两个白名单项目共提交 20 个任务，记录任务 ID、四段耗时、镜像摘要和证据路径。138、139 在这一批任务中注入容量不足与驱逐，140 汇总这次运行，不再提交一批任务。
  Red: `bash scripts/drill-20.sh` → 未实现时 `drill-20: baseline file not produced`
  Min: 脚本 + 基线 JSON；复用 10/92 的时间戳。
  Closes: GAP-4 | Dep: 112,92,109,146 | Blocks: 138,139
  Ref: PRD 15.3；16 章 M4 行；演练必须跑 44/145 验证过的发布镜像对
  QA: + 20 个任务全部收敛且基线可比较，所用镜像为 44 发布、145 验证过的那对；- 超过阈值时脚本非 0 退出。Ev `.omo/evidence/omo-orchestration-platform-v1/drill-20.json`
  Commit: `test(drill): 20-task concurrency baseline`
  Recommended task executor category: unspecified-high。

- [ ] 38. 北极星度量端点
  Do: `GET /api/v1/metrics/north-star` 按接受记录的周窗口，对已验证成功且被人工接受的任务 ID 去重计数；它是任务数，不是成功率或占比。
  Red: `go test ./internal/api -run '^TestNorthStarMetric$' -count=1` → `north star numerator must count accepted successes only`
  Min: 只读聚合查询；复用 31 的接受记录。
  Closes: GAP-8 | Dep: 31,17 | Blocks: 141
  Ref: PRD 15.1；M0 §2（metrics）
  QA: + 同一周两项已接受交付返回 2；- 混入上周接受、本周仅成功未接受和被驳回样本，计数不得增加。Ev `.omo/evidence/omo-orchestration-platform-v1/task-38-northstar.txt`
  Commit: `feat(api): north star metric`
  Recommended task executor category: deep-low。

- [ ] 39. 旧 Bun 控制面退役与迁移说明
  Do: 退役 `src/orchestrator/` 的控制面职责（保留 Worker 侧），把入口指向 Go 控制面；写迁移说明：旧表/旧事件/旧 SSE 与新契约的对照、兼容期与不可迁移项。
  Red: `bun test test/legacy-retirement.test.ts` → `the legacy orchestrator entry must not start the old control plane`
  Min: 只删控制面路径与新增说明，不改 Worker 行为。
  Closes: GAP-8 | Dep: 2,32,147 | Blocks: —
  Ref: PRD 7.4；`src/orchestrator/manager.ts`；退役排在 M4 演练、回滚门与发布判定之后
  QA: + 旧入口不再起控制面、Worker 测试仍绿；- 迁移说明缺不可迁移项断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-39-retire.txt`
  Commit: `refactor: retire the legacy bun control plane`
  Recommended task executor category: unspecified-low。

- [ ] 40. 运维手册：部署与迁移
  Do: 写成可执行的部署与迁移手册（顺序、回滚前置、幂等重跑、失败停点、验证命令），每条命令可直接复制执行并附预期输出。
  Red: `bash scripts/runbook-check.sh deploy` → 未实现时 `runbook-check: deploy section missing executable commands`
  Min: 手册 + 检查脚本（解析命令块并 shellcheck）。
  Closes: GAP-8 | Dep: 2,55 | Blocks: 143,144
  Ref: PRD 14 章；M0 §7
  QA: + 命令全部可执行、预期输出匹配；- 手册含占位符断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-40-runbook.txt`
  Commit: `docs(ops): deployment and migration runbook`
  Recommended task executor category: writing。

- [x] 41. M0：契约签收、路线清单与状态/响应冻结
  What to do: 产出 M0 签收记录（`.omo/plans/m0-signoff.md`）：基础路径 `/api/v1` 的全量路由清单（标注主管任务与 401/403/409 测试；任务 25 下载只能走 `GET /api/v1/artifacts/{artifactId}/download`）、状态机（无 `submitted`；任务 23 按 `queued → cancelled` 与 `running → cancel_requested → cancelled` 分支，运行取消须有停止证据；钉住 `queued→failed(queue_timeout)`、`queued→failed_start(image_pull_failed)`、`starting→failed_start`、`running→failed(execution_timeout)`）、幂等响应矩阵（同键同内容 200、不同内容 409 `idempotency_conflict`、配额满 202、未分类 202）、事件名集合（PRD 12.2）、错误码集合。每项标注 PRD 行号与签收记录。Must NOT: 用实现代码反推契约、签收前写业务代码。
  Closes: GAP-8
  Parallelization: Wave 1 | Dep: — | Blocks: 1
  References: PRD 11.1–11.7、9.1–9.3、12.1–12.2、16 章 M0 行。
  Acceptance criteria: 文件存在且含 7 个小节（6 个 v1.0 节 + 1 个 v1.1 追加节）；`grep -c '^## ' .omo/plans/m0-signoff.md` == 7；每节行号引用可解析；脚本核对两条取消分支和唯一下载路径与任务 23、25 验收一致。错误码小节列出全部签收补充码的 HTTP 状态、代码和响应样本，供任务 1 与 PRD 11.6 求并集；包含 400 `missing_idempotency_key`、401 `unauthenticated`、422 `invalid_initial_owner` 及 422 `invalid_base_commit`。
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
  Platform administrator contract: 依据 PRD 11.2 与 10.3，平台运维在可信控制面配置中提供 `PLATFORM_ADMIN_USER_IDS`，内容是已在该控制面 `users` 表创建的用户 `sub` 标识。仅当任务 43 验证 JWT 的签名、发行者、受众、有效期后，且 `sub` 命中列表，才授予平台管理员；空列表不授权，项目角色、前端属性或用户可写元数据不可提权。首次配置不需要项目或成员记录；用有权限账号登录创建首个项目。运营手册记录首次配置、变更和取消授权方式。
  First project owner contract: 签收 `POST /api/v1/projects` 的必填 `initialOwnerUserId`，由平台管理员指定同环境已存在账号的 `sub`；字段缺失、格式错误或账号不存在统一返回 422 `invalid_initial_owner`。在任务 8 的创建事务中持久化唯一首位负责人及审计，不自动把平台管理员加入项目。任务 28 仅允许已授权负责人经成员接口授予项目角色；任务 43 用控制面自签 JWT 验证空库端到端流程。
  QA scenarios: happy - 7 节齐全且行号全部命中；failure - 删掉一节后脚本断言失败。Evidence `.omo/evidence/omo-orchestration-platform-v1/task-41-m0.md`
  Commit: Y | `docs(plan): freeze M0 contract, route inventory and response matrix`
  Recommended task executor category: deep-low。

- [ ] 42. 共享执行夹具与就绪/身份
  Do: 提供校验过的共享执行夹具（v3 `spec` + `testdata/template-v3.json`）；Worker 内部 `/readyz` 与 `/internal/attempts/{id}/observations` 在 mTLS 身份下可用，匿名/错角色被拒。
  Red: `go test ./internal/api -run '^TestWorkerInboundIdentity$' -count=1` → `an anonymous internal call must be rejected`
  Min: 夹具文件 + 内部路由身份检查。
  Closes: GAP-10 | Dep: 13,79,9 | Blocks: 96,97,98
  Ref: M0 §2（内部路由）、§6（模板 schema）；PRD FR-19
  QA: + 合法身份通过、匿名被拒且无收据；- 夹具与签收 schema 不一致时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-42-fixture.txt`
  Commit: `feat(worker): shared execution fixture and inbound identity`
  Recommended task executor category: deep-high。

- [ ] 43. 控制面身份：用户登记与密码哈希
  Do: `users` 表落地 argon2id 哈希（含盐与参数）、唯一邮箱、`disabled_at`；创建用户与改密都只存哈希；明文永不落库也不进日志。
  Red: `go test ./internal/authz -run '^TestPasswordHashedArgon2id$' -count=1` → `stored password must be an argon2id hash`
  Min: 哈希器 + 用户仓储；参数可配置但必须可验证。
  Closes: GAP-9 | Dep: 3 | Blocks: 36,132
  Ref: M0 §2（认证路由）；PRD FR-1
  QA: + 哈希可验证、明文不出现；- 同密码两次哈希不同（盐随机）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-43-hash.txt`
  Commit: `feat(auth): argon2id password storage`
  Recommended task executor category: deep-low。

- [ ] 44. 双镜像构建与摘要登记
  Do: 构建控制面与 Worker 两个镜像，登记摘要与版本标签，同源代码的镜像摘要可复现；构建失败不产出标签。
  Red: `bash scripts/build-images.sh` → 未实现时 `build-images: controlplane image digest missing`
  Min: Dockerfile × 2 + 脚本；复用 15 的旧镜像摘要。
  Closes: GAP-8 | Dep: 13,32,105,141,148 | Blocks: 145
  Ref: PRD 14 章；7.3
  QA: + 两镜像摘要稳定可复现；- 缺标签时脚本失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-44-images.txt`
  Commit: `build: reproducible control plane and worker images`
  Recommended task executor category: unspecified-low。

- [ ] 45. 前端登录与令牌刷新拦截器
  Do: 浏览器端登录/登出、内存持有 access 令牌、`401` 时用 refresh 换一次并重放原请求（只重放一次，防循环）；刷新失败跳登录并清态。
  Red: `bun test console/src/lib/auth.test.ts` → `a 401 must trigger exactly one refresh and one replay`
  Min: 请求层拦截器；不把 refresh 存 localStorage。
  Closes: GAP-7 | Dep: 133,32 | Blocks: 137
  Ref: PRD 11.1；M0 §2
  QA: + 单次刷新与重放、失败跳转；- 循环刷新断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-45-authflow.txt`
  Commit: `feat(console): login and single-shot token refresh`
  Recommended task executor category: visual-engineering。

- [ ] 46. 保留期清理作业
  Do: 按保留期清理事件与产物：以 `retention_reset` 前移水位、保留终态任务与审计、删除对象存储内容；清理幂等、可续跑、不破坏回放语义。
  Red: `go test ./internal/events -run '^TestRetentionCleanupAdvancesWatermark$' -count=1` → `cleanup must advance the watermark with one retention_reset`
  Min: 复用 64 的水位语义；作业带租约防并发。
  Closes: GAP-6 | Dep: 64,29 | Blocks: 148
  Ref: PRD 13.3、FR-24
  QA: + 水位前移、终态与审计保留；- 重复清理产生第二个 reset 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-46-retention.txt`
  Commit: `feat(events): retention cleanup with watermark`
  Recommended task executor category: deep-low。

- [ ] 47. 模板绑定 CHECK 改为签收真值表
  Do: 把单向 `tasks_template_binding_check` 改成真值表：`needs_classification` 与分类超时的 `rejected` 允许三字段全空；其余状态必须 `template_id`、`template_version`、`template_hash` 同时非空，且禁止 SQL NULL 逃逸。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestTemplateBindingTruthTable$' -count=1` → `unbound queued row must be rejected`
  Min: 两份 DDL 的 CHECK 表达式改写；`internal/testdb/columns_test.go:158-177` 现把错误单向约束钉成期望值，改为签收真值表。
  Closes: GAP-1 | Dep: 3 | Blocks: 9,51,72,100
  Ref: M0 §3（状态、时钟与终态仲裁）；PRD:721-742
  QA: + 未绑定的 `queued` 行被拒、两个签收允许的空绑定用例通过；- 去掉 CHECK 后断言测试变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-47-binding.txt`
  Commit: `fix(db): enforce the signed template-binding truth table`
  Recommended task executor category: deep-high — 一条约束加一张表测试，按协议改用 deep-high 通道。

- [ ] 48. 单把未释放仓库锁 + 每任务一次接受
  Do: `repo_locks` 加部分唯一索引 `UNIQUE (project_id, repo_url) WHERE released_at IS NULL`，同一仓库两条未释放锁被拒、释放后可再获取。审阅唯一键由 160。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestSingleUnreleasedRepoLock$' -count=1` → `two unreleased locks on one repo must be rejected`
  Min: 两份 DDL 加部分唯一索引。
  Closes: GAP-1 | Dep: 3 | Blocks: 31,51,73,120,160
  Ref: M0 §3；PRD:721-742；`db/migrations/0001_init.sql:162-169,223-232`
  QA: + 第二个未释放锁被拒、释放后可再获取；- 删除索引后断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-48-unique.txt`
  Commit: `fix(db): single unreleased repo lock and single accepted review`
  Recommended task executor category: deep-high — 两条索引，按协议改用 deep-high 通道。

- [ ] 49. `projects`/`project_repos` 已签收状态列
  Do: `projects` 加 `version bigint NOT NULL DEFAULT 0`、`allowed_resource_profiles jsonb`、`status`；`project_repos` 加 `allowed boolean NOT NULL DEFAULT true`。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestProjectVersionAndRepoAllowlist$' -count=1` → `projects.version missing`
  Min: 两份 DDL；期望列集补 4 列。
  Closes: GAP-1 | Dep: 3 | Blocks: 8,51,65,66,67
  Ref: M0 §2（路由、权限与可观察副作用）；PRD:721-742
  QA: + 列存在且默认值正确；- 去掉 `allowed` 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-49-project-cols.txt`
  Commit: `feat(db): project version, resource profiles and repo allowlist`
  Recommended task executor category: deep-high。

- [ ] 50. 命令与事件的 attempt 关联约束
  Do: `commands.attempt_id` 与 `task_events.attempt_id` 在有 attempt 时必须非空，且必须指向同一任务的 attempt（CHECK + 触发器），两份方言同步。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestCommandEventAttemptAssociation$' -count=1` → `cross-task attempt must be rejected`
  Min: DDL 约束与触发器；夹具用例。
  Closes: GAP-1 | Dep: 3 | Blocks: 24,51
  Ref: M0 §5（事件信封）；PRD 12.1
  QA: + 同 attempt 写入通过、跨任务 attempt 被拒；- 去掉约束后断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-50-assoc.txt`
  Commit: `feat(db): bind commands and events to the owning attempt`
  Recommended task executor category: deep-high。

- [ ] 51. 迁移独立裁决与真实 15 表平价
  Do: 逐条对照 M0 §3/§4 与 PRD 13.1/13.2 出裁决表（列、约束、负向写入各一行），并让平价比较器跑真实 15 表；不写新行为代码。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestParityRealTables$' -count=1` → 新列未同步时 `column set differs for tasks`
  Min: 只补裁决表与平价用例；任何 FAIL 行开新单元，不在此处顺手改。
  Closes: GAP-1 | Dep: 3,47,48,49,50 | Blocks: 55,82
  Ref: M0 §3 §4；PRD:721-742；`controlplane/internal/testdb/parity/parity.go:24-102`
  QA: + 裁决表每行 PASS 且命令可复跑；- 临时改一列类型断言平价变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-51-verdict.md`
  Commit: `test(db): independent migration verdict over the signed column set`
  Recommended task executor category: deep-high — 需要读契约与实现两端并给裁决。

- [ ] 52. Postgres 容器生命周期与连通性
  Do: `scripts/db-test.sh` 与 `internal/testdb` 接受 `postgres://`；容器起停脚本固定镜像与端口；配置了但连不上必须显式失败，绝不回退 SQLite。
  Red: `bash scripts/db-test.sh`（未设 `POSTGRES_URL`）→ 退出 2 且打印 `db-test: postgres path not configured`
  Min: `internal/testdb/testdb.go:63-85` 的 Postgres 分支 + 容器脚本。
  Closes: GAP-1 | Dep: 4 | Blocks: 53,54
  Ref: M0 §7（v1.1：生产 Postgres）；`controlplane/cmd/controld/db.go:39-74`
  QA: + 未配置时退出 2 并给出该提示；容器起后 `go test ./internal/testdb -run '^TestPostgresPing$'` 绿；- 未配置却静默回退 SQLite、或端口被占用/镜像缺失时退出 0 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-52-pg.txt`
  Commit: `feat(testdb): postgres container lifecycle`
  Recommended task executor category: unspecified-low。

- [ ] 53. 每个测试独立 Postgres schema
  Do: 每个测试建独立 `t_<random>` schema 并在结束时 drop；失败时保留 schema 名并打印。
  Red: `go test ./internal/testdb -run '^TestPostgresPerTestSchema$' -count=1` → `two tests must not share a schema`
  Min: `internal/testdb` 的 per-test fixture 加 PG 分支。
  Closes: GAP-1 | Dep: 52 | Blocks: 54,55
  Ref: M0 §7；`controlplane/internal/testdb/testdb.go:225-241`
  QA: + 并行两测试各得独立 schema；- 复用同一 schema 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-53-schema.txt`
  Commit: `feat(testdb): per-test postgres schema`
  Recommended task executor category: unspecified-low。

- [ ] 54. 实时 Postgres schema 读取器接入比较器
  Do: 扩展 `internal/testdb/parity` 从 live PG 读表/列/PK/FK/CHECK；对合成 schema 注入一处变异必须红。
  Red: `go test ./internal/testdb/parity -run '^TestLivePostgresReader$' -count=1` → `live postgres reader must report a dropped column`
  Min: 新增 `parity/load_postgres.go`，复用现有 `Table` 模型。
  Closes: GAP-1 | Dep: 52,53 | Blocks: 55
  Ref: `controlplane/internal/testdb/parity/parity.go:24-102`、`load_sqlite.go:14-179`
  QA: + 真实 PG 读取与合成变异均正确；- 未连接 PG 时返回明确错误而非空表。Ev `.omo/evidence/omo-orchestration-platform-v1/task-54-reader.txt`
  Commit: `feat(parity): read live postgres schema`
  Recommended task executor category: unspecified-low。

- [ ] 55. 真实 15 表跨方言平价与控制面写权限
  Do: 用 PG 与 SQLite 逐列比较全部 15 表的结构，任何差异输出表名与列名。控制面写权限由 161。
  Red: `go test ./internal/testdb -run '^TestParityPostgres15$' -count=1` → `postgres and sqlite column sets differ`
  Min: 复用 54 的读取器 + 一个角色授权脚本。
  Closes: GAP-1 | Dep: 51,53,54 | Blocks: 40,114,161
  Ref: M0 §7；PRD 13.1；`controlplane/internal/testdb/parity/parity.go`
  QA: + 15 表全等；- 改一列类型后断言报出表名与列名。Ev `.omo/evidence/omo-orchestration-platform-v1/task-55-parity.txt`
  Commit: `test(db): real cross-dialect parity and write boundary`
  Recommended task executor category: unspecified-high。

- [ ] 56. 任务迁移边表与触发者/证据
  Do: `internal/store` 任务边表（PRD 9.1 全边）；非法边返回 `ErrIllegalTransition`；每次迁移必须带 actor 与独立 trigger evidence。
  Red: `go test ./internal/store -run '^TestTaskEdgesMatchSignedTable$' -count=1` → `queued→succeeded must be rejected`
  Min: 由 M0 §3 生成边表；`transition(...)` 校验 from/版本。
  Closes: GAP-1 | Dep: 5 | Blocks: 57,59
  Ref: M0 §3；PRD 9.1
  QA: + 合法边全部通过；- 注入一条未签收边断言被拒且无副作用。Ev `.omo/evidence/omo-orchestration-platform-v1/task-56-edges.txt`
  Commit: `feat(store): signed task transition table`
  Recommended task executor category: deep-low。

- [ ] 57. attempt 与 command 边表
  Do: attempt 边表（PRD 9.2，含 `launching→launch_failed`）逐条接受合法边、拒绝非法边。command 六态边由 162。
  Red: `go test ./internal/store -run '^TestAttemptEdges$' -count=1` → `bound→running must be rejected`
  Min: 复用 56 的机制，两张表。
  Closes: GAP-3 | Dep: 56 | Blocks: 24,58,89,104,162
  Ref: M0 §3；PRD 9.2、9.3
  QA: + 合法边逐条通过；- 注入一条非法 attempt 边时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-57-ee.txt`
  Commit: `feat(store): attempt and command transition tables`
  Recommended task executor category: deep-low。

- [ ] 58. fence 单调递增与陈旧拒绝
  Do: 同一任务下新 attempt 的 fence 必须大于上一条；写入前校验 `(attemptId, fence)` 与当前绑定一致；保留 `UNIQUE(task_id, fence)`。
  Red: `go test ./internal/store -run '^TestFencePreviousValueCannotWriteCurrentAttempt$' -count=1` → `the previous fence must not authorize a write to the current attempt`
  Min: 分配在任务行锁下串行；写入前置比较。
  Closes: GAP-3 | Dep: 57 | Blocks: 12,83,88
  Ref: M0 §3；`db/migrations/0001_init.sql:133-154`
  QA: + 陈旧 fence 被拒且目标行不变；- 去掉 fence 比较断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-58-fence.txt`
  Commit: `feat(store): monotonic fence and stale rejection`
  Recommended task executor category: deep-low。

- [ ] 59. 状态 + 事件 + 审计同事务回滚
  Do: 迁移事务内更新 version/status、用共享 `Append` 写映射事件（`payload.transition`）、写 `audit_log` 引用返回的游标；审计写入失败必须整体回滚。
  Red: `go test ./internal/store -run '^TestTransitionEvidenceAuditFailureRollsBack$' -count=1` → `a failed matching transition audit must roll back state, version, cursor and event`
  Min: 审计探针只在看到期望 actor/attempt/evidence/version/cursor 时抛 `audit_probe`。
  Closes: GAP-6 | Dep: 5,56 | Blocks: 23,29,60,116,117
  Ref: M0 §3；PRD 8.9；`db/migrations/0001_init.sql:235-247`
  QA: + 正常迁移三者同时提交；- 审计失败后状态/版本/游标/事件/审计均为 0 增量。Ev `.omo/evidence/omo-orchestration-platform-v1/task-59-atomic.txt`
  Commit: `feat(store): atomic transition, event and audit`
  Recommended task executor category: ultrabrain — 事务边界最容易写错。

- [ ] 60. 终态仲裁与迟到证据只记审计
  Do: 锁内重读任务；已终态禁止再迁移、禁新终态事件、禁 webhook 决策；迟到 refs 差异只写一条去重 `delivery_contract_violated` 审计；`willRetry` 与续跑不是停止证据。
  Red: `go test ./internal/store -run '^TestTerminalImmutableLateRefsAuditOnly$' -count=1` → `late ref evidence must add one violation audit without replacing the committed terminal result`
  Min: 仲裁函数在 `transition` 前执行；复用 59 的事务。
  Closes: GAP-5 | Dep: 59 | Blocks: 17,95
  Ref: M0 §3（终态仲裁）；PRD 8.6、FR-21
  QA: + 迟到证据只加一条审计、终态与版本不变；- 允许第二次终态时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-60-terminal-arb.txt`
  Commit: `feat(store): terminal arbitration with late-evidence audit`
  Recommended task executor category: ultrabrain — 竞态与证据语义交织。

- [ ] 61. 有序回放与排他游标
  Do: `Replay(taskId, after, limit)` 严格升序、排他于 `after`；两页边界与 `limit` 校验。
  Red: `go test ./internal/events -run '^TestReplayOrderedExclusive$' -count=1` → `replay must start strictly after the supplied cursor`
  Min: 一条 SQL 查询 + 参数校验。
  Closes: GAP-2 | Dep: 6 | Blocks: 7,64
  Ref: M0 §5；PRD 11.4
  QA: + 两页拼接无重无漏；- `after` 改为包含式断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-61-replay.txt`
  Commit: `feat(events): ordered exclusive replay`
  Recommended task executor category: deep-low。

- [ ] 62. 提交后唤醒、回滚不唤醒
  Do: 只有提交成功后才发唤醒；回滚不留事件也不唤醒；提交后、通知前崩溃，重连仍能回放。
  Red: `go test ./internal/events -run '^TestNotifyAfterCommitOnly$' -count=1` → `rollback must not notify`
  Min: `Append` 保持不通知；调用方在 commit 后调用 `Notify(taskId)`。
  Closes: GAP-2 | Dep: 6 | Blocks: 7,84
  Ref: M0 §5
  QA: + 回滚无唤醒、提交有唤醒；- 崩溃后重连仍取到事件。Ev `.omo/evidence/omo-orchestration-platform-v1/task-62-notify.txt`
  Commit: `feat(events): notify only after commit`
  Recommended task executor category: deep-low。

- [ ] 63. 丢失唤醒的有界补齐
  Do: 唯一唤醒丢失时按库补齐（可配置有界间隔）；不得依赖通知携带事件。
  Red: `go test ./internal/sse -run '^TestLostWakeupCatchUp$' -count=1` → `a lost wakeup must still deliver the committed row`
  Min: 发送循环等待超时后重读库。
  Closes: GAP-2 | Dep: 7 | Blocks: 110,113
  Ref: M0 §5
  QA: + 丢弃唤醒后仍收到事件；- 关闭补齐后断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-63-catchup.txt`
  Commit: `feat(sse): bounded catch-up when a wakeup is lost`
  Recommended task executor category: deep-low。

- [ ] 64. `source_gap` 与 `retention_reset` 回放
  Do: 回放 `source_gap`（边界可空）；客户端游标低于水位时先送 `retention_reset` 再补保留的语义事件由 163。
  Red: `go test ./internal/sse -run '^TestGapReplay$' -count=1` → `a client beyond the retained range must receive source_gap`
  Min: 在回放路径读取任务水位与保留事件。
  Closes: GAP-2 | Dep: 7,61 | Blocks: 46,111,125,131,148,163
  Ref: M0 §5（恢复）；PRD 11.4
  QA: + 断点以 `source_gap` 形式送达且边界可空；- 直接跳过断点时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-64-gap.txt`
  Commit: `feat(sse): replay gaps and retention resets`
  Recommended task executor category: deep-low。

- [ ] 65. 原子创建项目与首位负责人
  Do: `POST /api/v1/projects` 在同一事务写项目、`project_members` 首位负责人与审计；`initialOwnerUserId` 未知返回 422 `invalid_initial_owner` 且不落任何行。配额上限由 164。
  Red: `go test ./internal/api -run '^TestProjectCreateAtomic$' -count=1` → `unknown initialOwnerUserId must write no rows`
  Min: 单事务插入项目 + owner + audit；`UNIQUE`/计数检查在事务内。
  Closes: GAP-1 | Dep: 8,49 | Blocks: 66,69,73,164
  Ref: M0 §2、§6（`invalid_initial_owner` 422）；PRD 8.1、FR-1
  QA: + 干净库创建首个项目同时得到 owner 与审计；- 未知 `initialOwnerUserId` 返回 422 且项目/成员/审计计数不变。Ev `.omo/evidence/omo-orchestration-platform-v1/task-65-create.txt`
  Commit: `feat(api): atomic project creation with first owner`
  Recommended task executor category: deep-low。

- [ ] 66. `PATCH /projects/{projectId}` 版本守卫
  Do: 负责人携带 `If-Match` 更新；版本不匹配返回 409 `version_conflict`，成功则 `projects.version` 加一。
  Red: `go test ./internal/api -run '^TestProjectPatchIfMatch$' -count=1` → `stale If-Match must return version_conflict`
  Min: 单条更新 `WHERE id=$1 AND version=$2`。
  Closes: GAP-1 | Dep: 8,49,65 | Blocks: 10
  Ref: M0 §2（409 验收列）；PRD 8.1
  QA: + 正确版本更新成功且 version+1；- 陈旧版本返回 409 且无写入。Ev `.omo/evidence/omo-orchestration-platform-v1/task-66-patch.txt`
  Commit: `feat(api): versioned project patch`
  Recommended task executor category: deep-low。

- [ ] 67. 凭证只写与模板映射
  Do: `PUT /api/v1/projects/{projectId}/credentials` 只写不读：`GET` 返回 405，`PUT` 响应体只含 `updatedAt` 且不回显密文。模板映射由 165。
  Red: `go test ./internal/api -run '^TestCredentialsWriteOnly$' -count=1` → `GET credentials must return 405`
  Min: 两条路由；凭证走加密列，响应体只含 `updatedAt`。
  Closes: GAP-9 | Dep: 8,49 | Blocks: 22,165
  Ref: M0 §2（`GET` 405 验收）；PRD 8.1、FR-10
  QA: + 写入后 `GET` 405、响应无密文；- 响应体出现密文时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-67-creds.txt`
  Commit: `feat(api): write-only credentials and template mapping`
  Recommended task executor category: deep-low。

- [ ] 68. 幂等键语义：重放、冲突、缺失
  Do: 同键同内容返回 200 并带 `Idempotent-Replay: true` 与同一任务；重放比较原始指纹，不重新解析默认值。冲突与缺键由 166、167。
  Red: `go test ./internal/api -run '^TestIdempotentReplay$' -count=1` → `a replayed key with the same fingerprint must return 200`
  Min: 依赖 `UNIQUE(project_id, idempotency_key)` 与指纹比较。
  Closes: GAP-1 | Dep: 9 | Blocks: 21,113,166,167
  Ref: M0 §4 幂等响应矩阵、§6（400 补充码）；PRD FR-43
  QA: + 重放返回同一任务且带重放标记；- 重放新建第二个任务时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-68-idem.txt`
  Commit: `feat(api): idempotency replay, conflict and missing key`
  Recommended task executor category: deep-low。

- [ ] 69. 项目白名单与基线解析
  Do: 项目 `status`/白名单不允许时返回 403 `project_not_allowed` 并写拒绝审计、不创建任务。基线提交解析由 168。
  Red: `go test ./internal/api -run '^TestProjectNotAllowed403$' -count=1` → `a disallowed project must write a rejection audit and no task`
  Min: 复用 9 的事务前置检查；基线解析在提交事务内完成。
  Closes: GAP-1 | Dep: 9,65 | Blocks: 20,168
  Ref: M0 §2（403 `project_not_allowed`）、§6（422 `invalid_base_commit`）
  QA: + 403 且恰一条拒绝审计、零任务；- 白名单外仍创建任务时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-69-allow.txt`
  Commit: `feat(api): project allowlist and baseline resolution`
  Recommended task executor category: deep-low。

- [ ] 70. 队列位置：同原因 FIFO 与解除后置空
  Do: `queuePosition` 按同项目同原因内的入列顺序计算；原因解除或任务进入 `starting` 后必须为 null；不同项目互不影响。
  Red: `go test ./internal/api -run '^TestQueuePositionFIFO$' -count=1` → `queuePosition must be null once unblocked`
  Min: 只读查询，按 `queued_at` 与原因分组计数；不持久化位置。
  Closes: GAP-4 | Dep: 10 | Blocks: 109,114
  Ref: M0 §2（详情响应）；PRD 8.1、FR-4
  QA: + 同原因三条任务位置 1/2/3、解除后全部 null；- 跨项目相互影响断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-70-queue.txt`
  Commit: `feat(api): FIFO queue position`
  Recommended task executor category: deep-low。

- [ ] 71. 任务列表与任务详情
  Do: `GET /api/v1/projects/{projectId}/tasks` 支持状态/分类/时间筛选与分页，越界页码 422。任务详情字段由 169。
  Red: `go test ./internal/api -run '^TestTaskListFilters$' -count=1` → `an out-of-range page must be rejected`
  Min: 只读查询 + 授权；截止时间字段缺失时输出 null 而非零值。
  Closes: GAP-4 | Dep: 9 | Blocks: 10,30,122,124,169
  Ref: M0 §2（两条 GET）；PRD 8.1、FR-4
  QA: + 筛选与分页边界正确、总数与种子数据一致；- 越界页码返回 200 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-71-reads.txt`
  Commit: `feat(api): task list and detail`
  Recommended task executor category: deep-low。

- [ ] 72. 补分类 PATCH：版本化绑定与重新校验
  Do: `PATCH /api/v1/tasks/{taskId}` 在版本守卫下把 `needs_classification` 任务绑定模板、写入 `execution_input` 分类、设 `queued_deadline`；用 20 的同一校验器对新模板重校验，超限返回 422 `exceeds_template_limit` 且任务保持未分类、无模板、无截止时间。
  Red: `go test ./internal/api -run '^TestClassificationPatch$' -count=1` → `over-limit classification must stay needs_classification`
  Min: 单事务：校验 → 绑定 → 转换到 `queued` → 事件。
  Closes: GAP-1 | Dep: 9,20,47 | Blocks: 11,187
  Ref: M0 §3（分类超时例外）、§4；PRD FR-7
  QA: + 202 后补分类进入 `queued` 并返回钉住版本；- 超限补分类保持未分类且零 attempt。Ev `.omo/evidence/omo-orchestration-platform-v1/task-72-classify.txt`
  Commit: `feat(api): versioned classification patch`
  Recommended task executor category: deep-low。

- [ ] 73. 原因变化才发事件 + 配额留位
  Do: 队列原因只在变化时追加一次 `task_queued`，原因不变不追加第二条。预留扣减的一次性由 186 断言。
  Red: `go test ./internal/admission -run '^TestQueueReasonChangeOnly$' -count=1` → `an unchanged queue reason must not append a second task_queued`
  Min: 复用 5 的 Append；预留写入同一事务。
  Closes: GAP-4 | Dep: 10,48,65 | Blocks: 12,21,23,74,90,186
  Ref: M0 §3、§5；PRD FR-4、FR-18
  QA: + 原因不变只一条事件；- 原因不变仍追加事件时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-73-reason.txt`
  Commit: `feat(admission): reason-change events and single reservation`
  Recommended task executor category: deep-low。

- [ ] 74. 超时准入保留占用直至停止证明
  Do: 已超时但未经停止证明的 attempt 继续占用配额与写锁；只有在证实原 UID 已停止（UID 消失或同一 attempt 的停止证据）后才释放。仅收到删除回执或清理失败都不算停止，不得释放。
  Red: `go test ./internal/admission -run '^TestTimeoutKeepsLeaseUntilStopProof$' -count=1` → `a timed-out attempt must keep its lease until stop proof`
  Min: 释放路径要求 stop evidence；复用 12/16 的认领逻辑。
  Closes: GAP-4 | Dep: 10,73 | Blocks: 75,102
  Ref: M0 §3（超时与清理）；PRD 8.7
  QA: + 超时后仍有占用、证实原 UID 停止后才释放；- 仅凭删除回执或清理失败就释放时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-74-lease.txt`
  Commit: `feat(admission): hold leases until stop proof`
  Recommended task executor category: deep-low。

- [ ] 75. 无 attempt 的排队超时跨重启
  Do: `queued_deadline` 到期且零 attempt 时在独立进程重启后仍收敛为 `failed`/`queue_timeout` 并发一次 `task_failed`；扫描按任务表而非 attempt 表。
  Red: `go test ./internal/admission -run '^TestQueueExpiryAfterRestartWithoutAttempt$' -count=1` → `restart must expire the original queue deadline with zero attempts and one task_failed`
  Min: 子进程测试打开父进程的同一 SQLite 文件；启动扫描。
  Closes: GAP-4 | Dep: 11,74 | Blocks: 76,94,112,119
  Ref: M0 §3（队列截止）；PRD FR-4、8.7
  QA: + 重启后仍到期且 attempt 数前后为 0/0；- 改原因不应延长截止时间。Ev `.omo/evidence/omo-orchestration-platform-v1/task-75-queue-expire.txt`
  Commit: `feat(admission): queue expiry survives restart`
  Recommended task executor category: deep-low。

- [ ] 76. 启动/运行超时保留 attempt 与清理
  Do: 启动截止到点后任务落 `failed_start`（`start_timeout`），`bound` attempt 保留到 `bound→abandoned` 才收敛，不立即释放租约。运行超时由 170。
  Red: `go test ./internal/admission -run '^TestStartTimeoutKeepsBound$' -count=1` → `start timeout must keep the bound attempt until stop proof`
  Min: 复用 74 的租约规则与 57 的边表。
  Closes: GAP-4 | Dep: 75 | Blocks: 92,119,170
  Ref: M0 §3；PRD FR-15
  QA: + 超时后 attempt 仍在、停止后收敛；- 超时立即清 attempt 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-76-timeouts.txt`
  Commit: `feat(admission): start and run timeouts keep their attempts`
  Recommended task executor category: deep-low。

- [ ] 77. 发送与撤销串行化
  Do: 取消在 `createSentAt` 之后、实际发送之前提交时，发送路径必须在同一任务行锁下重查状态/版本/当前 attempt/fence 与撤销位，撤销已提交则零创建请求；`createSentAt` 只表示「可能已发送」。
  Red: `go test ./internal/api -run '^TestCancelQueuedAfterCreateMarkerBeforeSend$' -count=1` → `cancellation committed before transport send must leave create requests at zero`
  Min: 锁内重查 + 记录发送屏障；不使用 `AlreadyExists` 作为所有权证明。
  Closes: GAP-3 | Dep: 12 | Blocks: 78
  Ref: M0 §3（`launching→launch_failed` 原因 `dispatch_cancelled`）；PRD FR-28
  QA: + 撤销先提交 → 零创建；- 先发送后撤销 → 一个可认领 Pod 被清理。Ev `.omo/evidence/omo-orchestration-platform-v1/task-77-send.txt`
  Commit: `feat(dispatch): serialize send against revocation`
  Recommended task executor category: deep-high — 竞态窗口。

- [ ] 78. 同名重发认领与迟到清理
  Do: 崩溃恢复时以确定名重发一次，`AlreadyExists` 仅在与本 attempt 标签/UID 匹配且仍可派发时认领；不得产生第二个 Pod。迟到清理由 171。
  Red: `go test ./internal/dispatch -run '^TestSameNameRecovery$' -count=1` → `crash recovery must leave exactly one pod for the attempt`
  Min: 恢复路径读 `launch_intent`；清理以 UID 为前置。
  Closes: GAP-3 | Dep: 12,77 | Blocks: 27,81,93,171,191
  Ref: M0 §3；PRD FR-16/FR-21
  QA: + 恰一个 Pod、零次执行；- 重发产生第二个 Pod 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-78-recover.txt`
  Commit: `feat(dispatch): same-name recovery and late create cleanup`
  Recommended task executor category: deep-low。

- [ ] 79. 出向白名单与真实隔离夹具
  Do: NetworkPolicy 只允许 DNS、仓库、对象存储、控制面与模型代理；用真实集群夹具证明白名单目标可达、非白名单目标被拒。
  Red: `go test ./internal/dispatch -run '^TestEgressPolicy$' -count=1` → `an unlisted egress target must be denied`
  Min: 策略清单 + 夹具脚本；夹具不在本单元跑真实集群时先以 golden 断言。
  Closes: GAP-3 | Dep: 13 | Blocks: 42,81
  Ref: PRD FR-19、15.2 门槛 5
  QA: + 策略与 golden 一致；- 放开任意出向断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-79-egress.txt`
  Commit: `feat(dispatch): egress allowlist policy`
  Recommended task executor category: unspecified-low。

- [ ] 80. 优雅停机：停止收单、排空、关闭订阅
  Do: `SIGTERM` 后停止接受新提交、排空进行中的事务、关闭 SSE 订阅并以 0 退出；未完成任务保留持久化输入。
  Red: `go test ./cmd/controld -run '^TestShutdownDrains$' -count=1` → `shutdown must stop accepting new submissions`
  Min: 复用 2 的 shutdown 骨架，加排空钩子。
  Closes: GAP-1 | Dep: 14,7 | Blocks: 81,145
  Ref: PRD 11.4
  QA: + 停机期间无半提交、订阅收到 EOF；- 停机丢事件断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-80-shutdown.txt`
  Commit: `feat(controlplane): graceful drain on shutdown`
  Recommended task executor category: deep-low。

- [ ] 81. M1 门槛 1/2/5 场景夹具
  Do: 在 `controlplane/internal/gates` 写门槛 1 的真实场景驱动：创建回执丢失后同名重发恰一个 Pod；驱动可单独运行并留证据。门槛 2、5 由 172、173。
  Red: `go test ./internal/gates -run '^TestGate1$' -count=1` → `gate driver TestGate1 not implemented`
  Min: 复用 78/7/79 的实现，不新增产品行为。
  Closes: GAP-3, GAP-5 | Dep: 14,78,79,80 | Blocks: 27,82,110,172,173
  Ref: PRD 15.2 门槛 1/2/5；M0 §2
  QA: + 驱动单独可跑并产出证据；- 破坏同名单恢复后驱动变红。Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): M1 gate scenario drivers`
  Recommended task executor category: unspecified-high — 真实夹具驱动。

- [ ] 82. M1 判定与证据
  Do: 单条命令跑 1/2/5，输出 `gates-m1.json`（每项 `name/ok/evidence`），并要求 51 的迁移裁决为 PASS；任一失败阻止后续波。
  Red: `go test ./internal/gates -run '^TestM1Exit$' -count=1` → 未实现时 `gates-m1.json not produced`
  Min: 聚合器 + 证据写入。
  Closes: GAP-3 | Dep: 81,51 | Blocks: —
  Ref: PRD 16 章 M1 行
  QA: + 三项全过并留证据；- 破坏一项后判定失败并指出任务号。Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): M1 exit verdict`
  Recommended task executor category: unspecified-high。

- [ ] 83. 观测接收器：认证、去重与落库前脱敏
  Do: Worker 观测入口在 mTLS 身份校验后，用 `deliveryId` 去重、落盘 `receipt` 与脱敏事件（同一事务，ACK 即代表两者都已提交），并拒绝跨 attempt 身份。
  Red: `go test ./internal/api -run '^TestObservationReceiptAndSanitize$' -count=1` → `an ACK must imply both receipt and sanitized event are committed`
  Min: 接收器只允许白名单元数据与脱敏摘要；沿用 19 的规则。
  Closes: GAP-6 | Dep: 15,5,58 | Blocks: 17,19,84,85,86,113,146
  Ref: M0 §5；PRD 12.3、FR-26
  QA: + 重投同一 `deliveryId` 只一条收据一条事件；- 跨 attempt 身份被拒且无写入。Ev `.omo/evidence/omo-orchestration-platform-v1/task-83-receipt.txt`
  Commit: `feat(api): authenticated observation receipt with sanitized event`
  Recommended task executor category: deep-high — 跨进程契约。

- [ ] 84. 有界投递队列、重试与背压
  Do: Worker 侧有界待确认队列：未确认保留、重投、背压与永久拒绝（4xx 明确不可重试）各自可控；Go 停机期间保留不丢。
  Red: `go test ./internal/api -run '^TestObservationRetryAndBackpressure$' -count=1` → `an unacknowledged observation must be retained`
  Min: 队列与退避；`deliveryId` 稳定。
  Closes: GAP-2 | Dep: 83,62 | Blocks: 86,113
  Ref: M0 §5（恢复）；PRD FR-26
  QA: + 停机期间观测留在 Worker 并在重启后恰好一次入库；- 队列无界或丢观测断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-84-outbox.txt`
  Commit: `feat(worker): bounded outbox with retry and backpressure`
  Recommended task executor category: deep-low。

- [ ] 85. 订阅号与源序号、`source_gap` 边界
  Do: 观测携带 `subscriptionId` 与 `sourceSeq`，不同订阅可复用同一源序号而各自分配独立事件游标。断点边界由 174。
  Red: `go test ./internal/api -run '^TestSubscriptionSeqReuse$' -count=1` → `a reused sourceSeq on a new subscription must not collide`
  Min: 以 `(subscriptionId, sourceSeq)` 唯一 + 事件游标分配。
  Closes: GAP-2 | Dep: 83 | Blocks: 113,174
  Ref: M0 §5
  QA: + 复用源序号各得独立游标；- 以源序号全局去重时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-85-gap.txt`
  Commit: `feat(api): subscription-scoped sequence and gap bounds`
  Recommended task executor category: deep-low。

- [ ] 86. RPC 令牌自检与真实 Senpi 回归
  Do: Worker 启动自检 `SENPI_RPC_REQUIRE_TOKEN=1`，缺失即拒绝启动；用真实 Senpi 会话跑通 Worker→Go→SSE 一条观测，断言 Go 不因 `agent_end` 直接判成功。
  Red: `bun test test/senpi-observation.test.ts` → 未设令牌时 `worker must refuse to start without RPC token`
  Min: 复用 15 的镜像与 83 的接收器。
  Closes: GAP-5 | Dep: 83,84,15 | Blocks: 93
  Ref: M0 §2（凭证边界）；PRD FR-19、FR-20
  QA: + 真实观测经 SSE 到达且终态由 Go 决定；- 缺令牌启动成功断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-86-token.txt`
  Commit: `feat(worker): enforce RPC token and prove real observation path`
  Recommended task executor category: deep-high。

- [ ] 87. 从持久化输入重派（跨重启）
  Do: 重启后按持久化 `execution_input` 重建派发请求并派发，不依赖内存；同一任务只产生一个初始 attempt。
  Red: `go test ./internal/dispatch -run '^TestRedispatchFromStorage$' -count=1` → `an accepted task must be redispatchable from storage alone`
  Min: 复用 12 的准入事务与 9 的快照。
  Closes: GAP-1 | Dep: 9,12,14 | Blocks: 88,111
  Ref: PRD FR-16/FR-18
  QA: + 重启后同一任务继续且只一个 attempt；- 依赖内存则重启后不派发（断言红）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-87-redispatch.txt`
  Commit: `feat(dispatch): redispatch from persisted input`
  Recommended task executor category: deep-low。

- [ ] 88. Pod UID 绑定与陈旧身份拒绝
  Do: 观测/执行入口把 Pod UID 绑定到当前 attempt 并推进 `attempt_bound`（不产生任务迁移）；陈旧 UID 或跨 attempt 身份被拒并记 `stale_observation` 审计。
  Red: `go test ./internal/reconcile -run '^TestBindUIDAndRejectStale$' -count=1` → `a stale pod uid must be rejected with an audit and no receipt`
  Min: 以 `(attemptId, fence, podUid)` 校验；`attempt_bound` 不递增任务版本。
  Closes: GAP-3 | Dep: 16,58,87 | Blocks: 89,90,93
  Ref: M0 §3；PRD FR-21
  QA: + 同 UID 绑定成功、旧 UID 被拒；- 绑定时递增任务版本断言失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-88-bind.txt`
  Commit: `feat(reconcile): bind pod uid and reject stale identities`
  Recommended task executor category: deep-low。

- [ ] 89. attempt 叶身份签发、续期与吊销
  Do: 为 (attempt, fence, uid) 签发短时叶证书（测试 issuer），支持续期与吊销；Pod 只能拿到本 attempt 叶身份与信任链，拿不到签发私钥或控制面凭证。
  Red: `go test ./internal/reconcile -run '^TestLeafIdentityScope$' -count=1` → `a pod must not receive the issuing private key`
  Min: 证书签发器 + 挂载清单。
  Closes: GAP-3 | Dep: 13,57,88 | Blocks: —
  Ref: M0 §2（凭证边界）
  QA: + 叶身份仅含本 attempt、吊销后握手失败；- 挂载签发私钥断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-89-leaf.txt`
  Commit: `feat(reconcile): scoped attempt leaf identity`
  Recommended task executor category: unspecified-high。

- [ ] 90. 容量与镜像等待的排队原因
  Do: 集群容量不足时置 `cluster_capacity`，原因由证据驱动、解除后清零并记录一次原因变化事件。镜像等待原因由 175。
  Red: `go test ./internal/reconcile -run '^TestCapacityReason$' -count=1` → `insufficient cluster capacity must queue with cluster_capacity`
  Min: 复用 10/73 的原因与事件机制。
  Closes: GAP-4 | Dep: 16,88,73 | Blocks: 91,92,112,159,175
  Ref: M0 §3；PRD FR-4
  QA: + 容量原因按证据出现与清除；- 容量不足仍建 Pod 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-90-reason.txt`
  Commit: `feat(reconcile): evidence-driven capacity and image-pending reasons`
  Recommended task executor category: deep-low。

- [ ] 91. 镜像拉取失败：终态与诊断
  Do: 同 UID 的 `ErrImagePull`/`InvalidImageName` 提交 `queued→failed_start`（reason `image_pull_failed`），持久化 `image`、`container` 与脱敏 `reason`；拉取中不得判失败。
  Red: `go test ./internal/reconcile -run '^TestImagePullFailedPersistsTerminalDiagnostic$' -count=1` → `ErrImagePull on the bound UID must persist failed_start and its diagnostic`
  Min: 复用 59 的事务；诊断字段供 30 读取。
  Closes: GAP-4 | Dep: 16,90 | Blocks: 117,159
  Ref: M0 §3；PRD FR-36
  QA: + 终态与诊断字段一致；- 含凭据或超长错误被脱敏截断。Ev `.omo/evidence/omo-orchestration-platform-v1/task-91-imagepull.txt`
  Commit: `feat(reconcile): persist image pull failure with diagnostics`
  Recommended task executor category: deep-low。

- [ ] 92. 当前 Worker 的有效接单回执启动运行时钟
  Do: 在 16 就绪的同一 Pod 上，验证回执与当前 attempt、fence、Pod UID、Worker 进程及输入一致后，才提交 `starting→running`，从接单时刻计算运行截止时间。
  Red: `go test ./internal/reconcile -run '^TestRunClockStartsAtBoundWorkerReceipt$' -count=1` → `run deadline must start at the bound worker receipt, not pod readiness`
  Min: 复用 59 的状态/事件/审计事务与 76 的截止字段；重复同一回执不能重设运行截止或再发 `task_started`。
  Closes: GAP-4 | Dep: 16,90,76 | Blocks: 30,37,93
  Ref: M0 §3（时钟起点）
  QA: + 固定 t0 就绪、t1 接单（t1 > t0）：同 UID 在 t0 为 `starting` 且运行截止 null；t1 才为 `running`，截止为 t1 加预算，恰一条 `task_started`；- 先递交旧 fence 回执，仍为 `starting`。Ev `.omo/evidence/omo-orchestration-platform-v1/task-92-clocks.txt`
  Commit: `feat(reconcile): single start and run clock triggers`
  Recommended task executor category: deep-low。

- [ ] 93. 执行回执恢复、超时清理与终态关闭
  Do: 同一进程内重放执行请求返回同一回执，进程丢失后续跑不得启动第二次执行。超时清理与 attempt 关闭由 176、177。
  Red: `go test ./internal/reconcile -run '^TestReceiptRecovery$' -count=1` → `a lost receipt must not start a second execution`
  Min: 复用 78 的认领与 74 的租约规则。
  Closes: GAP-3 | Dep: 86,88,92,78 | Blocks: 96,111,139,149,176,177
  Ref: M0 §3；PRD FR-16/FR-21
  QA: + 回执恢复恰一次执行；- 二次启动断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-93-closure.txt`
  Commit: `feat(reconcile): receipt recovery, stop-proof cleanup and closure`
  Recommended task executor category: deep-high。

- [ ] 94. 中止语义：有/无取消两条路径
  Do: 经证实停止且不再续跑的 `aborted`：任务处于 `cancel_requested` 时收敛为 `cancelled`，否则从 `running` 收敛为 `failed`（reason `aborted`）；`willRetry` 与续跑不得判停止。
  Red: `go test ./internal/store -run '^TestAbortedNotSuccess$' -count=1` → `an aborted execution must never be success`
  Min: 复用 17 的证据聚合与 60 的仲裁。
  Closes: GAP-5 | Dep: 17,75 | Blocks: 102,109
  Ref: M0 §3；PRD 9.1
  QA: + 有取消请求 → `cancelled` 且无 `task_succeeded`；无取消 → `failed/aborted`；- 有 `willRetry` 时判停止断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-94-abort.txt`
  Commit: `feat(store): abort semantics with and without cancel`
  Recommended task executor category: deep-low。

- [ ] 95. 交付判定：refs 不变 + 全部成功证据
  Do: 交付决定要求全部成功证据且 refs 前后一致；refs 差异在仍可交付时产生 `failed_verification`；已终态时的迟到 refs 只走 60 的审计路径。
  Red: `go test ./internal/store -run '^TestDeliveryRequiresUnchangedRefs$' -count=1` → `changed refs must fail verification while still deliverable`
  Min: 复用 60 的仲裁与 26 的 webhook 触发点。
  Closes: GAP-10 | Dep: 17,60 | Blocks: 26,31
  Ref: PRD FR-42/FR-45；M0 §3
  QA: + refs 一致 → 交付；- refs 变化 → `failed_verification` 且无成功交付。Ev `.omo/evidence/omo-orchestration-platform-v1/task-95-delivery.txt`
  Commit: `feat(store): delivery requires unchanged refs`
  Recommended task executor category: deep-low。

- [ ] 96. 执行回执唯一会话（先注册后启动）
  Do: 执行入口在启动 Senpi 之前登记唯一会话/回执；同进程同绑定同输入重放返回同一回执；不同进程或 UID 不得启动替代执行。
  Red: `go test ./internal/api -run '^TestExecuteReceiptBeforeLaunch$' -count=1` → `the receipt must be registered before the session starts`
  Min: 复用 93 的恢复语义。
  Closes: GAP-3 | Dep: 42,93 | Blocks: 98
  Ref: M0 §3；PRD FR-16
  QA: + 重放返回同一回执、恰一次启动；- 先启动后登记断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-96-receipt.txt`
  Commit: `feat(worker): register execution receipt before launch`
  Recommended task executor category: deep-high。

- [ ] 97. 检出精确基线 + 内部取消端点
  Do: Worker 按持久化 `baseCommit` 检出（失败则启动失败，不落到默认分支），凭证按仓库作用域投递；Worker 暴露绑定的内部取消端点。
  Red: `bun test test/worker-checkout.test.ts` → `checkout must fail when the baseline is missing`
  Min: 检出脚本 + 内部取消路由。
  Closes: GAP-10 | Dep: 42,13 | Blocks: 98
  Ref: PRD FR-8、FR-28
  QA: + 精确基线检出、错误基线启动失败；- 取消端点绑定错 attempt 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-97-checkout.txt`
  Commit: `feat(worker): exact baseline checkout and bound cancel endpoint`
  Recommended task executor category: deep-low。

- [ ] 98. 模型档位 + 有序步骤 + 独立检查
  Do: 按批准模型档位经代理调用（夹具代理），按顺序执行步骤并强制工具白名单/资源/超时/停止策略；独立检查产生退出码与文件/行号证据。
  Red: `bun test test/worker-steps.test.ts` → `a tool outside the allowlist must be refused`
  Min: 步骤执行器 + 检查运行器。
  Closes: GAP-10 | Dep: 42,96,97 | Blocks: 99
  Ref: PRD FR-9、FR-10、15.2 门槛 6
  QA: + 白名单外工具被拒、检查失败留位置；- 自述完成被当作通过断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-98-steps.txt`
  Commit: `feat(worker): ordered steps with allowlist and independent checks`
  Recommended task executor category: deep-low。

- [ ] 99. 补丁/报告产出与真实执行回归
  Do: 产出非空 `patch` 与结构化 `report`，不推送分支、自动合并；用真实鉴权 Worker 执行一条任务，证明 Go 依据证据落终态且 SSE 可回放。
  Red: `bun test test/worker-artifacts.test.ts` → `a successful run must produce a non-empty patch and report`
  Min: 复用 98 的执行与产出路径，产物先落本地目录；登记由 25 负责。
  Closes: GAP-10 | Dep: 98 | Blocks: —
  Ref: PRD FR-33、FR-34/FR-35
  QA: + 补丁与报告非空且 hash 可核对；- 推送分支或自合并断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-99-run.txt`
  Commit: `feat(worker): produce patch and structured report`
  Recommended task executor category: deep-low。

- [ ] 100. 模板更新不漂移在飞任务
  Do: 已绑定任务在模板发布新版本后仍使用原 `template_version`/`template_hash` 执行；新提交才使用新版本；对比断言在飞任务读到的模板等于提交时钉住的三元组。
  Red: `go test ./internal/api -run '^TestPinnedTemplateDoesNotDrift$' -count=1` → `an in-flight task must keep its pinned template version`
  Min: 派发与执行只读钉住的三元组，不读模板最新版。
  Closes: GAP-10 | Dep: 22,47 | Blocks: 114
  Ref: PRD FR-10、FR-11
  QA: + 在飞任务不受新版本影响；- 读到最新版断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-100-pin.txt`
  Commit: `test(api): pinned template immutability`
  Recommended task executor category: deep-low。

- [ ] 101. 取消运行任务：先进入 cancel_requested
  Do: 对 `running` 任务，命令 `type=cancel` 先转 `cancel_requested` 并下发内部取消命令；不得直接写 `cancelled`。对 `starting` 发起取消的 409 由 23 负责；禁新 attempt 由 191 负责，禁成功判定由 190 负责。
  Red: `go test ./internal/api -run '^TestCancelRunningRequestsThenWaits$' -count=1` → `a running task must enter cancel_requested, not cancelled`
  Min: 复用 162 的命令边与 16、42 的内部取消入口 `POST /internal/attempts/{id}/cancel`；停止证明由 102 消费。
  Closes: GAP-4 | Dep: 23,104 | Blocks: 102,190,191,192
  Ref: M0 §3；PRD FR-28。
  QA: + 进入 `cancel_requested` 且无终态事件；- 直接写 `cancelled` 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-101-cancel-run.txt`
  Commit: `feat(api): request cancellation instead of forcing it`
  Recommended task executor category: deep-low。

- [ ] 102. 停止证明后收敛为 cancelled
  Do: `cancel_requested` 只有确认停止后才转为 `cancelled`（`terminal_reason=cancelled`、发恰一条 `task_cancelled`、把该 attempt 记为 `aborted` 并发恰一条 `attempt_aborted`、释放租约）；未获原 UID 停止证据时保持 `cancel_requested` 并继续占用租约。
  Red: `go test ./internal/api -run '^TestCancelConvergesOnUidGoneWithoutAbortObserved$' -count=1` → `a vanished original uid without an aborted observation must still converge to cancelled and release the lease`
  Min: 复用 94 的中止语义与 74 的租约规则；停止证明只认原 UID 已停止。
  Closes: GAP-4 | Dep: 101,74,94 | Blocks: 103,189,190,192
  Ref: M0 §3；PRD FR-28
  QA: + 原 UID 消失而无 `aborted` 观测时同事务收敛、恰一条 `task_cancelled`、租约释放；- 仅收到删除回执或清理出错就提前收敛、或提前释放租约时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-102-cancel-proof.txt`
  Commit: `feat(api): converge cancellation on stop proof`
  Recommended task executor category: deep-low。

- [ ] 103. 重复取消幂等
  Do: 任务处于 `cancel_requested` 时用新 `commandId` 再次取消：返回 200 并带当前状态，不第二次下发内部取消，也不写第二条带迁移标记的 `progress_note`。
  Red: `go test ./internal/api -run '^TestRepeatedCancelWhileRequestedIsNoop$' -count=1` → `a second cancel while cancel_requested must not dispatch or add a transition event`
  Min: 复用 60 的仲裁前置判断。
  Closes: GAP-4 | Dep: 102 | Blocks: 119,178
  Ref: M0 §2；PRD FR-28。
  QA: + 第二次取消返回 200 且内部取消下发次数仍为 1、迁移事件仍为 1；- 出现第二次下发或第二条迁移事件时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-103-cancel-idem.txt`
  Commit: `feat(api): ignore a repeated cancel while requested`
  Recommended task executor category: deep-low。

- [ ] 104. 命令未确认转 unknown
  Do: `applied` 状态的命令超过「`updated_at` + `commandConfirmWindow`」仍未被确认时转 `unknown` 并进入对账，追加恰一条 `command_unknown`，不盲目重发、不再重投，回执可由读接口取回。被拒分支只归 179。
  Red: `go test ./internal/api -run '^TestCommandUnconfirmedBecomesUnknown$' -count=1` → `an unconfirmed command must reconcile to unknown rather than expire`
  Min: 复用 24 的命令记录与 162 的五条边表。
  Closes: GAP-3 | Dep: 24,57,188 | Blocks: 101,179
  Ref: M0 §3（`applied→unknown`）；PRD FR-29。
  QA: + 未确认转 `unknown` 且 `command_unknown` 恰一条、零重投；- 出现未签收的 `expired` 状态、同名事件多于一条或过期命令被重投时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-104-cmd-term.txt`
  Commit: `feat(api): reconcile unconfirmed commands to unknown`
  Recommended task executor category: deep-low。

- [ ] 105. 对象存储写入与摘要校验
  Do: 上传时把 SHA-256 作为对象校验和与元数据一并写入私有对象 `taskId/attemptId/{kind}`，回读校验字节数与摘要后，事务内登记索引与 `artifact_ready` 事件；`kind` 仅 `patch` / `report`。成功一次上传恰产生 1 条索引与 1 条事件且摘要相等；HEAD 能读回该 SHA-256，供 184 在签发前比对。
  Red: `go test ./internal/api -run '^TestArtifactRegisterAfterVerifiedUpload$' -count=1` → `a verified upload must leave exactly one index row and one artifact_ready event`
  Min: 在存储边界确认上传结果，数据库只存对象键、字节数和摘要；索引与事件使用同一数据库事务，不假设对象存储能参与该事务。
  Closes: GAP-10 | Dep: 25 | Blocks: 44,107,182,183
  Ref: PRD FR-33；M0 §7（对象存储）
  QA: + 事件与索引各一条且摘要相等，HEAD 读回的 SHA-256 与索引一致；- 上传未附带校验和、或 HEAD 读不回摘要时断言变红。失败路径由 182、183 分别断言。Ev `.omo/evidence/omo-orchestration-platform-v1/task-105-storage.txt`
  Commit: `feat(api): content-addressed artifact storage`
  Recommended task executor category: deep-low。

- [ ] 106. 报告结构 v1 校验
  Do: 结构化报告按 v1 结构校验（`summary`、`filesChanged`、`checks`、`risks`、`nextSteps`），缺字段或类型错误拒绝登记并返回 422；合法报告可被详情读取。
  Red: `go test ./internal/api -run '^TestReportSchemaV1$' -count=1` → `a report missing checks must be rejected`
  Min: 结构定义 + 校验器；错误带字段路径。
  Closes: GAP-10 | Dep: 25 | Blocks: 114,129
  Ref: PRD FR-34；M0 §6
  QA: + 合法报告通过、缺字段被拒并指出路径；- 类型错误被放过断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-106-report.txt`
  Commit: `feat(api): validate report structure v1`
  Recommended task executor category: deep-low。

- [ ] 107. 对获准成员签发限时的私有产物链接
  Do: `GET /api/v1/artifacts/{artifactId}/download` 校验所属项目成员身份与可用索引后，返回 presigned URL 与到期时间。控制面不代理文件字节；不记录完整签名 URL。非成员 403 无链接；授权域内未知 ID 404；有过期标记的索引 410 `artifact_expired`。对象与索引的一致性由 184 在签发前复核。
  Red: `go test ./internal/api -run '^TestArtifactDownloadIssuesScopedExpiringLink$' -count=1` → `authorized response must contain an expiring private URL rather than artifact bytes`
  Min: 复用 105 的私有对象键与索引，通过受控签发器授权单对象 GET；控制面签发响应不处理 `Range`；对象复核与 TTL 上限分别由 184、185 实现。
  Closes: GAP-10 | Dep: 25,105 | Blocks: 129,148,184,185
  Ref: M0 §2、§4、§6；PRD FR-33、FR-35、13.4。
  QA: + 访问签名 URL（对象存储端）读全量 200，字节数与 SHA-256 与 25 的索引、105 的事件相等；同一有效 URL 请求合法字节范围得 206，字节等于全量对应切片；- 跨项目请求签发得 403、签发器零调用；测试用短 TTL，到期用原 URL 取件被对象存储拒绝，不返回任何产物字节。Ev `.omo/evidence/omo-orchestration-platform-v1/task-107-download.txt`
  Commit: `feat(api): issue scoped expiring artifact URLs`
  Recommended task executor category: deep-low。

- [ ] 108. 回调目标白名单与签名投递
  Do: 只投递到项目配置且已加白名单的 `callbackUrl`；请求带 HMAC 签名与时间戳，目标拒绝时按有界退避重试且不阻塞终态事务。
  Red: `go test ./internal/api -run '^TestCallbackAllowlistAndSigning$' -count=1` → `a non-allowlisted callback host must not be called`
  Min: 出站投递器 + 签名；失败只记审计。
  Closes: GAP-9 | Dep: 26 | Blocks: 109
  Ref: PRD FR-45；M0 §2（凭证与出向）
  QA: + 签名可验证、白名单外零请求；- 阻塞终态事务断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-108-callback.txt`
  Commit: `feat(api): allowlisted signed callbacks`
  Recommended task executor category: deep-low。

- [ ] 109. 终态回调内容取自提交态
  Do: 回调内容只从已提交的终态行与事件游标构造（不读内存），重放同一终态得到同一载荷；`willRetry`、`aborted`、取消各自映射到正确终态与原因。
  Red: `go test ./internal/api -run '^TestCallbackPayloadFromCommittedState$' -count=1` → `the callback payload must come from the committed terminal row`
  Min: 复用 26/94 的终态原因映射。
  Closes: GAP-5 | Dep: 26,108,94,70 | Blocks: 37
  Ref: PRD FR-45；M0 §5
  QA: + 三种终态载荷正确、重放同载荷；- 从内存取状态断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-109-payload.txt`
  Commit: `feat(api): terminal callbacks from committed state`
  Recommended task executor category: deep-low。

- [ ] 110. M2 回归：门槛 2 断线续传
  Do: 客户端在游标 k 断线后重连，断言 `[k+1..n]` 无重无漏、心跳不占游标、`Last-Event-ID` 排他。
  Red: `go test ./internal/gates -run '^TestGate2ReconnectNoLoss$' -count=1` → `reconnect must deliver each cursor exactly once`
  Min: 复用 7/18/61 的实现。
  Closes: GAP-2 | Dep: 81,18,63 | Blocks: 114
  Ref: PRD 15.2 门槛 2
  QA: + 两段拼接等于全集；- 重连后丢一条断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/gate2.json`
  Commit: `test(gates): gate 2 reconnect without loss`
  Recommended task executor category: unspecified-high。

- [ ] 111. M2 回归：重启中断后继续
  Do: 控制面重启而 Worker 仍在：断言接管原 attempt，不新建 attempt、不改 fence、不改 Pod UID、不改执行回执，执行计数保持 1；SSE 可回放断点前后事件。
  Red: `go test ./internal/gates -run '^TestM2RestartAdoptsLiveWorker$' -count=1` → `a restart must adopt the original attempt, fence and pod uid`
  Min: 复用 87/93/64。
  Closes: GAP-1 | Dep: 87,64,93 | Blocks: 114,149
  Ref: PRD 15.2 门槛 3；M0 §3、§5（认领原执行，无法确认时不得启动替代执行）
  QA: + 断点前后事件齐全、attempt/fence/UID/回执均不变且执行计数为 1；- 重启后新开 attempt 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-restart-adopt.json`
  Commit: `test(gates): M2 restart adopts the live worker`
  Recommended task executor category: unspecified-high。

- [ ] 112. M2 回归：容量不足与排队收敛
  Do: 集群容量置零后提交，断言任务排队而非失败、原因 `cluster_capacity`、容量恢复后自动准入且只一个 attempt；排队超时后收敛为 `failed` 且不建 Pod。
  Red: `go test ./internal/gates -run '^TestM2CapacityQueue$' -count=1` → `zero capacity must queue, not fail`
  Min: 复用 10/75/90。
  Closes: GAP-4 | Dep: 75,90 | Blocks: 37,114,138
  Ref: PRD 15.2；FR-4
  QA: + 排队→准入→单 attempt；- 直接失败断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-capacity.json`
  Commit: `test(gates): M2 capacity queueing`
  Recommended task executor category: unspecified-high。

- [ ] 113. M2 回归：幂等重投与观测重放
  Do: 同提交键重投 3 次 + 同 `deliveryId` 观测重投 3 次，断言一个任务、一个 attempt、事件无重复游标，SSE 全量可回放。
  Red: `go test ./internal/gates -run '^TestM2IdempotentReplay$' -count=1` → `replayed submissions and observations must not duplicate events`
  Min: 复用 21/68/83/84/85。
  Closes: GAP-1 | Dep: 21,68,83,84,85,63 | Blocks: 114
  Ref: PRD 15.2 门槛 4；M0 §4/§5
  QA: + 计数为 1/1 且游标连续；- 重复事件断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-idem.json`
  Commit: `test(gates): M2 idempotent replay`
  Recommended task executor category: unspecified-high。

- [ ] 114. M2 判定与证据汇总
  Do: 单条命令跑门槛 1/2/3/4 与模板钉住、请求收紧、15 表平价，输出 `m2.json`（`name/ok/evidence/taskId`）；任一失败阻止 M3 波并指出任务号。
  Red: `go test ./internal/gates -run '^TestM2Exit$' -count=1` → 未实现时 `m2.json not produced`
  Min: 复用 82 的聚合器。
  Closes: GAP-3 | Dep: 27,110,111,112,113,149,55,70,100,106 | Blocks: 140,144
  Ref: PRD 16 章 M2 行
  QA: + 全绿并留证据；- 单点破坏后判定失败且报任务号。Ev `.omo/evidence/omo-orchestration-platform-v1/m2.json`
  Commit: `test(gates): M2 exit verdict`
  Recommended task executor category: unspecified-high。

- [ ] 115. 跨项目拒绝矩阵
  Do: 对 M0 §2 签收路由常量中在第 5 波及以前已有主管单元的 24 条业务路由（不含第 6 波由 38 主管的 `/metrics/north-star`）逐条使用签收的身份及作用域：无授权主体请求项目资源为 403 `forbidden`，响应不含资源且有拒绝审计；`GET /projects` 按可见性过滤。两条签收例外按 29、30 验收，不得把“不是成员”当作全局拒绝条件：`GET /api/v1/audit` 的获准非成员身份可读其授权域，`GET /api/v1/tasks/{taskId}/diagnostics` 的获准 SRE 可读其授权域。north-star 的拒绝用例归 141。
  Red: `go test ./internal/api -run '^TestCrossProjectDenialMatrix$' -count=1` → `the denial matrix must list every registered project-scoped route exactly once`
  Min: 表驱动 + 路由清单常量；复用 28 的授权层。
  Closes: GAP-9 | Dep: 28,29,30,31,25,150 | Blocks: 116,117,136
  Ref: M0 §2（签收路由常量 25 条，其中 24 条由第 5 波及以前的主管单元覆盖，`GET /metrics/north-star` 由 141 覆盖）
  QA: + 矩阵与「签收常量减去排除表 `{GET /metrics/north-star → 141}`」逐条相等；- 除排除表外任一签收路由缺失、或排除表里出现签收常量之外的项时，矩阵失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-115-matrix.txt`
  Commit: `test(api): cross-project denial matrix`
  Recommended task executor category: unspecified-high。

- [ ] 116. 成员变更审计与最后一次 owner 保护
  Do: 成员增删改必须写审计（actor、target、role、from/to）；移除最后一名 `owner` 返回 409 `state_conflict`（M0 §6：移除最后负责人用 `state_conflict`）；删除自己需二次确认参数。
  Red: `go test ./internal/api -run '^TestLastOwnerProtected$' -count=1` → `removing the last owner must return 409`
  Min: 复用 59 的事务写审计。
  Closes: GAP-9 | Dep: 28,115,59 | Blocks: —
  Ref: PRD FR-2、FR-3
  QA: + 保护生效、审计齐全；- 撤销最后 owner 成功断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-116-owner.txt`
  Commit: `feat(api): protect the last owner and audit membership`
  Recommended task executor category: deep-low。

- [ ] 117. 审计覆盖面矩阵
  Do: 遍历 M0 §2 的业务写路由（包括成员变更、任务取消和审阅），用获准身份在 `GET /api/v1/audit` 验证每个成功写操作和越权拒绝都在 60 秒内可检索；核对操作者、任务或资源、动作、时间与关联命令/游标（适用时）。只读平台设置不作为写路由。
  Red: `go test ./internal/api -run '^TestAuditCoverageMatrix$' -count=1` → `every mutating route must write one audit row`
  Min: 复用 29 的查询与 115 的路由清单。
  Closes: GAP-6 | Dep: 29,59,91,115,31 | Blocks: —
  Ref: PRD FR-37、15.2 门槛 7；M0 §2
  QA: + 写路由全覆盖、字段齐全；- 新增写路由未覆盖时矩阵报出该路由名，且 60 秒内查不到对应审计时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-117-audit-matrix.txt`
  Commit: `test(api): audit coverage matrix`
  Recommended task executor category: unspecified-high。

- [ ] 118. 诊断不含凭证与原始日志
  Do: 诊断响应字段白名单校验：不得出现 token、私钥、环境变量值、完整工具参数；超长错误按 4KB 截断并标注。
  Red: `go test ./internal/api -run '^TestDiagnosticsNoSecrets$' -count=1` → `diagnostics must not contain credential material`
  Min: 复用 19 的脱敏规则与 30 的响应构造。
  Closes: GAP-6 | Dep: 30,19 | Blocks: —
  Ref: PRD FR-36、FR-44
  QA: + 注入哨兵后响应不含哨兵；- 超长错误未截断断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-118-nosecrets.txt`
  Commit: `test(api): diagnostics field allowlist`
  Recommended task executor category: deep-low。

- [ ] 119. 取消与超时的诊断一致性
  Do: 诊断段与终态/原因一致：`cancel_requested` 显示「等待停止证明」，`queue_timeout` 的排队段结束于截止时间，超时清理段以停止证明时间收尾。
  Red: `go test ./internal/api -run '^TestDiagnosticsMatchTerminalReason$' -count=1` → `a queue-timeout task must end its queue segment at the deadline`
  Min: 复用 30 的构造与 75/76 的时间戳。
  Closes: GAP-4 | Dep: 30,75,76,103 | Blocks: 126
  Ref: PRD FR-36；M0 §3
  QA: + 三种原因各自一致；- 段与终态矛盾断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-119-diag-consistency.txt`
  Commit: `test(api): diagnostics agree with terminal reason`
  Recommended task executor category: deep-low。

- [ ] 120. 驳回后重提：新键 + `retriesReviewId` 关联新任务
  Do: 获准提交者可用新幂等键与同项目 `retriesReviewId` 创建关联新任务（M0 §4：不自动重排、不改写原终态）；新任务写入 `tasks.retries_review_id`、沿用服务端存档的驳回原因作为输入；跨项目或已接受/非驳回的审阅 ID 返回 422 `invalid_request`；原任务的 ID、终态与审阅记录保持不变。
  Red: `go test ./internal/api -run '^TestRejectedReviewSpawnsLinkedTask$' -count=1` → `a linked retry must keep the original task id and terminal state`
  Min: 复用 9 的受理事务（新任务走同一条提交路径，不另开派发分支）。
  Closes: GAP-10 | Dep: 31,9,48 | Blocks: —
  Ref: M0 §4（获准提交者可用新键及同项目 `retriesReviewId` 创建关联新任务）；PRD:424-425
  QA: + 新任务落库且 `retries_review_id` 指向驳回记录，原任务终态与审阅记录不变；- 在同任务上开新 attempt 或改写原终态断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-120-retry.txt`
  Commit: `feat(api): linked retry task from a rejected review`
  Recommended task executor category: deep-high。

- [ ] 121. 审阅可见性：能力信息与驳回原因可达
  Do: `GET /api/v1/tasks/{taskId}` 只向本项目成员返回审阅记录与驳回原因。其他项目的 `reviewer` 对此任务无读取权；本项目 `submitter` 可读原因并用 120 关联重提，但没有 `reviewer` 角色不能提交审阅。
  Red: `go test ./internal/api -run '^TestReviewVisibility$' -count=1` → `a project member must read the rejection reason but not submit a review`
  Min: 复用 9/71 的只读响应与 28 的授权。
  Closes: GAP-10 | Dep: 31,9,28 | Blocks: —
  Ref: M0 §2（能力信息随项目列表读取，不另开审批路由）；PRD:424-425
  QA: + 能力信息与驳回原因可读、非 `reviewer` 提交被拒；- 驳回原因对成员不可见或 `submitter` 可提交审阅断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-121-review-surface.txt`
  Commit: `feat(api): review capability and rejection visibility`
  Recommended task executor category: deep-low。

- [ ] 122. 页面：任务列表与状态筛选
  Do: 任务列表页支持状态/分类/时间筛选、分页、排队原因与位置列；筛选状态写入 URL 查询串并可在刷新后复原。
  Red: `bun test console/src/pages/tasks.test.tsx` → `TaskListPage must sync filters to the URL`
  Min: 复用 33 的页面骨架与 71 的查询参数。
  Closes: GAP-7 | Dep: 33,71 | Blocks: 123
  Ref: PRD 10.2
  QA: + 筛选/分页/URL 复原正确；- 刷新后筛选丢失断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-122-tasks.png`
  Commit: `feat(console): task list with URL-synced filters`
  Recommended task executor category: visual-engineering。

- [ ] 123. 页面：项目概览→任务列表的钻取与诊断入口
  Do: 从项目概览进入任务列表再进入任务详情，面包屑与返回路径保持筛选上下文；诊断入口只在有 attempt 时可用。
  Red: `bun test console/src/pages/navigation.test.tsx` → `drill-down must preserve the active filters`
  Min: 路由与查询串透传；复用 30 的诊断接口。
  Closes: GAP-7 | Dep: 33,122,30 | Blocks: —
  Ref: PRD 10.1/10.2
  QA: + 面包屑与返回保持上下文；- 无 attempt 时诊断可点断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-123-nav.png`
  Commit: `feat(console): filter-preserving drill-down`
  Recommended task executor category: visual-engineering。

- [ ] 124. 页面：任务详情状态条
  Do: 状态条按终态/非终态分组显示当前状态与 `terminal_reason`，三截止时间展示剩余或「已过期」，`cancel_requested` 显示等待停止证明。
  Red: `bun test console/src/pages/task-status.test.tsx` → `the status bar must show terminal_reason for terminal tasks`
  Min: 复用 71 的详情响应。
  Closes: GAP-7 | Dep: 34,71 | Blocks: 125
  Ref: PRD 10.2；M0 §3
  QA: + 各状态文案与配色符合状态表；- 终态缺 reason 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-124-status.png`
  Commit: `feat(console): task status bar`
  Recommended task executor category: visual-engineering。

- [ ] 125. 页面：任务时间线与事件流
  Do: 时间线按游标序渲染事件、支持断线续传后的合并去重、`source_gap`/`retention_reset` 显示为分隔条而非错误。
  Red: `bun test console/src/pages/task-timeline.test.tsx` → `the timeline must dedupe events after reconnect`
  Min: 复用 36 的客户端与 64 的回放。
  Closes: GAP-7 | Dep: 124,36,64 | Blocks: 126
  Ref: PRD 10.2、11.4
  QA: + 重连后无重复条目、缺口可见；- 缺口显示为加载失败断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-125-timeline.png`
  Commit: `feat(console): task timeline with gap markers`
  Recommended task executor category: visual-engineering。

- [ ] 126. 页面：四段耗时可视化
  Do: 详情页展示四段耗时条形图与最近失败原因；缺失段留空而非 0；超长原因截断并可展开。
  Red: `bun test console/src/pages/task-diagnostics.test.tsx` → `a missing segment must render as empty, not zero`
  Min: 复用 30/118 的诊断响应。
  Closes: GAP-7 | Dep: 119,125 | Blocks: —
  Ref: PRD 10.2、FR-36
  QA: + 四段与 null 语义正确；- 含密钥字段渲染断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-126-diag.png`
  Commit: `feat(console): four-segment diagnostics chart`
  Recommended task executor category: visual-engineering。

- [ ] 127. 页面：审阅中心（交付接受/驳回）
  Do: 审阅中心列出本项目 `succeeded` 任务，`reviewer` 可接受或驳回（驳回必填原因，危险操作二次确认），提交后行内更新；非 `reviewer` 按钮禁用并给出原因；已接受任务显示不可重复接受。
  Red: `bun test console/src/pages/review-center.test.tsx` → `rejecting must require a reason`
  Min: 复用 31 的接口与 28 的 `reviewer` 角色。
  Closes: GAP-7 | Dep: 35,31 | Blocks: 130
  Ref: M0 §2（审阅路由与角色）；PRD:424-425、PRD 10.3
  QA: + 接受/驳回与越权禁用正确；- 空理由可提交断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-127-review.png`
  Commit: `feat(console): review center`
  Recommended task executor category: visual-engineering。

- [ ] 128. 页面：从只读平台设置检索已授权的审计记录
  Do: 平台管理员进入设置页，`GET /api/v1/platform/settings` 只读集群、档位和策略摘要；审计检索调用 29 的 `GET /api/v1/audit`，把项目等筛选条件放在查询串，不拼成项目路由，不提供全局设置写操作。负责人或合规身份的审计读取权不赋予设置页的管理员权限。
  Red: `bun test console/src/pages/platform-settings.test.tsx` → `an audit search must request GET /api/v1/audit with the selected project filter`
  Min: 同源请求层读取两个签收端点；只呈现后端返回的授权结果。
  Closes: GAP-7 | Dep: 29,150,32 | Blocks: 130
  Ref: M0 §2（只读设置与审计检索的独立授权）；PRD FR-37。
  QA: + 管理员按项目筛选，看见本次写入的已知审计行；- 普通项目成员访问设置被拒，响应与页面不含审计数据。Ev `.omo/evidence/omo-orchestration-platform-v1/task-128-settings.png`
  Commit: `feat(console): search scoped audit from read-only settings`
  Recommended task executor category: visual-engineering。

- [ ] 129. 页面：产物与报告区
  Do: 任务详情调用 `GET /api/v1/tasks/{taskId}/artifacts` 展示索引；用户点击后向控制面的 `GET /api/v1/artifacts/{artifactId}/download` 申请限时链接，再从签名 URL 取件，不向对象存储转发用户的控制面 JWT。无权取得链接时不发起对象 GET。
  Red: `bun test console/src/pages/artifacts.test.tsx` → `the artifact panel must render sha256 and size`
  Min: 复用 25/107 的接口与 106 的报告结构。
  Closes: GAP-7 | Dep: 35,25,106,107 | Blocks: 130
  Ref: PRD 10.3、FR-33/FR-34
  QA: + 实际网络记录依次为指定任务的索引、鉴权签发、私有对象取件；报告显示检查结果、失败定位和耗时；- 签发 403 时没有对象请求，到期时重新鉴权签发，不复用失效 URL。Ev `.omo/evidence/omo-orchestration-platform-v1/task-129-artifacts.png`
  Commit: `feat(console): artifacts and report panel`
  Recommended task executor category: visual-engineering。

- [ ] 130. 页面：审阅与重启区的可访问性基线
  Do: 审批中心、产物区与设置页通过键盘可达、焦点可见、标签关联、对比度达标；`prefers-reduced-motion` 下关闭动画。
  Red: `bun test console/src/pages/a11y.test.tsx` → `every interactive control must have an accessible name`
  Min: 复用 127/129/128 的组件，只改可访问性属性。
  Closes: GAP-7 | Dep: 127,129,128 | Blocks: 141
  Ref: PRD 10.4；15.2 门槛 5
  QA: + 键盘全流程可完成审批；- 移除 label 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-130-a11y.txt`
  Commit: `fix(console): accessibility baseline for admin surfaces`
  Recommended task executor category: visual-engineering。

- [ ] 131. SSE 客户端：缺口与弱网
  Do: 收到 `source_gap`/`retention_reset` 时先清空并按 `through_cursor` 重建；弱网下指数退避（有上限）、离线时暂停并在恢复后追上；错误不吞、暴露给 UI。
  Red: `bun test console/src/lib/sse-gap.test.ts` → `a retention_reset must rebuild the timeline from through_cursor`
  Min: 复用 36 的解析器与 64 的回放语义。
  Closes: GAP-2 | Dep: 36,64 | Blocks: 141
  Ref: PRD 11.4；M0 §5
  QA: + 缺口/重置/弱网三条路径正确；- 退避无上限断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-131-weaknet.txt`
  Commit: `feat(console): gap and weak-network handling`
  Recommended task executor category: deep-low。

- [ ] 132. 登录签发短时 JWT 与刷新令牌
  Do: `POST /api/v1/auth/login` 校验密码后签发短时 access JWT（含 `sub`、`role`、`exp`、`jti`）与一次性 refresh 令牌；错误密码与未知邮箱返回同一 401 文案与同一耗时量级。
  Red: `go test ./internal/authz -run '^TestLoginIssuesShortLivedJWT$' -count=1` → `access token lifetime must be short-lived`
  Min: 签名器 + refresh 存储（哈希后存）。
  Closes: GAP-9 | Dep: 43 | Blocks: 133,135
  Ref: M0 §2；PRD FR-1
  QA: + 令牌可验签、refresh 只存哈希；- 未知邮箱与错密码响应不可区分。Ev `.omo/evidence/omo-orchestration-platform-v1/task-132-login.txt`
  Commit: `feat(auth): login with short-lived JWT`
  Recommended task executor category: deep-high。

- [ ] 133. 刷新轮换、登出吊销与 `me`
  Do: `POST /api/v1/auth/refresh` 轮换 refresh，旧令牌立即失效、重放旧令牌返回 401。登出与 `me` 由 180、181。
  Red: `go test ./internal/authz -run '^TestRefreshRotation$' -count=1` → `a replayed refresh token must be rejected`
  Min: 复用 132 的存储与 29 的审计。
  Closes: GAP-9 | Dep: 132 | Blocks: 45,134,180,181
  Ref: M0 §2（4 条认证路由）
  QA: + 轮换后旧令牌失效、新令牌可用；- 重放旧 refresh 成功时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-133-refresh.txt`
  Commit: `feat(auth): refresh rotation, logout and me`
  Recommended task executor category: deep-high。

- [ ] 134. JWT 中间件：验签、过期与主体注入
  Do: 中间件校验签名、`exp`、`nbf`、`aud`、`iss` 与允许的时钟偏移，注入 `actor`（userId/role）；所有公开路由默认要求认证，白名单只含 `login`/`refresh`/健康检查。
  Red: `go test ./internal/authz -run '^TestMiddlewareRejects$' -count=1` → `a tampered token must be rejected`
  Min: 路由包装器 + 白名单常量；默认拒绝。
  Closes: GAP-9 | Dep: 133 | Blocks: 30,136,141,150
  Ref: M0 §2；PRD FR-1
  QA: + 篡改/过期/过期边界各自 401；- 未列入白名单的路由匿名可达断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-134-middleware.txt`
  Commit: `feat(auth): verifying JWT middleware with default-deny`
  Recommended task executor category: deep-high。

- [ ] 135. 认证失败审计与登录限流
  Do: 登录失败写审计（不含明文密码与令牌）、同 IP+邮箱连续失败按指数退避限流（有上限）、成功登录清除计数；限流命中返回 429 且不泄露账号是否存在。
  Red: `go test ./internal/authz -run '^TestLoginRateLimit$' -count=1` → `repeated failures must be rate limited`
  Min: 复用 29 的审计与 134 的中间件。
  Closes: GAP-9 | Dep: 132,29 | Blocks: 141
  Ref: PRD FR-1、FR-28
  QA: + 限流与审计正确、无敏感字段；- 成功登录后计数未清断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-135-limit.txt`
  Commit: `feat(auth): login auditing and rate limiting`
  Recommended task executor category: deep-low。

- [ ] 136. 401/403 语义与 `WWW-Authenticate`
  Do: 未认证返回 401 带 `WWW-Authenticate: Bearer`，已认证但越权返回 403（不泄露资源存在性）；两条路径都不返回资源字段；错误码与 M0 §6 词表一致。
  Red: `go test ./internal/authz -run '^TestAuthErrorSemantics$' -count=1` → `401 responses must carry a WWW-Authenticate header`
  Min: 统一错误写出器，复用 134 中间件。
  Closes: GAP-9 | Dep: 134,115 | Blocks: 141
  Ref: M0 §6；PRD FR-1
  QA: + 401/403 头与体正确；- 403 泄露存在性断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-136-authcode.txt`
  Commit: `feat(auth): precise 401 and 403 semantics`
  Recommended task executor category: deep-low。

- [ ] 137. 流式端点的浏览器鉴权与回退
  Do: 4 条认证路由与流式端点用带 `Authorization` 的 `fetch` 完成端到端浏览器测试；无 `ReadableStream` 的浏览器回退到长轮询，语义与 SSE 一致（同样的游标与缺口处理）。
  Red: `bun test console/src/lib/stream-auth.test.ts` → `the stream must be opened with an Authorization header`
  Min: 复用 36/131 的客户端与 7 的语义。
  Closes: GAP-2 | Dep: 36,45,7 | Blocks: 141
  Ref: PRD 11.4；M0 §2
  QA: + 带头上流、回退路径等价；- 回退路径丢游标断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-137-streampath.txt`
  Commit: `feat(console): authenticated streaming with fallback`
  Recommended task executor category: deep-low。

- [ ] 138. M4 演练：容量不足下的排队与恢复
  Do: 为 37 的同一批任务提供容量场景：阻住调度，验证 API 可见 `cluster_capacity`；恢复容量后按原 Pod UID 推进。独立测试可运行场景驱动，M4 只对选中的任务执行注入。
  Red: `bash scripts/drill-capacity.sh` → `drill-capacity: tasks must queue, not fail`
  Min: 复用 112 的夹具与 37 的基线。
  Closes: GAP-4 | Dep: 37,112 | Blocks: 140
  Ref: PRD 15.3、FR-4
  QA: + 无失败、队列按序消化；- 出现 `failed` 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/drill-capacity.json`
  Commit: `test(drill): capacity insufficiency drill`
  Recommended task executor category: unspecified-high。

- [ ] 139. M4 演练：Pod 驱逐与收敛
  Do: 运行中驱逐 Pod，验证任务在停止证明后收敛为 `failed`（reason `evicted`）、不重复执行、租约释放、诊断可读。
  Red: `bash scripts/drill-eviction.sh` → `drill-eviction: evicted pod must converge to failed/evicted`
  Min: 复用 93 的清理与 14 的孤儿处理。
  Closes: GAP-4 | Dep: 93,37 | Blocks: 140
  Ref: PRD 15.3、FR-21
  QA: + 终态与原因正确、无二次执行；- 驱逐后仍 running 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/drill-eviction.json`
  Commit: `test(drill): pod eviction convergence`
  Recommended task executor category: unspecified-high。

- [ ] 140. M4 判定与演练报告
  Do: 单条演练命令组合 37/138/139 的驱动，从同一次运行的 20 个任务生成 `m4.json`。记录实际镜像双摘要、容量和驱逐结果、真实指标响应、一次签名下载与哈希核对，以及 M1–M3 已产生的门槛证据；缺证据不生成通过报告。阈值判定归 142，不在此提前引用其结果。
  Red: `bash scripts/drill-all.sh` → 未实现时 `m4.json not produced`
  Min: 复用 114 的聚合器结构。
  Closes: GAP-4 | Dep: 138,139,114 | Blocks: 142,144
  Ref: PRD 16 章 M4 行
  QA: + 三项全过且基线比较有结论；- 基线回退时判定失败。Ev `.omo/evidence/omo-orchestration-platform-v1/m4.json`
  Commit: `test(drill): M4 verdict`
  Recommended task executor category: unspecified-high。

- [ ] 141. 护栏度量与 `/metrics` 访问控制
  Do: 在 38 的同一已签收端点返回 PRD 15.1 护栏 1–7（成功率、人工介入率、误报完成率、排队 p95、首次可用 p95、恢复演练通过率、跨项目拒绝率）、窗口和样本数；不增设 `/metrics`。平台管理员或获准只读运维可读，匿名 401、已认证越权 403；护栏 8 延期。
  Red: `go test ./internal/api -run '^TestGuardrailMetrics$' -count=1` → `anonymous metrics access must be rejected`
  Min: 复用 38 的聚合与 134 的中间件。
  Closes: GAP-8 | Dep: 38,134,135,136,130,131,137 | Blocks: 44,142
  Ref: PRD 15.1；M0 §2
  QA: + 用已知样本核对七项值；- 只具备项目成员身份的请求返回 403、无指标数据，且写入一条拒绝审计；匿名 401。Ev `.omo/evidence/omo-orchestration-platform-v1/task-141-metrics.txt`
  Commit: `feat(api): guardrail metrics behind internal auth`
  Recommended task executor category: deep-low。

- [ ] 142. 度量回归与基线阈值
  Do: 每次演练后自动比对基线阈值（失败率、队列 P95、四段耗时），超阈即失败并输出差值；阈值集中在单一配置文件中。
  Red: `go test ./internal/gates -run '^TestMetricThresholds$' -count=1` → `a regression beyond the baseline must fail the gate`
  Min: 复用 37/140 的基线与 141 的指标。
  Closes: GAP-8 | Dep: 141,140 | Blocks: 143,147
  Ref: PRD 15.1/15.3
  QA: + 超阈失败、未超阈通过；- 阈值散落多处断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-142-thresholds.txt`
  Commit: `test(gates): metric threshold regression`
  Recommended task executor category: unspecified-low。

- [ ] 143. 运维手册：回滚与容量
  Do: 补回滚与容量章节：双镜像回滚顺序、迁移不可逆时的处置、容量水位与扩容步骤、演练结论引用；检查脚本同样覆盖新增章节。
  Red: `bash scripts/runbook-check.sh rollback` → `runbook-check: rollback section missing executable commands`
  Min: 复用 40 的检查脚本与 146 的回滚证据。
  Closes: GAP-8 | Dep: 40,142,146 | Blocks: —
  Ref: PRD 14 章；15.3
  QA: + 回滚章节可执行；- 引用不存在镜像标签断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-143-rollback-doc.txt`
  Commit: `docs(ops): rollback and capacity runbook`
  Recommended task executor category: writing。

- [ ] 144. 发布前检查清单与门禁（夹具验收）
  Do: 发布清单逐项对应 F1–F4 与 M0–M4 证据文件，缺证据即拒绝发布；本单元的验收只用**测试夹具**证明门禁逻辑：构造缺一份证据的夹具目录 → 拒绝；构造全部存在且判定为 PASS 的夹具目录 → 放行。真实证据的发布判定不在本单元，按 Final verification wave 的前置规定排在 F1–F4 全部 APPROVE 之后。
  Red: `go test ./internal/gates -run '^TestReleaseReadiness$' -count=1` → `a release without M3 evidence must be refused`
  Min: 复用 82/114/140 的判定输出；夹具目录建在测试临时目录，不读 `.omo/evidence`。
  Closes: GAP-8 | Dep: 40,114,140 | Blocks: —
  Ref: PRD 16 章；14 章
  QA: + 两类夹具目录各自得出预期结论；- 门禁只看文件存在不看判定断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-144-readiness.txt`
  Commit: `test(gates): release readiness gate`
  Recommended task executor category: unspecified-high。

- [ ] 145. 滚动升级与回滚验证
  Do: 在夹具集群滚动升级两镜像并验证零丢失（连接排空、任务不中断），再回滚到 15 的钉住镜像并验证旧回归仍通过。
  Red: `bash scripts/rollout-verify.sh` → `rollout-verify: rollback to the pinned image must pass the legacy regression`
  Min: 用 44 的候选双摘要、15 的已钉住旧版本与 80 的排空机制验证升级及回滚；146 在此之后复用部署夹具。回滚测试结束后恢复候选双摘要，不能让 37 在旧镜像上取样。
  Closes: GAP-8 | Dep: 44,15,80 | Blocks: 146,147
  Ref: PRD 7.3、14 章
  QA: + 升级零丢失、回滚后旧回归通过；- 回滚后旧回归失败则脚本非 0。Ev `.omo/evidence/omo-orchestration-platform-v1/task-145-rollout.txt`
  Commit: `test(ops): rolling upgrade and pinned rollback`
  Recommended task executor category: unspecified-high。

- [ ] 146. 版本偏斜兼容
  Do: 旧 Worker 镜像 + 新控制面、新 Worker + 旧控制面两种组合下，观测与派发契约都不破（版本协商字段缺失时按旧语义处理，不静默丢观测）。
  Red: `bash scripts/skew-verify.sh` → `skew-verify: an old worker must not lose observations`
  Min: 复用 145 的部署夹具与 83 的接收器。
  Closes: GAP-3 | Dep: 145,83 | Blocks: 37,143
  Ref: PRD 7.3；M0 §5
  QA: + 两种偏斜各跑通；- 观测被静默丢弃时脚本失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-146-skew.txt`
  Commit: `test(ops): version skew compatibility`
  Recommended task executor category: unspecified-high。

- [ ] 147. 回滚触发条件与自动停点
  Do: 定义并实现回滚判定（错误率、迁移失败、演练阈值），命中即停止推进并保留现场（不自动回滚终态数据）；判定结果写入证据。
  Red: `bash scripts/rollback-gate.sh` → `rollback-gate: a failing migration must stop the rollout`
  Min: 复用 142 的阈值与 145 的脚本。
  Closes: GAP-8 | Dep: 142,145 | Blocks: 39
  Ref: PRD 14 章；15.3
  QA: + 三类触发各自停点正确；- 命中后继续推进断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-147-rollback-gate.txt`
  Commit: `feat(ops): rollback gate with hard stop`
  Recommended task executor category: unspecified-high。

- [ ] 148. 老化夹具：过期数据与回放
  Do: 提供老化夹具（超保留期事件、有过期标记的产物索引、跨水位客户端），断言回放返回 `retention_reset` 后补保留的语义事件。获准成员为已过保留期的产物请求链接得到 410 `artifact_expired` 且无链接；不存在的 ID 才是 404。已签发 URL 的到期取件由 107 在对象端验证。
  Red: `go test ./internal/gates -run '^TestAgingFixture$' -count=1` → `an aged client below the watermark must receive retention_reset`
  Min: 复用 46 的清理与 107 的下载语义。
  Closes: GAP-6 | Dep: 46,107,64 | Blocks: 44
  Ref: PRD 13.3
  QA: + 老化夹具三条断言通过；- 已删产物返回 200 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-148-aging.txt`
  Commit: `test(events): aging fixture`
  Recommended task executor category: unspecified-low。

- [ ] 149. M2 回归：Worker 已丢失且无法确认时按签收规则失败
  Do: 控制面重启且原 Worker 无法确认（Pod 已消失或身份不可验证）：任务按 M0 签收规则失败，不得启动替代执行，执行计数不增加；失败原因与证据可读。
  Red: `go test ./internal/gates -run '^TestM2RestartWithLostWorkerFails$' -count=1` → `an unconfirmable execution must fail without a second execution`
  Min: 复用 93 的回执恢复与 14 的孤儿清理；不新增替代派发路径。
  Closes: GAP-1 | Dep: 93,111 | Blocks: 114
  Ref: M0 §3、§5；PRD 15.2 门槛 3；PRD FR-21
  QA: + 任务收敛为失败、执行计数仍为 1；- 重启后出现第二次执行断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-restart-lost.json`
  Commit: `test(gates): M2 lost worker fails without re-execution`
  Recommended task executor category: unspecified-high。

- [ ] 150. 平台管理员读取非敏感的设置摘要
  Do: `GET /api/v1/platform/settings` 只返回集群标识、批准的资源档位和策略摘要。按可信部署身份识别平台管理员，不接受由项目角色推断的平台权限，不开放修改设置的路由。
  Red: `go test ./internal/api -run '^TestPlatformSettingsIsAdminReadOnly$' -count=1` → `authorized administrator must receive the read-only settings projection`
  Min: 通过已验证身份读部署配置的白名单字段，与 29 的审计检索权限分别判定。
  Closes: GAP-9 | Dep: 134 | Blocks: 115,128
  Ref: M0 §1、§2 的 `GET /platform/settings`（主管任务 35）。
  QA: + 平台管理员无项目成员资格也能得到 200，摘要中没有密钥；- 只获准查审计的合规身份或普通项目成员得到 403，无设置数据。Ev `.omo/evidence/omo-orchestration-platform-v1/task-150-settings-api.txt`
  Commit: `feat(api): expose read-only settings to platform administrators`
  Recommended task executor category: deep-low。

- [ ] 151. 五十写者游标仍连续
  Parent: 6
  Do: 用 50 条独立连接并发追加同一任务事件，提交的游标恰为 1..50 无空洞；夹具不得使用 `SetMaxOpenConns(1)`，否则竞争退化为串行。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/events -run '^TestCursorFiftyWriters$' -count=1` → `fifty concurrent appends must commit cursors 1..50 without gaps`
  Min: 复用 6 的实现，只把夹具换成 50 条独立连接。
  Closes: GAP-2 | Dep: 6 | Blocks: —
  Ref: M0 §5；PRD FR-23
  QA: + 50 个游标连续且无重复；- 换成共享单连接夹具后断言不再能探测竞争，记录为反例。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-151-cursor50.txt`
  Commit: `test(events): fifty writer cursor continuity`
  Recommended task executor category: deep-low。

- [ ] 152. 项目详情仅成员可读
  Parent: 8
  Do: `GET /api/v1/projects/{projectId}` 只对项目成员返回配额、模板版本、成员与最近任务；非成员 403 且响应体不含项目字段。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/api -run '^TestProjectDetailMemberOnly$' -count=1` → `non-member must not read project detail`
  Min: 复用 8 的只读 handler 与 28 注入的授权层。
  Closes: GAP-1 | Dep: 8 | Blocks: —
  Ref: M0 §2；PRD FR-2
  QA: + 成员读到完整详情；- 非成员 403 且无字段泄露。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-152-project-detail.txt`
  Commit: `test(api): project detail restricted to members`
  Recommended task executor category: deep-low。

- [ ] 153. 仓库写锁排队原因
  Parent: 10
  Do: 并发写同一仓库时排队原因为 `repo_write_lock`，并带持有者 taskId；解除后才能准入。
  Red: `go test ./internal/admission -run '^TestQueueReasonByRepoLock$' -count=1` → `a repo already being written must queue with repo_write_lock and its holder`
  Min: 复用 10 的判定函数与 73 的原因落库。
  Closes: GAP-4 | Dep: 10 | Blocks: —
  Ref: M0 §2、§4；PRD FR-14
  QA: + 原因与持有者 taskId 同时可见；- 锁未释放仍准入时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-153-lock.txt`
  Commit: `test(admission): repo write lock queue reason`
  Recommended task executor category: deep-low。

- [ ] 154. 孤儿清理不重写终态
  Parent: 14
  Do: 清理孤儿 Pod 时已提交终态不被改写，孤儿 attempt 收敛为 `abandoned`/`lost` 并发对应事件。
  Red: `go test ./internal/reconcile -run '^TestOrphanCleanupNoTerminalRewrite$' -count=1` → `startup must not rewrite a committed terminal state`
  Min: 复用 14 的启动扫描与 UID 前置删除。
  Closes: GAP-3 | Dep: 14 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 孤儿被删且终态与终态事件不变；- 重写终态断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-154-orphan.txt`
  Commit: `test(reconcile): orphan cleanup never rewrites a terminal state`
  Recommended task executor category: deep-low。

- [ ] 155. 安全参数覆盖被拒
  Parent: 20
  Do: 覆盖 `WORKER_API_TOKEN` 等安全参数返回 422 `invalid_security_override`，不写任务、不建 Pod。
  Red: `go test ./internal/api -run '^TestSecurityOverride$' -count=1` → `overriding a security parameter must return invalid_security_override`
  Min: 复用 20 的共享校验器。
  Closes: GAP-4 | Dep: 20 | Blocks: —
  Ref: M0 §2、§6；PRD FR-8
  QA: + 422 且零任务零 Pod；- 覆盖被接受时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-155-security.txt`
  Commit: `test(api): security overrides rejected`
  Recommended task executor category: deep-low。

- [ ] 156. 回调白名单外被拒
  Parent: 20
  Do: `callbackUrl` 不在项目白名单返回 422 且不写任务；合法请求持久化回调目标标识而非完整地址。
  Red: `go test ./internal/api -run '^TestCallbackAllowlist$' -count=1` → `a callback url outside the project allowlist must be rejected`
  Min: 复用 20 的校验器；回调目标标识随提交一起写入，不依赖终态回调单元。
  Closes: GAP-4 | Dep: 20 | Blocks: —
  Ref: M0 §2；PRD FR-8
  QA: + 合法请求落库目标标识；- 白名单外被接受时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-156-callback.txt`
  Commit: `test(api): callback allowlist enforced`
  Recommended task executor category: deep-low。

- [ ] 157. attempts 分页语义
  Parent: 30
  Do: `GET /api/v1/tasks/{taskId}/attempts` 按 `after` 排他、`limit` 1–500、默认 100 分页，越界 422 `invalid_request`。
  Red: `go test ./internal/api -run '^TestAttemptsPagination$' -count=1` → `an out-of-range limit must be rejected`
  Min: 复用 30 的只读查询。
  Closes: GAP-4 | Dep: 30 | Blocks: —
  Ref: M0 §2；PRD FR-36
  QA: + 三页拼接与一次全量查询结果相等；- `limit=501` 返回 422。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-157-attempts.txt`
  Commit: `feat(api): attempt pagination`
  Recommended task executor category: deep-low。

- [ ] 158. events 分页无缺口
  Parent: 30
  Do: `GET /api/v1/tasks/{taskId}/events` 按游标分页，跨页拼接无重复无缺口。
  Red: `go test ./internal/api -run '^TestEventsPagination$' -count=1` → `paging events by cursor must not skip or duplicate a seq`
  Min: 复用 30 的只读查询与 5 的游标。
  Closes: GAP-4 | Dep: 30 | Blocks: —
  Ref: M0 §2；PRD FR-22
  QA: + 分页拼接与全量一致；- 边界 seq 重复或缺失时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-158-events.txt`
  Commit: `feat(api): event pagination by cursor`
  Recommended task executor category: deep-low。

- [ ] 159. 镜像拉取失败归启动段
  Parent: 30
  Do: 镜像拉取失败的任务按 91 唯一的触发集合（`ErrImagePull`/`InvalidImageName`，`ImagePullBackOff` 属拉取中不得判失败）从 `queued` 直接进入 `failed_start`（`image_pull_failed`），从未进入 `starting`；诊断把失败归到启动段并读取 91 持久化的 `image`、`container` 与脱敏 `reason`，该段耗时为 null（因为从未启动），不得写成 0。
  Red: `go test ./internal/api -run '^TestImagePullFailureIsStartupSegment$' -count=1` → `an image pull failure must be attributed to the startup segment with image name, reason and a null duration`
  Min: 复用 30 的四段与 91 持久化的诊断字段；不另设镜像失败触发条件。
  Closes: GAP-4 | Dep: 30,90,91 | Blocks: —
  Ref: M0 §2、§4；PRD FR-36
  QA: + 失败段为启动、含镜像名、容器名与脱敏原因、耗时为 null；- 把它记成外部依赖段、写成 0 耗时、落在终态 `failed`、或原因中出现凭据时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-159-imagefail.txt`
  Commit: `feat(api): classify image pull failures as startup segment`
  Recommended task executor category: deep-low。

- [ ] 160. 每任务至多一次接受
  Parent: 48
  Do: `task_reviews` 唯一键为 `UNIQUE (task_id, decision) WHERE decision = 'accepted'`，同一任务两次接受被拒。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestSingleAcceptedReviewPerTask$' -count=1` → `a task must not be accepted twice`
  Min: 复用 48 的部分唯一索引 DDL。
  Closes: GAP-1 | Dep: 48 | Blocks: —
  Ref: M0 §2、§5；PRD FR-51
  QA: + 第二次接受被约束拒绝；- 删除索引后断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-160-review-unique.txt`
  Commit: `test(testdb): single accepted review per task`
  Recommended task executor category: deep-low。

- [ ] 161. 控制面外的直接写被拒
  Parent: 55
  Do: 只有控制面角色能写任务表，直接使用客户端凭据写入被拒。
  Red: `go test ./internal/testdb -run '^TestDirectClientWriteDenied$' -count=1` → `a direct client write to the task table must be denied`
  Min: 复用 55 的角色授权脚本。
  Closes: GAP-1 | Dep: 55 | Blocks: —
  Ref: M0 §5；PRD FR-46
  QA: + 控制面写入成功、直写失败；- 放宽角色后断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-161-writedeny.txt`
  Commit: `test(testdb): direct client writes denied`
  Recommended task executor category: deep-low。

- [ ] 162. 登记签收的五条命令边
  Parent: 57
  Do: 在 57 的边表机制上登记签收的五条边（`recorded→accepted`、`accepted→applied`、`applied→completed`、`applied→unknown`、`accepted→rejected`），五条边逐条可推进，表外边仍被拒。
  Red: `go test ./internal/store -run '^TestCommandEdgeAccepted$' -count=1` → `applied→unknown must be accepted once the signed edges are registered`
  Min: 在 57 的机制上登记五条签收边；表外边继续由 57 的默认拒绝覆盖。
  Closes: GAP-3 | Dep: 57 | Blocks: 188
  Ref: M0 §3；PRD FR-29
  QA: + 五条边逐条通过；- 任一条签收边被默认拒绝、或表外边被接受时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-162-cmdedge.txt`
  Commit: `feat(store): register the signed command edges`
  Recommended task executor category: deep-low。

- [ ] 163. 保留期重置回放
  Parent: 64
  Do: 客户端游标低于保留水位时先收到 `retention_reset`（带 `through_cursor`），再补保留的语义事件。
  Red: `go test ./internal/sse -run '^TestRetentionResetReplay$' -count=1` → `a client below the watermark must receive retention_reset first`
  Min: 复用 64 的回放路径与水位读取。
  Closes: GAP-2 | Dep: 64 | Blocks: —
  Ref: M0 §5；PRD FR-24
  QA: + 首帧恒定 reset；- 跳过 reset 直接推事件时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-163-reset.txt`
  Commit: `test(sse): retention reset replay`
  Recommended task executor category: deep-low。

- [ ] 164. 项目配额上限
  Parent: 65
  Do: 活动项目数达到配额上限（2）时第三个创建被拒 422，且不写项目、成员或审计。
  Red: `go test ./internal/api -run '^TestProjectLimit$' -count=1` → `creating a third active project must be rejected`
  Min: 复用 65 的事务内计数检查。
  Closes: GAP-1 | Dep: 65 | Blocks: —
  Ref: M0 §2；PRD FR-2
  QA: + 第二个成功、第三个 422；- 计数在事务外读取导致并发超额时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-164-limit.txt`
  Commit: `test(api): project quota limit`
  Recommended task executor category: deep-low。

- [ ] 165. 模板映射读写
  Parent: 67
  Do: `GET`/`POST /api/v1/projects/{projectId}/templates` 读写模板映射，`POST` 幂等且只接受已校验 v3 模板引用，未校验引用 422。
  Red: `go test ./internal/api -run '^TestTemplateMapping$' -count=1` → `an unvalidated template reference must be rejected`
  Min: 复用 67 的两条路由；只接受模板表中已置校验标记的 v3 引用（标记由 22 写入，缺标记即视为未校验）。
  Closes: GAP-9 | Dep: 67 | Blocks: —
  Ref: M0 §2；PRD FR-11
  QA: + 幂等 POST 后映射列表稳定；- 接受未校验引用时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-165-template.txt`
  Commit: `feat(api): template mapping read-write`
  Recommended task executor category: deep-low。

- [ ] 166. 幂等键内容冲突
  Parent: 68
  Do: 同键不同内容返回 409 `idempotency_conflict`，且不创建第二个任务。
  Red: `go test ./internal/api -run '^TestIdempotencyConflict$' -count=1` → `a replayed key with a different fingerprint must return idempotency_conflict`
  Min: 复用 68 的 `UNIQUE(project_id, idempotency_key)` 与指纹比较。
  Closes: GAP-1 | Dep: 68 | Blocks: —
  Ref: M0 §2、§6；PRD FR-13
  QA: + 409 且任务计数不变；- 不同内容被当作重放时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-166-idem-conflict.txt`
  Commit: `test(api): idempotency conflict`
  Recommended task executor category: deep-low。

- [ ] 167. 缺幂等键
  Parent: 68
  Do: 缺 `Idempotency-Key` 返回 400 `missing_idempotency_key`，不创建任务。
  Red: `go test ./internal/api -run '^TestMissingIdempotencyKey$' -count=1` → `a submission without an idempotency key must return missing_idempotency_key`
  Min: 复用 68 的受理前置检查。
  Closes: GAP-1 | Dep: 68 | Blocks: —
  Ref: M0 §2、§6；PRD FR-13
  QA: + 400 且零任务；- 缺键被当作随机键受理时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-167-idem-missing.txt`
  Commit: `test(api): missing idempotency key`
  Recommended task executor category: deep-low。

- [ ] 168. 基线提交解析
  Parent: 69
  Do: `baseCommit` 解析失败返回 422 `invalid_base_commit` 且不创建任务；成功时持久化解析后的基线。
  Red: `go test ./internal/api -run '^TestBaseCommitResolve$' -count=1` → `an unresolvable baseCommit must be rejected`
  Min: 复用 69 的事务内解析。
  Closes: GAP-1 | Dep: 69 | Blocks: —
  Ref: M0 §2；PRD FR-8
  QA: + 成功任务存解析后基线；- 解析失败仍建任务时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-168-basecommit.txt`
  Commit: `test(api): baseCommit resolution`
  Recommended task executor category: deep-low。

- [ ] 169. 任务详情字段完整
  Parent: 71
  Do: `GET /api/v1/tasks/{taskId}` 返回三条截止时间或 null、排队原因与位置、模板版本，缺字段用 null 不用零值。
  Red: `go test ./internal/api -run '^TestTaskDetail$' -count=1` → `an unset deadline must serialize as null rather than zero`
  Min: 复用 71 的只读 handler。
  Closes: GAP-4 | Dep: 71 | Blocks: —
  Ref: M0 §2、§4；PRD FR-15
  QA: + 未设截止为 null；- 用零值代替 null 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-169-detail.txt`
  Commit: `test(api): task detail fields`
  Recommended task executor category: deep-low。

- [ ] 170. 运行超时保留 active attempt
  Parent: 76
  Do: 运行截止到点后任务落 `failed`（`execution_timeout`），`active` attempt 保留到 `active→aborted` 才收敛。
  Red: `go test ./internal/admission -run '^TestRunTimeoutKeepsActive$' -count=1` → `run timeout must keep the active attempt until abort proof`
  Min: 复用 76 的租约规则与 57 的边表。
  Closes: GAP-4 | Dep: 76 | Blocks: —
  Ref: M0 §4；PRD FR-15
  QA: + 超时后 attempt 仍在、停止后收敛；- 超时立即清 attempt 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-170-runstop.txt`
  Commit: `test(admission): run timeout keeps the attempt`
  Recommended task executor category: deep-low。

- [ ] 171. 迟到 Pod 清理
  Parent: 78
  Do: 已撤销或迟到出现的 Pod 至多被认领一次并清理，不执行、不新建 attempt。
  Red: `go test ./internal/dispatch -run '^TestLateCreateCleanup$' -count=1` → `a late pod must be claimed once and cleaned without execution`
  Min: 复用 78 的 UID 前置清理。
  Closes: GAP-3 | Dep: 78 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 零次执行且单次认领；- 二次认领时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-171-late.txt`
  Commit: `test(dispatch): late pod cleanup`
  Recommended task executor category: deep-low。

- [ ] 172. 门槛 2 断线续传驱动
  Parent: 81
  Do: `controlplane/internal/gates` 的门槛 2 驱动：客户端断线后用 `lastEventId` 续传，无重无漏，可单独运行并留证据。
  Red: `go test ./internal/gates -run '^TestGate2$' -count=1` → `gate driver TestGate2 not implemented`
  Min: 复用 7 的续传实现，不新增产品行为。
  Closes: GAP-2 | Dep: 81 | Blocks: —
  Ref: PRD 15.2 门槛 2；M0 §5
  QA: + 驱动单独可跑并产出证据文件；- 破坏续传语义后驱动变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): gate 2 resume driver`
  Recommended task executor category: deep-low。

- [ ] 173. 门槛 5 隔离与凭证边界
  Parent: 81
  Do: 门槛 5 驱动：Pod 内拿不到控制面凭证、跨项目不可见，可单独运行并留证据。
  Red: `go test ./internal/gates -run '^TestGate5$' -count=1` → `gate driver TestGate5 not implemented`
  Min: 复用 79 的隔离实现，不新增产品行为。
  Closes: GAP-5 | Dep: 81 | Blocks: —
  Ref: PRD 15.2 门槛 5；M0 §1
  QA: + 驱动单独可跑并产出证据；- 把凭证注入 Pod 后驱动变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): gate 5 isolation driver`
  Recommended task executor category: deep-low。

- [ ] 174. 上游断点边界
  Parent: 85
  Do: 上游断点持久化为 `source_gap`，边界可以是已知区间或 null，两者都能回放。
  Red: `go test ./internal/api -run '^TestSourceGapBounds$' -count=1` → `a source gap with an unknown bound must still be replayable`
  Min: 复用 85 的 `(subscriptionId, sourceSeq)` 唯一约束。
  Closes: GAP-2 | Dep: 85 | Blocks: —
  Ref: M0 §5；PRD FR-24
  QA: + 已知与 null 边界各回放一次；- 以源序号去重丢事件时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-174-gapbounds.txt`
  Commit: `test(api): source gap bounds`
  Recommended task executor category: deep-low。

- [ ] 175. 镜像等待保持排队
  Parent: 90
  Do: 镜像仍在拉取时任务保持 `queued` 且原因为 `image_pending`，不是终态，原因解除后清零并记一次原因变化事件。
  Red: `go test ./internal/reconcile -run '^TestImagePendingReason$' -count=1` → `an in-progress pull must stay queued with image_pending`
  Min: 复用 90 的原因与事件机制。
  Closes: GAP-4 | Dep: 90 | Blocks: —
  Ref: M0 §4；PRD FR-14、FR-36
  QA: + 拉取中保持排队、解除后清零；- 把拉取中当失败时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-175-imagepending.txt`
  Commit: `test(reconcile): image pending keeps queueing`
  Recommended task executor category: deep-low。

- [ ] 176. 超时清理需停止证明
  Parent: 93
  Do: 超时或已撤销的 Pod 以 UID 为前置清理，取得停止证据后才释放租约。
  Red: `go test ./internal/reconcile -run '^TestTimeoutCleanupStopProof$' -count=1` → `an unconfirmed pod must not release its lease`
  Min: 复用 93 的清理与 74 的租约规则。
  Closes: GAP-3 | Dep: 93 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 无停止证据时不释放；- 直接释放租约时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-176-stopproof.txt`
  Commit: `test(reconcile): cleanup requires stop proof`
  Recommended task executor category: deep-low。

- [ ] 177. 终态关闭 attempt
  Parent: 93
  Do: 任务落终态后对应 attempt 关闭，不再接受新回执。
  Red: `go test ./internal/reconcile -run '^TestAttemptClosure$' -count=1` → `a closed attempt must reject new receipts`
  Min: 复用 93 的终态仲裁。
  Closes: GAP-3 | Dep: 93 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 关闭后回执被拒；- 关闭后仍可写入时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-177-closure.txt`
  Commit: `test(reconcile): attempt closure`
  Recommended task executor category: deep-low。

- [ ] 178. 终态任务取消返回原状态
  Parent: 103
  Do: 对任一已终态任务（包括 `cancelled`）用新 `commandId` 发起取消：只返回原终态与 `terminal_reason`，不产生新动作、不写新事件、不改写原因。
  Red: `go test ./internal/api -run '^TestCancelTerminalReturnsOriginalState$' -count=1` → `cancelling a terminal task must return its original state and start no action`
  Min: 复用 103 的仲裁前置判断与本项目的终态读取；本行实现终态短路的只读回执。
  Closes: GAP-4 | Dep: 103 | Blocks: —
  Ref: M0 §2、§3；PRD FR-28。
  QA: + 终态 `succeeded` 与 `cancelled` 两种情况都原样返回、事件数不变、无内部取消下发；- 返回新终态、新事件或改写 `terminal_reason` 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-178-terminal-cancel.txt`
  Commit: `feat(api): return the original state when cancelling a terminal task`
  Recommended task executor category: deep-low。

- [ ] 179. 记录 Worker 拒绝回执
  Parent: 104
  Do: Worker 明确拒绝命令时走 `accepted→rejected` 并带原因，追加恰一条 `command_rejected`，回执可读且不再重投。
  Red: `go test ./internal/api -run '^TestCommandRejected$' -count=1` → `a rejected command must carry its reason and never be redelivered`
  Min: 复用 24 的五条边推进与 162 的边表；本行实现 Worker 拒绝的接收、`reject_reason` 落库与停止重投。
  Closes: GAP-3 | Dep: 104,188 | Blocks: 189
  Ref: M0 §3、§5（`command_rejected` 冻结事件名）；PRD FR-28、FR-29。
  QA: + 拒绝原因可取回、`command_rejected` 恰一条且零重投；- 拒绝后重投或事件缺失时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-179-cmdrej.txt`
  Commit: `feat(api): record the worker rejection receipt`
  Recommended task executor category: deep-low。

- [ ] 180. 登出吊销当前 jti
  Parent: 133
  Do: `POST /api/v1/auth/logout` 吊销当前 jti，之后同一访问令牌被拒。
  Red: `go test ./internal/authz -run '^TestLogoutRevokes$' -count=1` → `a logged-out access token must be rejected`
  Min: 复用 133 的令牌存储与吊销表。
  Closes: GAP-9 | Dep: 133 | Blocks: —
  Ref: M0 §2；PRD FR-46
  QA: + 登出后 401；- 登出后仍可用时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-180-logout.txt`
  Commit: `test(authz): logout revokes the jti`
  Recommended task executor category: deep-low。

- [ ] 181. 当前主体与角色
  Parent: 133
  Do: `GET /api/v1/auth/me` 返回当前主体标识与角色，不含任何密钥或令牌内容。
  Red: `go test ./internal/authz -run '^TestMe$' -count=1` → `the me endpoint must return the principal and roles only`
  Min: 复用 133 的中间件注入。
  Closes: GAP-9 | Dep: 133 | Blocks: —
  Ref: M0 §2；PRD FR-46
  QA: + 字段恰为主体与角色；- 响应含令牌或密文时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-181-me.txt`
  Commit: `test(authz): me endpoint`
  Recommended task executor category: deep-low。

- [ ] 182. 摘要不符不登记
  Parent: 105
  Do: 对象回读摘要或字节数与预期不符时，不登记索引、不发 `artifact_ready`，并记录失败原因。
  Red: `go test ./internal/api -run '^TestArtifactDigestMismatchBlocksRegistration$' -count=1` → `a digest mismatch must leave no registration row and no artifact_ready event`
  Min: 复用 105 的存储边界确认。
  Closes: GAP-10 | Dep: 105 | Blocks: —
  Ref: PRD FR-33；M0 §7
  QA: + 索引与事件计数均为零；- 摘要不符仍登记时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-182-artifact-mismatch.txt`
  Commit: `test(api): digest mismatch blocks registration`
  Recommended task executor category: deep-low。

- [ ] 183. 重复登记冲突
  Parent: 105
  Do: 同 `(taskId, attemptId, kind)` 第二次登记返回 409 `state_conflict`，不覆盖已登记内容、不追加第二条事件。
  Red: `go test ./internal/api -run '^TestArtifactDuplicateRegistrationConflicts$' -count=1` → `a second registration for the same task attempt and kind must conflict`
  Min: 复用 105 的唯一约束与事务。
  Closes: GAP-10 | Dep: 105 | Blocks: —
  Ref: PRD FR-33；M0 §6
  QA: + 409 且事件恰一条；- 覆盖写入时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-183-artifact-dup.txt`
  Commit: `test(api): duplicate artifact registration`
  Recommended task executor category: deep-low。

- [ ] 184. 签发前对象复核
  Parent: 107
  Do: 在 107 的签发路径之前用 HEAD 读取对象字节数与存储端 SHA-256（由 105 上传时写入校验和），与索引不一致时不签发链接、签发器零调用，返回 404 `not_found`（对象不可交付，不泄露索引内容，不占用 409 与 `state_conflict`），并写恰好一条审计，审计里记明不一致的字段。
  Red: `go test ./internal/api -run '^TestArtifactDownloadRefusesMismatchedObject$' -count=1` → `a stored size or digest mismatch must withhold the link, return not_found and audit once`
  Min: 复用 105 的索引与对象键；比对失败只写审计并短路签发，不改签收 §6 的错误码集合。
  Closes: GAP-10 | Dep: 107 | Blocks: —
  Ref: M0 §4；PRD FR-33、13.4
  QA: + 不一致时 404 `not_found`、无链接、签发器零调用、恰一条审计且审计含不一致字段；- 返回链接、返回 409/500、或审计缺失时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-184-artifact-verify.txt`
  Commit: `feat(api): verify the stored object before signing`
  Recommended task executor category: deep-low。

- [ ] 185. 签发有效期上限
  Parent: 107
  Do: 在签发器处把有效期截断为 `min(配置值, 900 秒)`，签发的到期时间因此永不超过 900 秒；不采用“拒绝签发”的另一种行为。
  Red: `go test ./internal/api -run '^TestArtifactDownloadCapsTtlAt900Seconds$' -count=1` → `the issued expiry must be clamped to at most 900 seconds`
  Min: 复用 107 的签发器参数，在签发前做一次上限截断；本行实现截断本身。
  Closes: GAP-10 | Dep: 107 | Blocks: —
  Ref: M0 §2；PRD FR-35、13.4
  QA: + 配置 3600 秒时到期时间与签发时刻差恰为 900 秒；- 直接透传配置值或拒绝签发时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-185-artifact-ttl.txt`
  Commit: `feat(api): clamp artifact link ttl to fifteen minutes`
  Recommended task executor category: deep-low。

- [ ] 186. 重复准入只扣减一次预留
  Parent: 73
  Do: 同一任务重复准入时配额与仓库锁的预留只扣减一次，不产生第二次扣减。
  Red: `go test ./internal/admission -run '^TestReserveOnce$' -count=1` → `a repeated admission must not reserve twice`
  Min: 复用 73 的事务内预留写入。
  Closes: GAP-4 | Dep: 73 | Blocks: —
  Ref: M0 §5；PRD FR-4、FR-18
  QA: + 两次准入后预留计数为 1；- 重复扣减时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-186-reserve.txt`
  Commit: `test(admission): reserve exactly once`
  Recommended task executor category: deep-low。

- [ ] 187. 补分类与 TTL 扫描的竞争
  Parent: 11
  Do: 补分类与 TTL 扫描并发时先提交者胜：补分类先提交则任务保持已分类且不发生超时拒绝；TTL 先提交则补分类被拒。
  Red: `go test ./internal/admission -run '^TestClassificationRaceFirstWins$' -count=1` → `a patch that commits first must keep the task classified while the TTL scan loses`
  Min: 复用 11 的任务行锁与 72 的事务。
  Closes: GAP-1 | Dep: 11,72 | Blocks: —
  Ref: M0 §3；PRD FR-7
  QA: + 两种提交顺序各得一次成功；- 双方都成功或都失败时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-187-race.txt`
  Commit: `test(admission): classification race first wins`
  Recommended task executor category: deep-low。

- [ ] 188. 命令每一步都写同名事件
  Parent: 24
  Do: 在命令记录与状态推进处写入 M0 §5 冻结的命令事件：记录时写 `command_recorded`，其后每条合法边写对应的 `command_accepted`、`command_applied`、`command_completed`、`command_unknown`、`command_rejected`。每次写入与命令行状态变更在同一事务提交，每条边恰好一条，不发未签收的事件名。
  Red: `go test ./internal/api -run '^TestCommandStepsEmitSameNamedEvent$' -count=1` → `recording a command must append command_recorded and every later edge must append its own event`
  Min: 复用 24 的命令记录事务与 162 的五条边表；事件名取自 M0 §5 冻结集合，不新增事件。
  Closes: GAP-3 | Dep: 24,162 | Blocks: 23,104,179
  Ref: M0 §5（命令事件名冻结）；PRD 9.3、FR-28、FR-29
  QA: + 记录与五条边各产生恰一条同名事件且与命令同事务提交；- 边成功但事件缺失、重复或出现未签收事件名时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-188-cmdevents.txt`
  Commit: `feat(api): emit command events at every step`
  Recommended task executor category: deep-low。

- [ ] 189. 命令被拒后任务回到 running
  Parent: 179
  Do: 已证实的取消命令被拒且未应用、同一 attempt 仍活跃时，在写 `command_rejected` 的同一事务里把任务从 `cancel_requested` 退回 `running`，并写一条带 `payload.transition` 与拒绝依据的 `progress_note`。证据不足或清理出错时保持 `cancel_requested`，不回退。
  Red: `go test ./internal/api -run '^TestRejectedCancelRevertsToRunning$' -count=1` → `a proven rejected cancel must revert the task to running in the same transaction`
  Min: 复用 179 的拒绝接收与 102 的停止证明前置；回退用 M0 §5 的 `progress_note` 迁移标记，不新增状态。
  Closes: GAP-3 | Dep: 179,102 | Blocks: —
  Ref: M0 §3（`cancel_requested→running` 仅限已证实拒绝且同一执行活跃）、§5；PRD FR-28
  QA: + 拒绝且仍有活跃执行时回到 `running`、迁移标记与拒绝依据同事务可查；- 证据不足却回退、或回退不写迁移标记时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-189-revert.txt`
  Commit: `feat(api): revert a proven rejected cancel to running`
  Recommended task executor category: deep-low。

- [ ] 190. cancel_requested 期间禁成功判定
  Parent: 101
  Do: 任务处于 `cancel_requested` 时，即使到达与 refs 相符的成功证据，也不生成 patch/report 交付、不发起终态回调，证据只进入取消对账。
  Red: `go test ./internal/api -run '^TestCancelRequestedBlocksDelivery$' -count=1` → `success evidence during cancel_requested must not produce a patch or a delivery callback`
  Min: 复用 60 的仲裁前置与 102 的取消对账；成功证据只落对账事实，不落交付事实。
  Closes: GAP-4 | Dep: 101,102 | Blocks: —
  Ref: M0 §3（已接受取消只走取消对账）；PRD FR-28
  QA: + 期间到达成功证据后没有 patch/report 产物、没有终态回调，证据仅在对账里可见；- 生成交付物或发出回调时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-190-blocksuccess.txt`
  Commit: `feat(api): block delivery while cancellation is requested`
  Recommended task executor category: deep-low。

- [ ] 191. cancel_requested 期间禁新 attempt
  Parent: 101
  Do: 任务处于 `cancel_requested` 时不再创建新 attempt，恢复路径与派发路径都不得写入新 attempt。
  Min: 复用 78 的派发前置与 60 的仲裁；在派发入口读任务当前状态拒绝。
  Red: `go test ./internal/api -run '^TestCancelRequestedBlocksNewAttempt$' -count=1` → `a cancellation in progress must not create a new attempt`
  Closes: GAP-4 | Dep: 101,78 | Blocks: —
  Ref: M0 §3；PRD FR-28
  QA: + 期间派发被拒且 attempt 计数不变；- 出现新 attempt 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-191-blockattempt.txt`
  Commit: `feat(api): refuse new attempts while cancellation is requested`
  Recommended task executor category: deep-low。

- [ ] 192. 清理失败留下可查的错误记录
  Parent: 102
  Do: 取消请求期间清理失败时，状态保持 `cancel_requested`、租约继续占用，并在同一路径追加一条不带迁移标记的 `progress_note`，内容含清理动作与脱敏后的失败原因。只使用冻结事件名，不新增事件。
  Red: `go test ./internal/api -run '^TestCleanupFailureIsRecorded$' -count=1` → `a failed cleanup must be recorded while the task stays cancel_requested`
  Min: 复用 102 的收敛前置与 5 的追加；只新增一条 `progress_note`，不新增状态或事件名。
  Closes: GAP-4 | Dep: 101,102 | Blocks: —
  Ref: M0 §2、§5（`progress_note` 冻结事件名）；PRD FR-28。
  QA: + 清理失败后状态仍为 `cancel_requested`、租约仍占用，SSE 流（7、18）能收到该条 `progress_note` 且原因已脱敏、不含凭据；- 状态被改写、租约被释放，或没有任何记录出现时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-192-cleanupfail.txt`
  Commit: `feat(api): record cleanup failures while cancelling`
  Recommended task executor category: deep-low。

## Final verification wave

> Runs in parallel after ALL todos. ALL must APPROVE. Surface results and wait for the user's explicit okay before declaring complete. The real-evidence release verdict (the production run of task 144's gate against .omo/evidence) runs only AFTER F1-F4 all approve; task 144 itself proves the gate logic with fixtures.

- [ ] F1. Plan compliance audit
  Verify every todo 1–192 is implemented or explicitly carried as a recorded exception, every GAP-1…GAP-10 closed by the named todo, and no Must-NOT violated. Allow only the three recorded P1/P2 exceptions: FR-35 controlled download, FR-49 cancel force-stop, and FR-8 `baseCommit` intake, persistence and checkout. Confirm FR-8 does not accept caller-supplied path allowlists or verification commands. Also confirm no todo was silently merged: the unit list must still contain 192 impl rows and every original task 1–46 must map to at least one row. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F1-compliance.md`. Recommended task executor category: unspecified-high.
- [ ] F2. Code quality review
  Review Go/TS diffs for duplicated state paths, swallowed errors, dead code, and test that cannot fail. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F2-quality.md`. Recommended task executor category: deep-low.
- [ ] F3. Real manual QA
  在隔离 QA 环境启动真实数据库（SQLite 测试库或可选本地 Postgres 容器，任务 4 的 `scripts/db-test.sh`）、Go 控制面和控制台，用控制面账号登录。先提交真实任务，观察时间线，运行中停止并重启控制面，验证按原游标续传。随后在真实浏览器中对以下八个页面逐个执行 1280px 和 390px 两档检查：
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
  阶段证据：在真实集群先阻住调度，使 Pod UID 已绑定但任务仍为 `queued`，再放开容量让同一 UID 调度并等到镜像可用或就绪证据，随后接单、运行至终态。以平台管理员或部署授权的合规只读身份（不是“授权运维”：项目负责人只能读本项目）调用 `GET /api/v1/audit` 查询 `state_transition`，按任务版本和游标核对事件回放中的 `payload.transition`。断言 `attempt_bound` 不带迁移标记、早于 `queued→starting` 的 `progress_note`，其后 `starting→running` 的 `task_started` 使用不同任务版本和游标。逐条确认起止状态相接、真实触发者有稳定标识、命令/观察/验证报告或持久化的脱敏事实能指回同一任务。并同时断言三条权限语义：写入后 60 秒内可检索到该条记录；项目负责人查询同一接口只得到本项目记录；普通项目成员得到 403 且无任何记录。记录缺失、证据串任务、越权可见或迟到观察改写终态均失败。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/stage-evidence.json`。
  查询路由：任务 30、43 完成后，以本项目成员的 JWT 请求真实 attempts 路由，将返回的 Pod 名和 UID 与实际已绑定 Pod 对照；用 `after/limit` 对真实 events 路由连续取两页，与已知事件按游标比对。再以无目标项目成员资格的另一项目 JWT 请求两个相同 URL，均返回 403，响应无尝试或事件数据。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-queries.json`。
  诊断浏览器验收：真实项目成员登录，在 1280px 和 390px 分别打开已完成任务与启动失败任务的详情。记录浏览器实际发出的诊断请求及 200 响应，逐项比对 UI 四段耗时与失败点；启动失败时运行段显示「未发生」。截图及脱敏 API/UI 对照关联到该宽度的任务详情验收，不记录 JWT。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-diagnostics.json`。
  管理员验收：用控制面签发的平台管理员 JWT 完成空库首项目创建（任务 65）后，浏览器打开平台设置并取得授权数据；普通项目成员访问相同页面及其数据接口被拒。证据记录发出的请求、状态码及角色，不记录 JWT。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/platform-admin.json`。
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
| IS-1 | 3（3、47–51）、5（5、56–60）、9（9、68–72）、12（12、77–78）、14（14、80–82）、16（16、88–93）、21、27（27、110–114）、42（42、96–99） | 任务 27 门槛 1 验证收到 202 后无 attempt 重启仍按原输入执行且仅启动一次，以及接单确认丢失后复用原会话；单元 77/78 验证创建回执丢失恰一个 Pod；任务 21 验证同内容重放与不同内容冲突 | `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`、`.omo/evidence/omo-orchestration-platform-v1/m2.json`、`.omo/evidence/omo-orchestration-platform-v1/task-21-idem.txt` |
| IS-2 | 5（5、56–60）、6（6、61–62）、7（7、63–64）、15（15、83–87）、18、27（27、110–114）、36（36、131）、37（37、138–140）、46（46、148） | 单元 83/84/85 验证跨订阅序号复用、重投去重和缺口；任务 113 验证真实 Worker 在 Go 停机期间产生的观测恢复后恰好入库并在 SSE 出现一次；单元 7/36 验证有序续传；单元 46/148 验证保留期重置 | `.omo/evidence/omo-orchestration-platform-v1/task-83-receipt.txt`、`.omo/evidence/omo-orchestration-platform-v1/m2.json`、`.omo/evidence/omo-orchestration-platform-v1/m2-idem.json` |
| IS-3 | 5（5、56–60）、16（16、88–93）、17（17、94–95）、29（29、117）、F3 | 单元 59 原子写迁移证据；F3 用授权审计查询与回放逐条核对真实任务每次阶段推进的触发者和证据；单元 17/94 与门槛 3 验证中止不判成功 | `.omo/evidence/omo-orchestration-platform-v1/F3-qa/transition-evidence.json`、`.omo/evidence/omo-orchestration-platform-v1/task-17-terminal.txt` |
| IS-4 | 3（3、47–51）、9（9、68–72）、10（10、73–74）、11（11、75–76）、16、22（22、100）、27（27、110–114）、30（30、118–119）、37（37、138–140） | 单元 75 验证无 attempt 的排队任务重启后按原截止时间超时；单元 76 验证运行超时且 Go 重启后原 Worker 仍被停掉；单元 90/37 验证真实容量排队及原 UID 恢复；单元 119 验证耗时与原因一致 | `.omo/evidence/omo-orchestration-platform-v1/task-75-queue-expire.txt`、`.omo/evidence/omo-orchestration-platform-v1/m2-capacity.json`、`.omo/evidence/omo-orchestration-platform-v1/m4.json` |
| IS-5 | 13（13、79）、25（25、105–107）、26（26、108–109）、31（31、120–121）、37（37、138–140）、42（42、96–99）、44（44、145–147） | 任务 37 核对发布版 Worker 的真实模型调用及非空产物；产物 hash 一致；人工接受计数 +1；驳回后的关联任务收到存档原因且原终态不变 | `.omo/evidence/omo-orchestration-platform-v1/drill-20.json`、`.omo/evidence/omo-orchestration-platform-v1/task-25-artifacts.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-31-review.txt` |
| IS-6 | 13、15（15、83–87）、16、20、28（28、115–116）、37、41、42、43（43、132–136）、44 | 任务 37 在发布版 Worker 验证可上报本 attempt、无法跨 attempt 或访问用户接口，且未注入控制面凭证；单元 79/89 验证 Pod 隔离与叶身份；单元 20/115/136 验证令牌覆盖及跨项目拒绝 | `.omo/evidence/omo-orchestration-platform-v1/task-89-leaf.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-20-tighten.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-136-authcode.txt` |
| IS-7 | 8（8、65–67）、28（28、115–116）、30（30、118–119）、32、33（33、122–123）、34（34、124–126）、35（35、127–130）、36（36、131）、43（43、132–136）、45（45、137）、F3 | 单元 65 从空库创建项目及首位负责人，单元 43/132 实测负责人授予提交和审阅权限；单元 126 接入四段诊断，F3 按真实角色验收八页 × 1280/390 并比对诊断页面和真实响应；单元 45 验证过期 JWT，单元 36 验证断线续传 | `.omo/evidence/omo-orchestration-platform-v1/task-65-create.txt`、`.omo/evidence/omo-orchestration-platform-v1/F3-qa/route-matrix.json`、`.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-diagnostics.json`、`.omo/evidence/omo-orchestration-platform-v1/task-36-sse.txt` |
