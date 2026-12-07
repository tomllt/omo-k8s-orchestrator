# v1.0 M0 契约签收记录

## 1. 基线与签收范围

冻结版本：`v1.0-M0.1`，日期：2026-12-05。先签收 FR-15、FR-18、FR-43，后按同一基线补齐任务 41 的剩余契约。发生差异时，以本文明确列出的决定为准；其余沿用 PRD。改变已冻结的行为需要再次记录差异与签收。

| 项目 | 本次记录 |
| --- | --- |
| 产品基线 | [PRD v1.0](../prd/omo-orchestration-platform-prd.md)，文件 SHA-256：`9d60796a2fac4267d9952d18097360ad8b17791c861a640258336a4605d24f01` |
| 工程基线 | [v1.0 实施计划](omo-orchestration-platform-v1.md)，文件 SHA-256：`5fe689c2112aea4458dd2cce0c8a4cfc23a24a869f62d8ba8a206581fb502454` |
| 首次签收 | 用户回复「按推荐签收」；范围为 FR-15 的查询与时钟、FR-18 的两段事务、FR-43 的两阶段验收。 |
| 本次签收 | 同一用户确认「本人兼任两职」，随后回复「按推荐补齐并签收」。本次范围扩至任务 41 的完整 M0 契约，包括本文六节和所链接的模板 v3 schema。 |
| 产品与工程签收 | 本次会话用户（兼任产品负责人、工程负责人），2026-12-05。仅签收实施和验收依据，不签署上线门槛的运行结果。 |

依据：PRD:147-159、PRD:968-979；计划:680-709。上表工程摘要对应签收时的计划内容，不含后续任务勾选状态的变更。门槛与证据见[任务 41 记录](../evidence/omo-orchestration-platform-v1/task-41-m0.md)。

**版本边界。** v1.0 只交付白名单项目和单一版本化流程；PRD 的 P1/P2 仅开放 FR-8 的受控基线检出、FR-35 的受控下载、FR-49 的取消强制终止。不得开放调用方自带验收命令、通用重试、审批执行、阶段历史或自动合并。

**发布模板。** [模板 v3 的结构约束](../../testdata/contracts/template-v3.schema.json)是任务 22 和 42 共用的输入。`schemaVersion=3` 是结构版本，模板 ID、发布版本、内容 hash 是外层不可变绑定。步骤按数组顺序执行；每步必填唯一 `id`、工具白名单、CPU 毫核、内存 MiB、超时秒数、至少一项命令及期望退出码、失败策略。v1.0 唯一策略 `stop`：失败即停止，验收失败不被模型自述覆盖。结构约束之外，发布者必须核对跨步骤 ID 唯一、工具来自部署批准集合、资源和时间不超档位上限、`modelProfile` 命中部署配置。模板发布与执行入口均验证；未知字段、审批步骤、任意模型地址或密钥不进入执行。

**身份与模型边界。** 对外用户 API 只接受验证过签名、发行者、受众和有效期的 JWT；以 `sub` 查当前成员关系。平台管理员来自服务端 `PLATFORM_ADMIN_USER_IDS`，空名单无人获权，管理员不自动成为项目成员。SRE 与合规只读身份同样取自可信部署授权，不从调用方自报角色取得。控制面公开监听不挂内部路由。内部双向 TLS 区分控制面出站、服务端、模型代理及 Worker 叶身份；Worker 叶证书只绑定 `(attemptId, fence, podUID)`。控制面先按已持久化意图绑定 UID，再签发并挂载专用短期证书；不等 Worker Ready 才签发。续期重验绑定，回收即撤销，Worker 不得持有签发私钥、控制面客户端凭证、数据库凭证或服务账号令牌。

模型代理目标固定为 `omo-model-proxy.omo-system.svc:8443`，仅允许 `omo-system` 中带 `app.kubernetes.io/name=omo-model-proxy` 的目标 Pod 和 TLS 端口 8443。Worker 适配层用当前叶身份连接代理；Senpi 使用 `openai-completions` 兼容入口 `POST /v1/chat/completions`，须支持消息、工具调用、流式增量、结束和错误，不记录提示或输出正文。`modelProfile` 仅解析部署批准的模型映射；代理校验当前绑定和预算，再使用其专用上游 HTTPS 地址和凭证引用，不跟随重定向。具体供应商、密钥值、预算和集群白名单由部署配置提供，不写入签收单；任务 42 用兼容夹具、44 配置、37 在发布版验收。依据：PRD:302-317、PRD:906-923；计划:698-708。

## 2. 路由、权限与可观察副作用

PRD 第 296–297 行要求三段时钟分离；第 1114 行将查询落点指向 `/stages`，但第 420–421 行将阶段历史 FR-50 列为 P1。按计划第 686 行签收：v1.0 由任务 9 的 `GET /api/v1/tasks/{taskId}` 返回排队、启动、运行三个截止时间，未开始的阶段返回 `null`；任务 30 的 `GET /api/v1/tasks/{taskId}/diagnostics` 返回分段耗时。v1.0 不发布 `/stages`，不因此推迟 FR-15。

依据：PRD:107-120、PRD:513-551、PRD:616-637。以下为公开业务 API，统一前缀 `/api/v1`。每行均测未认证 **401**；有项目或平台权限要求的行均测已认证越权 **403**、无数据泄露、无业务副作用并留拒绝审计。`GET /projects` 仅按身份过滤，无可见项目时返回空列表。末列说明该路由的 **409** 场景；“无”表示不存在业务版本冲突。写操作与成功审计同事务提交，拒绝审计不得被业务回滚抹掉。

| 方法 | 相对路径 | 主管任务 | 允许身份 | 成功结果 / 写入 | 409 验收 |
| --- | --- | --- | --- | --- | --- |
| GET | `/projects` | 8 | 已认证 | 可见项目、配额使用和运行数；只读 | 无 |
| POST | `/projects` | 8 | 平台管理员 | 201；原子创建项目、仓库登记和首位负责人 | 同键异内容 |
| GET | `/projects/{projectId}` | 8 | 项目成员 | 配额、档位、状态、版本及已配置凭证标记；不回显凭证 | 无 |
| PATCH | `/projects/{projectId}` | 8 | 项目负责人 | 按 `If-Match` 更新并递增版本 | 版本过期 |
| GET | `/projects/{projectId}/members` | 28 | 项目成员 | 本项目成员与角色；只读 | 无 |
| POST | `/projects/{projectId}/members` | 28 | 项目负责人 | 给现有账号授予 owner/submitter/reviewer | 变更将移除最后一位负责人 |
| DELETE | `/projects/{projectId}/members/{userId}` | 28 | 项目负责人 | 撤权，旧 JWT 再读项目即拒绝；重复撤权无第二次副作用 | 不得移除最后一位负责人 |
| PUT | `/projects/{projectId}/credentials` | 8 | 项目负责人 | 只写受控引用和指纹，读取同资源 405 | 无 |
| GET | `/projects/{projectId}/templates` | 8、22 | 项目成员 | 本项目模板、版本、步骤与映射；只读 | 无 |
| POST | `/projects/{projectId}/templates` | 8、22 | 项目负责人 | 验证 spec 后发布不可变版本并登记分类映射 | 同键异内容或版本已占用 |
| POST | `/projects/{projectId}/tasks` | 9、31 | 项目提交者 | 新任务 202、同内容重放 200；可引用同项目驳回记录 | 同键异内容 |
| GET | `/projects/{projectId}/tasks` | 9 | 项目成员 | 状态/分类/时间筛选与分页；只读 | 无 |
| GET | `/tasks/{taskId}` | 9 | 项目成员 | 状态、原因、位置、版本、三个截止时间或 null；只读 | 无 |
| PATCH | `/tasks/{taskId}` | 9、22 | 项目提交者或负责人 | 比较版本、补分类、钉住模板并入列 | 版本过期或当前状态不允许 |
| GET | `/tasks/{taskId}/attempts` | 30 | 项目成员 | 返回尝试、Pod 名与 UID；只读 | 无 |
| GET | `/tasks/{taskId}/events` | 30 | 项目成员 | `after` 排他，默认 0；`limit` 1–500，默认 100；按游标升序 | 无 |
| GET | `/tasks/{taskId}/stream` | 7、18 | 项目成员 | 先鉴权再发送 SSE，按最后游标续传；只读 | 无 |
| POST | `/tasks/{taskId}/commands` | 23、24 | 本任务提交者或本项目负责人 | v1.0 仅 cancel；记录命令并返回回执 | 期望绑定冲突、异内容重用 ID 或当前状态不支持 |
| GET | `/tasks/{taskId}/artifacts` | 25 | 项目成员 | 本任务产物索引及 hash；只读 | 无 |
| GET | `/artifacts/{artifactId}/download` | 25 | 产物所属项目成员 | 唯一下载入口；核归属后签发不超过 15 分钟的私有链接 | 无 |
| POST | `/tasks/{taskId}/review` | 31 | 本项目审阅者 | 对已验证成功任务接受或驳回；驳回需原因，发审阅事件 | 已接受或状态不允许 |
| GET | `/tasks/{taskId}/diagnostics` | 30 | 项目成员或获准 SRE | 四段耗时、失败阶段与脱敏证据；只读 | 无 |
| GET | `/audit` | 29 | 项目负责人限本项目；管理员或获准合规角色限授权域 | 按项目、任务、操作者、时间、动作检索；只读 | 无 |
| GET | `/platform/settings` | 35 | 平台管理员 | 只读集群标识、档位、策略摘要；无密钥或可写全局配置 | 无 |
| GET | `/metrics/north-star` | 38 | 平台管理员或获准只读运维 | 周接受任务数、护栏、窗口与样本数；只读 | 无 |

项目创建必须传同环境已注册的 `initialOwnerUserId`；缺失、格式错误或不存在均不创建项目/成员。平台默认最多同时开通 2 个活动项目，创建与恢复停用项目共同争名额。负责人授予或收回成员资格，平台管理员无该项目负责人身份时不能代授。审批中心显示 v1.0 不支持审批动作，已认证的能力信息可随项目列表读取，不另开审批路由。

**非业务监听。** `GET /healthz`、`GET /readyz` 为根路径探针（2），`/` 托管同源控制台（32）。内部观测 `POST /api/v1/internal/attempts/{id}/observations`（15、16）只接受该 attempt 的 Worker 身份，按 `deliveryId` 去重。内部 Worker 握手、派发、停止（16、42）只接受控制面出站身份；稳定入口分别为 `GET /internal/ready`、`POST /internal/attempts/{id}/execute`、`POST /internal/attempts/{id}/cancel`。重发同输入返回原回执、异内容 409；新进程或异 UID 不启动。模型代理的模型调用端点只接收绑定 Worker；代理以独立服务身份调用 `POST /api/v1/internal/attempts/{id}/model-access`（44）核验档位和剩余预算，无权派发或写任务。TLS 认证失败可在握手阶段结束，不伪造用户 API 的 401。任一内部接口不能从公开监听访问。

## 3. 状态、时钟与终态仲裁

排队时钟从任务首次进入 `queued` 起算，绝对截止时间持久化在 `tasks.queued_deadline`，不依赖 attempt 已经存在；重启、幂等重放和排队原因变化均不延长截止时间。启动截止时间从进入 `starting` 起算，运行预算从 Worker 接单并进入 `running` 起算。绑定 Pod UID 本身不启动运行时钟。依据：计划第 394、700 行。

验收：分别设置两种排队预算。在允许等待超过 30 分钟的样本中，排队 30 分钟并重启控制面，详情仍返回原排队截止时间，运行截止时间为 `null`，运行预算未被扣减。在配额一直阻塞、截止时间已到的样本中，重启后按原截止时间收敛为 `failed/queue_timeout`，attempt 数仍为零。责任任务：9、11、27、30。

依据：PRD:429-477、PRD:889-898；计划:687-689、计划:693-702。无 `submitted` 状态。初态为 `needs_classification` 或 `queued`；补分类进入 `queued`，超期进入 `rejected/classification_timeout`。仅这两个未绑定分类的情形允许模板 ID、版本和 hash 同为空；所有可执行状态必须三者齐备。

| 来源 | 目标 | 唯一准许的推进依据 |
| --- | --- | --- |
| `queued` | `starting` | 同一已绑定 UID 的镜像已可用或容器就绪；仅创建、绑定或调度不够 |
| `queued` | `failed` / `failed_start` | 排队到期 `queue_timeout` / 同 UID 镜像拉取失败 `image_pull_failed` |
| `queued` | `cancelled` | 排队取消立即终态；先撤销派发，已发请求认领并清理，不发送执行或停止命令 |
| `starting` | `running` / `failed_start` | Worker 已接单 / 启动失败、截止或执行进程无法确认 |
| `running` | `succeeded` / `failed_verification` / `failed` | 成功需期望输入成功、新静默证据、独立检查与产物通过且 refs 未变；检查或交付失败 / 执行失败、超时、驱逐或非主动中止 |
| `running` | `cancel_requested` | 已授权运行取消先记录命令；不得直接取消 |
| `cancel_requested` | `cancelled` | 同 attempt 的停止证据；清理失败或仅获删除回执仍保持请求中 |
| `cancel_requested` | `running` | 仅限已证实命令被拒且未应用、同一执行仍活跃；记录依据。不能以清理错误或证据缺失回退 |

`waiting_approval` 与审批产生的 `expired` 保留枚举，v1.0 不进入。终态 `succeeded / failed / failed_verification / failed_start / cancelled / rejected / expired` 不可覆盖。终态写入持任务锁，比较版本、当前 fence、取消状态、截止时间；已接受取消只走取消对账，已到运行截止走超时。迟到 refs 差异只按 task/attempt 去重追加 `delivery_contract_violated` 审计，不再发终态或回调。`willRetry`、压缩或排队续跑不能作为停止证据；未请求取消且已证实中止、无续跑时 `running→failed`，原因 `aborted`。

尝试路径：`planned→launching→bound→active`；`planned→superseded`、`launching→launch_failed`、`bound→abandoned`、`active→completed/failed/aborted/lost`。新尝试 fence 必须递增；不自动重跑。排队撤销后不重发创建，`dispatch_cancelled` 不改写任务终态；仍有资格时只用原意图和确定名，核验对象归属后认领。启动超时保留 `bound` 与租约，运行超时保留 `active` 与租约；重启扫描待清理组合，证实原 UID 已停止后分别记 `abandoned`、`aborted` 并释放写锁。驱逐中的活跃尝试为 `lost`，任务 `failed/evicted`。

命令按 PRD 状态图和事件表签收**六态**（第 477 行“五种”为计数笔误）：`recorded→accepted→applied→completed/unknown`，或 `accepted→rejected`（必须有原因）。`unknown` 进入对账，不盲目重发。提交者只能取消自己提交的任务；项目负责人可取消项目内任何任务。以持久化 `submitted_by` 判定，客户端不能代填。无 attempt 的排队取消允许空期望绑定；运行取消须匹配 attempt、会话与期望回合；重放先授权再取原回执。终态取消返回原状态，无新动作；未分类或启动中不支持发起取消。

## 4. 提交、幂等响应与交付

明确替代 PRD 第 307 行“提交、尝试与启动意图在同一事务内落库”的要求；保留第 308 行关于创建响应丢失后认领原 Pod 的验收。以计划第 694 行为准：

1. **受理事务（任务 9）：** 原子保存任务、执行输入、幂等指纹及初始事件。提交成功才返回 `202`，此时可以没有 attempt 和 Pod。
2. **派发事务（任务 12）：** 准入通过后，原子保存当前 attempt、启动意图及派发事件。事务提交后才请求创建 Pod；未获准入不创建 attempt。

保留的保证：控制面重启不要求调用者重新提交，不丢失执行输入，不因创建响应丢失而重复运行。

依据：PRD:554-589、PRD:616-637、PRD:393-425、PRD:706-898；计划:690-696、计划:702-708。

| 提交场景 | HTTP | 持久结果 |
| --- | --- | --- |
| 新键，映射已存在，配额可用或暂满 | 202 | 同一受理事务写 `queued`、快照、指纹、首批事件与绝对排队截止时间；不创建 attempt |
| 新键，分类无映射 | 202 | `needs_classification`、模板和排队截止为空；保存待校验限制，不派发 |
| 同键同内容 / 同键异内容 | 200 / 409 | 前者返回原 taskId 与 `Idempotent-Replay: true`；后者 `idempotency_conflict`，均不重新解析默认值或重复写入 |
| 非白名单 / 项目已停用 | 403 | 拒绝审计；不创建任务，不占配额 |
| 已知模板时放宽限制 / 覆盖安全参数 | 422 | 不入列；没有映射时仍校验安全参数，补分类时按最终版本重验限额 |

`tasks.execution_input` 的签收字段：`repoId`、完整 `baseCommit`、`description`、可补齐的 `category`、`resourceProfile`、`runBudgetSec`、`requestedResources`、获准的 `toolAllowlist`、可空 `callbackTargetId` 与 `retriesReviewId`。缺可选项用 null，凭证仅存引用，模板 ID/版本/hash 在任务行单独钉住。`tasks.submission_fingerprint` 为原始提交语义字段按固定键序与规范 JSON 编码所得 SHA-256，不含服务端解析的基线或变化的默认配置；保留显式值与缺省的区别。首次提交在项目仓库把基线唯一解析为完整提交，不可解析或歧义即 422；缺省则固化当时默认分支提交。恢复检出只用快照，无法取得原提交即失败。补分类同事务核版本、校验模板限制并绑定，无论成功或失败都不改原始指纹。

`queueReason` 仅为 `project_concurrency / repo_write_lock / cluster_capacity / image_pending`；无阻塞返回 null。`queuePosition` 按同作用域活动排队的 `created_at,id` 从 1 计数，项目级前两项、集群级后两项，无阻塞为 null。镜像失败不同于镜像等待：记脱敏镜像、容器与原因；容量或镜像等待只耗排队预算。单写锁事件带实际持有者 taskId。

回调仅接受项目配置的 HTTPS 白名单目标，快照存目标标识。终态提交后重查白名单，仅发送任务 ID、终态和完成时间，不跟随重定向、不回写终态。成功交付清单仅为 `patch` 和 `report`；脱敏日志摘要置于报告或作为受控诊断引用。按 task/attempt/kind 唯一登记，重复登记 409；下载内容、索引与事件 SHA-256 相等。失败报告有文件、行号、耗时与退出码。每个已验证任务最多一条接受记录；驳回必填原因。获准提交者可用新键及同项目 `retriesReviewId` 创建关联新任务，使用服务端存档原因；不自动重排或改写原终态。

## 5. 事件信封、词表与恢复

| 故障窗口 | 后续实现必须证明的结果 | 责任任务 |
| --- | --- | --- |
| 收到 `202`，尚未获准派发时控制面重启 | 原任务和初始事件可查，attempt 为零。释放配额后，无需重提请求，使用原输入执行一次。 | 9、27 |
| 已提交 attempt、启动意图及 `attempt_launching`，Pod 已创建但回执丢失 | 按原意图核对对象归属，绑定数据库中的 attempt 与实际 Pod UID；重启后仍是同一 UID、一个工作负载，无第二次执行。 | 12、14、27 |

依据：PRD:307-308、PRD:661-699、PRD:1114-1116；计划:335-359、计划:513-530、计划:687-689。冻结 PRD 12.2 的事件名称，不新增心跳或“陈旧观测”业务事件。

| 事件类别 | 冻结名称 |
| --- | --- |
| 任务生命周期 | `task_queued`、`task_started`、`task_succeeded`、`task_failed`、`task_failed_verification`、`task_failed_start`、`task_cancelled`、`task_rejected`、`task_expired`、`task_classification_required` |
| 尝试 | `attempt_launching`、`attempt_bound`、`attempt_completed`、`attempt_failed`、`attempt_aborted`、`attempt_lost`、`attempt_abandoned`、`attempt_launch_failed`、`attempt_superseded` |
| 步骤 | `step_started`、`step_finished`、`step_failed` |
| 可公开摘要 | `plan_ready`、`progress_note` |
| 工具 | `tool_started`、`tool_finished`、`tool_failed` |
| 命令 | `command_recorded`、`command_accepted`、`command_applied`、`command_completed`、`command_rejected`、`command_unknown` |
| 人工审批（保留） | `approval_requested`、`approval_resolved`、`approval_expired` |
| 缺口 | `source_gap`、`retention_reset` |
| 产物 | `artifact_ready`、`verification_finished` |
| 审阅 | `review_recorded` |

信封必填 `v=1, taskId, attemptId, cursor, type, at, payload`；`attemptId` 在尚无尝试时为 null；`step, turnId, toolCallId` 可省略。`at` 为服务端 ISO 时间，`cursor` 为任务内严格递增游标。事务内写状态、游标、事件及对应迁移审计，提交后才通知。每次实际任务迁移恰一条带 `payload.transition={from,to,taskVersion}` 的既有事件，初态 `from=null`；入列 `task_queued`、未分类 `task_classification_required`、进入 starting 或请求取消/已证实回退用 `progress_note`、进入 running 用 `task_started`（取消回退例外），各终态用对应生命周期事件。`attempt_bound` 和普通摘要不更新任务版本。样本：

```json
[
  {"v":1,"taskId":"t1","attemptId":"a1","cursor":3,"type":"progress_note","at":"2026-12-05T10:00:01Z","payload":{"transition":{"from":"queued","to":"starting","taskVersion":2}}},
  {"v":1,"taskId":"t1","attemptId":"a1","cursor":4,"type":"task_started","at":"2026-12-05T10:00:02Z","payload":{"transition":{"from":"starting","to":"running","taskVersion":3}}}
]
```

`Last-Event-ID` 为排他游标；`source_gap` 来自上游中断或同订阅跳号，未知边界留 null；`retention_reset` 含实际清理水位 `through_cursor`。只清理已终态且超过保留期的普通摘要，带迁移标记的摘要长期保留。空闲每 15 秒发 `: heartbeat` 注释，无事件、无游标。上报重投复用 `(attemptId, deliveryId)`，确认以收据和事件提交为准；`subscriptionId` 或源序号不是跨订阅去重键。旧 UID/fence 只记拒绝审计。执行回执仅同 UID、同 Worker 进程标识、同 attempt/fence、同输入可重放；身份丢失不自动开新会话，按第 3 节收敛。

## 6. 错误码、响应样本与签收结论

PRD 第 399–400 行要求 20 路并发请求返回时就指向同一 `attemptId`。按计划第 695 行签收：保留“同键只产生一个初始尝试”，将检查拆到受理和准入两个时点；提交响应不承诺已经有 `attemptId`。

| 任务 21 的验收步骤 | 预期响应与可核对结果 |
| --- | --- |
| 预先占满配额，同项目用一个新键并发提交 20 次相同内容 | 恰 1 次 `202`、19 次 `200`；重放响应带 `Idempotent-Replay: true`，20 个响应指向同一 `taskId`。全部返回时，该任务为 1 行、0 个 attempt、0 个 Pod。 |
| 释放配额并等待首次派发 | 同一 `taskId` 下恰 1 个初始 attempt、1 个 Pod，已绑定 UID 与真实 Pod 一致。 |
| 同一项目、同一键改用不同内容 | 返回 `409 idempotency_conflict`，不创建第二个任务、attempt 或 Pod。 |

依据：PRD:515-519、PRD:639-657；计划:680-686、计划:690-690、计划:705-708。下表是 PRD 11.6 基集；保留 P1 码不等于 v1.0 提供该功能。

| 基集代码 | HTTP | 场景 |
| --- | --- | --- |
| `project_not_allowed` | 403 | 项目或仓库未获准 |
| `project_suspended` | 403 | 停用项目拒绝提交 |
| `forbidden` | 403 | 已认证但权限不足 |
| `idempotency_conflict` | 409 | 同键异内容 |
| `command_conflict` | 409 | 期望绑定不符或异内容重用命令 ID |
| `task_terminal` | 409 | 已终态且请求不允许；终态取消返回原状态 |
| `task_not_classified` | 409 | 未分类不可派发 |
| `project_limit_reached` | 422 | 活动项目数达到平台上限 |
| `exceeds_template_limit` | 422 | 请求超过模板限额 |
| `invalid_security_override` | 422 | 安全覆盖或未允许的回调目标 |
| `missing_impact_list` | 422 | 保留给 FR-46；v1.0 不要求影响清单 |
| `artifact_expired` | 410 | 已过期的产物访问 |
| `rate_limited` | 429 | 限流 |

**M0 补充集合。** 前四项来自任务 41 的明确补充；其余用于本计划要求返回错误、但 PRD 未给出准确代码的路径，避免两端猜测。每行是完整响应样本；实际 `requestId` 由服务端分配。错误信息与 `details` 均脱敏，401 在任何 SSE 数据之前返回。

| 补充代码 | HTTP | 响应样本 |
| --- | --- | --- |
| `missing_idempotency_key` | 400 | `{"error":{"code":"missing_idempotency_key","message":"Idempotency key required","details":{},"requestId":"r1"}}` |
| `unauthenticated` | 401 | `{"error":{"code":"unauthenticated","message":"Authentication required","details":{},"requestId":"r2"}}` |
| `invalid_initial_owner` | 422 | `{"error":{"code":"invalid_initial_owner","message":"Invalid initial owner","details":{},"requestId":"r3"}}` |
| `invalid_base_commit` | 422 | `{"error":{"code":"invalid_base_commit","message":"Invalid base commit","details":{},"requestId":"r4"}}` |
| `version_conflict` | 409 | `{"error":{"code":"version_conflict","message":"Version changed","details":{"currentVersion":3},"requestId":"r5"}}` |
| `state_conflict` | 409 | `{"error":{"code":"state_conflict","message":"Action conflicts with current state","details":{},"requestId":"r6"}}` |
| `invalid_request` | 422 | `{"error":{"code":"invalid_request","message":"Invalid request","details":{},"requestId":"r7"}}` |
| `not_found` | 404 | `{"error":{"code":"not_found","message":"Resource not found","details":{},"requestId":"r8"}}` |
| `method_not_allowed` | 405 | `{"error":{"code":"method_not_allowed","message":"Method not allowed","details":{},"requestId":"r9"}}` |

版本过期用 `version_conflict`；当前状态不支持取消、移除最后负责人、不可变版本/产物重复登记、重复接受用 `state_conflict`；缺驳回原因、非法模板、非法分页用 `invalid_request`。PRD 已有更具体代码时优先使用。授权检查在披露当前绑定、版本或资源内容之前执行。

**签收结论：** 本次会话用户以产品负责人及工程负责人身份签收上述 v1.0 M0 契约。任务 1 可在 M0 文档校验通过后按此版本冻结 Go/TS 类型。本记录不表明后续实现、集群演练或上线门槛已经通过。

## 7. v1.1 变更签收

本节是 2026-12-06 的追加记录，不修改第 1–6 节。第 1–6 节及其中的 v1.0-M0.1 文件摘要保留为历史；本节列出的新摘要取代第 1 节表中的产品与工程基线摘要，之后以本节为准。

**用户决策（原文）。** 「supabase改为sqlite+pg」

**已确认的三项选择。**

1. SQLite 仅用于本地与测试；生产仍为 Postgres。
2. Supabase Auth 与 Supabase Storage 均被替换：控制面自行签发 JWT；产物写入 S3 兼容存储，本地使用 MinIO。
3. 迁移为单一 Postgres DDL 集，附带由它派生的 SQLite 夹具；CI 检查两端的列与约束一致。

**新基线。**

| 项目 | 本次记录 |
| --- | --- |
| 产品基线 | [PRD v1.1](../prd/omo-orchestration-platform-prd.md)，文件 SHA-256：`abbeabc62b00d4eb701222eefd7fb2eabb08a3248692176d695e67a87b098abc` |
| 工程基线 | [v1.1 实施计划](omo-orchestration-platform-v1.md)，文件 SHA-256：`bbc35e862dee0e12514c0b2b185081b0e334cd2d70baf8f968990cef0913277e`（按既有口径，对任务卡勾选状态做 `- [ ]` 归一化后计算） |
| 日期 | 2026-12-06 |
| 核心表 | 15 张：新增 `users`（argon2id 密码哈希、状态、创建/更新时间） |
| 身份 | 控制面自签 15 分钟 access JWT 与 30 天旋转 refresh token；`POST /auth/login`、`POST /auth/refresh`、`POST /auth/logout`、`GET /auth/me` |
| 存储 | S3 兼容对象存储（本地 MinIO）；私有桶与 presigned URL |
| 数据库 | 生产 Postgres；本地与测试 SQLite；单一 Postgres DDL、派生 SQLite 夹具与 CI 平价检查 |

**v1.1 认证端点（追加，不改变第 2 节已签收的业务路由）。** 基础路径 `/api/v1`。

| 方法 | 相对路径 | 主管任务 | 允许身份 | 成功结果 / 写入 | 409 验收 |
| --- | --- | --- | --- | --- | --- |
| POST | `/auth/login` | 43 | 邮箱与密码 | 校验 argon2id 后返回短期 access JWT 与旋转 refresh token，并写登录审计 | 无 |
| POST | `/auth/refresh` | 43 | 有效 refresh token | 旋转 refresh token 并返回新 access JWT；旧 token 立即失效 | token 重用或已撤销 |
| POST | `/auth/logout` | 43 | 已认证用户或有效 refresh token | 撤销当前会话族；重复登出幂等 | 无 |
| GET | `/auth/me` | 43 | 已认证用户 | 返回 `sub`、账号状态、平台角色与项目角色；只读 | 无 |

**范围。** 本节只覆盖数据库、身份与对象存储的替换，以及由此产生的 15 张表和四个认证端点；第 1–6 节的状态机、事件、错误码、取消与幂等矩阵保持不变。依据：PRD:664-676（11.7 身份与会话）、PRD:721-742（13.1 数据库与 `users` 表）、PRD:939-945（13.4 对象存储）。本记录不表明实现、集群演练或上线门槛已经通过。

**v1.1.1 修订记录（进度与任务拆分，2026-12-06）。** 不改变第 1–7 节的产品契约。

本节记录 2026-12-06 对实施计划的两次过程性修订，不改变第 1–7 节的产品契约。

- **进度标记归一化。** `.omo/plans/check-m0.mjs` 在计算工程基线摘要前，把全部任务卡勾选状态归一化为 `- [ ]`，因为执行进度不是签收内容；已签收的 PRD 与计划正文未因进度而改动。
- **任务 4 拆分。** 原卡片同时承担本地测试库、每测试夹具、Postgres 容器路径与跨方言平价，粒度偏粗；现拆为 4（SQLite 测试库、每测试临时库、平价比较器与合成 schema 验收）与 4b（可选 Postgres 容器路径与跨方言平价，阻塞于 4、3）。
- **新基线摘要。** 产品基线 `abbeabc62b00d4eb701222eefd7fb2eabb08a3248692176d695e67a87b098abc`；工程基线 `bbc35e862dee0e12514c0b2b185081b0e334cd2d70baf8f968990cef0913277e`（按上述归一化口径计算）。二者取代第 7 节记录的同名摘要。

**v1.1.2 修订记录（TDD 单元重切，2026-12-06）。** 不改变第 1–7 节的产品契约，只改写计划的执行粒度与进度标记。

- **问题。** v1.1.1 之后仍开放的 41 个任务卡平均包含 8–16 个子契约（任务 9 有 16 个、任务 41 有 30 个），单个子智能体一次要改多张表、多个端点与多个断言，deep-low 通道无法在可接受时间内收敛。拆分粒度过粗是执行失败的直接原因，不是模型选择问题。
- **重切规则。** 一行一行为：每行只描述一个可观察行为，`Red:` 给出第一条必然失败的断言，`Min:` 只做让该断言变绿的最小实现；需要两个独立断言才能验收的行为必须拆成两行。原任务 1–46 的编号全部保留，路由归属 id（7、8、9、18、22、23、24、25、28、29、30、31、35、38、43）不变，新增单元从 47 连续编号到 192，共 192 行实现行 + 4 个终验器：149 为 r29 后拆出的 Worker 丢失分支，150 为平台设置读取端点，151–192 为独立评审要求“一行一个测试”后从复合卡拆出的单测试行（`Parent:` 标明被拆原卡）。
- **原 `4b` 行改为整数行。** 该行违反生产者契约（只接受正整数行号），现改为 52–55 四个单元：Postgres 容器生命周期、每测试独立 schema、实时 Postgres schema 读取器、真实 15 表跨方言平价与控制面写权限。
- **任务 3 重新打开。** 它虽已实现但未达签收条件：`tasks` 缺 `terminal_reason`、`queued_deadline`、`execution_input`、`submission_fingerprint`、`submitted_by`、`retries_review_id`；`tasks_template_binding_check` 是单向约束；`repo_locks` 允许同一仓库两把未释放锁；`task_reviews` 的唯一键含 `reviewer_id`，同一任务可被接受两次；`internal/testdb/testdb.go` 的 `SetMaxOpenConns(1)` 让并发测试静默串行。上述缺陷分别由单元 3、47、48、6 关闭。
- **依赖矩阵单一来源。** 每张卡只写 `Dep`，`Blocks` 由 `Dep` 反推生成；v1.0 里手工各写一份导致 31 行不一致，本版不再重复。
- **新基线摘要。** 产品基线 `abbeabc62b00d4eb701222eefd7fb2eabb08a3248692176d695e67a87b098abc`（未变）；工程基线 `a885448c62b0148774d1213e91b3eae6930ad73d463b1812d91bf6abb2f35ef6`（按同一归一化口径，对任务卡勾选状态做 `- [ ]` 归一化后计算）。二者取代本节上方记录的同名摘要。
- **独立评审。** r29–r43 共 15 轮只读评审，每轮以成品原始 SHA-256 绑定；r29–r42 的判定为 REJECT 并逐条折入（契约冲突、拆分粒度、伪通过断言、缺失实现行），r43 以摘要 `eb365a07` 给出 `[APPROVE]`，无遗留阻塞。评审账本见 `.omo/drafts/omo-orchestration-platform-v1.md`。
- **校验。** `bun .omo/plans/check-m0.mjs` 在本记录写入后重新运行为退出 0：7 节签收、25 条公开路由 + 4 条认证路由、41 个事件、22 个错误码、15 张表、模板 v3 schema。本记录不表明实现、集群演练或上线门槛已经通过。
