# v1.1.2 拆分单元（151–189）：从复合卡拆出的单测试行

每行只保留一个测试，`Parent:` 指向被拆的原卡；波次与所属任务由 `Parent` 继承，`Blocks` 由 `Dep` 反推。本文件由成品计划行还原，字段顺序与装配输出一致。

- [ ] 151. 五十写者游标仍连续
  Parent: 6
  Do: 用 50 条独立连接并发追加同一任务事件，提交的游标恰为 1..50 无空洞；夹具不得使用 `SetMaxOpenConns(1)`，否则竞争退化为串行。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/events -run '^TestCursorFiftyWriters$' -count=1` → `fifty concurrent appends must commit cursors 1..50 without gaps`
  Min: 复用 6 的实现，只把夹具换成 50 条独立连接。
  Closes: GAP-2 | Dep: 6 | Blocks: —
  Ref: M0 §5；PRD FR-23
  QA: + 50 个游标连续且无重复；- 换成共享单连接夹具后断言不再能探测竞争，记录为反例。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-151-cursor50.txt`
  Commit: `test(events): fifty writer cursor continuity` | Category: deep-low。

- [ ] 152. 项目详情仅成员可读
  Parent: 8
  Do: `GET /api/v1/projects/{projectId}` 只对项目成员返回配额、模板版本、成员与最近任务；非成员 403 且响应体不含项目字段。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/api -run '^TestProjectDetailMemberOnly$' -count=1` → `non-member must not read project detail`
  Min: 复用 8 的只读 handler 与 28 注入的授权层。
  Closes: GAP-1 | Dep: 8 | Blocks: —
  Ref: M0 §2；PRD FR-2
  QA: + 成员读到完整详情；- 非成员 403 且无字段泄露。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-152-project-detail.txt`
  Commit: `test(api): project detail restricted to members` | Category: deep-low。

- [ ] 153. 仓库写锁排队原因
  Parent: 10
  Do: 并发写同一仓库时排队原因为 `repo_write_lock`，并带持有者 taskId；解除后才能准入。
  Red: `go test ./internal/admission -run '^TestQueueReasonByRepoLock$' -count=1` → `a repo already being written must queue with repo_write_lock and its holder`
  Min: 复用 10 的判定函数与 73 的原因落库。
  Closes: GAP-4 | Dep: 10 | Blocks: —
  Ref: M0 §2、§4；PRD FR-14
  QA: + 原因与持有者 taskId 同时可见；- 锁未释放仍准入时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-153-lock.txt`
  Commit: `test(admission): repo write lock queue reason` | Category: deep-low。

- [ ] 154. 孤儿清理不重写终态
  Parent: 14
  Do: 清理孤儿 Pod 时已提交终态不被改写，孤儿 attempt 收敛为 `abandoned`/`lost` 并发对应事件。
  Red: `go test ./internal/reconcile -run '^TestOrphanCleanupNoTerminalRewrite$' -count=1` → `startup must not rewrite a committed terminal state`
  Min: 复用 14 的启动扫描与 UID 前置删除。
  Closes: GAP-3 | Dep: 14 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 孤儿被删且终态与终态事件不变；- 重写终态断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-154-orphan.txt`
  Commit: `test(reconcile): orphan cleanup never rewrites a terminal state` | Category: deep-low。

- [ ] 155. 安全参数覆盖被拒
  Parent: 20
  Do: 覆盖 `WORKER_API_TOKEN` 等安全参数返回 422 `invalid_security_override`，不写任务、不建 Pod。
  Red: `go test ./internal/api -run '^TestSecurityOverride$' -count=1` → `overriding a security parameter must return invalid_security_override`
  Min: 复用 20 的共享校验器。
  Closes: GAP-4 | Dep: 20 | Blocks: —
  Ref: M0 §2、§6；PRD FR-8
  QA: + 422 且零任务零 Pod；- 覆盖被接受时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-155-security.txt`
  Commit: `test(api): security overrides rejected` | Category: deep-low。

- [ ] 156. 回调白名单外被拒
  Parent: 20
  Do: `callbackUrl` 不在项目白名单返回 422 且不写任务；合法请求持久化回调目标标识而非完整地址。
  Red: `go test ./internal/api -run '^TestCallbackAllowlist$' -count=1` → `a callback url outside the project allowlist must be rejected`
  Min: 复用 20 的校验器；回调目标标识随提交一起写入，不依赖终态回调单元。
  Closes: GAP-4 | Dep: 20 | Blocks: —
  Ref: M0 §2；PRD FR-8
  QA: + 合法请求落库目标标识；- 白名单外被接受时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-156-callback.txt`
  Commit: `test(api): callback allowlist enforced` | Category: deep-low。

- [ ] 157. attempts 分页语义
  Parent: 30
  Do: `GET /api/v1/tasks/{taskId}/attempts` 按 `after` 排他、`limit` 1–500、默认 100 分页，越界 422 `invalid_request`。
  Red: `go test ./internal/api -run '^TestAttemptsPagination$' -count=1` → `an out-of-range limit must be rejected`
  Min: 复用 30 的只读查询。
  Closes: GAP-4 | Dep: 30 | Blocks: —
  Ref: M0 §2；PRD FR-36
  QA: + 三页拼接与一次全量查询结果相等；- `limit=501` 返回 422。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-157-attempts.txt`
  Commit: `feat(api): attempt pagination` | Category: deep-low。

- [ ] 158. events 分页无缺口
  Parent: 30
  Do: `GET /api/v1/tasks/{taskId}/events` 按游标分页，跨页拼接无重复无缺口。
  Red: `go test ./internal/api -run '^TestEventsPagination$' -count=1` → `paging events by cursor must not skip or duplicate a seq`
  Min: 复用 30 的只读查询与 5 的游标。
  Closes: GAP-4 | Dep: 30 | Blocks: —
  Ref: M0 §2；PRD FR-22
  QA: + 分页拼接与全量一致；- 边界 seq 重复或缺失时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-158-events.txt`
  Commit: `feat(api): event pagination by cursor` | Category: deep-low。

- [ ] 159. 镜像拉取失败归启动段
  Parent: 30
  Do: 镜像拉取失败的任务按 91 唯一的触发集合（`ErrImagePull`/`InvalidImageName`，`ImagePullBackOff` 属拉取中不得判失败）从 `queued` 直接进入 `failed_start`（`image_pull_failed`），从未进入 `starting`；诊断把失败归到启动段并读取 91 持久化的 `image`、`container` 与脱敏 `reason`，该段耗时为 null（因为从未启动），不得写成 0。
  Red: `go test ./internal/api -run '^TestImagePullFailureIsStartupSegment$' -count=1` → `an image pull failure must be attributed to the startup segment with image name, reason and a null duration`
  Min: 复用 30 的四段与 91 持久化的诊断字段；不另设镜像失败触发条件。
  Closes: GAP-4 | Dep: 30,90,91 | Blocks: —
  Ref: M0 §2、§4；PRD FR-36
  QA: + 失败段为启动、含镜像名、容器名与脱敏原因、耗时为 null；- 把它记成外部依赖段、写成 0 耗时、落在终态 `failed`、或原因中出现凭据时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-159-imagefail.txt`
  Commit: `feat(api): classify image pull failures as startup segment` | Category: deep-low。

- [ ] 160. 每任务至多一次接受
  Parent: 48
  Do: `task_reviews` 唯一键为 `UNIQUE (task_id, decision) WHERE decision = 'accepted'`，同一任务两次接受被拒。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestSingleAcceptedReviewPerTask$' -count=1` → `a task must not be accepted twice`
  Min: 复用 48 的部分唯一索引 DDL。
  Closes: GAP-1 | Dep: 48 | Blocks: —
  Ref: M0 §2、§5；PRD FR-51
  QA: + 第二次接受被约束拒绝；- 删除索引后断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-160-review-unique.txt`
  Commit: `test(testdb): single accepted review per task` | Category: deep-low。

- [ ] 161. 控制面外的直接写被拒
  Parent: 55
  Do: 只有控制面角色能写任务表，直接使用客户端凭据写入被拒。
  Red: `go test ./internal/testdb -run '^TestDirectClientWriteDenied$' -count=1` → `a direct client write to the task table must be denied`
  Min: 复用 55 的角色授权脚本。
  Closes: GAP-1 | Dep: 55 | Blocks: —
  Ref: M0 §5；PRD FR-46
  QA: + 控制面写入成功、直写失败；- 放宽角色后断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-161-writedeny.txt`
  Commit: `test(testdb): direct client writes denied` | Category: deep-low。

- [ ] 162. 登记签收的五条命令边
  Parent: 57
  Do: 在 57 的边表机制上登记签收的五条边（`recorded→accepted`、`accepted→applied`、`applied→completed`、`applied→unknown`、`accepted→rejected`），五条边逐条可推进，表外边仍被拒。
  Red: `go test ./internal/store -run '^TestCommandEdgeAccepted$' -count=1` → `applied→unknown must be accepted once the signed edges are registered`
  Min: 在 57 的机制上登记五条签收边；表外边继续由 57 的默认拒绝覆盖。
  Closes: GAP-3 | Dep: 57 | Blocks: 188
  Ref: M0 §3；PRD FR-29
  QA: + 五条边逐条通过；- 任一条签收边被默认拒绝、或表外边被接受时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-162-cmdedge.txt`
  Commit: `feat(store): register the signed command edges` | Category: deep-low。

- [ ] 163. 保留期重置回放
  Parent: 64
  Do: 客户端游标低于保留水位时先收到 `retention_reset`（带 `through_cursor`），再补保留的语义事件。
  Red: `go test ./internal/sse -run '^TestRetentionResetReplay$' -count=1` → `a client below the watermark must receive retention_reset first`
  Min: 复用 64 的回放路径与水位读取。
  Closes: GAP-2 | Dep: 64 | Blocks: —
  Ref: M0 §5；PRD FR-24
  QA: + 首帧恒定 reset；- 跳过 reset 直接推事件时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-163-reset.txt`
  Commit: `test(sse): retention reset replay` | Category: deep-low。

- [ ] 164. 项目配额上限
  Parent: 65
  Do: 活动项目数达到配额上限（2）时第三个创建被拒 422，且不写项目、成员或审计。
  Red: `go test ./internal/api -run '^TestProjectLimit$' -count=1` → `creating a third active project must be rejected`
  Min: 复用 65 的事务内计数检查。
  Closes: GAP-1 | Dep: 65 | Blocks: —
  Ref: M0 §2；PRD FR-2
  QA: + 第二个成功、第三个 422；- 计数在事务外读取导致并发超额时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-164-limit.txt`
  Commit: `test(api): project quota limit` | Category: deep-low。

- [ ] 165. 模板映射读写
  Parent: 67
  Do: `GET`/`POST /api/v1/projects/{projectId}/templates` 读写模板映射，`POST` 幂等且只接受已校验 v3 模板引用，未校验引用 422。
  Red: `go test ./internal/api -run '^TestTemplateMapping$' -count=1` → `an unvalidated template reference must be rejected`
  Min: 复用 67 的两条路由；只接受模板表中已置校验标记的 v3 引用（标记由 22 写入，缺标记即视为未校验）。
  Closes: GAP-9 | Dep: 67 | Blocks: —
  Ref: M0 §2；PRD FR-11
  QA: + 幂等 POST 后映射列表稳定；- 接受未校验引用时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-165-template.txt`
  Commit: `feat(api): template mapping read-write` | Category: deep-low。

- [ ] 166. 幂等键内容冲突
  Parent: 68
  Do: 同键不同内容返回 409 `idempotency_conflict`，且不创建第二个任务。
  Red: `go test ./internal/api -run '^TestIdempotencyConflict$' -count=1` → `a replayed key with a different fingerprint must return idempotency_conflict`
  Min: 复用 68 的 `UNIQUE(project_id, idempotency_key)` 与指纹比较。
  Closes: GAP-1 | Dep: 68 | Blocks: —
  Ref: M0 §2、§6；PRD FR-13
  QA: + 409 且任务计数不变；- 不同内容被当作重放时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-166-idem-conflict.txt`
  Commit: `test(api): idempotency conflict` | Category: deep-low。

- [ ] 167. 缺幂等键
  Parent: 68
  Do: 缺 `Idempotency-Key` 返回 400 `missing_idempotency_key`，不创建任务。
  Red: `go test ./internal/api -run '^TestMissingIdempotencyKey$' -count=1` → `a submission without an idempotency key must return missing_idempotency_key`
  Min: 复用 68 的受理前置检查。
  Closes: GAP-1 | Dep: 68 | Blocks: —
  Ref: M0 §2、§6；PRD FR-13
  QA: + 400 且零任务；- 缺键被当作随机键受理时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-167-idem-missing.txt`
  Commit: `test(api): missing idempotency key` | Category: deep-low。

- [ ] 168. 基线提交解析
  Parent: 69
  Do: `baseCommit` 解析失败返回 422 `invalid_base_commit` 且不创建任务；成功时持久化解析后的基线。
  Red: `go test ./internal/api -run '^TestBaseCommitResolve$' -count=1` → `an unresolvable baseCommit must be rejected`
  Min: 复用 69 的事务内解析。
  Closes: GAP-1 | Dep: 69 | Blocks: —
  Ref: M0 §2；PRD FR-8
  QA: + 成功任务存解析后基线；- 解析失败仍建任务时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-168-basecommit.txt`
  Commit: `test(api): baseCommit resolution` | Category: deep-low。

- [ ] 169. 任务详情字段完整
  Parent: 71
  Do: `GET /api/v1/tasks/{taskId}` 返回三条截止时间或 null、排队原因与位置、模板版本，缺字段用 null 不用零值。
  Red: `go test ./internal/api -run '^TestTaskDetail$' -count=1` → `an unset deadline must serialize as null rather than zero`
  Min: 复用 71 的只读 handler。
  Closes: GAP-4 | Dep: 71 | Blocks: —
  Ref: M0 §2、§4；PRD FR-15
  QA: + 未设截止为 null；- 用零值代替 null 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-169-detail.txt`
  Commit: `test(api): task detail fields` | Category: deep-low。

- [ ] 170. 运行超时保留 active attempt
  Parent: 76
  Do: 运行截止到点后任务落 `failed`（`execution_timeout`），`active` attempt 保留到 `active→aborted` 才收敛。
  Red: `go test ./internal/admission -run '^TestRunTimeoutKeepsActive$' -count=1` → `run timeout must keep the active attempt until abort proof`
  Min: 复用 76 的租约规则与 57 的边表。
  Closes: GAP-4 | Dep: 76 | Blocks: —
  Ref: M0 §4；PRD FR-15
  QA: + 超时后 attempt 仍在、停止后收敛；- 超时立即清 attempt 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-170-runstop.txt`
  Commit: `test(admission): run timeout keeps the attempt` | Category: deep-low。

- [ ] 171. 迟到 Pod 清理
  Parent: 78
  Do: 已撤销或迟到出现的 Pod 至多被认领一次并清理，不执行、不新建 attempt。
  Red: `go test ./internal/dispatch -run '^TestLateCreateCleanup$' -count=1` → `a late pod must be claimed once and cleaned without execution`
  Min: 复用 78 的 UID 前置清理。
  Closes: GAP-3 | Dep: 78 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 零次执行且单次认领；- 二次认领时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-171-late.txt`
  Commit: `test(dispatch): late pod cleanup` | Category: deep-low。

- [ ] 172. 门槛 2 断线续传驱动
  Parent: 81
  Do: `controlplane/internal/gates` 的门槛 2 驱动：客户端断线后用 `lastEventId` 续传，无重无漏，可单独运行并留证据。
  Red: `go test ./internal/gates -run '^TestGate2$' -count=1` → `gate driver TestGate2 not implemented`
  Min: 复用 7 的续传实现，不新增产品行为。
  Closes: GAP-2 | Dep: 81 | Blocks: —
  Ref: PRD 15.2 门槛 2；M0 §5
  QA: + 驱动单独可跑并产出证据文件；- 破坏续传语义后驱动变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): gate 2 resume driver` | Category: deep-low。

- [ ] 173. 门槛 5 隔离与凭证边界
  Parent: 81
  Do: 门槛 5 驱动：Pod 内拿不到控制面凭证、跨项目不可见，可单独运行并留证据。
  Red: `go test ./internal/gates -run '^TestGate5$' -count=1` → `gate driver TestGate5 not implemented`
  Min: 复用 79 的隔离实现，不新增产品行为。
  Closes: GAP-5 | Dep: 81 | Blocks: —
  Ref: PRD 15.2 门槛 5；M0 §1
  QA: + 驱动单独可跑并产出证据；- 把凭证注入 Pod 后驱动变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`
  Commit: `test(gates): gate 5 isolation driver` | Category: deep-low。

- [ ] 174. 上游断点边界
  Parent: 85
  Do: 上游断点持久化为 `source_gap`，边界可以是已知区间或 null，两者都能回放。
  Red: `go test ./internal/api -run '^TestSourceGapBounds$' -count=1` → `a source gap with an unknown bound must still be replayable`
  Min: 复用 85 的 `(subscriptionId, sourceSeq)` 唯一约束。
  Closes: GAP-2 | Dep: 85 | Blocks: —
  Ref: M0 §5；PRD FR-24
  QA: + 已知与 null 边界各回放一次；- 以源序号去重丢事件时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-174-gapbounds.txt`
  Commit: `test(api): source gap bounds` | Category: deep-low。

- [ ] 175. 镜像等待保持排队
  Parent: 90
  Do: 镜像仍在拉取时任务保持 `queued` 且原因为 `image_pending`，不是终态，原因解除后清零并记一次原因变化事件。
  Red: `go test ./internal/reconcile -run '^TestImagePendingReason$' -count=1` → `an in-progress pull must stay queued with image_pending`
  Min: 复用 90 的原因与事件机制。
  Closes: GAP-4 | Dep: 90 | Blocks: —
  Ref: M0 §4；PRD FR-14、FR-36
  QA: + 拉取中保持排队、解除后清零；- 把拉取中当失败时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-175-imagepending.txt`
  Commit: `test(reconcile): image pending keeps queueing` | Category: deep-low。

- [ ] 176. 超时清理需停止证明
  Parent: 93
  Do: 超时或已撤销的 Pod 以 UID 为前置清理，取得停止证据后才释放租约。
  Red: `go test ./internal/reconcile -run '^TestTimeoutCleanupStopProof$' -count=1` → `an unconfirmed pod must not release its lease`
  Min: 复用 93 的清理与 74 的租约规则。
  Closes: GAP-3 | Dep: 93 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 无停止证据时不释放；- 直接释放租约时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-176-stopproof.txt`
  Commit: `test(reconcile): cleanup requires stop proof` | Category: deep-low。

- [ ] 177. 终态关闭 attempt
  Parent: 93
  Do: 任务落终态后对应 attempt 关闭，不再接受新回执。
  Red: `go test ./internal/reconcile -run '^TestAttemptClosure$' -count=1` → `a closed attempt must reject new receipts`
  Min: 复用 93 的终态仲裁。
  Closes: GAP-3 | Dep: 93 | Blocks: —
  Ref: M0 §4；PRD FR-19
  QA: + 关闭后回执被拒；- 关闭后仍可写入时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-177-closure.txt`
  Commit: `test(reconcile): attempt closure` | Category: deep-low。

- [ ] 178. 终态任务取消返回原状态
  Parent: 103
  Do: 对任一已终态任务（包括 `cancelled`）用新 `commandId` 发起取消：只返回原终态与 `terminal_reason`，不产生新动作、不写新事件、不改写原因。
  Red: `go test ./internal/api -run '^TestCancelTerminalReturnsOriginalState$' -count=1` → `cancelling a terminal task must return its original state and start no action`
  Min: 复用 103 的仲裁前置判断与本项目的终态读取；本行实现终态短路的只读回执。
  Closes: GAP-4 | Dep: 103 | Blocks: —
  Ref: M0 §2、§3；PRD FR-28。
  QA: + 终态 `succeeded` 与 `cancelled` 两种情况都原样返回、事件数不变、无内部取消下发；- 返回新终态、新事件或改写 `terminal_reason` 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-178-terminal-cancel.txt`
  Commit: `feat(api): return the original state when cancelling a terminal task` | Category: deep-low。

- [ ] 179. 记录 Worker 拒绝回执
  Parent: 104
  Do: Worker 明确拒绝命令时走 `accepted→rejected` 并带原因，追加恰一条 `command_rejected`，回执可读且不再重投。
  Red: `go test ./internal/api -run '^TestCommandRejected$' -count=1` → `a rejected command must carry its reason and never be redelivered`
  Min: 复用 24 的五条边推进与 162 的边表；本行实现 Worker 拒绝的接收、`reject_reason` 落库与停止重投。
  Closes: GAP-3 | Dep: 104,188 | Blocks: 189
  Ref: M0 §3、§5（`command_rejected` 冻结事件名）；PRD FR-28、FR-29。
  QA: + 拒绝原因可取回、`command_rejected` 恰一条且零重投；- 拒绝后重投或事件缺失时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-179-cmdrej.txt`
  Commit: `feat(api): record the worker rejection receipt` | Category: deep-low。

- [ ] 180. 登出吊销当前 jti
  Parent: 133
  Do: `POST /api/v1/auth/logout` 吊销当前 jti，之后同一访问令牌被拒。
  Red: `go test ./internal/authz -run '^TestLogoutRevokes$' -count=1` → `a logged-out access token must be rejected`
  Min: 复用 133 的令牌存储与吊销表。
  Closes: GAP-9 | Dep: 133 | Blocks: —
  Ref: M0 §2；PRD FR-46
  QA: + 登出后 401；- 登出后仍可用时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-180-logout.txt`
  Commit: `test(authz): logout revokes the jti` | Category: deep-low。

- [ ] 181. 当前主体与角色
  Parent: 133
  Do: `GET /api/v1/auth/me` 返回当前主体标识与角色，不含任何密钥或令牌内容。
  Red: `go test ./internal/authz -run '^TestMe$' -count=1` → `the me endpoint must return the principal and roles only`
  Min: 复用 133 的中间件注入。
  Closes: GAP-9 | Dep: 133 | Blocks: —
  Ref: M0 §2；PRD FR-46
  QA: + 字段恰为主体与角色；- 响应含令牌或密文时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-181-me.txt`
  Commit: `test(authz): me endpoint` | Category: deep-low。

- [ ] 182. 摘要不符不登记
  Parent: 105
  Do: 对象回读摘要或字节数与预期不符时，不登记索引、不发 `artifact_ready`，并记录失败原因。
  Red: `go test ./internal/api -run '^TestArtifactDigestMismatchBlocksRegistration$' -count=1` → `a digest mismatch must leave no registration row and no artifact_ready event`
  Min: 复用 105 的存储边界确认。
  Closes: GAP-10 | Dep: 105 | Blocks: —
  Ref: PRD FR-33；M0 §7
  QA: + 索引与事件计数均为零；- 摘要不符仍登记时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-182-artifact-mismatch.txt`
  Commit: `test(api): digest mismatch blocks registration` | Category: deep-low。

- [ ] 183. 重复登记冲突
  Parent: 105
  Do: 同 `(taskId, attemptId, kind)` 第二次登记返回 409 `state_conflict`，不覆盖已登记内容、不追加第二条事件。
  Red: `go test ./internal/api -run '^TestArtifactDuplicateRegistrationConflicts$' -count=1` → `a second registration for the same task attempt and kind must conflict`
  Min: 复用 105 的唯一约束与事务。
  Closes: GAP-10 | Dep: 105 | Blocks: —
  Ref: PRD FR-33；M0 §6
  QA: + 409 且事件恰一条；- 覆盖写入时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-183-artifact-dup.txt`
  Commit: `test(api): duplicate artifact registration` | Category: deep-low。

- [ ] 184. 签发前对象复核
  Parent: 107
  Do: 在 107 的签发路径之前用 HEAD 读取对象字节数与存储端 SHA-256（由 105 上传时写入校验和），与索引不一致时不签发链接、签发器零调用，返回 404 `not_found`（对象不可交付，不泄露索引内容，不占用 409 与 `state_conflict`），并写恰好一条审计，审计里记明不一致的字段。
  Red: `go test ./internal/api -run '^TestArtifactDownloadRefusesMismatchedObject$' -count=1` → `a stored size or digest mismatch must withhold the link, return not_found and audit once`
  Min: 复用 105 的索引与对象键；比对失败只写审计并短路签发，不改签收 §6 的错误码集合。
  Closes: GAP-10 | Dep: 107 | Blocks: —
  Ref: M0 §4；PRD FR-33、13.4
  QA: + 不一致时 404 `not_found`、无链接、签发器零调用、恰一条审计且审计含不一致字段；- 返回链接、返回 409/500、或审计缺失时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-184-artifact-verify.txt`
  Commit: `feat(api): verify the stored object before signing` | Category: deep-low。

- [ ] 185. 签发有效期上限
  Parent: 107
  Do: 在签发器处把有效期截断为 `min(配置值, 900 秒)`，签发的到期时间因此永不超过 900 秒；不采用“拒绝签发”的另一种行为。
  Red: `go test ./internal/api -run '^TestArtifactDownloadCapsTtlAt900Seconds$' -count=1` → `the issued expiry must be clamped to at most 900 seconds`
  Min: 复用 107 的签发器参数，在签发前做一次上限截断；本行实现截断本身。
  Closes: GAP-10 | Dep: 107 | Blocks: —
  Ref: M0 §2；PRD FR-35、13.4
  QA: + 配置 3600 秒时到期时间与签发时刻差恰为 900 秒；- 直接透传配置值或拒绝签发时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-185-artifact-ttl.txt`
  Commit: `feat(api): clamp artifact link ttl to fifteen minutes` | Category: deep-low。

- [ ] 186. 重复准入只扣减一次预留
  Parent: 73
  Do: 同一任务重复准入时配额与仓库锁的预留只扣减一次，不产生第二次扣减。
  Red: `go test ./internal/admission -run '^TestReserveOnce$' -count=1` → `a repeated admission must not reserve twice`
  Min: 复用 73 的事务内预留写入。
  Closes: GAP-4 | Dep: 73 | Blocks: —
  Ref: M0 §5；PRD FR-4、FR-18
  QA: + 两次准入后预留计数为 1；- 重复扣减时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-186-reserve.txt`
  Commit: `test(admission): reserve exactly once` | Category: deep-low。

- [ ] 187. 补分类与 TTL 扫描的竞争
  Parent: 11
  Do: 补分类与 TTL 扫描并发时先提交者胜：补分类先提交则任务保持已分类且不发生超时拒绝；TTL 先提交则补分类被拒。
  Red: `go test ./internal/admission -run '^TestClassificationRaceFirstWins$' -count=1` → `a patch that commits first must keep the task classified while the TTL scan loses`
  Min: 复用 11 的任务行锁与 72 的事务。
  Closes: GAP-1 | Dep: 11,72 | Blocks: —
  Ref: M0 §3；PRD FR-7
  QA: + 两种提交顺序各得一次成功；- 双方都成功或都失败时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-187-race.txt`
  Commit: `test(admission): classification race first wins` | Category: deep-low。

- [ ] 188. 命令每一步都写同名事件
  Parent: 24
  Do: 在命令记录与状态推进处写入 M0 §5 冻结的命令事件：记录时写 `command_recorded`，其后每条合法边写对应的 `command_accepted`、`command_applied`、`command_completed`、`command_unknown`、`command_rejected`。每次写入与命令行状态变更在同一事务提交，每条边恰好一条，不发未签收的事件名。
  Red: `go test ./internal/api -run '^TestCommandStepsEmitSameNamedEvent$' -count=1` → `recording a command must append command_recorded and every later edge must append its own event`
  Min: 复用 24 的命令记录事务与 162 的五条边表；事件名取自 M0 §5 冻结集合，不新增事件。
  Closes: GAP-3 | Dep: 24,162 | Blocks: 23,104,179
  Ref: M0 §5（命令事件名冻结）；PRD 9.3、FR-28、FR-29
  QA: + 记录与五条边各产生恰一条同名事件且与命令同事务提交；- 边成功但事件缺失、重复或出现未签收事件名时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-188-cmdevents.txt`
  Commit: `feat(api): emit command events at every step` | Category: deep-low。

- [ ] 189. 命令被拒后任务回到 running
  Parent: 179
  Do: 已证实的取消命令被拒且未应用、同一 attempt 仍活跃时，在写 `command_rejected` 的同一事务里把任务从 `cancel_requested` 退回 `running`，并写一条带 `payload.transition` 与拒绝依据的 `progress_note`。证据不足或清理出错时保持 `cancel_requested`，不回退。
  Red: `go test ./internal/api -run '^TestRejectedCancelRevertsToRunning$' -count=1` → `a proven rejected cancel must revert the task to running in the same transaction`
  Min: 复用 179 的拒绝接收与 102 的停止证明前置；回退用 M0 §5 的 `progress_note` 迁移标记，不新增状态。
  Closes: GAP-3 | Dep: 179,102 | Blocks: —
  Ref: M0 §3（`cancel_requested→running` 仅限已证实拒绝且同一执行活跃）、§5；PRD FR-28
  QA: + 拒绝且仍有活跃执行时回到 `running`、迁移标记与拒绝依据同事务可查；- 证据不足却回退、或回退不写迁移标记时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-189-revert.txt`
  Commit: `feat(api): revert a proven rejected cancel to running` | Category: deep-low。
- [ ] 190. cancel_requested 期间禁成功判定
  Parent: 101
  Do: 任务处于 `cancel_requested` 时，即使到达与 refs 相符的成功证据，也不生成 patch/report 交付、不发起终态回调，证据只进入取消对账。
  Red: `go test ./internal/api -run '^TestCancelRequestedBlocksDelivery$' -count=1` → `success evidence during cancel_requested must not produce a patch or a delivery callback`
  Min: 复用 60 的仲裁前置与 102 的取消对账；成功证据只落对账事实，不落交付事实。
  Closes: GAP-4 | Dep: 101,102 | Blocks: —
  Ref: M0 §3（已接受取消只走取消对账）；PRD FR-28
  QA: + 期间到达成功证据后没有 patch/report 产物、没有终态回调，证据仅在对账里可见；- 生成交付物或发出回调时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-190-blocksuccess.txt`
  Commit: `feat(api): block delivery while cancellation is requested` | Category: deep-low。

- [ ] 191. cancel_requested 期间禁新 attempt
  Parent: 101
  Do: 任务处于 `cancel_requested` 时不再创建新 attempt，恢复路径与派发路径都不得写入新 attempt。
  Min: 复用 78 的派发前置与 60 的仲裁；在派发入口读任务当前状态拒绝。
  Red: `go test ./internal/api -run '^TestCancelRequestedBlocksNewAttempt$' -count=1` → `a cancellation in progress must not create a new attempt`
  Closes: GAP-4 | Dep: 101,78 | Blocks: —
  Ref: M0 §3；PRD FR-28
  QA: + 期间派发被拒且 attempt 计数不变；- 出现新 attempt 时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-191-blockattempt.txt`
  Commit: `feat(api): refuse new attempts while cancellation is requested` | Category: deep-low。
- [ ] 192. 清理失败留下可查的错误记录
  Parent: 102
  Do: 取消请求期间清理失败时，状态保持 `cancel_requested`、租约继续占用，并在同一路径追加一条不带迁移标记的 `progress_note`，内容含清理动作与脱敏后的失败原因。只使用冻结事件名，不新增事件。
  Red: `go test ./internal/api -run '^TestCleanupFailureIsRecorded$' -count=1` → `a failed cleanup must be recorded while the task stays cancel_requested`
  Min: 复用 102 的收敛前置与 5 的追加；只新增一条 `progress_note`，不新增状态或事件名。
  Closes: GAP-4 | Dep: 101,102 | Blocks: —
  Ref: M0 §2、§5（`progress_note` 冻结事件名）；PRD FR-28。
  QA: + 清理失败后状态仍为 `cancel_requested`、租约仍占用，SSE 流（7、18）能收到该条 `progress_note` 且原因已脱敏、不含凭据；- 状态被改写、租约被释放，或没有任何记录出现时断言变红。 Ev `.omo/evidence/omo-orchestration-platform-v1/task-192-cleanupfail.txt`
  Commit: `feat(api): record cleanup failures while cancelling` | Category: deep-low。
