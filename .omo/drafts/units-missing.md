- [ ] 16. 只采信当前 Pod 的调度、镜像与就绪证据
  Do: 对账读取已绑定 UID 对应的调度、镜像和容器就绪事实；只绑定、只调度都不能进入 `starting`。镜像可用或容器就绪可触发 `queued→starting`，不能证明 Worker 已接单，也不能启动运行时钟。
  Red: `go test ./internal/reconcile -run '^TestReadyPodIsNotExecutionReceipt$' -count=1` → `ready pod without an execution receipt must stay starting with no run deadline`
  Min: 对当前绑定核对 UID；就绪分支只提交启动迁移与启动截止时间。接单回执由 92 处理。
  Closes: GAP-3 | Dep: 14 | Blocks: —
  Ref: M0 §3；PRD FR-21
  QA: + 对当前 UID 暂扣回执，记录就绪后 `starting`、启动截止已设、运行截止为 null；- 输入其他 UID 的就绪事实，当前任务的状态、版本和两个截止时间不变。Ev `.omo/evidence/omo-orchestration-platform-v1/task-16-facts.txt`
  Commit: `feat(reconcile): scope pod evidence to scheduling and readiness` | Category: deep-low。

- [ ] 104. 命令未确认转 unknown
  Do: `applied` 状态的命令超过「`updated_at` + `commandConfirmWindow`」仍未被确认时转 `unknown` 并进入对账，追加恰一条 `command_unknown`，不盲目重发、不再重投，回执可由读接口取回。被拒分支只归 179。
  Red: `go test ./internal/api -run '^TestCommandUnconfirmedBecomesUnknown$' -count=1` → `an unconfirmed command must reconcile to unknown rather than expire`
  Min: 复用 24 的命令记录与 162 的五条边表。
  Closes: GAP-3 | Dep: 24,57,188 | Blocks: 101,179
  Ref: M0 §3（`applied→unknown`）；PRD FR-29。
  QA: + 未确认转 `unknown` 且 `command_unknown` 恰一条、零重投；- 出现未签收的 `expired` 状态、同名事件多于一条或过期命令被重投时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-104-cmd-term.txt`
  Commit: `feat(api): reconcile unconfirmed commands to unknown` | Category: deep-low。

- [ ] 117. 审计覆盖面矩阵
  Do: 遍历 M0 §2 的业务写路由（包括成员变更、任务取消和审阅），用获准身份在 `GET /api/v1/audit` 验证每个成功写操作和越权拒绝都在 60 秒内可检索；核对操作者、任务或资源、动作、时间与关联命令/游标（适用时）。只读平台设置不作为写路由。
  Red: `go test ./internal/api -run '^TestAuditCoverageMatrix$' -count=1` → `every mutating route must write one audit row`
  Min: 复用 29 的查询与 115 的路由清单。
  Closes: GAP-6 | Dep: 29,59,91,115,31 | Blocks: —
  Ref: PRD FR-37、15.2 门槛 7；M0 §2
  QA: + 写路由全覆盖、字段齐全；- 新增写路由未覆盖时矩阵报出该路由名，且 60 秒内查不到对应审计时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-117-audit-matrix.txt`
  Commit: `test(api): audit coverage matrix` | Category: unspecified-high。

- [ ] 144. 发布前检查清单与门禁（夹具验收）
  Do: 发布清单逐项对应 F1–F4 与 M0–M4 证据文件，缺证据即拒绝发布；本单元的验收只用**测试夹具**证明门禁逻辑：构造缺一份证据的夹具目录 → 拒绝；构造全部存在且判定为 PASS 的夹具目录 → 放行。真实证据的发布判定不在本单元，按 Final verification wave 的前置规定排在 F1–F4 全部 APPROVE 之后。
  Red: `go test ./internal/gates -run '^TestReleaseReadiness$' -count=1` → `a release without M3 evidence must be refused`
  Min: 复用 82/114/140 的判定输出；夹具目录建在测试临时目录，不读 `.omo/evidence`。
  Closes: GAP-8 | Dep: 40,114,140 | Blocks: —
  Ref: PRD 16 章；14 章
  QA: + 两类夹具目录各自得出预期结论；- 门禁只看文件存在不看判定断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-144-readiness.txt`
  Commit: `test(gates): release readiness gate` | Category: unspecified-high。
