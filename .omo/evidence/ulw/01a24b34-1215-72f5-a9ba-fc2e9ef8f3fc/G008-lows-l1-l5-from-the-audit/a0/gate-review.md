# Gate review record for the audit fix campaign

Reviewed against the finding list in .omo/audit/2026-12-07-wave6-code-audit.md.

## Verdict

APPROVE. All 26 findings (5 blockers, 6 highs, 10 mediums, 5 lows) are closed by 12 atomic commits, each carrying a regression test and, for the blockers and the security highs, a transcript from the running binary.

## Per-finding closure

| id | closure | evidence |
|---|---|---|
| B1 | controld mounts auth, API, SSE, internal routes, scanners and retention and holds a real *sql.DB | surface-transcript: B1 |
| B2 | JWT -> api.Caller and worker token -> WorkerIdentity middlewares | surface-transcript: B2 |
| B3 | internal/kube PodClient and internal/objstore S3 client, wired into controld | surface-transcript: B3 |
| B4 | pgx stdlib handle plus statement-split Postgres auto-migration | surface-transcript: B4 |
| B5 | worker observation reporter and a controld deployment manifest | surface-transcript: B5 |
| H1 | cancel paths check RowsAffected and answer 409 on a lost race | surface-transcript: H1 |
| H2 | CONTROL_PLANE_JWT_SECRET required in production | surface-transcript: H2 |
| H3 | refresh tokens hashed in the database with expiry and rotation | authz refresh_persistence_test.go |
| H4 | console parses SSE incrementally | console suite 62 pass |
| H5 | unique conflict replays or conflicts, never invalid_request | idempotency_race_test.go |
| H6 | repo lock contention yields the queue reason | repo_lock_concurrency_test.go |
| M1 | rate limit keys on the peer address | surface-transcript: M1 |
| M2 | credentials AES-GCM encrypted, fingerprint over the plaintext | surface-transcript: M2 |
| M3 | repo credential actually delivered to git | worker-checkout.test.ts |
| M4 | dispatch cancellation emits event and audit row | dispatch tests |
| M5 | metric query failures answer 500 | wave6_metrics_test.go |
| M6 | cancel dispatch failure records unknown | wave4_commands_test.go |
| M7 | artifact keys validated | wave4_artifacts_test.go |
| M8 | duplicate detection via SQLSTATE/result code | wave4_artifacts_test.go |
| M9 | portable scripts verifying real state | ops-scripts.test.ts |
| M10 | static hosting test runs against a disk fixture | static_test.go |
| L1 | deadlines normalised and compared as times | admission tests |
| L2 | task ids carry crypto/rand entropy | task_id_test.go |
| L3 | reserved statuses documented and pinned | reserved_status_test.go |
| L4 | replay body matches the first submission | wave2_api_test.go |
| L5 | release gate verifies evidence content | wave6_gates_test.go |

## Open items carried forward

The audit section 6 items stay unverified here: go test -race needs cgo on this machine, and no real Kubernetes cluster or senpi daemon is reachable, so a fake API server, a fake S3 endpoint and a real Postgres container stand in for them. The root Bun suite keeps four senpi-daemon startup timeouts, two fewer than the audit baseline.

---

## Source audit (verbatim)

# wave 6 代码高精度审核报告

- 审核对象：`ulw/platform-v1-wave1`，HEAD `2ac910c`（与 `origin/ulw/platform-v1-wave1` 一致），499 个受跟踪文件
- 审核方式：只读。逐文件阅读 Go 控制面、TS worker、控制台、迁移与运维脚本；对关键结论做静态交叉验证与一次可执行复现
- 审核日期：2026-12-07
- 本报告不修改任何生产代码；所有结论都可在给定位置复核

## 0. 结论摘要

工程实现的水准高于一般项目：状态机边表、事务内事件追加、围栏校验、SSE 交接顺序都写得严谨，`go build`、`go vet`、Go 全量测试与控制台 58 个测试全绿。

但这份代码当前**不是可运行系统**，而是「完整的库 + 完整的测试 + 一个只提供健康检查的进程」。测试之所以全绿，是因为测试直接调用包函数并手工注入身份，绕过了真实入口。计划自身的最终验证波 F1–F4 仍全部为 `[ ]`，说明计划并没有声称端到端通过——本次审核补上的正是 F1/F2 在代码层应该发现的内容。

| 级别 | 数量 | 含义 |
|---|---|---|
| 阻断 B | 5 | 装配缺失，进程跑起来也不提供任何业务能力 |
| 高 H | 6 | 状态机、安全、前端功能的真实缺陷 |
| 中 M | 10 | 一致性、安全性、可移植性问题 |
| 低 L | 5 | 边界与规范问题 |

已确认正确的实现见第 5 节；无法在本机验证的部分见第 6 节，未计入通过。

## 1. 阻断级：进程层空白

### B1. `controld` 只提供 `/healthz` 与 `/readyz`

- 位置：`controlplane/cmd/controld/main.go:55-63`（`newRouter` 只挂两条探针）、`controlplane/cmd/controld/config.go:42-48`（`startConfig` 只保留 `ping`，数据库句柄被丢弃）、`Dockerfile.controlplane`（镜像入口即该二进制）
- 现象：非测试代码中没有任何包引用 `controlplane/internal/api`。`internal/api`、`internal/authz`、`internal/sse`、`internal/admission`、`internal/reconcile` 的非测试引用数依次为 0、0、0、0、0；`gates` 同样为 0。
- 影响：镜像启动后没有业务路由、没有调度器、没有 SSE、没有对账与保留清理。所有 M1–M4 的「通过」都是 Go 测试内的模拟（假 Pod、内存对象存储、直接构造请求），不是端到端行为。
- 修复方向：在 `controld` 中装配 `authz.Middleware → api.NewServer → api.NewInternalHandler → sse.NewHandler`，并启动 dispatcher、四个过期扫描器与 retention；`startConfig` 持有 `*sql.DB` 而非仅 `ping`。

### B2. 生产身份链从未接线

- 位置：`controlplane/internal/api/projects.go:33`（`WithCaller` 只有定义）、`controlplane/internal/authz/authz.go:500,531`（`Middleware` / `ServeAuthMux` 只有定义）、`controlplane/internal/api/internal_worker.go:33`（`WithWorkerIdentity` 只在测试中使用）
- 现象：`Server.ServeHTTP` 第一行就要求 `CallerFrom(ctx)`，而生产路径上没有任何中间件把 JWT 的 `authz.Actor` 映射成 `api.Caller`；`authz.Actor` 与 `api.Caller` 之间也不存在转换函数。
- 影响：即使把 `api.Server` 挂到路由上，全部业务路由恒返回 401；`/internal/attempts/*` 同样恒 401。内部身份校验代码本身是对的，但永远收不到身份。
- 修复方向：写一个中间件，校验 Bearer JWT 后构造 `api.Caller`（含 `IsPlatformSRE`、`IsComplianceReader` 的映射）与 `api.WorkerIdentity`（含 attempt/podUID 绑定校验），并挂到对应路由。

### B3. 集群与对象存储没有真实实现

- 位置：`controlplane/internal/dispatch/dispatch.go:38-42`（`PodClient` 接口）；实现只存在于 `dispatch_test.go:26`、`gates_test.go:42`、`reconcile_test.go:20`、`cancel_send_test.go:16` 等测试文件
- 现象：`controlplane/go.mod` 没有 `k8s.io/client-go` 或任何 Kubernetes 客户端；`ObjectStore` 只有 `MemoryObjectStore`（`api/templates_artifacts_delivery.go:98`），产物存内存。
- 影响：调度器无法创建 Pod；产物在进程重启后全部丢失，与 PRD 的 S3 兼容存储要求不符；`/artifacts/{id}/download` 只能对内存对象签发下载。
- 修复方向：补 `client-go` 的 `PodClient` 实现与 S3/MinIO 的 `ObjectStore` 实现，二者都通过接口注入，现有测试假实现可继续使用。

### B4. Postgres 通道接不上（计划已声明未完成）

- 位置：`controlplane/cmd/controld/db.go:68`（`postgres://` 返回 `pgxpool`，类型不是 `*sql.DB`）、`controlplane/internal/testdb/testdb.go:75`（「Postgres support is deferred to task 4b」，即计划中仍未完成的 52–55）
- 现象：`store`/`api` 全部接收 `*sql.DB` 且 SQL 使用 `?` 占位符；没有注册 `pgx` 的 `database/sql` 驱动；`db/migrations/0001_init.sql` 没有任何代码路径执行，`testdb` 只加载 SQLite 夹具。
- 影响：生产 Postgres 无法被当前代码使用；Postgres DDL 从未在真实库上执行过，只有 SQLite 夹具与文本级 parity 校验。
- 说明：这一点在计划里是**已知未完成项**（52–55 未勾选），不属于隐藏缺陷；但 B1 修好之前容易被误认为「Postgres 只是没配」。
- 修复方向：用 `pgx/v5/stdlib` 打开 `*sql.DB`；把占位符统一成 `$n` 或引入一层重写；让迁移成为启动步骤并在 CI 对真实 Postgres 跑一遍 parity。

### B5. worker 不上报控制面，且唯一部署清单部署的是已退役进程

- 位置：`src/worker/*` 中不存在任何指向 `/internal/attempts/.../observations` 或 `/execute` 的客户端（`src/worker/runtime-guard.ts:53` 只有本地 cancel server 路由）；`src/orchestrator/main.ts` 已被改为拒绝启动；`k8s/orchestrator-deployment.yaml:41` 仍部署 `omo-k8s-orchestrator:latest`（旧 Bun 镜像，`Dockerfile.orchestrator` 入口即该文件）
- 影响：worker 的观测无法进入 Go 控制面；旧编排器退出码为 1；仓库中没有部署 `controld` 的清单。三段链路（worker → 控制面 → SSE）实际不存在。
- 修复方向：补 worker 端观测上报客户端（带 attempt 绑定与重试），把 K8s 清单换成 `controld` 并删除对退役镜像的引用。

## 2. 高：真实缺陷

### H1. 取消路径绕过状态机且不检查影响行数

- 位置：`controlplane/internal/api/commands.go:181`（queued → cancelled）、`:262`（running → cancel_requested）、`:531`（cancel_requested → running 回退）、`controlplane/internal/dispatch/dispatch.go:192`（queued → cancelled）
- 现象：四处都是裸 `UPDATE ... WHERE id = ? AND version = ?`（或 `AND status = 'queued'`），只判断 `err != nil`，不判断 `RowsAffected`。版本已变时更新 0 行、无报错，随后代码仍插入命令、追加 `task_cancelled` / `progress_note` 事件并提交。
- 影响：事件日志会声称一次从未发生的状态迁移（例如任务实际已 `starting`，日志却写 `queued → cancelled`）；running 取消这一段还完全没有写 `audit_log`，与 `TransitionTask` 的审计约定不一致。派发把 queued 改成 starting 的窗口正好落在这段读-写之间。
- 修复方向：统一走 `store.TransitionTask`，或至少检查 `RowsAffected == 1` 并在 0 行时回滚并返回 `state_conflict`。

### H2. JWT 签名密钥硬编码，且没有任何环境变量读取

- 位置：`controlplane/internal/authz/authz.go:183-184`
- 现象：`SigningSecret` 为空时回落到源码内的固定字符串；全仓库只有 `api/validate.go:23` 提到 `CONTROL_PLANE_JWT_SECRET`，且只是把它列进「禁止调用方覆盖」的名单，没有任何地方从环境读取并注入。
- 影响：任何部署都无法替换密钥；能看到源码的人即可签发 `platform_admin` 令牌。与 `DATABASE_URL` 缺失就拒绝启动的严格策略相比，安全项反而最宽松。
- 修复方向：启动时从环境读取，长度不足或缺失时在 `production` 下拒绝启动（与 `errProductionRequiresPostgres` 同构）。

### H3. 刷新令牌无过期、只存内存，DDL 列闲置

- 位置：`controlplane/internal/authz/authz.go:137`（`refreshRecord` 无过期字段）、`:216-218`（`refreshes`/`revokedJTIs` 为 map）；`db/migrations/0001_init.sql:14-17`（`users.refresh_token_hash/sid/expires_at/rotated_at` 四列）
- 现象：刷新令牌只存在于进程内，无 TTL；登出只把 JTI 记在当前进程；四列 `refresh_token_*` 在 Go 代码中零引用。
- 影响：刷新令牌永久有效；重启后会话与登出状态全部丢失；多副本之间互不认可，副本 A 签发的刷新令牌在 B 上失效。
- 修复方向：刷新令牌落库（哈希 + 过期 + 轮换时间），登出写吊销表；内存 map 只做热缓存。

### H4. 控制台 SSE 整包缓冲，时间线不会实时更新

- 位置：`console/src/lib/sse.ts:147`（`const text = await res.text()`）
- 现象：`res.text()` 要等响应体结束才返回，而 SSE 流永不结束。真实环境下 `connect()` 一直挂住，帧一个都不会被解析；只有服务端断开才一次性渲染。测试使用完整 body 的 mock，因此全绿。
- 影响：IS-2「断线续传、实时可见」在浏览器里不成立；弱网与长任务场景下时间线看起来是冻结的。
- 修复方向：改用 `res.body.getReader()` + `TextDecoder` 增量解析，按 `\n\n` 切帧并保留半帧缓冲；补一条「流未结束即可收到帧」的测试。

### H5. 幂等提交存在检查-插入竞态

- 位置：`controlplane/internal/api/tasks.go:112-130`（先查）、`:273-284`（后插）；约束在 `db/migrations/0001_init.sql:113`
- 现象：两个并发同键提交都会通过查询（查不到），第二条 INSERT 触发 `UNIQUE(project_id, idempotency_key)`，被统一映射成 400 `invalid_request`「Task insert failed」。
- 影响：契约要求幂等在接收点成立；并发重试的客户端会收到 400 而不是首次回执。
- 修复方向：捕获唯一冲突后回查并按「同指纹则回放、异指纹则 409 冲突」处理，与串行路径共用同一个回放函数。

### H6. 仓库写锁并发时抛唯一约束错误，而不是排队

- 位置：`controlplane/internal/admission/admission.go:149`（`ON CONFLICT (project_id, repo_url, task_id) DO UPDATE`）；约束在 `db/migrations/0001_init.sql:170-172`（部分唯一索引 `(project_id, repo_url) WHERE released_at IS NULL`）
- 现象：ON CONFLICT 目标不覆盖真正的单写者约束。用 bun:sqlite 按同构 DDL 实测：第二条未释放锁插入直接报 `UNIQUE constraint failed: repo_locks.project_id, repo_locks.repo_url`。
- 影响：并发准入得到 error 而不是 `repo_write_lock` 队列原因；若上层把它当 500，用户会看到内部错误而不是「在等别人写完」。
- 修复方向：改为 `INSERT ... ON CONFLICT (project_id, repo_url) WHERE released_at IS NULL DO NOTHING` 后检查影响行数，0 行则读取持有者并返回排队决策。

## 3. 中

### M1. 登录限流可被请求头绕过

`controlplane/internal/authz/authz.go:358` 无条件采用 `X-Forwarded-For` 首段作为限流维度，客户端换头即换桶；`RemoteAddr` 还带端口。建议只信任受控代理注入的头，并在直连时回落到 `RemoteAddr` 的 IP 部分。

### M2. 项目凭证没有加密，指纹算的是密文

`controlplane/internal/api/projects.go:601-630` 把调用方给的 `cipherRef` 原样入库，指纹是对该字符串做 SHA-256。没有 KMS/AES 实现，传明文就以明文存储，且指纹无法用来校验明文。

### M3. repo 作用域凭证是空转

`src/worker/runtime-guard.ts:26-34` 取到凭证后只用于返回 `credentialScoped: true`，`git clone` 从未应用它（无 credential helper、无 URL 注入）。私有仓库无法克隆，测试只断言了布尔值。

### M4. `RevokeQueuedDispatch` 无事件无审计

`controlplane/internal/dispatch/dispatch.go:163-196` 直接把任务状态改成 `cancelled`，不追加 `task_cancelled`，不写 `audit_log`，与「每次状态变化都产生事件」的全局约定不一致。该函数目前只有测试调用，属于接线后才会暴露的隐患。

### M5. 指标查询吞错

`controlplane/internal/api/metrics_northstar.go:160,176,184,195` 用 `_ =` 丢弃 `QueryRowContext` 的错误，查询失败时看板静默显示 0，无法区分「没有失败」与「查询坏了」。

### M6. 取消下发错误被吞

`controlplane/internal/api/commands.go:301` 丢弃 `CancelDispatcher` 的返回值，接口仍返回 202；命令可能停在 `recorded`，且没有补偿扫描把它推进到 `unknown`。

### M7. 产物对象 key 未校验字符集

`controlplane/internal/api/templates_artifacts_delivery.go:184` 的 key 由请求体的 `taskId/attemptId/kind` 直接拼接。内存存储无所谓，换成文件系统实现即为目录穿越。建议加 `^[A-Za-z0-9_-]+$` 校验。

### M8. 重复检测依赖驱动错误字符串

`controlplane/internal/api/templates_artifacts_delivery.go:218` 用 `strings.Contains(err, "unique")` 判断重复。SQLite 与 Postgres 恰好都命中，但这是巧合而非契约，换驱动或换语言环境即失效。

### M9. 演练与发布脚本不可移植，且发布验证是本地模拟

`scripts/drill-20.sh:9-10`、`scripts/rollout-verify.sh:12-13` 硬编码 `/home/spark/.local/tools/go/bin` 与 `GOTMPDIR=/working_dir/c_f5a24646eeb0f8e0/.gotmp`；`rollout-verify.sh` 自己写 `active-deployment.json` 再断言它存在，属于模拟而非真实发布验证；`drill-capacity.sh` 与 `drill-eviction.sh` 复用同一个 `TestM4CombinedDrill`，两者只是检查该测试写出的不同 JSON 文件。

### M10. 静态资源测试永久跳过

`controlplane/internal/api/static_test.go:175` 的 `t.Skip("console/dist not built")`：CI 不构建控制台时这条永不执行，控制台托管路径实际上没有回归保护。

## 4. 低

### L1. 截止时间用 RFC3339Nano 字符串比较

`controlplane/internal/admission/admission.go:232,278,328,381` 以文本比较时间。小数位数不同时排序会错（例如 `...01.1Z` 与 `...01.12Z`），扫描最多提前或延后约 1 秒。建议存 `unixepoch()` 或统一固定精度。

### L2. 任务 ID 用纳秒时间戳

`controlplane/internal/api/tasks.go:262` 的 `tsk_<UnixNano>` 无随机成分，同纳秒并发不保证唯一。

### L3. 未使用状态

`expired`、`waiting_approval` 在契约中定义但不在 `signedTaskEdges` 内，`TransitionEventType` 的 `expired` 分支永远走不到。契约注释说明是 v1.1 保留，可接受，但应在文档中标注为不可达。

### L4. 幂等回放返回体与首次不同

`controlplane/internal/api/tasks.go:119-126` 只返回 `{id,status}`，首次提交返回 `{id,status,queuedDeadline}`。客户端无法用同一形状解析。

### L5. 发布门禁只认 `ok:true`

`controlplane/internal/gates/wave6_gates.go:124-150` 的 `EvaluateReleaseReadiness` 只检查每个证据文件的 `ok`/`verdict` 字段，任何伪造 JSON 都能通过。它是一份清单，不是控制。

## 5. 已确认正确的部分

- `TransitionTask`（`store/terminal.go`）：事务内终态仲裁、边表校验、`version` 乐观锁 + `RowsAffected == 1`、事件与审计同事务提交。
- `events.Append`：游标从 `tasks.last_event_cursor` 行内分配，事务内插入，提交后才 `Notify`；`Replay` 严格按 cursor 升序分页，limit 有上下界。
- SSE 服务端（`sse/handler.go`）：先订阅后取快照，交接窗口不会漏事件；`retention_reset` 先于回放发出；心跳与单发送者排空；`Last-Event-ID` 与 `after` 两种游标都支持。
- attempt 围栏（`store/fence.go`）：每次迁移先校验当前 `(attemptId, fence)`，更新后检查影响行数。
- API 项目级授权：提交要求 owner/submitter，列表与详情要求成员，管理端旁路只对 platform admin 开放；凭证写入要求 owner。
- 静态资源处理（`api/static.go`）：`path.Clean("/"+path)` 后查文件，无目录穿越。
- 测试规模真实：Go 192 个测试、控制台 58 个测试；`go build ./...` 与 `go vet ./...` 干净。

## 6. 未能验证

| 项目 | 原因 |
|---|---|
| `go test -race` | 本机没有 gcc，`-race requires cgo`，竞态检测未运行 |
| 真实 Postgres | 代码路径未接线（B4），且本机无实例 |
| 真实 Kubernetes | 无 `PodClient` 实现（B3），本机无集群 |
| 真实 senpi 守护进程 | 根目录 `test/worker-real-senpi.test.ts` 依赖 daemon，本机不可用 |
| 根目录 Bun 套件 | 14 个测试中 6 个失败：Bun 把 `/tmp` 解析成 `\tmp`、git 解析成 `%TEMP%`，fixture 的 `git commit`/`git clone` 看不到同一目录，属环境差异 |

## 7. 与计划状态的关系

- 192 个实现行中 187 行已勾选，剩余 52、53、54、55、161 未完成——正好对应 Postgres 平价（52–55）与一条重试/补偿相关单元（161）。Postgres 缺口是计划内已知项。
- 最终验证波 F1–F4 全部为 `[ ]`；`F1-compliance.md` 记录的判定是 `NOT PASS - NOT COMPLIANT`（在 `1f744b0` 上执行，当时实现尚未落地）。因此计划本身没有声称端到端通过。
- 需要修订的是**勾选口径**：77/78（Pod 创建与撤销）、44/140/145（镜像、演练、滚动发布）等行已勾选，但其生产装配或真实环境执行并不存在。建议在计划中把这些行的完成定义固定为「单元测试通过」，另设一行「运行时装配」承接 B1–B5。

## 8. 建议的修复顺序

1. **接线**（B1、B2）：`controld` 装配中间件、API、内部处理器、SSE、dispatcher、过期扫描器与 retention；`startConfig` 持有 `*sql.DB`。
2. **补实现**（B3、B4）：`client-go` 的 `PodClient`、S3/MinIO 的 `ObjectStore`、`pgx` stdlib 的 `*sql.DB` 与真实迁移执行。
3. **安全三件套**（H2、H3、H1）：JWT 密钥从环境读取并在生产缺失时拒绝启动；刷新令牌落库并加过期；取消路径改走 `TransitionTask` 或至少检查 `RowsAffected`。
4. **前端实时性**（H4）：SSE 改增量读取，补一条流未结束即可收帧的测试。
5. **一致性收尾**（H5、H6、M4–M8）：幂等冲突回放、仓库锁并发语义、事件与审计补齐、对象 key 校验。
6. **部署**（B5）：K8s 清单换成 `controld`，删除对已退役镜像的引用。

## 附录：复核命令

```
cd controlplane
go build ./...
go vet ./...
TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./...
```

```
cd console && bun install && bun test          # 58 pass
cd . && bun test test/                          # 8 pass / 6 fail（环境）
```

关键静态核对：

```
grep -rl '"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"' --include=*.go \
  | grep -v _test.go          # 无输出：API 未被任何生产代码引用
grep -rn "WithCaller("        # 只有定义
grep -rn "openDatabase("      # 只被 ready.go 与测试调用
```

仓库锁语义复现（bun:sqlite，与 DDL 同构）：

```js
db.run("CREATE UNIQUE INDEX repo_locks_single_unreleased_idx ON repo_locks (project_id, repo_url) WHERE released_at IS NULL")
// 第一条未释放锁插入成功；第二条报 UNIQUE constraint failed
```
