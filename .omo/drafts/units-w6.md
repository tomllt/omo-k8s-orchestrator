- [ ] 43. 控制面身份：用户登记与密码哈希
  Do: `users` 表落地 argon2id 哈希（含盐与参数）、唯一邮箱、`disabled_at`；创建用户与改密都只存哈希；明文永不落库也不进日志。
  Red: `go test ./internal/authz -run '^TestPasswordHashedArgon2id$' -count=1` → `stored password must be an argon2id hash`
  Min: 哈希器 + 用户仓储；参数可配置但必须可验证。
  Closes: GAP-9 | Dep: 3 | Blocks: 132,133
  Ref: M0 §2（认证路由）；PRD FR-1
  QA: + 哈希可验证、明文不出现；- 同密码两次哈希不同（盐随机）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-43-hash.txt`
  Commit: `feat(auth): argon2id password storage` | Category: deep-low。

- [ ] 132. 登录签发短时 JWT 与刷新令牌
  Do: `POST /api/v1/auth/login` 校验密码后签发短时 access JWT（含 `sub`、`role`、`exp`、`jti`）与一次性 refresh 令牌；错误密码与未知邮箱返回同一 401 文案与同一耗时量级。
  Red: `go test ./internal/authz -run '^TestLoginIssuesShortLivedJWT$' -count=1` → `access token lifetime must be short-lived`
  Min: 签名器 + refresh 存储（哈希后存）。
  Closes: GAP-9 | Dep: 43 | Blocks: 133,135
  Ref: M0 §2；PRD FR-1
  QA: + 令牌可验签、refresh 只存哈希；- 未知邮箱与错密码响应不可区分。Ev `.omo/evidence/omo-orchestration-platform-v1/task-132-login.txt`
  Commit: `feat(auth): login with short-lived JWT` | Category: deep-high。

- [ ] 133. 刷新轮换、登出吊销与 `me`
  Do: `POST /api/v1/auth/refresh` 轮换 refresh，旧令牌立即失效、重放旧令牌返回 401。登出与 `me` 由 180、181。
  Red: `go test ./internal/authz -run '^TestRefreshRotation$' -count=1` → `a replayed refresh token must be rejected`
  Min: 复用 132 的存储与 29 的审计。
  Closes: GAP-9 | Dep: 132 | Blocks: 134,136
  Ref: M0 §2（4 条认证路由）
  QA: + 轮换后旧令牌失效、新令牌可用；- 重放旧 refresh 成功时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-133-refresh.txt`
  Commit: `feat(auth): refresh rotation, logout and me` | Category: deep-high。

- [ ] 134. JWT 中间件：验签、过期与主体注入
  Do: 中间件校验签名、`exp`、`nbf`、`aud`、`iss` 与允许的时钟偏移，注入 `actor`（userId/role）；所有公开路由默认要求认证，白名单只含 `login`/`refresh`/健康检查。
  Red: `go test ./internal/authz -run '^TestMiddlewareRejects$' -count=1` → `a tampered token must be rejected`
  Min: 路由包装器 + 白名单常量；默认拒绝。
  Closes: GAP-9 | Dep: 133 | Blocks: 135,136,115
  Ref: M0 §2；PRD FR-1
  QA: + 篡改/过期/过期边界各自 401；- 未列入白名单的路由匿名可达断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-134-middleware.txt`
  Commit: `feat(auth): verifying JWT middleware with default-deny` | Category: deep-high。

- [ ] 135. 认证失败审计与登录限流
  Do: 登录失败写审计（不含明文密码与令牌）、同 IP+邮箱连续失败按指数退避限流（有上限）、成功登录清除计数；限流命中返回 429 且不泄露账号是否存在。
  Red: `go test ./internal/authz -run '^TestLoginRateLimit$' -count=1` → `repeated failures must be rate limited`
  Min: 复用 29 的审计与 134 的中间件。
  Closes: GAP-9 | Dep: 132,29 | Blocks: 141
  Ref: PRD FR-1、FR-28
  QA: + 限流与审计正确、无敏感字段；- 成功登录后计数未清断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-135-limit.txt`
  Commit: `feat(auth): login auditing and rate limiting` | Category: deep-low。

- [ ] 136. 401/403 语义与 `WWW-Authenticate`
  Do: 未认证返回 401 带 `WWW-Authenticate: Bearer`，已认证但越权返回 403（不泄露资源存在性）；两条路径都不返回资源字段；错误码与 M0 §6 词表一致。
  Red: `go test ./internal/authz -run '^TestAuthErrorSemantics$' -count=1` → `401 responses must carry a WWW-Authenticate header`
  Min: 统一错误写出器，复用 134 中间件。
  Closes: GAP-9 | Dep: 134,115 | Blocks: 141
  Ref: M0 §6；PRD FR-1
  QA: + 401/403 头与体正确；- 403 泄露存在性断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-136-authcode.txt`
  Commit: `feat(auth): precise 401 and 403 semantics` | Category: deep-low。

- [ ] 45. 前端登录与令牌刷新拦截器
  Do: 浏览器端登录/登出、内存持有 access 令牌、`401` 时用 refresh 换一次并重放原请求（只重放一次，防循环）；刷新失败跳登录并清态。
  Red: `bun test console/src/lib/auth.test.ts` → `a 401 must trigger exactly one refresh and one replay`
  Min: 请求层拦截器；不把 refresh 存 localStorage。
  Closes: GAP-7 | Dep: 133,32 | Blocks: 137
  Ref: PRD 11.1；M0 §2
  QA: + 单次刷新与重放、失败跳转；- 循环刷新断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-45-authflow.txt`
  Commit: `feat(console): login and single-shot token refresh` | Category: visual-engineering。

- [ ] 137. 流式端点的浏览器鉴权与回退
  Do: 4 条认证路由与流式端点用带 `Authorization` 的 `fetch` 完成端到端浏览器测试；无 `ReadableStream` 的浏览器回退到长轮询，语义与 SSE 一致（同样的游标与缺口处理）。
  Red: `bun test console/src/lib/stream-auth.test.ts` → `the stream must be opened with an Authorization header`
  Min: 复用 36/131 的客户端与 7 的语义。
  Closes: GAP-2 | Dep: 36,45,7 | Blocks: 141
  Ref: PRD 11.4；M0 §2
  QA: + 带头上流、回退路径等价；- 回退路径丢游标断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-137-streampath.txt`
  Commit: `feat(console): authenticated streaming with fallback` | Category: deep-low。

- [ ] 37. M4 演练：20 个并发任务基线
  Do: 在真实测试集群恢复 44 的候选镜像对并核对运行时 imageID。对两个白名单项目共提交 20 个任务，记录任务 ID、四段耗时、镜像摘要和证据路径。138、139 在这一批任务中注入容量不足与驱逐，140 汇总这次运行，不再提交一批任务。
  Red: `bash scripts/drill-20.sh` → 未实现时 `drill-20: baseline file not produced`
  Min: 脚本 + 基线 JSON；复用 10/92 的时间戳。
  Closes: GAP-4 | Dep: 112,92,109,146 | Blocks: 138,139,142
  Ref: PRD 15.3；16 章 M4 行；演练必须跑 44/145 验证过的发布镜像对
  QA: + 20 个任务全部收敛且基线可比较，所用镜像为 44 发布、145 验证过的那对；- 超过阈值时脚本非 0 退出。Ev `.omo/evidence/omo-orchestration-platform-v1/drill-20.json`
  Commit: `test(drill): 20-task concurrency baseline` | Category: unspecified-high。

- [ ] 138. M4 演练：容量不足下的排队与恢复
  Do: 为 37 的同一批任务提供容量场景：阻住调度，验证 API 可见 `cluster_capacity`；恢复容量后按原 Pod UID 推进。独立测试可运行场景驱动，M4 只对选中的任务执行注入。
  Red: `bash scripts/drill-capacity.sh` → `drill-capacity: tasks must queue, not fail`
  Min: 复用 112 的夹具与 37 的基线。
  Closes: GAP-4 | Dep: 37,112 | Blocks: 140
  Ref: PRD 15.3、FR-4
  QA: + 无失败、队列按序消化；- 出现 `failed` 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/drill-capacity.json`
  Commit: `test(drill): capacity insufficiency drill` | Category: unspecified-high。

- [ ] 139. M4 演练：Pod 驱逐与收敛
  Do: 运行中驱逐 Pod，验证任务在停止证明后收敛为 `failed`（reason `evicted`）、不重复执行、租约释放、诊断可读。
  Red: `bash scripts/drill-eviction.sh` → `drill-eviction: evicted pod must converge to failed/evicted`
  Min: 复用 93 的清理与 14 的孤儿处理。
  Closes: GAP-4 | Dep: 93,37 | Blocks: 140
  Ref: PRD 15.3、FR-21
  QA: + 终态与原因正确、无二次执行；- 驱逐后仍 running 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/drill-eviction.json`
  Commit: `test(drill): pod eviction convergence` | Category: unspecified-high。

- [ ] 140. M4 判定与演练报告
  Do: 单条演练命令组合 37/138/139 的驱动，从同一次运行的 20 个任务生成 `m4.json`。记录实际镜像双摘要、容量和驱逐结果、真实指标响应、一次签名下载与哈希核对，以及 M1–M3 已产生的门槛证据；缺证据不生成通过报告。阈值判定归 142，不在此提前引用其结果。
  Red: `bash scripts/drill-all.sh` → 未实现时 `m4.json not produced`
  Min: 复用 114 的聚合器结构。
  Closes: GAP-4 | Dep: 138,139,114 | Blocks: 143
  Ref: PRD 16 章 M4 行
  QA: + 三项全过且基线比较有结论；- 基线回退时判定失败。Ev `.omo/evidence/omo-orchestration-platform-v1/m4.json`
  Commit: `test(drill): M4 verdict` | Category: unspecified-high。

- [ ] 38. 北极星度量端点
  Do: `GET /api/v1/metrics/north-star` 按接受记录的周窗口，对已验证成功且被人工接受的任务 ID 去重计数；它是任务数，不是成功率或占比。
  Red: `go test ./internal/api -run '^TestNorthStarMetric$' -count=1` → `north star numerator must count accepted successes only`
  Min: 只读聚合查询；复用 31 的接受记录。
  Closes: GAP-8 | Dep: 31,17 | Blocks: 141
  Ref: PRD 15.1；M0 §2（metrics）
  QA: + 同一周两项已接受交付返回 2；- 混入上周接受、本周仅成功未接受和被驳回样本，计数不得增加。Ev `.omo/evidence/omo-orchestration-platform-v1/task-38-northstar.txt`
  Commit: `feat(api): north star metric` | Category: deep-low。

- [ ] 141. 护栏度量与 `/metrics` 访问控制
  Do: 在 38 的同一已签收端点返回 PRD 15.1 护栏 1–7（成功率、人工介入率、误报完成率、排队 p95、首次可用 p95、恢复演练通过率、跨项目拒绝率）、窗口和样本数；不增设 `/metrics`。平台管理员或获准只读运维可读，匿名 401、已认证越权 403；护栏 8 延期。
  Red: `go test ./internal/api -run '^TestGuardrailMetrics$' -count=1` → `anonymous metrics access must be rejected`
  Min: 复用 38 的聚合与 134 的中间件。
  Closes: GAP-8 | Dep: 38,134,135,136,130,131,137 | Blocks: 142
  Ref: PRD 15.1；M0 §2
  QA: + 用已知样本核对七项值；- 只具备项目成员身份的请求返回 403、无指标数据，且写入一条拒绝审计；匿名 401。Ev `.omo/evidence/omo-orchestration-platform-v1/task-141-metrics.txt`
  Commit: `feat(api): guardrail metrics behind internal auth` | Category: deep-low。

- [ ] 142. 度量回归与基线阈值
  Do: 每次演练后自动比对基线阈值（失败率、队列 P95、四段耗时），超阈即失败并输出差值；阈值集中在单一配置文件中。
  Red: `go test ./internal/gates -run '^TestMetricThresholds$' -count=1` → `a regression beyond the baseline must fail the gate`
  Min: 复用 37/140 的基线与 141 的指标。
  Closes: GAP-8 | Dep: 141,140 | Blocks: 143
  Ref: PRD 15.1/15.3
  QA: + 超阈失败、未超阈通过；- 阈值散落多处断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-142-thresholds.txt`
  Commit: `test(gates): metric threshold regression` | Category: unspecified-low。

- [ ] 40. 运维手册：部署与迁移
  Do: 写成可执行的部署与迁移手册（顺序、回滚前置、幂等重跑、失败停点、验证命令），每条命令可直接复制执行并附预期输出。
  Red: `bash scripts/runbook-check.sh deploy` → 未实现时 `runbook-check: deploy section missing executable commands`
  Min: 手册 + 检查脚本（解析命令块并 shellcheck）。
  Closes: GAP-8 | Dep: 2,55 | Blocks: 144
  Ref: PRD 14 章；M0 §7
  QA: + 命令全部可执行、预期输出匹配；- 手册含占位符断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-40-runbook.txt`
  Commit: `docs(ops): deployment and migration runbook` | Category: writing。

- [ ] 143. 运维手册：回滚与容量
  Do: 补回滚与容量章节：双镜像回滚顺序、迁移不可逆时的处置、容量水位与扩容步骤、演练结论引用；检查脚本同样覆盖新增章节。
  Red: `bash scripts/runbook-check.sh rollback` → `runbook-check: rollback section missing executable commands`
  Min: 复用 40 的检查脚本与 146 的回滚证据。
  Closes: GAP-8 | Dep: 40,142,146 | Blocks: 148
  Ref: PRD 14 章；15.3
  QA: + 回滚章节可执行；- 引用不存在镜像标签断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-143-rollback-doc.txt`
  Commit: `docs(ops): rollback and capacity runbook` | Category: writing。

- [ ] 44. 双镜像构建与摘要登记
  Do: 构建控制面与 Worker 两个镜像，登记摘要与版本标签，同源代码的镜像摘要可复现；构建失败不产出标签。
  Red: `bash scripts/build-images.sh` → 未实现时 `build-images: controlplane image digest missing`
  Min: Dockerfile × 2 + 脚本；复用 15 的旧镜像摘要。
  Closes: GAP-8 | Dep: 13,32,105,141,148 | Blocks: 145,147
  Ref: PRD 14 章；7.3
  QA: + 两镜像摘要稳定可复现；- 缺标签时脚本失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-44-images.txt`
  Commit: `build: reproducible control plane and worker images` | Category: unspecified-low。

- [ ] 145. 滚动升级与回滚验证
  Do: 在夹具集群滚动升级两镜像并验证零丢失（连接排空、任务不中断），再回滚到 15 的钉住镜像并验证旧回归仍通过。
  Red: `bash scripts/rollout-verify.sh` → `rollout-verify: rollback to the pinned image must pass the legacy regression`
  Min: 用 44 的候选双摘要、15 的已钉住旧版本与 80 的排空机制验证升级及回滚；146 在此之后复用部署夹具。回滚测试结束后恢复候选双摘要，不能让 37 在旧镜像上取样。
  Closes: GAP-8 | Dep: 44,15,80 | Blocks: 147
  Ref: PRD 7.3、14 章
  QA: + 升级零丢失、回滚后旧回归通过；- 回滚后旧回归失败则脚本非 0。Ev `.omo/evidence/omo-orchestration-platform-v1/task-145-rollout.txt`
  Commit: `test(ops): rolling upgrade and pinned rollback` | Category: unspecified-high。

- [ ] 146. 版本偏斜兼容
  Do: 旧 Worker 镜像 + 新控制面、新 Worker + 旧控制面两种组合下，观测与派发契约都不破（版本协商字段缺失时按旧语义处理，不静默丢观测）。
  Red: `bash scripts/skew-verify.sh` → `skew-verify: an old worker must not lose observations`
  Min: 复用 145 的部署夹具与 83 的接收器。
  Closes: GAP-3 | Dep: 145,83 | Blocks: 148
  Ref: PRD 7.3；M0 §5
  QA: + 两种偏斜各跑通；- 观测被静默丢弃时脚本失败。Ev `.omo/evidence/omo-orchestration-platform-v1/task-146-skew.txt`
  Commit: `test(ops): version skew compatibility` | Category: unspecified-high。

- [ ] 147. 回滚触发条件与自动停点
  Do: 定义并实现回滚判定（错误率、迁移失败、演练阈值），命中即停止推进并保留现场（不自动回滚终态数据）；判定结果写入证据。
  Red: `bash scripts/rollback-gate.sh` → `rollback-gate: a failing migration must stop the rollout`
  Min: 复用 142 的阈值与 145 的脚本。
  Closes: GAP-8 | Dep: 142,145 | Blocks: 148
  Ref: PRD 14 章；15.3
  QA: + 三类触发各自停点正确；- 命中后继续推进断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-147-rollback-gate.txt`
  Commit: `feat(ops): rollback gate with hard stop` | Category: unspecified-high。

- [ ] 46. 保留期清理作业
  Do: 按保留期清理事件与产物：以 `retention_reset` 前移水位、保留终态任务与审计、删除对象存储内容；清理幂等、可续跑、不破坏回放语义。
  Red: `go test ./internal/events -run '^TestRetentionCleanupAdvancesWatermark$' -count=1` → `cleanup must advance the watermark with one retention_reset`
  Min: 复用 64 的水位语义；作业带租约防并发。
  Closes: GAP-6 | Dep: 64,29 | Blocks: 148
  Ref: PRD 13.3、FR-24
  QA: + 水位前移、终态与审计保留；- 重复清理产生第二个 reset 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-46-retention.txt`
  Commit: `feat(events): retention cleanup with watermark` | Category: deep-low。

- [ ] 148. 老化夹具：过期数据与回放
  Do: 提供老化夹具（超保留期事件、有过期标记的产物索引、跨水位客户端），断言回放返回 `retention_reset` 后补保留的语义事件。获准成员为已过保留期的产物请求链接得到 410 `artifact_expired` 且无链接；不存在的 ID 才是 404。已签发 URL 的到期取件由 107 在对象端验证。
  Red: `go test ./internal/gates -run '^TestAgingFixture$' -count=1` → `an aged client below the watermark must receive retention_reset`
  Min: 复用 46 的清理与 107 的下载语义。
  Closes: GAP-6 | Dep: 46,107,64 | Blocks: —
  Ref: PRD 13.3
  QA: + 老化夹具三条断言通过；- 已删产物返回 200 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-148-aging.txt`
  Commit: `test(events): aging fixture` | Category: unspecified-low。
