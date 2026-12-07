- [ ] 22. 模板 v3 校验与版本钉住
  Do: 只接受已校验的 v3 模板（`spec` 结构、`varSchema`、`tools`、`limits`），未通过校验的模板不能绑定；绑定写入 `template_id`、`template_version`、`template_hash` 三列。
  Red: `go test ./internal/api -run '^TestTemplateV3Validation$' -count=1` → `an invalid v3 spec must not be bindable`
  Min: 校验器 + 绑定写入；复用 67 的两条路由。
  Closes: GAP-10 | Dep: 67 | Blocks: 100,114
  Ref: M0 §6（模板 schema）；PRD FR-10
  QA: + 合法 v3 绑定三列齐备；- 缺 `limits` 的模板被拒且无绑定行。Ev `.omo/evidence/omo-orchestration-platform-v1/task-22-template.txt`
  Commit: `feat(api): validate v3 templates and pin bindings` | Category: deep-low。

- [ ] 100. 模板更新不漂移在飞任务
  Do: 已绑定任务在模板发布新版本后仍使用原 `template_version`/`template_hash` 执行；新提交才使用新版本；对比断言在飞任务读到的模板等于提交时钉住的三元组。
  Red: `go test ./internal/api -run '^TestPinnedTemplateDoesNotDrift$' -count=1` → `an in-flight task must keep its pinned template version`
  Min: 派发与执行只读钉住的三元组，不读模板最新版。
  Closes: GAP-10 | Dep: 22,47 | Blocks: 111
  Ref: PRD FR-10、FR-11
  QA: + 在飞任务不受新版本影响；- 读到最新版断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-100-pin.txt`
  Commit: `test(api): pinned template immutability` | Category: deep-low。

- [ ] 23. 取消排队任务：直接终止、零 attempt
  Do: `POST /api/v1/tasks/{taskId}/commands` 带 `type=cancel`：以空期望绑定记录命令，对 `queued` 任务在同一事务内原子转 `cancelled`（释放预留、发 `task_cancelled`），返回带 `commandId` 与状态的回执，审计行带同一 `commandId`；attempt 数前后都为 0。对 `needs_classification` 与 `starting` 返回 409 `state_conflict`，不写终态、不发事件。
  Cancellation contract（本组三个单元共同满足，逐条由各自断言验收）：`queued` 原子转为 `cancelled`（本单元）；`running` 先转为 `cancel_requested`（单元 101）；`cancel_requested` 只有确认停止后才转为 `cancelled`（单元 102）。
  Red: `go test ./internal/api -run '^TestCancelQueuedViaCommand$' -count=1` → `cancelling a queued task must go through the commands route and create no attempt`
  Min: 复用 59 的事务与 60 的仲裁。
  Closes: GAP-4 | Dep: 24,59,73,188 | Blocks: 102,119
  Ref: M0 §2（`POST /tasks/{taskId}/commands`，`type=cancel`）、§3；PRD FR-29、FR-28。
  QA: + 回执含 `commandId` 与终态、审计行同一 `commandId`、零 attempt，且事件序列恰为 `command_recorded→command_accepted→command_applied→command_completed` 加一条 `task_cancelled`；- 未分类与启动中返回 409 且无命令记录、无终态写入。Ev `.omo/evidence/omo-orchestration-platform-v1/task-23-cancel-queued.txt`
  Commit: `feat(api): cancel a queued task through the command route` | Category: deep-low。

- [ ] 101. 取消运行任务：先进入 cancel_requested
  Do: 对 `running` 任务，命令 `type=cancel` 先转 `cancel_requested` 并下发内部取消命令；不得直接写 `cancelled`。对 `starting` 发起取消的 409 由 23 负责；禁新 attempt 由 191 负责，禁成功判定由 190 负责。
  Red: `go test ./internal/api -run '^TestCancelRunningRequestsThenWaits$' -count=1` → `a running task must enter cancel_requested, not cancelled`
  Min: 复用 162 的命令边与 16、42 的内部取消入口 `POST /internal/attempts/{id}/cancel`；停止证明由 102 消费。
  Closes: GAP-4 | Dep: 23,104 | Blocks: 102,119
  Ref: M0 §3；PRD FR-28。
  QA: + 进入 `cancel_requested` 且无终态事件；- 直接写 `cancelled` 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-101-cancel-run.txt`
  Commit: `feat(api): request cancellation instead of forcing it` | Category: deep-low。

- [ ] 102. 停止证明后收敛为 cancelled
  Do: `cancel_requested` 只有确认停止后才转为 `cancelled`（`terminal_reason=cancelled`、发恰一条 `task_cancelled`、把该 attempt 记为 `aborted` 并发恰一条 `attempt_aborted`、释放租约）；未获原 UID 停止证据时保持 `cancel_requested` 并继续占用租约。
  Red: `go test ./internal/api -run '^TestCancelConvergesOnUidGoneWithoutAbortObserved$' -count=1` → `a vanished original uid without an aborted observation must still converge to cancelled and release the lease`
  Min: 复用 94 的中止语义与 74 的租约规则；停止证明只认原 UID 已停止。
  Closes: GAP-4 | Dep: 101,74,94 | Blocks: 119
  Ref: M0 §3；PRD FR-28
  QA: + 原 UID 消失而无 `aborted` 观测时同事务收敛、恰一条 `task_cancelled`、租约释放；- 仅收到删除回执或清理出错就提前收敛、或提前释放租约时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-102-cancel-proof.txt`
  Commit: `feat(api): converge cancellation on stop proof` | Category: deep-low。

- [ ] 103. 重复取消幂等
  Do: 任务处于 `cancel_requested` 时用新 `commandId` 再次取消：返回 200 并带当前状态，不第二次下发内部取消，也不写第二条带迁移标记的 `progress_note`。
  Red: `go test ./internal/api -run '^TestRepeatedCancelWhileRequestedIsNoop$' -count=1` → `a second cancel while cancel_requested must not dispatch or add a transition event`
  Min: 复用 60 的仲裁前置判断。
  Closes: GAP-4 | Dep: 102 | Blocks: 119
  Ref: M0 §2；PRD FR-28。
  QA: + 第二次取消返回 200 且内部取消下发次数仍为 1、迁移事件仍为 1；- 出现第二次下发或第二条迁移事件时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-103-cancel-idem.txt`
  Commit: `feat(api): ignore a repeated cancel while requested` | Category: deep-low。

- [ ] 24. 命令六态与幂等回执
  Do: `POST /api/v1/tasks/{taskId}/commands` 只走签收的五条边（`recorded→accepted`、`accepted→applied`、`applied→completed`、`applied→unknown`、`accepted→rejected`），同 `commandId` 重放返回同一回执；未知任务 404、跨项目 403。命令确认期限由签收列 `updated_at` 加代码常量 `commandConfirmWindow`（默认 60 秒，不写库、不进回执）计算，104 消费同一常量；对已终态任务的取消短路由 178 负责；边的完整性、同名事件与重放回执以外的语义分别由 162、188 负责。
  Red: `go test ./internal/api -run '^TestCommandSixStates$' -count=1` → `a replayed commandId must return the original receipt`
  Min: 复用 57 的 command 边表与 50 的关联约束。
  Closes: GAP-3 | Dep: 57,50 | Blocks: 101,107
  Ref: M0 §2（`POST /commands`）、§3（命令五态边：`recorded→accepted`、`accepted→applied`、`applied→completed`、`applied→unknown`、`accepted→rejected`）；PRD FR-29。
  QA: + 同 `commandId` 重放得到逐字段相同的回执；- 重放产生第二条回执或新命令记录时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-24-commands.txt`
  Commit: `feat(api): command lifecycle with idempotent receipts` | Category: deep-low。

- [ ] 25. 只列出指定任务的产物索引
  Do: 项目成员调用 `GET /api/v1/tasks/{taskId}/artifacts`，取得本任务的产物 ID、类型、字节数与 SHA-256；列表不返回私有对象地址或签名链接。路由归属 25；本组另一个签收入口 `GET /api/v1/artifacts/{artifactId}/download` 的鉴权和签发由单元 107 实现。
  Red: `go test ./internal/api -run '^TestArtifactIndexIsTaskScoped$' -count=1` → `task A index must not contain an artifact from task B in the same project`
  Min: 从任务确定所属项目，校验成员资格后按 taskId 读索引；不用列桶权限。
  Closes: GAP-10 | Dep: 3,9 | Blocks: 105,106,107,99
  Ref: M0 §2（两条产物路由）；PRD FR-33
  QA: + 给同项目 A/B 两任务存不同索引，查 A 只得到 A 且摘要与种子数据一致；- 另一项目成员查 A 得 403，不返回产物 ID、对象引用或摘要。Ev `.omo/evidence/omo-orchestration-platform-v1/task-25-artifacts.txt`
  Commit: `feat(api): list artifact metadata by task` | Category: deep-low。

- [ ] 105. 对象存储写入与摘要校验
  Do: 上传时把 SHA-256 作为对象校验和与元数据一并写入私有对象 `taskId/attemptId/{kind}`，回读校验字节数与摘要后，事务内登记索引与 `artifact_ready` 事件；`kind` 仅 `patch` / `report`。成功一次上传恰产生 1 条索引与 1 条事件且摘要相等；HEAD 能读回该 SHA-256，供 184 在签发前比对。
  Red: `go test ./internal/api -run '^TestArtifactRegisterAfterVerifiedUpload$' -count=1` → `a verified upload must leave exactly one index row and one artifact_ready event`
  Min: 在存储边界确认上传结果，数据库只存对象键、字节数和摘要；索引与事件使用同一数据库事务，不假设对象存储能参与该事务。
  Closes: GAP-10 | Dep: 25 | Blocks: 107,145
  Ref: PRD FR-33；M0 §7（对象存储）
  QA: + 事件与索引各一条且摘要相等，HEAD 读回的 SHA-256 与索引一致；- 上传未附带校验和、或 HEAD 读不回摘要时断言变红。失败路径由 182、183 分别断言。Ev `.omo/evidence/omo-orchestration-platform-v1/task-105-storage.txt`
  Commit: `feat(api): content-addressed artifact storage` | Category: deep-low。

- [ ] 106. 报告结构 v1 校验
  Do: 结构化报告按 v1 结构校验（`summary`、`filesChanged`、`checks`、`risks`、`nextSteps`），缺字段或类型错误拒绝登记并返回 422；合法报告可被详情读取。
  Red: `go test ./internal/api -run '^TestReportSchemaV1$' -count=1` → `a report missing checks must be rejected`
  Min: 结构定义 + 校验器；错误带字段路径。
  Closes: GAP-10 | Dep: 25 | Blocks: 131
  Ref: PRD FR-34；M0 §6
  QA: + 合法报告通过、缺字段被拒并指出路径；- 类型错误被放过断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-106-report.txt`
  Commit: `feat(api): validate report structure v1` | Category: deep-low。

- [ ] 107. 对获准成员签发限时的私有产物链接
  Do: `GET /api/v1/artifacts/{artifactId}/download` 校验所属项目成员身份与可用索引后，返回 presigned URL 与到期时间。控制面不代理文件字节；不记录完整签名 URL。非成员 403 无链接；授权域内未知 ID 404；有过期标记的索引 410 `artifact_expired`。对象与索引的一致性由 184 在签发前复核。
  Red: `go test ./internal/api -run '^TestArtifactDownloadIssuesScopedExpiringLink$' -count=1` → `authorized response must contain an expiring private URL rather than artifact bytes`
  Min: 复用 105 的私有对象键与索引，通过受控签发器授权单对象 GET；控制面签发响应不处理 `Range`；对象复核与 TTL 上限分别由 184、185 实现。
  Closes: GAP-10 | Dep: 25,105 | Blocks: 129,148
  Ref: M0 §2、§4、§6；PRD FR-33、FR-35、13.4。
  QA: + 访问签名 URL（对象存储端）读全量 200，字节数与 SHA-256 与 25 的索引、105 的事件相等；同一有效 URL 请求合法字节范围得 206，字节等于全量对应切片；- 跨项目请求签发得 403、签发器零调用；测试用短 TTL，到期用原 URL 取件被对象存储拒绝，不返回任何产物字节。Ev `.omo/evidence/omo-orchestration-platform-v1/task-107-download.txt`
  Commit: `feat(api): issue scoped expiring artifact URLs` | Category: deep-low。

- [ ] 26. 交付契约：不合并、不推送、终态回调
  Do: 交付只返回补丁与报告，不自动合并、不推送分支；webhook 仅在终态决策提交后触发一次，携带 `taskId`、终态、`terminal_reason`、产物摘要与事件游标。
  Red: `go test ./internal/api -run '^TestDeliveryDoesNotMergeOrPush$' -count=1` → `delivery must not push or merge`
  Min: 复用 95 的交付判定与 60 的仲裁。
  Closes: GAP-5 | Dep: 95,17 | Blocks: 108,109
  Ref: PRD FR-35/FR-42；M0 §3
  QA: + 无推送无合并、终态后一次回调；- 提前回调断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-26-delivery.txt`
  Commit: `feat(api): delivery without merge or push` | Category: deep-low。

- [ ] 108. 回调目标白名单与签名投递
  Do: 只投递到项目配置且已加白名单的 `callbackUrl`；请求带 HMAC 签名与时间戳，目标拒绝时按有界退避重试且不阻塞终态事务。
  Red: `go test ./internal/api -run '^TestCallbackAllowlistAndSigning$' -count=1` → `a non-allowlisted callback host must not be called`
  Min: 出站投递器 + 签名；失败只记审计。
  Closes: GAP-9 | Dep: 26 | Blocks: 109
  Ref: PRD FR-45；M0 §2（凭证与出向）
  QA: + 签名可验证、白名单外零请求；- 阻塞终态事务断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-108-callback.txt`
  Commit: `feat(api): allowlisted signed callbacks` | Category: deep-low。

- [ ] 109. 终态回调内容取自提交态
  Do: 回调内容只从已提交的终态行与事件游标构造（不读内存），重放同一终态得到同一载荷；`willRetry`、`aborted`、取消各自映射到正确终态与原因。
  Red: `go test ./internal/api -run '^TestCallbackPayloadFromCommittedState$' -count=1` → `the callback payload must come from the committed terminal row`
  Min: 复用 26/94 的终态原因映射。
  Closes: GAP-5 | Dep: 26,108,94,70 | Blocks: 137
  Ref: PRD FR-45；M0 §5
  QA: + 三种终态载荷正确、重放同载荷；- 从内存取状态断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-109-payload.txt`
  Commit: `feat(api): terminal callbacks from committed state` | Category: deep-low。

- [ ] 27. M2 回归：门槛 1 创建回执丢失
  Do: 在真实集群风格夹具上注入「创建回执丢失」，断言同一 attempt 名重发恰产生一个 Pod、零二次执行、任务进入正确终态。
  Red: `go test ./internal/gates -run '^TestGate1LostCreateReceipt$' -count=1` → `a lost create receipt must still yield exactly one pod`
  Min: 复用 78 的恢复与 81 的驱动骨架。
  Closes: GAP-3 | Dep: 81,78 | Blocks: 114
  Ref: PRD 15.2 门槛 1
  QA: + 恰一个 Pod、零二次执行；- 两个 Pod 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/gate1.json`
  Commit: `test(gates): gate 1 lost create receipt` | Category: unspecified-high。

- [ ] 110. M2 回归：门槛 2 断线续传
  Do: 客户端在游标 k 断线后重连，断言 `[k+1..n]` 无重无漏、心跳不占游标、`Last-Event-ID` 排他。
  Red: `go test ./internal/gates -run '^TestGate2ReconnectNoLoss$' -count=1` → `reconnect must deliver each cursor exactly once`
  Min: 复用 7/18/61 的实现。
  Closes: GAP-2 | Dep: 81,18,63 | Blocks: 114
  Ref: PRD 15.2 门槛 2
  QA: + 两段拼接等于全集；- 重连后丢一条断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/gate2.json`
  Commit: `test(gates): gate 2 reconnect without loss` | Category: unspecified-high。

- [ ] 111. M2 回归：重启中断后继续
  Do: 控制面重启而 Worker 仍在：断言接管原 attempt，不新建 attempt、不改 fence、不改 Pod UID、不改执行回执，执行计数保持 1；SSE 可回放断点前后事件。
  Red: `go test ./internal/gates -run '^TestM2RestartAdoptsLiveWorker$' -count=1` → `a restart must adopt the original attempt, fence and pod uid`
  Min: 复用 87/93/64。
  Closes: GAP-1 | Dep: 87,64,93 | Blocks: 114,149
  Ref: PRD 15.2 门槛 3；M0 §3、§5（认领原执行，无法确认时不得启动替代执行）
  QA: + 断点前后事件齐全、attempt/fence/UID/回执均不变且执行计数为 1；- 重启后新开 attempt 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-restart-adopt.json`
  Commit: `test(gates): M2 restart adopts the live worker` | Category: unspecified-high。

- [ ] 149. M2 回归：Worker 已丢失且无法确认时按签收规则失败
  Do: 控制面重启且原 Worker 无法确认（Pod 已消失或身份不可验证）：任务按 M0 签收规则失败，不得启动替代执行，执行计数不增加；失败原因与证据可读。
  Red: `go test ./internal/gates -run '^TestM2RestartWithLostWorkerFails$' -count=1` → `an unconfirmable execution must fail without a second execution`
  Min: 复用 93 的回执恢复与 14 的孤儿清理；不新增替代派发路径。
  Closes: GAP-1 | Dep: 93,111 | Blocks: —
  Ref: M0 §3、§5；PRD 15.2 门槛 3；PRD FR-21
  QA: + 任务收敛为失败、执行计数仍为 1；- 重启后出现第二次执行断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-restart-lost.json`
  Commit: `test(gates): M2 lost worker fails without re-execution` | Category: unspecified-high。

- [ ] 112. M2 回归：容量不足与排队收敛
  Do: 集群容量置零后提交，断言任务排队而非失败、原因 `cluster_capacity`、容量恢复后自动准入且只一个 attempt；排队超时后收敛为 `failed` 且不建 Pod。
  Red: `go test ./internal/gates -run '^TestM2CapacityQueue$' -count=1` → `zero capacity must queue, not fail`
  Min: 复用 10/75/90。
  Closes: GAP-4 | Dep: 75,90 | Blocks: 114
  Ref: PRD 15.2；FR-4
  QA: + 排队→准入→单 attempt；- 直接失败断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-capacity.json`
  Commit: `test(gates): M2 capacity queueing` | Category: unspecified-high。

- [ ] 113. M2 回归：幂等重投与观测重放
  Do: 同提交键重投 3 次 + 同 `deliveryId` 观测重投 3 次，断言一个任务、一个 attempt、事件无重复游标，SSE 全量可回放。
  Red: `go test ./internal/gates -run '^TestM2IdempotentReplay$' -count=1` → `replayed submissions and observations must not duplicate events`
  Min: 复用 21/68/83/84/85。
  Closes: GAP-1 | Dep: 21,68,83,84,85,63 | Blocks: 114
  Ref: PRD 15.2 门槛 4；M0 §4/§5
  QA: + 计数为 1/1 且游标连续；- 重复事件断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/m2-idem.json`
  Commit: `test(gates): M2 idempotent replay` | Category: unspecified-high。

- [ ] 114. M2 判定与证据汇总
  Do: 单条命令跑门槛 1/2/3/4 与模板钉住、请求收紧、15 表平价，输出 `m2.json`（`name/ok/evidence/taskId`）；任一失败阻止 M3 波并指出任务号。
  Red: `go test ./internal/gates -run '^TestM2Exit$' -count=1` → 未实现时 `m2.json not produced`
  Min: 复用 82 的聚合器。
  Closes: GAP-3 | Dep: 27,110,111,112,113,149,55,70,100,106 | Blocks: 122
  Ref: PRD 16 章 M2 行
  QA: + 全绿并留证据；- 单点破坏后判定失败且报任务号。Ev `.omo/evidence/omo-orchestration-platform-v1/m2.json`
  Commit: `test(gates): M2 exit verdict` | Category: unspecified-high。

- [ ] 28. 角色矩阵落地
  Do: `GET/POST/DELETE /api/v1/projects/{projectId}/members` 按签收词表 `owner / submitter / reviewer` 执行权限：成员管理（增删改角色）需 `owner`；`submitter` 与 `reviewer` 无成员管理权；越权返回签收码 403 `forbidden` 并写拒绝审计；平台管理员无该项目负责人身份时不能代授。
  Red: `go test ./internal/api -run '^TestMemberRoleMatrix$' -count=1` → `a submitter must not manage project members`
  Min: 授权层 + 三条成员路由（由夹具注入身份）。
  Closes: GAP-9 | Dep: 3,8 | Blocks: 115,116
  Ref: M0 §2（成员路由，角色词表 owner/submitter/reviewer）；PRD:669、PRD:767；M0 §6（403 `forbidden`）
  QA: + 三个签收角色各自允许/拒绝正确；- `submitter` 或 `reviewer` 成员管理成功断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-28-roles.txt`
  Commit: `feat(api): member role matrix` | Category: deep-low。

- [ ] 115. 跨项目拒绝矩阵
  Do: 对 M0 §2 签收路由常量中在第 5 波及以前已有主管单元的 24 条业务路由（不含第 6 波由 38 主管的 `/metrics/north-star`）逐条使用签收的身份及作用域：无授权主体请求项目资源为 403 `forbidden`，响应不含资源且有拒绝审计；`GET /projects` 按可见性过滤。两条签收例外按 29、30 验收，不得把“不是成员”当作全局拒绝条件：`GET /api/v1/audit` 的获准非成员身份可读其授权域，`GET /api/v1/tasks/{taskId}/diagnostics` 的获准 SRE 可读其授权域。north-star 的拒绝用例归 141。
  Red: `go test ./internal/api -run '^TestCrossProjectDenialMatrix$' -count=1` → `the denial matrix must list every registered project-scoped route exactly once`
  Min: 表驱动 + 路由清单常量；复用 28 的授权层。
  Closes: GAP-9 | Dep: 28,29,30,31,25,150 | Blocks: 116,117,136
  Ref: M0 §2（签收路由常量 25 条，其中 24 条由第 5 波及以前的主管单元覆盖，`GET /metrics/north-star` 由 141 覆盖）
  QA: + 矩阵与「签收常量减去排除表 `{GET /metrics/north-star → 141}`」逐条相等；- 除排除表外任一签收路由缺失、或排除表里出现签收常量之外的项时，矩阵失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-115-matrix.txt`
  Commit: `test(api): cross-project denial matrix` | Category: unspecified-high。

- [ ] 116. 成员变更审计与最后一次 owner 保护
  Do: 成员增删改必须写审计（actor、target、role、from/to）；移除最后一名 `owner` 返回 409 `state_conflict`（M0 §6：移除最后负责人用 `state_conflict`）；删除自己需二次确认参数。
  Red: `go test ./internal/api -run '^TestLastOwnerProtected$' -count=1` → `removing the last owner must return 409`
  Min: 复用 59 的事务写审计。
  Closes: GAP-9 | Dep: 28,115,59 | Blocks: 132
  Ref: PRD FR-2、FR-3
  QA: + 保护生效、审计齐全；- 撤销最后 owner 成功断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-116-owner.txt`
  Commit: `feat(api): protect the last owner and audit membership` | Category: deep-low。

- [ ] 29. 按调用者授权域检索审计记录
  Do: 唯一检索入口 `GET /api/v1/audit`。负责人限自己负责的项目；平台管理员和部署授权的合规只读身份限其授权域，无须成为目标项目成员。普通 `submitter`/`reviewer` 没有审计读取权。项目、任务、操作者、时间、动作过滤和游标分页只能缩小授权域。
  Red: `go test ./internal/api -run '^TestAuditQueryStaysInAuthorizedScope$' -count=1` → `authorized compliance reader without membership must receive only in-scope audit rows`
  Min: 复用 28 的负责人判断和可信部署授权，先确定可读项目集合，再查 59 的只增账本；无身份 401，无读取权或显式请求域外项目 403 `forbidden`。
  Closes: GAP-6 | Dep: 59,3,28 | Blocks: 133
  Ref: M0 §1（可信部署身份）、§2（`GET /audit`）；PRD FR-37。
  QA: + 在 A/B 各写一条已知审计：负责人 A 只见 A；无项目成员身份但获准查 B 的管理员或合规身份只见 B；- 普通成员查本项目与负责人查域外项目均 403，响应无记录，拒绝审计可由获准身份检索。Ev `.omo/evidence/omo-orchestration-platform-v1/task-29-audit.txt`
  Commit: `feat(api): query audit within the caller's authorized scope` | Category: deep-low。
