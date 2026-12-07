- [ ] 15. 钉住变更前 Worker 镜像并迁移旧回归
  Do: 记录变更前 Worker 镜像摘要，把现有 `test/orchestrator-k8s-e2e.test.ts` 改为对钉住镜像运行并通过；该镜像与摘要供任务 44 的回滚对使用。
  Red: `bun test test/legacy-image-pin.test.ts` → `legacy image pin missing`
  Min: 新增只含一条断言的钉住测试 `test/legacy-image-pin.test.ts`（断言钉住的镜像摘要存在且 `orchestrator-k8s-e2e.test.ts` 的镜像来源指向它），再把 e2e 的镜像来源改为该钉住值；不改产品代码。
  Closes: GAP-3 | Dep: 2 | Blocks: 83,146
  Ref: PRD 7.3；`test/orchestrator-k8s-e2e.test.ts:49-99`
  QA: + 钉住测试绿、e2e 三个既有用例在该镜像上全绿并记录摘要；- 镜像摘要变化时钉住测试失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-15-legacy.txt`
  Commit: `test(worker): pin pre-change image for legacy regression` | Category: unspecified-low。

- [ ] 83. 观测接收器：认证、去重与落库前脱敏
  Do: Worker 观测入口在 mTLS 身份校验后，用 `deliveryId` 去重、落盘 `receipt` 与脱敏事件（同一事务，ACK 即代表两者都已提交），并拒绝跨 attempt 身份。
  Red: `go test ./internal/api -run '^TestObservationReceiptAndSanitize$' -count=1` → `an ACK must imply both receipt and sanitized event are committed`
  Min: 接收器只允许白名单元数据与脱敏摘要；沿用 19 的规则。
  Closes: GAP-6 | Dep: 15,5,58 | Blocks: 84,85
  Ref: M0 §5；PRD 12.3、FR-26
  QA: + 重投同一 `deliveryId` 只一条收据一条事件；- 跨 attempt 身份被拒且无写入。Ev `.omo/evidence/omo-orchestration-platform-v1/task-83-receipt.txt`
  Commit: `feat(api): authenticated observation receipt with sanitized event` | Category: deep-high — 跨进程契约。

- [ ] 84. 有界投递队列、重试与背压
  Do: Worker 侧有界待确认队列：未确认保留、重投、背压与永久拒绝（4xx 明确不可重试）各自可控；Go 停机期间保留不丢。
  Red: `go test ./internal/api -run '^TestObservationRetryAndBackpressure$' -count=1` → `an unacknowledged observation must be retained`
  Min: 队列与退避；`deliveryId` 稳定。
  Closes: GAP-2 | Dep: 83,62 | Blocks: 113
  Ref: M0 §5（恢复）；PRD FR-26
  QA: + 停机期间观测留在 Worker 并在重启后恰好一次入库；- 队列无界或丢观测断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-84-outbox.txt`
  Commit: `feat(worker): bounded outbox with retry and backpressure` | Category: deep-low。

- [ ] 85. 订阅号与源序号、`source_gap` 边界
  Do: 观测携带 `subscriptionId` 与 `sourceSeq`，不同订阅可复用同一源序号而各自分配独立事件游标。断点边界由 174。
  Red: `go test ./internal/api -run '^TestSubscriptionSeqReuse$' -count=1` → `a reused sourceSeq on a new subscription must not collide`
  Min: 以 `(subscriptionId, sourceSeq)` 唯一 + 事件游标分配。
  Closes: GAP-2 | Dep: 83 | Blocks: 113
  Ref: M0 §5
  QA: + 复用源序号各得独立游标；- 以源序号全局去重时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-85-gap.txt`
  Commit: `feat(api): subscription-scoped sequence and gap bounds` | Category: deep-low。

- [ ] 86. RPC 令牌自检与真实 Senpi 回归
  Do: Worker 启动自检 `SENPI_RPC_REQUIRE_TOKEN=1`，缺失即拒绝启动；用真实 Senpi 会话跑通 Worker→Go→SSE 一条观测，断言 Go 不因 `agent_end` 直接判成功。
  Red: `bun test test/senpi-observation.test.ts` → 未设令牌时 `worker must refuse to start without RPC token`
  Min: 复用 15 的镜像与 83 的接收器。
  Closes: GAP-5 | Dep: 83,84,15 | Blocks: 93
  Ref: M0 §2（凭证边界）；PRD FR-19、FR-20
  QA: + 真实观测经 SSE 到达且终态由 Go 决定；- 缺令牌启动成功断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-86-token.txt`
  Commit: `feat(worker): enforce RPC token and prove real observation path` | Category: deep-high。

- [ ] 87. 从持久化输入重派（跨重启）
  Do: 重启后按持久化 `execution_input` 重建派发请求并派发，不依赖内存；同一任务只产生一个初始 attempt。
  Red: `go test ./internal/dispatch -run '^TestRedispatchFromStorage$' -count=1` → `an accepted task must be redispatchable from storage alone`
  Min: 复用 12 的准入事务与 9 的快照。
  Closes: GAP-1 | Dep: 9,12,14 | Blocks: 88,111
  Ref: PRD FR-16/FR-18
  QA: + 重启后同一任务继续且只一个 attempt；- 依赖内存则重启后不派发（断言红）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-87-redispatch.txt`
  Commit: `feat(dispatch): redispatch from persisted input` | Category: deep-low。

- [ ] 88. Pod UID 绑定与陈旧身份拒绝
  Do: 观测/执行入口把 Pod UID 绑定到当前 attempt 并推进 `attempt_bound`（不产生任务迁移）；陈旧 UID 或跨 attempt 身份被拒并记 `stale_observation` 审计。
  Red: `go test ./internal/reconcile -run '^TestBindUIDAndRejectStale$' -count=1` → `a stale pod uid must be rejected with an audit and no receipt`
  Min: 以 `(attemptId, fence, podUid)` 校验；`attempt_bound` 不递增任务版本。
  Closes: GAP-3 | Dep: 16,58,87 | Blocks: 89,90
  Ref: M0 §3；PRD FR-21
  QA: + 同 UID 绑定成功、旧 UID 被拒；- 绑定时递增任务版本断言失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-88-bind.txt`
  Commit: `feat(reconcile): bind pod uid and reject stale identities` | Category: deep-low。

- [ ] 89. attempt 叶身份签发、续期与吊销
  Do: 为 (attempt, fence, uid) 签发短时叶证书（测试 issuer），支持续期与吊销；Pod 只能拿到本 attempt 叶身份与信任链，拿不到签发私钥或控制面凭证。
  Red: `go test ./internal/reconcile -run '^TestLeafIdentityScope$' -count=1` → `a pod must not receive the issuing private key`
  Min: 证书签发器 + 挂载清单。
  Closes: GAP-3 | Dep: 13,57,88 | Blocks: 130
  Ref: M0 §2（凭证边界）
  QA: + 叶身份仅含本 attempt、吊销后握手失败；- 挂载签发私钥断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-89-leaf.txt`
  Commit: `feat(reconcile): scoped attempt leaf identity` | Category: unspecified-high。

- [ ] 90. 容量与镜像等待的排队原因
  Do: 集群容量不足时置 `cluster_capacity`，原因由证据驱动、解除后清零并记录一次原因变化事件。镜像等待原因由 175。
  Red: `go test ./internal/reconcile -run '^TestCapacityReason$' -count=1` → `insufficient cluster capacity must queue with cluster_capacity`
  Min: 复用 10/73 的原因与事件机制。
  Closes: GAP-4 | Dep: 16,88,73 | Blocks: 91,92
  Ref: M0 §3；PRD FR-4
  QA: + 容量原因按证据出现与清除；- 容量不足仍建 Pod 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-90-reason.txt`
  Commit: `feat(reconcile): evidence-driven capacity and image-pending reasons` | Category: deep-low。

- [ ] 91. 镜像拉取失败：终态与诊断
  Do: 同 UID 的 `ErrImagePull`/`InvalidImageName` 提交 `queued→failed_start`（reason `image_pull_failed`），持久化 `image`、`container` 与脱敏 `reason`；拉取中不得判失败。
  Red: `go test ./internal/reconcile -run '^TestImagePullFailedPersistsTerminalDiagnostic$' -count=1` → `ErrImagePull on the bound UID must persist failed_start and its diagnostic`
  Min: 复用 59 的事务；诊断字段供 30 读取。
  Closes: GAP-4 | Dep: 16,90 | Blocks: 117
  Ref: M0 §3；PRD FR-36
  QA: + 终态与诊断字段一致；- 含凭据或超长错误被脱敏截断。Ev `.omo/evidence/omo-orchestration-platform-v1/task-91-imagepull.txt`
  Commit: `feat(reconcile): persist image pull failure with diagnostics` | Category: deep-low。

- [ ] 92. 当前 Worker 的有效接单回执启动运行时钟
  Do: 在 16 就绪的同一 Pod 上，验证回执与当前 attempt、fence、Pod UID、Worker 进程及输入一致后，才提交 `starting→running`，从接单时刻计算运行截止时间。
  Red: `go test ./internal/reconcile -run '^TestRunClockStartsAtBoundWorkerReceipt$' -count=1` → `run deadline must start at the bound worker receipt, not pod readiness`
  Min: 复用 59 的状态/事件/审计事务与 76 的截止字段；重复同一回执不能重设运行截止或再发 `task_started`。
  Closes: GAP-4 | Dep: 16,90,76 | Blocks: 93,111
  Ref: M0 §3（时钟起点）
  QA: + 固定 t0 就绪、t1 接单（t1 > t0）：同 UID 在 t0 为 `starting` 且运行截止 null；t1 才为 `running`，截止为 t1 加预算，恰一条 `task_started`；- 先递交旧 fence 回执，仍为 `starting`。Ev `.omo/evidence/omo-orchestration-platform-v1/task-92-clocks.txt`
  Commit: `feat(reconcile): single start and run clock triggers` | Category: deep-low。

- [ ] 93. 执行回执恢复、超时清理与终态关闭
  Do: 同一进程内重放执行请求返回同一回执，进程丢失后续跑不得启动第二次执行。超时清理与 attempt 关闭由 176、177。
  Red: `go test ./internal/reconcile -run '^TestReceiptRecovery$' -count=1` → `a lost receipt must not start a second execution`
  Min: 复用 78 的认领与 74 的租约规则。
  Closes: GAP-3 | Dep: 86,88,92,78 | Blocks: 137
  Ref: M0 §3；PRD FR-16/FR-21
  QA: + 回执恢复恰一次执行；- 二次启动断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-93-closure.txt`
  Commit: `feat(reconcile): receipt recovery, stop-proof cleanup and closure` | Category: deep-high。

- [ ] 17. 终态证据：期望输入 + 新静默 + 产物校验
  Do: 成功需三项同时成立：期望输入的成功结果、新的静默证据、产物校验通过；`agent_end` 单事件不足以判成功。
  Red: `go test ./internal/store -run '^TestTerminalRequiresEvidence$' -count=1` → `agent_end alone must not decide success`
  Min: 在 60 的仲裁之上加证据聚合。
  Closes: GAP-5 | Dep: 60,83 | Blocks: 94,107
  Ref: PRD FR-20、8.6；`src/worker/senpi-rpc-client.ts:170-175`、`src/worker/gateway.ts:179-185`
  QA: + 三证齐备才 `succeeded`；- 缺静默证据断言不成功。Ev `.omo/evidence/omo-orchestration-platform-v1/task-17-terminal.txt`
  Commit: `feat(store): terminal decision from evidence, not stream end` | Category: ultrabrain。

- [ ] 94. 中止语义：有/无取消两条路径
  Do: 经证实停止且不再续跑的 `aborted`：任务处于 `cancel_requested` 时收敛为 `cancelled`，否则从 `running` 收敛为 `failed`（reason `aborted`）；`willRetry` 与续跑不得判停止。
  Red: `go test ./internal/store -run '^TestAbortedNotSuccess$' -count=1` → `an aborted execution must never be success`
  Min: 复用 17 的证据聚合与 60 的仲裁。
  Closes: GAP-5 | Dep: 17,75 | Blocks: 109
  Ref: M0 §3；PRD 9.1
  QA: + 有取消请求 → `cancelled` 且无 `task_succeeded`；无取消 → `failed/aborted`；- 有 `willRetry` 时判停止断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-94-abort.txt`
  Commit: `feat(store): abort semantics with and without cancel` | Category: deep-low。

- [ ] 95. 交付判定：refs 不变 + 全部成功证据
  Do: 交付决定要求全部成功证据且 refs 前后一致；refs 差异在仍可交付时产生 `failed_verification`；已终态时的迟到 refs 只走 60 的审计路径。
  Red: `go test ./internal/store -run '^TestDeliveryRequiresUnchangedRefs$' -count=1` → `changed refs must fail verification while still deliverable`
  Min: 复用 60 的仲裁与 26 的 webhook 触发点。
  Closes: GAP-10 | Dep: 17,60 | Blocks: 107,108
  Ref: PRD FR-42/FR-45；M0 §3
  QA: + refs 一致 → 交付；- refs 变化 → `failed_verification` 且无成功交付。Ev `.omo/evidence/omo-orchestration-platform-v1/task-95-delivery.txt`
  Commit: `feat(store): delivery requires unchanged refs` | Category: deep-low。

- [ ] 18. SSE 心跳（无游标）
  Do: 空闲 15s 发 `: heartbeat` 注释行，不分配游标、不落库；真实流上保持 10 分钟无业务事件且连接不断。
  Red: `go test ./internal/sse -run '^TestHeartbeatNoCursor$' -count=1` → `a heartbeat must not allocate a cursor`
  Min: 发送循环定时写注释行。
  Closes: GAP-2 | Dep: 7 | Blocks: 130
  Ref: M0 §5；PRD FR-25
  QA: + 3 次心跳后 `task_events` 行数不变；- 10 分钟空闲连接保持且无 `Connection` 头。Ev `.omo/evidence/omo-orchestration-platform-v1/task-18-heartbeat.txt`
  Commit: `feat(sse): cursorless heartbeats` | Category: quick。

- [ ] 19. 脱敏规则与数据库哨兵
  Do: 归一化管线只保留阶段、工具名、耗时、脱敏摘要与用户可见摘要；查询真实数据库证明既有正向事件、又无哨兵与模拟密钥、无原始推理/完整工具参数。
  Red: `go test ./internal/events -run '^TestSentinelAbsent$' -count=1` → `the observation must be persisted before the sentinel check`
  Min: 复用 83 的落库入口，补规则与哨兵用例。
  Closes: GAP-6 | Dep: 83 | Blocks: 104
  Ref: PRD FR-26/FR-44、12.3；`src/orchestrator/manager.ts:351,385`
  QA: + 正向事件入库、哨兵缺席；- 注入哨兵后查询命中则断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-19-sanitize.txt`
  Commit: `feat(events): sanitize before persist with sentinel proof` | Category: unspecified-high。

- [ ] 21. 并发幂等只产生一个尝试
  Do: 同键同内容并发：一条 202、其余 200 且同一 taskId；配额满时零 attempt；释放配额后恰一个初始 attempt 与一个 Pod；同键不同内容一条 409 `idempotency_conflict`。
  Red: `go test ./internal/dispatch -run '^TestConcurrentIdempotentOneTaskAcrossAdmission$' -count=1` → `one submission key must have one task, zero attempts before admission and one after`
  Min: 复用 68 的幂等语义与 12 的准入事务，不新增逻辑。
  Closes: GAP-1 | Dep: 68,12,73 | Blocks: 113
  Ref: M0 §4（幂等矩阵）；PRD FR-43
  QA: + 两个观测点都成立（阻塞期零 attempt、释放后恰一）；- 按返回主键计数会漏检重复提交（记录为反例）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-21-idem.txt`
  Commit: `test(dispatch): one attempt per idempotency key under concurrency` | Category: deep-low。

- [ ] 42. 共享执行夹具与就绪/身份
  Do: 提供校验过的共享执行夹具（v3 `spec` + `testdata/template-v3.json`）；Worker 内部 `/readyz` 与 `/internal/attempts/{id}/observations` 在 mTLS 身份下可用，匿名/错角色被拒。
  Red: `go test ./internal/api -run '^TestWorkerInboundIdentity$' -count=1` → `an anonymous internal call must be rejected`
  Min: 夹具文件 + 内部路由身份检查。
  Closes: GAP-10 | Dep: 13,79,9 | Blocks: 96,97,98,99
  Ref: M0 §2（内部路由）、§6（模板 schema）；PRD FR-19
  QA: + 合法身份通过、匿名被拒且无收据；- 夹具与签收 schema 不一致时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-42-fixture.txt`
  Commit: `feat(worker): shared execution fixture and inbound identity` | Category: deep-high。

- [ ] 96. 执行回执唯一会话（先注册后启动）
  Do: 执行入口在启动 Senpi 之前登记唯一会话/回执；同进程同绑定同输入重放返回同一回执；不同进程或 UID 不得启动替代执行。
  Red: `go test ./internal/api -run '^TestExecuteReceiptBeforeLaunch$' -count=1` → `the receipt must be registered before the session starts`
  Min: 复用 93 的恢复语义。
  Closes: GAP-3 | Dep: 42,93 | Blocks: 98,111
  Ref: M0 §3；PRD FR-16
  QA: + 重放返回同一回执、恰一次启动；- 先启动后登记断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-96-receipt.txt`
  Commit: `feat(worker): register execution receipt before launch` | Category: deep-high。

- [ ] 97. 检出精确基线 + 内部取消端点
  Do: Worker 按持久化 `baseCommit` 检出（失败则启动失败，不落到默认分支），凭证按仓库作用域投递；Worker 暴露绑定的内部取消端点。
  Red: `bun test test/worker-checkout.test.ts` → `checkout must fail when the baseline is missing`
  Min: 检出脚本 + 内部取消路由。
  Closes: GAP-10 | Dep: 42,13 | Blocks: 98,131
  Ref: PRD FR-8、FR-28
  QA: + 精确基线检出、错误基线启动失败；- 取消端点绑定错 attempt 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-97-checkout.txt`
  Commit: `feat(worker): exact baseline checkout and bound cancel endpoint` | Category: deep-low。

- [ ] 98. 模型档位 + 有序步骤 + 独立检查
  Do: 按批准模型档位经代理调用（夹具代理），按顺序执行步骤并强制工具白名单/资源/超时/停止策略；独立检查产生退出码与文件/行号证据。
  Red: `bun test test/worker-steps.test.ts` → `a tool outside the allowlist must be refused`
  Min: 步骤执行器 + 检查运行器。
  Closes: GAP-10 | Dep: 42,96,97 | Blocks: 99,137
  Ref: PRD FR-9、FR-10、15.2 门槛 6
  QA: + 白名单外工具被拒、检查失败留位置；- 自述完成被当作通过断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-98-steps.txt`
  Commit: `feat(worker): ordered steps with allowlist and independent checks` | Category: deep-low。

- [ ] 99. 补丁/报告产出与真实执行回归
  Do: 产出非空 `patch` 与结构化 `report`，不推送分支、自动合并；用真实鉴权 Worker 执行一条任务，证明 Go 依据证据落终态且 SSE 可回放。
  Red: `bun test test/worker-artifacts.test.ts` → `a successful run must produce a non-empty patch and report`
  Min: 复用 98 的执行与产出路径，产物先落本地目录；登记由 25 负责。
  Closes: GAP-10 | Dep: 98 | Blocks: 129
  Ref: PRD FR-33、FR-34/FR-35
  QA: + 补丁与报告非空且 hash 可核对；- 推送分支或自合并断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-99-run.txt`
  Commit: `feat(worker): produce patch and structured report` | Category: deep-low。
