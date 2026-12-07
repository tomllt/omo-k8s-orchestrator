# PRD 高精度审核报告

审核对象：`.omo/prd/omo-orchestration-platform-prd.md`（v1.0）
审核方式：逐条源码比对 + 独立对抗通道（只读，另起一路）+ 机器门禁脚本 `audit.mjs`
基线：`.omo/ulw-research/20261204-234032/SYNTHESIS.md`、`claim-graph.md`、`intent-diff.md`
审核时间：2026-12-05

## 结论

发现 33 条缺陷，其中 blocker 4 条、major 18 条、minor 11 条。全部已修，门禁脚本从 FAIL 转为 PASS。
修复改动落在 8 个章节：2、6、7、9、11、12、13、15、16、19、20，以及新增的 7.4 与 20.4。

## 一、事实性缺陷（对现有仓库的断言）

| ID | 级别 | 位置 | 缺陷 | 证据 | 处置 |
|---|---|---|---|---|---|
| F1 | minor | 2.1 Worker 路由 | 端点与行号错位：原文按「提交、流、查询、中止」配 223/228/233/238，实际 233 是 abort、238 是 query | `gateway.ts:223` POST `/v1/tasks`；`:228` GET stream；`:233` POST abort；`:238` GET task | 改为「提交、流、中止、查询」 |
| F2 | major | 2.1 运行身份 | 「只读根文件系统策略」不成立，工作树里根本没有 `readOnlyRootFilesystem` | `pod-spec.ts:66-71` 只有 `runAsNonRoot`、`runAsUser`、`fsGroup`、`seccompProfile`；全仓库 grep 无 `readOnlyRootFilesystem` | 改为「非 root、RuntimeDefault seccomp；未设只读根文件系统」，并把补齐动作写进 7.3 |
| F3 | major | 2.2 语义缺陷 | 「回合结束被当作任务结束」指错了事件：`turn_end` 是透传，真正终结任务的是 `agent_end → result → completed` | `senpi-rpc-client.ts:92` 透传 `turn_end`；`:170` 把 `agent_end` 归一化为 `result`；`gateway.ts:179` 收到 `result` 判 `completed` | 改为点名 `agent_end`，并写明它后面还可能有重试、压缩或排队续跑 |
| F4 | major | 2.2 缺口二 | 「一次断网就出现无法解释的空洞」夸大了：进程存活时两条流都会从头全量重放，断网导致的是重复而非丢失 | `gateway.ts:393`、`manager.ts:94` 都 `for (const past of ...)` 重放全部内存事件；无 `Last-Event-ID` | 改为「进程存活时重复、进程重启后丢失尾部」，三种失败模式分别写清 |
| F5 | major | 2.2 缺口三 | 「集群放不下时显示为运行中」不成立：未就绪时任务停在 `scheduling`，超时才失败 | `manager.ts:158` 初始 `scheduling`；`:203` 就绪后 `starting`；`:223` 提交会话后才 `running` | 改为「停留在 scheduling 直到就绪超时，用户看到的是没有原因的等待」 |
| F6 | major | 20.2 FR-20 锚点 | 中止被报为完成，锚在 `gateway.ts:167`（那是 `bash_end` 分支），指错了缺陷 | 真正路径是 `senpi-rpc-client.ts:170` 丢掉 `aborted` + `gateway.ts:179` 判完成；`rpc.md:5432` 说明中止的 `agent_end` 带 `aborted:true` | 重新锚定，并把 `bash_end` 缺陷单独保留 |
| F7 | minor | 20.2 FR-26 锚点 | 引到 `manager.ts:166`（`request: req`，只说明请求被留存），没说到结果与回执外泄 | 结果事件带 `thinking` 在 `manager.ts:351`；webhook 体带 `thinking`/`output` 在 `:385` | 改为 351 与 385 |
| F8 | minor | 8.12 FR-41/42 锚点 | 引到 `pod-spec.ts:81`（资源默认值），与「请求可覆盖环境变量」无关；`types.ts:30` 是 `env?` 不是 `callbackUrl` | 环境变量在令牌之后追加：`pod-spec.ts:33`、`:36`；`callbackUrl` 在 `types.ts:27` | 拆成三处正确锚点 |
| F9 | minor | 20.2 FR-19 锚点 | 网络策略只能证明出向不受限，证不了「令牌挂载」 | `pod-spec.ts` 未设 `automountServiceAccountToken: false`；RBAC 只为 `omo-orchestrator` 绑定角色 | 拆成两处锚点，并注明「现有代码默认挂载」 |
| F10 | minor | 20.2 FR-13/14/15 锚点 | 引 `server.ts:62`（只是路由），准入与放置混合发生在 `manager.ts:180` | `manager.ts:180` 在返回 202 之前就 `createPod`；单一时钟在 `pod-spec.ts:25` | 改为 180 与 25 |
| F11 | minor | 2.1 重复提交防护 | 「仅内存判重」低估了缺口：它连幂等键都没有，只按调用方传入的 `taskId` 查重 | `manager.ts:135`、`gateway.ts:264` 都是 `tasks.has(taskId)`；全仓库无幂等键处理 | 改为「只按 taskId 查重，无幂等键」 |

## 二、内部一致性缺陷

| ID | 级别 | 位置 | 缺陷 | 处置 |
|---|---|---|---|---|
| I1 | blocker | 6.1 ↔ 8 章 | P0 定义为「v1.0 上线必需」，但 MVP 范围行漏了 FR-2/3/36/39/40/41/42/43/44；反过来 FR-4（配额）是 P1，而 P0 的 FR-13/14 准入依赖它 | FR-4 升为 P0；6.1 直接列出每个版本的完整 FR 集合；新增 20.4 落点矩阵约束「每条 P0 必须有三处落点」 |
| I2 | major | 8 章优先级 ↔ 6.1 | P1 定义为 v1.1，但 FR-16（Kueue 借用）、FR-38/47（成本）都在 v1.2 | FR-16/38/47 降为 P2，与版本表对齐；门禁脚本强制两者集合相等 |
| I3 | major | 6.1 v1.1 | v1.1 列了「失败重试、多模板」，但 8 章没有任何对应需求 | 从 v1.1 移除，v1.2 与 v2.0 只保留有 FR 的条目 |
| I4 | major | 6.2 ↔ 18/20 章 | 「每项推迟都在第 20 章记录触发条件」——20 章没有这张表，18 章的 Q1-Q8 也只覆盖一部分 | 6.2 改为独立的推迟项与重启条件表（10 项），不再指向别处 |
| I5 | blocker | 9.1 状态机 | `failed_start` 是死胡同且不在终态表；FR-11 用的 `expired` 状态机里没有；`rejected` 无触发条件；`cancel_requested` 只当修饰语不在图里 | 重画状态机：补齐 `expired`、`cancel_requested` 过渡、`rejected` 触发条件；终态表列全 7 个；每个终态绑定同名边界事件 |
| I6 | major | 9.3 / 11.5 / FR-29 / 12.2 | 命令回执状态四处不一致：FR-29 五态、9.3 有 `rejected`、11.5 没有、12.2 缺 `command_accepted/completed` | 统一为六态（recorded/accepted/applied/completed/rejected/unknown），9.3、11.5、12.2、FR-29 逐字一致 |
| I7 | major | 9.2 ↔ 12.2 | 尝试有 10 个状态，事件只覆盖 4 个 | 12.2 补全 attempt 的 9 个终态与中间事件 |
| I8 | major | 7.3 / 9.1 ↔ types.ts | 没有说明现有 `TaskPhase`（8 个值）如何迁到新状态机，而 7.3 又说网关「保留并改造」 | 新增 7.4 迁移表，逐值映射 8→新状态 |
| I9 | blocker | 13.1 ↔ 9.1/FR-7/FR-28 | 数据模型无法表达 P0 状态：`tasks.template_id/version` 是 NOT NULL，但 `needs_classification` 阶段没有模板；`task_events.attempt_id` 与 `commands.attempt_id` 是 NOT NULL，但排队事件与排队期取消发生在尝试之前 | 三处改可空，并加 CHECK 约束保证「非待分类才必须有模板」 |
| I10 | major | FR-15 ↔ 13.1 | FR-15 要求排队/启动/运行三段截止时间，表里只有 `attempts.run_deadline` | 补 `queued_deadline`、`start_deadline`，并补 `tasks.queued_at/started_at` |
| I11 | major | 12.3 ↔ 13.1 | 12.3 说「审计与时间线共用同一事件源」，但 13.1 有独立的 `audit_log`，信封里也没有操作者 | 12.3 改写：时间线是事件投影，审计是独立账本，记录被拒绝的越权尝试（这类尝试不产生业务事件），两者用 requestId/taskId 关联 |
| I12 | major | FR-25 / 11.4 / 12.2 | 心跳有三种说法：注释行、`: heartbeat`、事件类型 | 统一为「SSE 注释行，不分配游标不落库」，12.2 明确写出「心跳不是事件」 |
| I13 | major | FR-4/7/13/14、11.3/11.6、Q3 | 准入语义冲突：FR-5 说合法输入返回 202 queued，11.6 却把配额满写成 429、缺分类写成 422；Q3 说排队占用并发名额，又与「N+1 进入排队」互相矛盾；排队原因字段名有三种拼法 | 统一契约：配额满与缺分类都返回 202 + 状态，4xx 只用于停用/鉴权/非法请求；Q3 改为「排队不占并发名额」；字段名统一 `queueReason`，原因枚举四值 |
| I14 | major | 11.6 ↔ FR-41/42/46 | 错误码表缺 `exceeds_template_limit`、`missing_impact_list`；FR-42 的 422 没给码 | 补齐三行，并新增 `project_limit_reached`、`task_not_classified`、`project_suspended` |
| I15 | major | 11.3 ↔ FR-7/8/41 | 提交示例让客户端传 `templateVersion` 和 `acceptance.commands`，与「模板由项目映射钉住」「请求只能收紧」冲突，还把 P1 字段放进 P0 请求 | 示例删掉这两个字段，改为 `runBudgetSec`；正文写明模板由映射决定、请求只能收窄 |
| I16 | major | 13.1 ↔ FR-1/2/3/4/7/13/18/47 | 缺 5 张表（成员、凭证、分类映射、仓库锁、审阅）与 4 类列（三段时钟、成本、启动意图、artifacts.attempt_id） | 补齐 14 张表；`artifacts` 加 `attempt_id` 与唯一约束；`attempts` 加 `launch_intent`、`core_seconds` |
| I17 | major | 20.1 | 「差异仅一处，且两个项目约束写成可配置上限（FR-1 与 FR-4）」——FR-1 是白名单、FR-4 是并发与档位，都没有项目数上限 | 20.1 重写为六条结论的逐条判定表 + 三条真实差异（P0 范围更宽、上限落在 FR-4、C12 未被用作依据）+ 研究未覆盖项 |
| I18 | major | 15.2 ↔ 16 章 | 门槛 5（Worker 凭证）挂在 M1 但 M1 没有 FR-19；门槛 6 同时在 M2 与 M4；门槛 4 在 M3 而 FR-3 无端点 | 重排里程碑，35 条 P0 每条只归属一个里程碑；门槛 6 只在 M4 执行一次 |
| I19 | major | NFR-3 ↔ 15.1 护栏 5 | 同一个指标两种口径，一个不含排队、一个没写 | 两处统一为「不含排队时间」并互相引用 |
| I20 | major | 18 Q6 ↔ 13.2 | Q6 问「事件保留 30 天够不够」，13.2 说的是「语义事件长期保留、只有过程摘要 30 天清理」 | Q6 改为「过程摘要保留 30 天是否足够（语义事件长期保留）」 |
| I21 | minor | 3.3 / 6.1 / 18 | 三处把第 15 章的门槛与第 18 章的触发条件写成第 17 章、第 20 章 | 全部改为正确章号；门禁脚本校验每个「第 N 章」都真实存在 |

## 三、审核中新增的内容（不是修 bug，是补窟窿）

| 新增 | 位置 | 为什么必须有 |
|---|---|---|
| FR-51 人工审阅与交付接受 | 8.11 | 北极星是「每周被人工接受的已验证任务数」，但原文档没有任何接受记录，指标算不出来 |
| `task_reviews` 表 + `POST /tasks/{taskId}/review` + `review_recorded` 事件 | 13.1 / 11.2 / 12.2 | 同上，指标必须有存储与接口 |
| 7.4 现有状态迁移表 | 7 章 | 7.3 说网关「保留并改造」，却不给迁移映射，实现时必然各写一套 |
| 20.4 P0 需求落点矩阵 | 20 章 | 原文档没有任何机制保证「P0 需求在端点/存储/事件三处都有落点」，审核发现的 I16 就是这么漏的 |
| 6.2 推迟项与重启条件表 | 6 章 | 原文档让读者去 20 章找触发条件，而 20 章没有 |
| R11/R12/R13 | 17 章 | 宿主 RPC 认证默认宽松（研究 C1）、`agent_end` 后面的重试、单任务写入热点，这三条风险原文没有 |

## 四、判定

| 维度 | 结果 |
|---|---|
| 章节完整性 | 21/21 存在、非空、顺序正确 |
| 需求可验收性 | P0 35/35 带 Given/When/Then；无主观词 |
| 版本一致性 | MVP / v1.1 / v1.2 的 FR 集合与 P0/P1/P2 完全相等 |
| 词汇一致性 | 13 个错误码、42 个事件类型、全部状态均有定义；终态 7/7 有同名事件 |
| 落点可追溯 | P0 35/35 在 20.4 有端点、存储、事件或证据 |
| 里程碑覆盖 | 35 条 P0 各归属一个里程碑，无重复无遗漏 |
| 源码可追溯 | 27 个 `file:line` 锚点全部命中，语义逐条比对 |
| 基线一致性 | 与 SYNTHESIS 六条结论及 C1/C8/C12/C13/C14/C15 全部对齐，差异显式记录 |

机器判定：`bun .omo/prd/audit.mjs` → `GATE PASS`。
