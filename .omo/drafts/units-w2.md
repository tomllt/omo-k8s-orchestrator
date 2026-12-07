- [ ] 8. 项目读取面：列表与详情
  Do: `GET /api/v1/projects` 返回调用者可见项目、各自运行中任务数与配额；不可见项目不出现。项目详情由 152。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/api -run '^TestProjectList$' -count=1` → `the project list must only contain projects the caller can see`
  Min: `internal/api/projects.go` 两条只读路由 + 授权调用（任务 28 的授权层由夹具注入）。
  Closes: GAP-1 | Dep: 3,49 | Blocks: 66,122
  Ref: M0 §2（`GET /projects`、`GET /projects/{projectId}`）；PRD 8.1
  QA: + 列表只含可见项目且计数与种子数据一致；- 不可见项目出现在列表时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-8-read.txt`
  Commit: `feat(api): project list and member-only detail` | Category: deep-low — 两条只读路由加一张表测试。

- [ ] 65. 原子创建项目与首位负责人
  Do: `POST /api/v1/projects` 在同一事务写项目、`project_members` 首位负责人与审计；`initialOwnerUserId` 未知返回 422 `invalid_initial_owner` 且不落任何行。配额上限由 164。
  Red: `go test ./internal/api -run '^TestProjectCreateAtomic$' -count=1` → `unknown initialOwnerUserId must write no rows`
  Min: 单事务插入项目 + owner + audit；`UNIQUE`/计数检查在事务内。
  Closes: GAP-1 | Dep: 8,49 | Blocks: 66,73,135
  Ref: M0 §2、§6（`invalid_initial_owner` 422）；PRD 8.1、FR-1
  QA: + 干净库创建首个项目同时得到 owner 与审计；- 未知 `initialOwnerUserId` 返回 422 且项目/成员/审计计数不变。Ev `.omo/evidence/omo-orchestration-platform-v1/task-65-create.txt`
  Commit: `feat(api): atomic project creation with first owner` | Category: deep-low。

- [ ] 66. `PATCH /projects/{projectId}` 版本守卫
  Do: 负责人携带 `If-Match` 更新；版本不匹配返回 409 `version_conflict`，成功则 `projects.version` 加一。
  Red: `go test ./internal/api -run '^TestProjectPatchIfMatch$' -count=1` → `stale If-Match must return version_conflict`
  Min: 单条更新 `WHERE id=$1 AND version=$2`。
  Closes: GAP-1 | Dep: 8,49,65 | Blocks: 73
  Ref: M0 §2（409 验收列）；PRD 8.1
  QA: + 正确版本更新成功且 version+1；- 陈旧版本返回 409 且无写入。Ev `.omo/evidence/omo-orchestration-platform-v1/task-66-patch.txt`
  Commit: `feat(api): versioned project patch` | Category: deep-low。

- [ ] 67. 凭证只写与模板映射
  Do: `PUT /api/v1/projects/{projectId}/credentials` 只写不读：`GET` 返回 405，`PUT` 响应体只含 `updatedAt` 且不回显密文。模板映射由 165。
  Red: `go test ./internal/api -run '^TestCredentialsWriteOnly$' -count=1` → `GET credentials must return 405`
  Min: 两条路由；凭证走加密列，响应体只含 `updatedAt`。
  Closes: GAP-9 | Dep: 8,49 | Blocks: 100,120
  Ref: M0 §2（`GET` 405 验收）；PRD 8.1、FR-10
  QA: + 写入后 `GET` 405、响应无密文；- 响应体出现密文时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-67-creds.txt`
  Commit: `feat(api): write-only credentials and template mapping` | Category: deep-low。

- [ ] 9. 提交事务：指纹 + 快照 + 首次事件 + 202
  Do: `POST /api/v1/projects/{projectId}/tasks` 在一个事务内写任务（`execution_input`、`submission_fingerprint`、`submitted_by` 来自已认证调用者）、首个事件、`queued_deadline`（首次入列）、`category` 为空时置 `needs_classification`；返回 202。**不创建 attempt**（FR-18 双事务覆盖）。
  Red: `go test ./internal/api -run '^TestSubmitCreatesDurableSnapshot$' -count=1` → `accepted submission must persist execution_input and fingerprint`
  Min: 提交事务复用 5 的 Append；配额/锁判定留给准入事务（10/12）。
  Closes: GAP-1 | Dep: 3,5,47 | Blocks: 68,69,71,72,73
  Ref: M0 §4（提交与幂等）、§3（队列截止时间）；PRD FR-18
  QA: + 202 后数据库任务含输入/指纹/提交者/首事件且零 attempt；- 事务内任一步失败则无任务无事件。Ev `.omo/evidence/omo-orchestration-platform-v1/task-9-submit.txt`
  Commit: `feat(api): atomic task submission with durable snapshot` | Category: deep-low。

- [ ] 68. 幂等键语义：重放、冲突、缺失
  Do: 同键同内容返回 200 并带 `Idempotent-Replay: true` 与同一任务；重放比较原始指纹，不重新解析默认值。冲突与缺键由 166、167。
  Red: `go test ./internal/api -run '^TestIdempotentReplay$' -count=1` → `a replayed key with the same fingerprint must return 200`
  Min: 依赖 `UNIQUE(project_id, idempotency_key)` 与指纹比较。
  Closes: GAP-1 | Dep: 9 | Blocks: 74,113
  Ref: M0 §4 幂等响应矩阵、§6（400 补充码）；PRD FR-43
  QA: + 重放返回同一任务且带重放标记；- 重放新建第二个任务时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-68-idem.txt`
  Commit: `feat(api): idempotency replay, conflict and missing key` | Category: deep-low。

- [ ] 69. 项目白名单与基线解析
  Do: 项目 `status`/白名单不允许时返回 403 `project_not_allowed` 并写拒绝审计、不创建任务。基线提交解析由 168。
  Red: `go test ./internal/api -run '^TestProjectNotAllowed403$' -count=1` → `a disallowed project must write a rejection audit and no task`
  Min: 复用 9 的事务前置检查；基线解析在提交事务内完成。
  Closes: GAP-1 | Dep: 9,65 | Blocks: 70
  Ref: M0 §2（403 `project_not_allowed`）、§6（422 `invalid_base_commit`）
  QA: + 403 且恰一条拒绝审计、零任务；- 白名单外仍创建任务时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-69-allow.txt`
  Commit: `feat(api): project allowlist and baseline resolution` | Category: deep-low。

- [ ] 70. 队列位置：同原因 FIFO 与解除后置空
  Do: `queuePosition` 按同项目同原因内的入列顺序计算；原因解除或任务进入 `starting` 后必须为 null；不同项目互不影响。
  Red: `go test ./internal/api -run '^TestQueuePositionFIFO$' -count=1` → `queuePosition must be null once unblocked`
  Min: 只读查询，按 `queued_at` 与原因分组计数；不持久化位置。
  Closes: GAP-4 | Dep: 10 | Blocks: 71,118
  Ref: M0 §2（详情响应）；PRD 8.1、FR-4
  QA: + 同原因三条任务位置 1/2/3、解除后全部 null；- 跨项目相互影响断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-70-queue.txt`
  Commit: `feat(api): FIFO queue position` | Category: deep-low。

- [ ] 71. 任务列表与任务详情
  Do: `GET /api/v1/projects/{projectId}/tasks` 支持状态/分类/时间筛选与分页，越界页码 422。任务详情字段由 169。
  Red: `go test ./internal/api -run '^TestTaskListFilters$' -count=1` → `an out-of-range page must be rejected`
  Min: 只读查询 + 授权；截止时间字段缺失时输出 null 而非零值。
  Closes: GAP-4 | Dep: 9 | Blocks: 122,123
  Ref: M0 §2（两条 GET）；PRD 8.1、FR-4
  QA: + 筛选与分页边界正确、总数与种子数据一致；- 越界页码返回 200 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-71-reads.txt`
  Commit: `feat(api): task list and detail` | Category: deep-low。

- [ ] 72. 补分类 PATCH：版本化绑定与重新校验
  Do: `PATCH /api/v1/tasks/{taskId}` 在版本守卫下把 `needs_classification` 任务绑定模板、写入 `execution_input` 分类、设 `queued_deadline`；用 20 的同一校验器对新模板重校验，超限返回 422 `exceeds_template_limit` 且任务保持未分类、无模板、无截止时间。
  Red: `go test ./internal/api -run '^TestClassificationPatch$' -count=1` → `over-limit classification must stay needs_classification`
  Min: 单事务：校验 → 绑定 → 转换到 `queued` → 事件。
  Closes: GAP-1 | Dep: 9,20,47 | Blocks: 100,114
  Ref: M0 §3（分类超时例外）、§4；PRD FR-7
  QA: + 202 后补分类进入 `queued` 并返回钉住版本；- 超限补分类保持未分类且零 attempt。Ev `.omo/evidence/omo-orchestration-platform-v1/task-72-classify.txt`
  Commit: `feat(api): versioned classification patch` | Category: deep-low。

- [ ] 10. 准入决策与可解释排队
  Do: 准入事务内按项目并发配额决定排队原因 `project_concurrency`；配额未满不排队。仓库写锁原因由 153，容量原因由 90、175。
  Red: `go test ./internal/admission -run '^TestQueueReasonByQuota$' -count=1` → `a busy project must queue with project_concurrency`
  Min: 判定函数 + `admission` 包；原因与位置读接口复用 71。
  Closes: GAP-4 | Dep: 9,66,71 | Blocks: 73,74,88
  Ref: M0 §3；PRD 6.3、FR-4
  QA: + 配额用尽的任务排队且原因精确；- 超配额仍建 Pod 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-10-admission.txt`
  Commit: `feat(admission): explainable queue decisions` | Category: deep-low。

- [ ] 73. 原因变化才发事件 + 配额留位
  Do: 队列原因只在变化时追加一次 `task_queued`，原因不变不追加第二条。预留扣减的一次性由 186 断言。
  Red: `go test ./internal/admission -run '^TestQueueReasonChangeOnly$' -count=1` → `an unchanged queue reason must not append a second task_queued`
  Min: 复用 5 的 Append；预留写入同一事务。
  Closes: GAP-4 | Dep: 10,48,65 | Blocks: 74,88
  Ref: M0 §3、§5；PRD FR-4、FR-18
  QA: + 原因不变只一条事件；- 原因不变仍追加事件时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-73-reason.txt`
  Commit: `feat(admission): reason-change events and single reservation` | Category: deep-low。

- [ ] 74. 超时准入保留占用直至停止证明
  Do: 已超时但未经停止证明的 attempt 继续占用配额与写锁；只有在证实原 UID 已停止（UID 消失或同一 attempt 的停止证据）后才释放。仅收到删除回执或清理失败都不算停止，不得释放。
  Red: `go test ./internal/admission -run '^TestTimeoutKeepsLeaseUntilStopProof$' -count=1` → `a timed-out attempt must keep its lease until stop proof`
  Min: 释放路径要求 stop evidence；复用 12/16 的认领逻辑。
  Closes: GAP-4 | Dep: 10,73 | Blocks: 112,113
  Ref: M0 §3（超时与清理）；PRD 8.7
  QA: + 超时后仍有占用、证实原 UID 停止后才释放；- 仅凭删除回执或清理失败就释放时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-74-lease.txt`
  Commit: `feat(admission): hold leases until stop proof` | Category: deep-low。

- [ ] 11. 分类 TTL
  Do: `needs_classification` 超过模板分类截止时间后原子转 `rejected`（reason `classification_timeout`）并发 `task_rejected`。与并发补分类的竞争由 187 断言。
  Red: `go test ./internal/admission -run '^TestClassificationTTL$' -count=1` → `classification timeout must reject the task and emit task_rejected`
  Min: 扫描器 + 任务行锁；复用 72 的事务。
  Closes: GAP-1 | Dep: 9,72 | Blocks: 75
  Ref: M0 §3、§5；PRD FR-7
  QA: + TTL 到期进入 `rejected`、原因精确且恰一条 `task_rejected`；- 到期仍停在 `needs_classification` 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-11-ttl.txt`
  Commit: `feat(admission): classification TTL` | Category: deep-low。

- [ ] 75. 无 attempt 的排队超时跨重启
  Do: `queued_deadline` 到期且零 attempt 时在独立进程重启后仍收敛为 `failed`/`queue_timeout` 并发一次 `task_failed`；扫描按任务表而非 attempt 表。
  Red: `go test ./internal/admission -run '^TestQueueExpiryAfterRestartWithoutAttempt$' -count=1` → `restart must expire the original queue deadline with zero attempts and one task_failed`
  Min: 子进程测试打开父进程的同一 SQLite 文件；启动扫描。
  Closes: GAP-4 | Dep: 11,74 | Blocks: 94,112
  Ref: M0 §3（队列截止）；PRD FR-4、8.7
  QA: + 重启后仍到期且 attempt 数前后为 0/0；- 改原因不应延长截止时间。Ev `.omo/evidence/omo-orchestration-platform-v1/task-75-queue-expire.txt`
  Commit: `feat(admission): queue expiry survives restart` | Category: deep-low。

- [ ] 76. 启动/运行超时保留 attempt 与清理
  Do: 启动截止到点后任务落 `failed_start`（`start_timeout`），`bound` attempt 保留到 `bound→abandoned` 才收敛，不立即释放租约。运行超时由 170。
  Red: `go test ./internal/admission -run '^TestStartTimeoutKeepsBound$' -count=1` → `start timeout must keep the bound attempt until stop proof`
  Min: 复用 74 的租约规则与 57 的边表。
  Closes: GAP-4 | Dep: 75 | Blocks: 93,111
  Ref: M0 §3；PRD FR-15
  QA: + 超时后 attempt 仍在、停止后收敛；- 超时立即清 attempt 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-76-timeouts.txt`
  Commit: `feat(admission): start and run timeouts keep their attempts` | Category: deep-low。

- [ ] 12. 准入事务：配额 + attempt + fence + 意图 + 事件
  Do: 准入事务内预留配额/写锁、插入 attempt、分配递增 fence、写 `launch_intent`（含 `createSentAt` 语义位）并发 `attempt_launching`；同一事务提交后才允许创建 Pod。
  Red: `go test ./internal/dispatch -run '^TestAdmissionCommitsIntentBeforeCreate$' -count=1` → `an attempt must be committed before any create request`
  Min: 单事务；`UNIQUE(task_id, fence)` 已存在。
  Closes: GAP-3 | Dep: 10,58,73 | Blocks: 77,78,88
  Ref: M0 §3（派发窗口）、§4；PRD FR-16
  QA: + 提交后才有创建请求；- 先创建后提交断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-12-admit.txt`
  Commit: `feat(dispatch): commit intent before creating the pod` | Category: deep-low。

- [ ] 77. 发送与撤销串行化
  Do: 取消在 `createSentAt` 之后、实际发送之前提交时，发送路径必须在同一任务行锁下重查状态/版本/当前 attempt/fence 与撤销位，撤销已提交则零创建请求；`createSentAt` 只表示「可能已发送」。
  Red: `go test ./internal/api -run '^TestCancelQueuedAfterCreateMarkerBeforeSend$' -count=1` → `cancellation committed before transport send must leave create requests at zero`
  Min: 锁内重查 + 记录发送屏障；不使用 `AlreadyExists` 作为所有权证明。
  Closes: GAP-3 | Dep: 12 | Blocks: 78,102
  Ref: M0 §3（`launching→launch_failed` 原因 `dispatch_cancelled`）；PRD FR-28
  QA: + 撤销先提交 → 零创建；- 先发送后撤销 → 一个可认领 Pod 被清理。Ev `.omo/evidence/omo-orchestration-platform-v1/task-77-send.txt`
  Commit: `feat(dispatch): serialize send against revocation` | Category: deep-high — 竞态窗口。

- [ ] 78. 同名重发认领与迟到清理
  Do: 崩溃恢复时以确定名重发一次，`AlreadyExists` 仅在与本 attempt 标签/UID 匹配且仍可派发时认领；不得产生第二个 Pod。迟到清理由 171。
  Red: `go test ./internal/dispatch -run '^TestSameNameRecovery$' -count=1` → `crash recovery must leave exactly one pod for the attempt`
  Min: 恢复路径读 `launch_intent`；清理以 UID 为前置。
  Closes: GAP-3 | Dep: 12,77 | Blocks: 88,93
  Ref: M0 §3；PRD FR-16/FR-21
  QA: + 恰一个 Pod、零次执行；- 重发产生第二个 Pod 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-78-recover.txt`
  Commit: `feat(dispatch): same-name recovery and late create cleanup` | Category: deep-low。

- [ ] 13. Pod 规格：attempt 派生名与硬化
  Do: Pod 名由完整 attempt 身份派生（确定性、≤63 字符）；无服务账号令牌、非 root、只读根文件系统、挂载本 attempt 叶身份；`SENPI_RPC_REQUIRE_TOKEN=1`。
  Red: `go test ./internal/dispatch -run '^TestPodSpecHardened$' -count=1` → `automountServiceAccountToken must be false`
  Min: `pod-spec` 生成器 + golden YAML。
  Closes: GAP-3 | Dep: 12 | Blocks: 79,89
  Ref: M0 §2（凭证边界）；PRD FR-19
  QA: + golden 断言逐项通过；- 打开 SA token 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-13-podspec.txt`
  Commit: `feat(dispatch): attempt-derived hardened pod spec` | Category: deep-low。

- [ ] 79. 出向白名单与真实隔离夹具
  Do: NetworkPolicy 只允许 DNS、仓库、对象存储、控制面与模型代理；用真实集群夹具证明白名单目标可达、非白名单目标被拒。
  Red: `go test ./internal/dispatch -run '^TestEgressPolicy$' -count=1` → `an unlisted egress target must be denied`
  Min: 策略清单 + 夹具脚本；夹具不在本单元跑真实集群时先以 golden 断言。
  Closes: GAP-3 | Dep: 13 | Blocks: 130
  Ref: PRD FR-19、15.2 门槛 5
  QA: + 策略与 golden 一致；- 放开任意出向断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-79-egress.txt`
  Commit: `feat(dispatch): egress allowlist policy` | Category: unspecified-low。

- [ ] 14. 启动接管与孤儿清理
  Do: 启动时接管仍归本实例的 running attempt，不重复启动、不重写已提交终态。孤儿清理由 154。
  Red: `go test ./internal/reconcile -run '^TestStartupAdoptsRunning$' -count=1` → `startup must adopt a running attempt without starting it twice`
  Min: 启动扫描 + UID 前置删除。
  Closes: GAP-3 | Dep: 12,13 | Blocks: 80,81,93
  Ref: M0 §3；PRD FR-21
  QA: + 接管后零次重复启动；- 重启后再派发一次时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-14-adopt.txt`
  Commit: `feat(reconcile): startup adoption and orphan cleanup` | Category: deep-low。

- [ ] 80. 优雅停机：停止收单、排空、关闭订阅
  Do: `SIGTERM` 后停止接受新提交、排空进行中的事务、关闭 SSE 订阅并以 0 退出；未完成任务保留持久化输入。
  Red: `go test ./cmd/controld -run '^TestShutdownDrains$' -count=1` → `shutdown must stop accepting new submissions`
  Min: 复用 2 的 shutdown 骨架，加排空钩子。
  Closes: GAP-1 | Dep: 14,7 | Blocks: 81
  Ref: PRD 11.4
  QA: + 停机期间无半提交、订阅收到 EOF；- 停机丢事件断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-80-shutdown.txt`
  Commit: `feat(controlplane): graceful drain on shutdown` | Category: deep-low。

- [ ] 81. M1 门槛 1/2/5 场景夹具
  Do: 在 `controlplane/internal/gates` 写门槛 1 的真实场景驱动：创建回执丢失后同名重发恰一个 Pod；驱动可单独运行并留证据。门槛 2、5 由 172、173。
  Red: `go test ./internal/gates -run '^TestGate1$' -count=1` → `gate driver TestGate1 not implemented`
  Min: 复用 78/7/79 的实现，不新增产品行为。
  Closes: GAP-3, GAP-5 | Dep: 14,78,79,80 | Blocks: 82
  Ref: PRD 15.2 门槛 1/2/5；M0 §2
  QA: + 驱动单独可跑并产出证据；- 破坏同名单恢复后驱动变红。Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): M1 gate scenario drivers` | Category: unspecified-high — 真实夹具驱动。

- [ ] 82. M1 判定与证据
  Do: 单条命令跑 1/2/5，输出 `gates-m1.json`（每项 `name/ok/evidence`），并要求 51 的迁移裁决为 PASS；任一失败阻止后续波。
  Red: `go test ./internal/gates -run '^TestM1Exit$' -count=1` → 未实现时 `gates-m1.json not produced`
  Min: 聚合器 + 证据写入。
  Closes: GAP-3 | Dep: 81,51 | Blocks: 83
  Ref: PRD 16 章 M1 行
  QA: + 三项全过并留证据；- 破坏一项后判定失败并指出任务号。Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): M1 exit verdict` | Category: unspecified-high。
