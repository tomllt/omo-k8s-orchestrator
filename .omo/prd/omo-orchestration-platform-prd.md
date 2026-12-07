# 基于 OmO 的分布式项目任务自动化编排平台 — 产品需求文档（PRD）

## 文档信息

| 项 | 内容 |
|---|---|
| 文档名称 | 基于 OmO 的分布式项目任务自动化编排平台 产品需求文档 |
| 版本 | v1.1 |
| 状态 | 待评审（v1.1 修订） |
| 日期 | 2026-12-06 |
| 适用仓库 | `omo-k8s-orchestrator` |
| 主要读者 | 产品负责人、平台架构师、后端与前端工程团队、SRE、安全评审 |
| 关联文档 | `.omo/ulw-research/20261204-234032/SYNTHESIS.md`（架构研究）、`report.html`（完整论证与引用）、`claim-graph.md`（声明与证据） |
| 决策基线 | 研究会话的 15 条声明，其中 11 条已进入 verified-claims |

**变更记录**

| 版本 | 日期 | 变更 | 作者 |
|---|---|---|---|
| v1.0 | 2026-12-05 | 首版：范围收窄到可证明的 MVP，补齐需求、契约、状态机与验收 | 平台产品组 |
| v1.1 | 2026-12-06 | 按用户决定「supabase改为sqlite+pg」修订：生产 Postgres、本地与测试 SQLite；控制面自签 JWT 取代 Supabase Auth；产物改用 S3 兼容存储（本地 MinIO）取代 Supabase Storage；新增 `users` 表，核心表变为 15 张 | 平台产品组 |

**阅读指南**：第 1 至 6 章回答「为什么做、给谁做、做到哪」；第 7 至 9 章回答「做成什么样」；第 10 至 16 章是研发与测试的执行依据；第 17 至 20 章是上线与风险治理。所有对现有仓库的事实断言都带 `file:line` 锚点，可在源码中逐条核对；所有架构决策标注了与研究结论的一致性。

---

## 1. 摘要

本产品把「用自然语言或结构化指令提交一个开发任务」变成一条可审计、可恢复、可交互的生产流水线：Web 端按项目提交任务，平台按项目配额与集群可分配资源决定何时、以什么流程执行，在隔离的 Worker 中驱动 OmO/Senpi 会话完成代码修改与验证，并把思考摘要、工具调用、产物与验收结果实时回传；人可以在运行中介入，最终拿到可审核的变更与检查报告。

当前仓库已跑通一条纵向链路：控制面创建 Worker Pod、等待就绪、转发任务、把思考与工具事件转成 SSE、写回调、按超时与空闲回收。但三块地基缺失，使它只能演示一条任务，不能承载多项目生产：任务状态只在进程内、事件没有可续传游标、准入与放置混在一起。

因此 v1.0 的范围被显式收窄：两个白名单项目、一个版本化的「改补丁并跑测试」流程、每次显式尝试一个隔离 Pod，提供提交、状态、断线续看时间线、请求取消、下载已验证补丁与检查报告。追加引导、问答对话框、暂停恢复、自动重跑、写 PR、不互信多租户与通用流程编排进入后续版本。

**一句话定位**：面向研发团队的、以 Kubernetes 为执行底座、以 OmO 为编码智能体、以可审计状态机为骨架的任务编排平台。

---

## 2. 背景与问题

### 2.1 现状：可信原型，不是平台

现有仓库已经具备真实可用的部件，也具备真实的缺口。以下为核对过的现状事实（锚点均在当前工作树中）：

| 能力 | 现状 | 证据锚点 |
|---|---|---|
| Worker 事件归一化 | 思考、工具、bash、文本、结果事件已成型，SSE 与 NDJSON 双格式 | `src/shared/sse.ts:3`、`src/worker/gateway.ts:228` |
| Worker 路由 | 提交、流、中止、查询四个端点齐备 | `src/worker/gateway.ts:223`、`:228`、`:233`、`:238` |
| 控制面路由 | 提交、列表、流、中止、删除 Pod、查询 | `src/orchestrator/server.ts:62`、`:84`、`:89`、`:126`、`:133`、`:139` |
| 任务状态 | 进程内 `Map`，重启即失忆 | `src/orchestrator/manager.ts:49`、`src/worker/gateway.ts:39` |
| 重复提交防护 | 只按调用方传入的 taskId 查重，无幂等键，内存判重 | `src/orchestrator/manager.ts:135`、`src/worker/gateway.ts:264` |
| 事件续传 | SSE 的 `id` 用每任务 `seq`，无 `Last-Event-ID` 分支 | `src/shared/sse.ts:4` |
| 心跳 | 类型已声明，全仓库无发送点 | `src/shared/types.ts:55` |
| Pod 语义 | 常驻 HTTP 服务，`restartPolicy: Never`，靠就绪轮询 | `src/orchestrator/pod-spec.ts:63` |
| 截止时间 | 单表达式派生运行兜底与过期注解，留 60 秒余量 | `src/orchestrator/pod-spec.ts:25` |
| 资源默认值 | 请求 250m / 512Mi，上限 2 核 / 2Gi | `src/orchestrator/pod-spec.ts:81` |
| 运行身份 | 非 root、RuntimeDefault seccomp；未设只读根文件系统 | `src/orchestrator/pod-spec.ts:66` |
| 集群权限 | Pod 的 create/get/list/watch/delete | `k8s/rbac.yaml:15` |
| 网络策略 | 仅 Ingress，出向不受限 | `k8s/worker-networkpolicy.yaml:11` |
| 控制面副本 | 单副本 | `k8s/orchestrator-deployment.yaml:24` |

### 2.2 三个地基缺口

**缺口一：任务状态不可持久。** 控制面与网关都把任务放在进程内映射表（`manager.ts:49`、`gateway.ts:39`）。控制面重启后任务记录、订阅、回调重试全部消失，运行中的 Pod 只能靠 `activeDeadlineSeconds` 兜底，无法被重新接管。

**缺口二：事件不可续传。** SSE 用每任务自增序号当事件 id（`sse.ts:4`），没有 `Last-Event-ID` 分支；进程存活时重连会把内存里的事件全量重放一遍（`gateway.ts:393`、`manager.ts:94`），进程重启后内存事件消失，重连只剩残缺的尾部。上游 Senpi 订阅在重连后不重放、只给新快照。三者叠加，浏览器断网后要么看到重复条目，要么看到无法解释的空洞。

**缺口三：准入与放置混在一起。** 提交即创建 Pod，没有项目配额、没有并发上限、不看 Pending 原因（`manager.ts:180` 在返回 202 之前就调用 `createPod`）。集群放不下时，任务停留在 `scheduling`（`manager.ts:158`）直到就绪超时，用户看到的是一个没有原因的等待。

此外还有四处已被实测或源码确认的语义缺陷，它们不改变架构，但会让上层结论出错：任意 shell 调用结束都会终结任务（`gateway.ts:167`）；`agent_end` 被归一化为 `result`（`senpi-rpc-client.ts:170`）并直接判定完成（`gateway.ts:179`），而 `agent_end` 只是一次 agent 运行的结束，后面还可能有重试、压缩或排队中的续跑；删除 Pod 时先置已回收标志再调用接口并吞掉异常（`manager.ts:436`）。实测还发现被中止的回合经网关映射后上报为完成。

### 2.3 机会

开发任务的执行正在从「人写代码」变成「人定义目标、智能体执行、人审核结果」。这类平台的价值不在模型能力，而在四件事：可预期（同样的输入得到同样的流程）、可干预（运行中能改方向）、可审计（每一步有证据）、可恢复（失败不用从头再来）。现有仓库已经把最难的一步（把 Senpi 会话变成可流式的服务）做完，缺的是把它变成产品所需的骨架。

---

## 3. 目标与非目标

### 3.1 产品目标

| 编号 | 目标 | 可观测的成功形态 |
|---|---|---|
| G1 | 多项目任务可在 Web 端提交并全程可见 | 用户提交到看到首条思考摘要的路径无人工介入 |
| G2 | 任务按项目配额与集群容量有序执行 | 资源不足时呈现可解释的排队状态，而不是静默卡住 |
| G3 | 分类决定流程，流程决定验收 | 同一分类的任务走同一版本化模板，验收由产物与检查判定 |
| G4 | 运行中可安全介入 | 取消在 v1.0 即可用；引导与审批在 v1.1 补齐，三者都有明确回执与终态 |
| G5 | 故障后可恢复且不产生重复副作用 | 控制面重启只接管一份工作负载，终态不被覆盖 |
| G6 | 项目之间在凭证、事件、产物上隔离 | 跨项目读取一律被拒，且留下审计记录 |

### 3.2 非目标（v1.0 明确不做）

| 编号 | 非目标 | 原因 |
|---|---|---|
| N1 | 自动合并代码、自动部署 | 交付契约是可审核的变更与检查报告，合并权仍归人 |
| N2 | 不互信多租户托管 | 需要更强运行时隔离，v1.0 只服务同一信任域内的白名单项目 |
| N3 | 通用工作流编排（任意 DAG、任意语言步骤） | 首版用一个固定模板证明闭环，避免过早抽象 |
| N4 | 展示原始内部推理 | 产品只展示计划、步骤与决策摘要，原始推理不落库不外传 |
| N5 | 替代节点调度器或自研调度算法 | 放置交给 Kubernetes，平台只做业务与队列准入 |
| N6 | 跨集群联邦、跨地域容灾 | 单集群内先跑通恢复语义 |

### 3.3 成功度量概览

北极星候选：**每周被人工接受的已验证任务数**（accepted verified tasks per week）。它同时约束数量与质量：产出必须可审核，且必须通过机器可判定的检查。护栏指标见第 15 章。

---

## 4. 用户与角色

| 角色 | 他在平台上的任务 | 成功的样子 | 关键权限 |
|---|---|---|---|
| 项目负责人 | 接入仓库、配置流程模板与配额、决定谁能提交 | 项目一接入就能按模板跑通，配额可解释 | 项目配置、成员管理、查看全部任务与产物 |
| 提交者（开发者） | 用自然语言或结构化输入提交开发任务 | 提交后能看清进度，必要时能改方向 | 在自己项目内提交、查看、引导、取消 |
| 审阅者 | 审核变更与检查报告，决定是否合并 | 一屏看到差异、测试结果与风险点 | 查看产物与检查报告、批准或驳回 |
| 平台管理员 | 管理集群接入、资源档位、全局策略 | 容量与配额一目了然，异常可追 | 全局配置、项目开通、审计查看 |
| SRE / 值班 | 处理卡住、失败、资源不足的任务 | 能定位到是排队、启动、运行还是外部依赖 | 查看运行态、重试、终止、查看诊断 |
| 安全与合规 | 确认隔离、凭证与审计满足要求 | 能证明谁能看到什么、凭证如何授予 | 只读审计、策略配置 |

**角色冲突的裁决**：提交者可以取消自己的任务；项目负责人可以取消项目内任何任务；平台管理员不直接操作业务任务，只处理平台级异常。所有操作写审计。

---

## 5. 核心场景（Jobs to be Done）

S1、S3、S5、S6、S7、S8 是 v1.0 必须跑通的场景；S2（引导）与 S4（审批）是 v1.1 的场景，列在这里是为了让流程设计与状态机一次性留出入口，不代表 v1.0 交付。

**S1 提交一个缺陷修复任务。** 提交者选择项目、粘贴问题描述与复现步骤、选择分类「缺陷修复」，确认资源档位后提交。系统给出排队位置与预计开始时间；开始后时间线实时显示计划、当前步骤与工具调用摘要；结束时给出补丁与检查报告。

**S2 运行中改方向（v1.1）。** 提交者发现智能体理解偏了，在时间线输入框追加一条引导（例如「不要改公共接口，只加适配层」）。系统返回「已排队」，在下一个回合边界把这条消息投递给会话，时间线标记为「已应用」。

**S3 资源不足时的等待。** 项目配额已满，任务进入排队。界面显示「等待项目配额（当前 3/3 运行中）」，而不是「运行中」。配额释放后自动开始，无需重新提交。

**S4 审批一个高风险步骤（v1.1）。** 模板声明某一步骤需要人工批准（例如删除文件、修改 CI 配置）。执行到该步骤时任务进入「待人工」，界面给出待批准动作与影响范围；批准后继续，驳回则按模板回退到上一个安全步骤。

**S5 控制面重启。** 运维滚动更新控制面。重启后，运行中的任务被重新接管，时间线从平台游标继续；已完成任务保持终态不被覆盖；孤儿工作负载被识别并清理，且留下对账记录。

**S6 审核与交付。** 审阅者打开任务，看到差异摘要、检查报告、风险标记与完整时间线，决定合并或退回。退回时填写原因，该原因成为下一次尝试的输入。

**S7 跨项目隔离验证。** 安全评审用另一个项目的账号访问事件流、产物下载与凭证接口，全部被拒并留下审计记录。

**S8 失败诊断。** 任务失败。SRE 打开诊断视图，看到失败发生在「启动」（镜像拉取失败）而不是「运行」，因此不去改业务代码，而是修镜像与节点池。

---

## 6. 范围与版本策略


### 6.1 版本划分

优先级口径：P0 = v1.0（MVP）上线必需，P1 = v1.1，P2 = v1.2 及以后。下表与第 8 章逐条对应，二者不得出现同一需求在不同版本里。

| 版本 | 主题 | 包含的需求 | 退出标准 |
|---|---|---|---|
| MVP（v1.0） | 持久闭环 | FR-1、FR-2、FR-3、FR-4、FR-5、FR-6、FR-7、FR-9、FR-10、FR-13、FR-14、FR-15、FR-17、FR-18、FR-19、FR-20、FR-22、FR-23、FR-24、FR-25、FR-26、FR-28、FR-29、FR-33、FR-34、FR-36、FR-37、FR-39、FR-40、FR-41、FR-42、FR-43、FR-44、FR-45、FR-51 | 第 15 章上线门槛全部满足 |
| v1.1 | 交互与质量 | FR-8、FR-11、FR-21、FR-27、FR-30、FR-31、FR-35、FR-46、FR-48、FR-49、FR-50 | 引导、审批、取消兜底的端到端验收通过 |
| v1.2 | 规模化与成本 | FR-12、FR-16、FR-32、FR-38、FR-47 | 两个以上项目并发运行、配额与成本可解释 |
| v2.0 | 平台化 | 更强隔离（专用节点池/沙箱运行时）、PR 交付、指标与告警完善 | 安全评审通过不互信租户评估 |

MVP 只做三件事的完整闭环：提交与分类、一个版本化的「改补丁并跑测试」模板、隔离执行与可审计时间线。项目数量上限默认 2，由 FR-4 的 `max_concurrency` 与平台级开通上限共同约束。


### 6.2 明确推迟与重启条件

| 推迟项 | 推迟到 | 重新评估的触发条件 |
|---|---|---|
| 多轮对话（引导之外） | v1.1 之后 | 出现连续 3 个任务因无法追问而失败 |
| 暂停/恢复 | v1.1 之后 | 出现需要长时间人工检查点再继续的真实任务 |
| 自动重跑 | 不做 | 任何情况下都不自动重跑；重跑必须由人显式发起并单独计次计费 |
| 写 PR / 自动合并 | v2.0 | 安全评审通过，且误报完成率连续两个月为 0 |
| 跨仓库任务 | v2.0 | 出现真实的跨仓库变更需求（Q7） |
| 通用 DAG 编排 | v2.0 | 三个以上模板共享同一子流程且改动频繁 |
| 模型自选 | v1.2 | 不同模型在同一模板上的验收通过率出现显著差异（Q8） |
| 成本计费 | v1.2 | 项目方要求按用量结算 |
| 插件市场 | 不在路线图 | 不做；模板库（FR-12）已覆盖内部复用 |
| 不互信多租户 | v2.0 | 出现跨组织共享集群的需求 |

## 7. 产品架构

### 7.1 分层

```
┌──────────────────────────────────────────────────────────────┐
│ Web 控制台：项目 / 任务提交 / 时间线 / 审批 / 产物 / 审计      │
└───────────────┬──────────────────────────────────────────────┘
                │ HTTPS + SSE（下行） / REST（上行命令）
┌───────────────▼──────────────────────────────────────────────┐
│ 控制面 API：鉴权、项目授权、命令受理、事件回放、审计           │
├──────────────────────────────────────────────────────────────┤
│ 状态与调度：任务/尝试/命令状态机 · 业务准入 · 队列 · 对账       │
├──────────────────────────────────────────────────────────────┤
│ 执行编排：Worker 生命周期 · 会话绑定 · 回执与验收               │
└───────────────┬──────────────────────────────────────────────┘
                │ K8s API（创建/接管/清理 Pod）· 事件落库
┌───────────────▼──────────────────────────────────────────────┐
│ 集群：kube-scheduler 放置 · 可选 Kueue 配额 · 节点池           │
├──────────────────────────────────────────────────────────────┤
│ Worker Pod：Senpi 宿主 + OmO 扩展 + 任务适配器 + 工作区         │
└──────────────────────────────────────────────────────────────┘
                │
        S3 兼容对象存储（产物；本地 MinIO）· Postgres（生产）/ SQLite（本地测试）· 日志/指标
```

### 7.2 关键设计决策

| 编号 | 决策 | 理由 | 被否决的替代 |
|---|---|---|---|
| D1 | 控制面自有持久状态机，不引入 Temporal 作为首版权威 | 单一状态权威，改动可控，与现有链路连续；Temporal 解决的是多次长时间等待与补偿，首版没有 | 直接用 Temporal（双权威、运维成本高） |
| D2 | 任务、尝试、命令三层身份分离 | 任务对用户，尝试对执行，命令对控制；三层分开才能表达「已请求取消但未停止」 | 单一状态字段（无法表达部分完成） |
| D3 | 事件先落库再推送，平台单调游标 | 上游重连不重放，源 seq 只在一个订阅内单调 | 直接把源 seq 当全局游标（会跳号） |
| D4 | 游标在与写入同一事务内按任务加锁分配 | 预留顺序不等于提交顺序会导致永久跳过 | 依赖数据库序列或时间戳排序 |
| D5 | 放置交给 Kubernetes，平台只做业务与队列准入 | 调度按声明的 requests 与约束，实时使用率不能作为放行条件 | 自研空闲资源探测（读数不等于可调度） |
| D6 | 成功由「期望输入的成功结果 + 新的静默证据 + 独立验证的产物」共同判定 | 回执只证明受理；宿主被杀后回合不续跑 | 收到 agent_end 即成功（会把中止当完成） |
| D7 | 首版一次尝试一个隔离 Pod，Pod 名由服务端尝试 ID 派生 | 可对账、可绑定 UID、可防同名替代 | 复用长驻 Worker（隔离与配额都难保证） |
| D8 | 事件在归一化阶段、落库之前脱敏 | 结果与回调载荷同源，展示层隐藏无效 | 前端过滤（数据已经外泄） |


### 7.3 与现有仓库的映射

| 现有部件 | v1.0 处置 | 说明 |
|---|---|---|
| `src/worker/gateway.ts` | 保留并改造 | 端点形状可用；补事件脱敏、终止语义、心跳与游标 |
| `src/worker/senpi-rpc-client.ts` | 保留并改造 | 分帧与归一化可用；补 `agent_end` 的 `aborted`/`willRetry` 识别、超时可配置、公开入口 |
| `src/orchestrator/manager.ts` | 拆分为调度器 + 执行器 | 进程内 Map 换成持久存储；轮询换事件；对账独立 |
| `src/orchestrator/pod-spec.ts` | 保留为模板 | 由调度器填充约束、优先级与标签；补 `automountServiceAccountToken: false` 与只读根文件系统 |
| `src/shared/sse.ts` | 保留并扩展 | 补 `Last-Event-ID`、`retry:`、心跳注释 |
| `k8s/*` | 扩展 | 配额、LimitRange、出向策略、项目命名空间模板 |

### 7.4 现有状态到新状态机的迁移

现有 `TaskPhase`（`src/shared/types.ts:3`）只有 8 个值，且把「中止」与「超时」混在终态里。迁移映射如下，网关改造必须按此表落地：

| 现有 `TaskPhase` | 新任务状态 | 说明 |
|---|---|---|
| `pending` | `queued` | 尚未分配资源 |
| `scheduling` | `queued`（`queueReason=cluster_capacity`） | 等 Pod 就绪期间不显示为运行中 |
| `starting` | `starting` | Pod 就绪、尚未提交会话 |
| `running` | `running` | 会话已受理 |
| `completed` | `succeeded` 或 `failed_verification` | 由验收结果决定，不再直接判成功 |
| `failed` | `failed` | 执行失败 |
| `timed_out` | `failed`（`reason=execution_timeout`） | 超时是失败原因，不是独立终态 |
| `aborted` | `cancelled` | 取消有独立终态 |
| —（新增） | `needs_classification`、`waiting_approval`、`rejected`、`expired`、`failed_start`、`cancel_requested` | 现有代码无对应值，需要新增 |

## 8. 功能需求

优先级定义：P0 为 v1.0 上线必需；P1 为 v1.1；P2 为后续。每条 P0 需求都带可测验收标准（Given/When/Then 或可观测断言）。

### 8.1 项目与授权

**FR-1（P0）项目接入与白名单。** 平台管理员可创建项目，绑定组织、仓库地址、默认分支与信任域；未在白名单的仓库无法提交任务。
验收：Given 未登记仓库，When 提交任务，Then 返回 403 且错误码为 `project_not_allowed`，审计表新增一条拒绝记录。

**FR-2（P0）项目成员与角色。** 项目负责人可授予成员「提交者 / 审阅者 / 负责人」角色；权限判定在服务端完成。
验收：Given 提交者角色，When 调用项目配置接口，Then 返回 403；Given 负责人角色，Then 返回 200 且变更落库。

**FR-3（P0）凭证按项目授予。** 仓库凭证以项目为单位存储，仅在执行该项目的 Worker 内可见；接口不回显凭证内容。
验收：Given 任意角色，When 读取项目凭证，Then 响应中不含明文凭证（断言响应体不含凭证字段名与值），且 Worker 之外无法获取。

**FR-4（P0）项目配额与资源档位。** 项目可设并发上限、项目级并发名额与资源档位（S/M/L 对应不同 requests/limits）；平台级还有一个「已开通项目数」上限，首版默认 2。
验收：Given 并发上限为 N 且 N 个任务在运行，When 提交第 N+1 个任务，Then 返回 202 且 `status=queued`、`queueReason=project_concurrency`，被托管的 Worker Pod 数仍为 N；Given 已开通项目数为上限，When 管理员再开通一个项目，Then 返回 422 且错误码为 `project_limit_reached`。

### 8.2 任务提交与分类

**FR-5（P0）提交任务。** 提交者选择项目、输入任务描述、选择分类、确认资源档位后提交；返回任务 ID 与初始状态。
验收：Given 合法输入，When POST `/api/v1/projects/{projectId}/tasks`，Then 返回 202 与 `{taskId, status:"queued"}`，且事件流在 5 秒内出现 `task_queued`。

**FR-6（P0）幂等提交。** 同一 `Idempotency-Key` 的重复提交只创建一个任务，并返回既有任务。
验收：Given 同一幂等键连续提交两次，When 第二次返回，Then 状态码为 200 且 `taskId` 与第一次相同，任务表只有一行。

**FR-7（P0）分类与模板绑定。** 分类由人工选择或白名单规则决定；推断只作为建议。分类到模板版本的映射由项目维护，提交时钉住版本。
验收：Given 项目未配置某分类的映射，When 以该分类提交，Then 任务进入 `needs_classification` 且 `templateVersion` 为 null，而不是套用默认模板；Given 随后通过 `PATCH /tasks/{taskId}` 补齐分类，Then 同一 `taskId` 绑定到映射的模板版本并继续排队，不产生新任务。

**FR-8（P1）结构化输入。** 支持附加仓库基线提交、目标路径白名单、验收命令。
验收：Given 指定基线提交，When 执行开始，Then Worker 工作区的 HEAD 等于该提交。

### 8.3 流程模板

**FR-9（P0）版本化模板。** 模板声明步骤、每步工具白名单、资源、超时、验收条件与失败策略；模板有版本号，任务钉住提交时的版本。
验收：Given 模板 v3 已发布后发布 v4，When 查询旧任务，Then 该任务仍显示 v3 且步骤与 v3 一致。

**FR-10（P0）验收由产物与检查判定。** 每步的完成条件必须是机器可判定的产物或检查结果，不能是模型自述。
验收：Given 步骤声明「目标测试通过」，When 智能体声称完成但测试退出码非 0，Then 任务不得进入 `succeeded`，状态为 `failed_verification` 且时间线出现 `task_failed_verification`。

**FR-11（P1）审批步骤。** 模板可将某一步骤标记为需人工批准，任务在该步骤前进入 `waiting_approval`。
验收：Given 待批准步骤，When 无人批准且超过 TTL，Then 任务进入 `expired` 并记录未决动作。

**FR-12（P2）模板库与组合。** 支持从模板库派生与组合子流程。

### 8.4 调度与准入

**FR-13（P0）业务准入。** 提交后先进入业务准入：检查项目并发上限、仓库写锁、项目状态与重复任务；通过才进入队列。
验收：Given 同一仓库已有运行中任务且策略为单写，When 再提交，Then 返回 202 且 `queueReason=repo_write_lock`，事件 `task_queued` 的 payload 含锁持有者 `taskId`。

**FR-14（P0）队列状态可解释。** 排队中的任务必须给出原因枚举 `queueReason ∈ {project_concurrency, repo_write_lock, cluster_capacity, image_pending}` 与预计位置；`waiting_approval` 是独立状态，不作为排队原因。
验收：Given 集群无可用节点，When 查询任务，Then `status=queued` 且 `queueReason=cluster_capacity`，不得显示 `running`。

**FR-15（P0）三层时钟分离。** 排队、启动、运行各有独立截止时间；运行兜底截止时间不用于排队。
验收：Given 排队 30 分钟的任务，When 查询剩余时间，Then 运行预算未被扣减（断言 `runDeadline` 在启动时才开始计算）。

**FR-16（P2）配额借用与优先级。** 接入 Kueue 或等价准入控制器，支持项目配额借用与优先级。
验收：Given 项目 A 配额已满、项目 B 空闲且允许借用，When 提交，Then 任务被准入且记录借用来源。

### 8.5 执行与隔离

**FR-17（P0）一次尝试一个隔离 Pod。** 每个显式尝试创建独立的 Worker Pod，名称由服务端尝试 ID 派生；Pod 绑定 UID 后才允许推进状态。
验收：Given 尝试 A 创建成功后控制面重启，When 对账运行，Then 复用同一 Pod（UID 相同）且不创建第二个；断言集群中同名 Pod 数为 1。

**FR-18（P0）启动意图先持久化。** 提交、尝试与启动意图在同一事务内落库后才发起外部调用。
验收：Given 创建请求已提交但响应丢失，When 重试，Then 通过意图记录识别既有对象并接管；断言集群中带该任务标签的 Pod 数为 1，且 `attempts.pod_uid` 等于该 Pod 的 UID。

**FR-19（P0）无集群凭证的执行边界。** Worker 不挂载服务账号令牌，不允许出向任意地址；出向策略为白名单。
验收：Given Worker 启动，When 读取 `/var/run/secrets/kubernetes.io/serviceaccount`，Then 不存在；When 访问非白名单地址，Then 连接被拒并记录。

**FR-20（P0）终止语义。** 只有期望输入的成功结果 + 新的静默证据 + 产物验证三者同时成立才判定成功；中止的回合不得上报为完成。
验收：Given 运行中收到取消，When 事件流结束，Then 终态为 `cancelled` 且事件流中不存在 `task_succeeded`。

**FR-21（P1）会话与工作区恢复。** Pod 被驱逐后，若模板声明了检查点，则从检查点继续，否则以新尝试从受控基线重跑。
验收：Given 模板无检查点，When Pod 被驱逐，Then 新尝试从基线提交开始，且旧尝试标记 `lost`。

### 8.6 事件与时间线

**FR-22（P0）先落库再推送。** 所有对外事件先写入事件表，再推送给订阅者；推送失败不影响落库。
验收：Given 订阅者断开，When 任务继续产生 10 条事件，Then 事件表有 10 条，重连后按游标全部回放。

**FR-23（P0）平台游标续传。** 事件流使用平台单调游标；重连带 `Last-Event-ID` 从该游标继续，不重复不丢失。
验收：Given 客户端收到游标 42 后断线，When 以 `Last-Event-ID: 42` 重连，Then 首条事件游标为 43，且区间内无缺口（断言游标连续）。

**FR-24（P0）缺口显式化。** 上游中断或保留期到期时，时间线插入显式的缺口事件，区分 `source_gap` 与 `retention_reset`。
验收：Given 上游订阅中断，When 恢复，Then 时间线出现 `source_gap` 事件并包含起止时间，不得静默拼接。

**FR-25（P0）心跳与保活。** 事件流在空闲时按固定间隔发送 SSE 注释行 `: heartbeat`（不分配游标、不落库），长思考期间连接不被中间层切断；响应头不得使用 HTTP/2 下的连接级头。
验收：Given 任务 10 分钟无业务事件，When 观察连接，Then 每 15 秒至少一条 `: heartbeat` 注释行，连接未断开，且响应头不含 `Connection` 字段。

**FR-26（P0）脱敏与最小暴露。** 落库前完成脱敏：只保留阶段、工具名、耗时、结果摘要与用户可见摘要；不落库原始推理、完整工具参数与完整输出。
验收：Given 一次含长输出的任务，When 检查事件表，Then 不存在原始推理字段，超长输出以制品引用表示。

**FR-27（P1）时间线检索。** 支持按任务、阶段、工具、时间范围检索事件。
验收：Given 指定工具名，When 检索，Then 返回该工具的全部调用摘要且分页稳定。

### 8.7 交互控制

**FR-28（P0）取消。** 提交者可请求取消；状态先进入 `cancel_requested`，直到有证据表明已停止才进入 `cancelled`。
验收：Given 取消请求，When 清理失败，Then 状态停留在 `cancel_requested` 且记录清理错误，不得显示已取消。

**FR-29（P0）命令幂等与回执。** 每个命令带固定命令 ID，绑定尝试、会话与期望回合；回执状态为「已记录/已接收/已应用/已结束/已拒绝/结果未知」六种，与 9.3 一致。
验收：Given 同一命令 ID 重复提交，When 第二次返回，Then 返回既有回执且不产生第二次副作用。

**FR-30（P1）追加引导。** 运行中可追加引导，系统返回「已排队」，在下一个回合边界投递并标记「已应用」。
验收：Given 运行中提交引导，When 回合边界到达，Then 事件流出现 `steer_applied`，且后续摘要体现该引导。

**FR-31（P1）审批与问题应答。** 待审批动作可在 Web 端批准或驳回；问题应答回传会话。
验收：Given 待审批动作，When 批准，Then 命令回执为「已应用」且任务继续；When 驳回，Then 任务回退到上一安全步骤。

**FR-32（P2）暂停与恢复。** 在安全点暂停调度，恢复后继续。

### 8.8 产物与验收

**FR-33（P0）产物采集。** 任务产出差异补丁、检查报告与日志摘要，存入 S3 兼容对象存储（本地 MinIO）并以任务 ID 建立索引。
验收：Given 任务成功，When 下载产物，Then 得到补丁与检查报告两个文件，且校验和与事件中记录一致。

**FR-34（P0）检查报告结构。** 报告包含执行的检查、结果、失败项与耗时；失败项必须可定位到文件与行。
验收：Given 检查失败，When 打开报告，Then 至少一条失败项包含文件路径与行号。

**FR-35（P1）产物访问控制。** 产物下载需项目授权，链接短期有效。
验收：Given 其他项目成员，When 请求下载链接，Then 403；Given 本项目成员，Then 返回带过期时间的 presigned URL。

### 8.9 观测与成本

口径说明：FR-36 的「四段」是**耗时轴**（排队、启动、运行、外部依赖），回答「时间花在哪」；FR-48 的「四类」是**归因轴**（调度、启动、执行、验收），回答「失败该找谁」。两者不共用同一套名称，也不互相推导。

**FR-36（P0）任务诊断视图。** 按「排队 / 启动 / 运行 / 外部依赖」四段展示耗时与失败点。
验收：Given 镜像拉取失败，When 打开诊断，Then 失败段为「启动」且包含镜像名与错误原因。

**FR-37（P0）审计日志。** 记录谁在何时对哪个任务做了什么，不可篡改。
验收：Given 一次取消操作，When 查询审计，Then 存在一条含操作者、任务、命令 ID 与时间的记录。

**FR-38（P2）成本可见。** 按任务记录资源时长，按项目汇总。
验收：Given 一个 30 分钟任务，When 查询成本，Then 返回该任务的 CPU/内存时长与折算值。

### 8.10 平台运维

**FR-39（P0）对账。** 控制面启动时对账：运行中任务重新接管，孤儿 Pod 清理，终态不被覆盖。
验收：Given 数据库中有运行中任务且集群有对应 Pod，When 启动，Then 该任务恢复为 `running` 并继续接收事件；Given 集群有带任务标签但数据库无记录的 Pod，Then 被清理并记录。

**FR-40（P0）优雅停机。** 控制面退出时不丢未落库事件，重启后从游标继续。
验收：Given 停机信号，When 进程退出，Then 停机前已接收的事件条数与 `task_events` 中新增条数相等（差值为 0），且重启后按游标回放不产生重复 `cursor`。

---

### 8.11 补充需求（头脑风暴收敛）

以下条款由头脑风暴候选清单收敛而来，收敛标准是「可观测、二元判定、与现状缺口直接相关」。它们修补的现状缺口统一列在 20.2，此处不重复。

**FR-41（P0）请求只能收紧不能放宽。** 提交请求中的超时、资源与工具白名单只能在模板声明的上限内收窄；超出上限直接拒绝。
验收：Given 模板运行上限 45 分钟，When 请求 60 分钟，Then 返回 422 且错误码为 `exceeds_template_limit`；When 请求 30 分钟，Then 受理且任务记录的运行预算为 30 分钟。

**FR-42（P0）请求不得改写安全参数。** 提交字段不能覆盖 Worker 的鉴权令牌、端口或回调目标；回调地址必须命中项目白名单。
验收：Given 请求体携带令牌覆盖字段或白名单外的 `callbackUrl`，When 提交，Then 返回 422，且创建的 Pod 环境变量与默认值逐项相等。

**FR-43（P0）并发幂等只产生一个尝试。** 同一幂等键的并发提交只允许一个尝试胜出，其余返回既有记录。
验收：Given 20 路并发同键提交，When 全部返回，Then 全部指向同一 `attemptId`，尝试表该任务记录数为 1，集群中被托管的 Worker Pod 数为 1。

**FR-44（P0）脱敏可被证伪。** 事件落库与对外接口都不得包含原始推理或秘密；用哨兵串验证。
验收：Given 任务提示中包含哨兵串与模拟密钥串，When 任务结束，Then 事件表与 API 响应中两个哨兵的命中数均为 0。

**FR-45（P0）交付物是补丁而不是合并。** 首版不推送分支、不自动合并；任务前后远端 refs 完全一致。
验收：Given 任务成功，When 对比任务前后的远端分支列表，Then 列表完全一致，产物只含补丁与检查报告。

**FR-46（P1）模板变更的影响面。** 模板发布需附版本差异与受影响项目清单；缺清单不能发布。
验收：Given 变更缺少影响清单，When 发布，Then 被拒绝并提示 `missing_impact_list`。

**FR-47（P2）成本归因到尝试。** 每次尝试记录请求核数与运行秒数，可按项目聚合。
验收：Given 0.5 核运行 60 秒的尝试，When 查询，Then `coreSeconds` 落在 30 加减 0.3 的区间内。

**FR-48（P1）失败四分类。** 失败按「调度 / 启动 / 执行 / 验收」四类归档并可计数。
验收：Given 四类故障各注入一次，When 查询分类计数，Then 四类计数均为 1。

**FR-49（P1）取消兜底。** 取消请求在时限内未被响应时，强制终止工作负载并记录原因。
验收：Given 注入不响应取消的 Worker，When 超过时限，Then Pod 被删除且 `destroyReason` 为 `force_deleted`。

**FR-50（P1）阶段历史可查。** 对外暴露阶段数组（排队、启动、运行、外部依赖、结束，与 FR-36 的耗时段同轴）及各阶段时间戳，时间戳单调不减。
验收：Given 任意已完成任务，When 查询阶段历史，Then 数组长度不小于 3 且时间戳单调不减。

**FR-51（P0）人工审阅与交付接受。** 审阅者可对已完成任务做「接受 / 驳回」；驳回必须填原因，原因成为下一次尝试的输入。北极星「每周被人工接受的已验证任务数」以本记录为准。
验收：Given 审阅者对 `succeeded` 任务点驳回，When 提交，Then 写入一条 `task_reviews` 记录（decision=rejected、reason 必填）并出现事件 `review_recorded`；Given 同一任务已接受，When 再次提交接受，Then 返回 409 且不产生第二条记录。

## 9. 状态机


### 9.1 任务状态

```
needs_classification ──► queued ──► starting ──► running ──┬─► succeeded
        │                  │            │                  ├─► failed
        │                  │            │                  ├─► failed_verification
        │                  │            │                  └─► waiting_approval ──┬─► running（批准）
        │                  │            │                                        ├─► rejected（驳回）
        │                  │            └─► failed_start                         └─► expired（审批超时）
        │                  └─► cancelled（排队期取消，立即终态）
        └─► rejected（分类缺失且超过 TTL）

running ──► cancel_requested ──► cancelled（清理证据到达）
                            └──► running（取消失败，回退并记录原因）
```

规则：
1. 终态为 `succeeded / failed / failed_verification / cancelled / rejected / expired / failed_start`；终态不可被后续写入覆盖。
2. `cancel_requested` 是 `running` 的显式过渡状态，不是修饰标记：查询接口必须能返回它，只有清理证据到达才允许进入 `cancelled`；超时未清理由兜底任务强制终止（FR-49）。
3. `queued` 不占用项目并发名额（否则排队会自我阻塞）；`waiting_approval` 不占用运行预算，占用并发名额（可配置，默认开启）。见 Q3。
4. `needs_classification` 只能通过补分类动作离开（提交时显式分类，或 `PATCH /tasks/{taskId}` 补分类）；超过 TTL 未处理转 `rejected`。
5. 每个终态都有对应的边界事件：`succeeded→task_succeeded`、`failed→task_failed`、`failed_verification→task_failed_verification`、`failed_start→task_failed_start`、`cancelled→task_cancelled`、`rejected→task_rejected`、`expired→task_expired`。

6. `waiting_approval` 与 `expired` 属于 v1.1 的审批流程（FR-11）；v1.0 的模板不允许声明审批步骤，状态机保留这两个状态但不产生进入路径，避免 v1.1 变更状态机契约。

### 9.2 尝试状态

```
planned ──► launching ──► bound ──► active ──┬─► completed
   │            │            │                ├─► failed
   │            │            │                ├─► aborted
   │            │            │                └─► lost（Pod 消失且无检查点）
   │            │            └─► abandoned（接管校验失败）
   │            └─► launch_failed
   └─► superseded
```

规则：同一任务同一时刻最多一个 `active` 尝试；新尝试必须递增 fencing 令牌；旧尝试的迟到写入被拒绝但保留审计。每个尝试终态都有事件：`attempt_completed`、`attempt_failed`、`attempt_aborted`、`attempt_lost`、`attempt_abandoned`、`attempt_launch_failed`、`attempt_superseded`。


### 9.3 命令回执状态

```
recorded ──► accepted ──► applied ──┬─► completed
                    │                └─► unknown（无法确认，需对账）
                    └─► rejected（被拒绝，必须带原因）
```

规则：回执状态共五种，与 FR-29 一致；每一步都产生同名事件（`command_recorded / command_accepted / command_applied / command_completed / command_rejected / command_unknown`）。`unknown` 不是失败，必须进入对账；不得重放非幂等命令。

## 10. 信息架构与关键界面

### 10.1 页面清单

| 层级 | 页面 | 主要用途 |
|---|---|---|
| L1 | 项目列表 | 我可见的项目、运行中任务数、配额使用 |
| L2 | 项目概览 | 配额、模板版本、成员、最近任务 |
| L2 | 任务列表 | 按状态/分类/时间筛选，批量查看排队原因 |
| L3 | 任务提交 | 项目、分类、描述、基线、资源档位、幂等键 |
| L3 | 任务详情 | 状态、时间线、当前步骤、产物、诊断、审计 |
| L3 | 模板详情 | 步骤、工具白名单、验收、版本历史 |
| L3 | 审批中心 | 待我审批的动作，含影响范围与 TTL |
| L4 | 平台设置 | 集群接入、资源档位、全局策略、审计检索 |

### 10.2 任务详情页结构

自上而下：状态条（状态、排队原因、已用运行预算、取消按钮）→ 当前步骤卡（步骤名、开始时间、工具摘要、当前动作）→ 时间线（可滚动、缺口显式、按阶段分组）→ 产物区（补丁、检查报告、日志摘要）→ 诊断（四段耗时）→ 审计。

时间线交互：支持暂停自动滚动；点击事件展开摘要；缺口事件以显著但不刺眼的样式标注原因与时间范围；不提供原始推理的展开入口（数据未落库，界面上也不存在该字段）。

### 10.3 关键可用性要求

| 编号 | 要求 | 验收 |
|---|---|---|
| UX-1 | 任何时刻用户能回答「现在在做什么、为什么还没开始」 | 任务详情首屏包含状态与原因枚举 |
| UX-2 | 断线重连后时间线连续且不重复 | 关闭标签页再打开，条目数不变、无重复条目 |
| UX-3 | 危险操作二次确认并显示影响范围 | 取消与驳回显示将终止/回退的步骤 |
| UX-4 | 移动宽度下可读 | 390px 宽度无横向滚动，表格改为卡片 |

---

## 11. API 契约

### 11.1 约定

- 基础路径 `/api/v1`；请求与响应均为 JSON（事件流为 `text/event-stream`）。
- 鉴权：除 `POST /auth/login` 与 `POST /auth/refresh` 外，所有面向用户的端点都要求 `Authorization: Bearer <access JWT>`；令牌由控制面自签并在控制面校验签名、发行者、受众、过期与用户状态，见 11.7。项目权限不写入令牌，统一由 `project_members` 判定。
- 幂等：写操作接受 `Idempotency-Key`；同一键重复提交返回既有结果。
- 并发：任务与项目变更带 `If-Match: <version>`（等价 `expectedVersion`）；命令带 `expectedAttemptId`/`expectedTurnId`。不匹配一律返回 409。
- 错误体：`{ "error": { "code": "...", "message": "...", "details": {...}, "requestId": "..." } }`。


### 11.2 端点

| 方法 | 路径 | 用途 | 幂等 | 权限 |
|---|---|---|---|---|
| POST | `/auth/login` | 登录并签发 access JWT 与 refresh token（11.7） | 是 | 匿名（TLS） |
| POST | `/auth/refresh` | 旋转 refresh token 并签发新 access JWT（11.7） | 是 | 有效 refresh token |
| POST | `/auth/logout` | 撤销当前会话族（11.7） | 是 | 已认证 |
| GET | `/auth/me` | 当前用户、状态与项目角色（11.7） | 是 | 任意已认证 |
| GET | `/projects` | 我可见的项目 | 是 | 任意已认证 |
| POST | `/projects` | 创建项目与仓库白名单（FR-1） | 需幂等键 | 平台管理员 |
| GET | `/projects/{projectId}` | 项目详情与配额 | 是 | 项目成员 |
| PATCH | `/projects/{projectId}` | 并发上限、资源档位、项目状态（FR-4） | 否 | 项目负责人 |
| GET | `/projects/{projectId}/members` | 成员与角色（FR-2） | 是 | 项目成员 |
| POST | `/projects/{projectId}/members` | 授予成员角色（FR-2） | 是 | 项目负责人 |
| DELETE | `/projects/{projectId}/members/{userId}` | 收回角色（FR-2） | 是 | 项目负责人 |
| PUT | `/projects/{projectId}/credentials` | 写入仓库凭证；只写不读（FR-3） | 是 | 项目负责人 |
| GET | `/projects/{projectId}/templates` | 模板与版本 | 是 | 项目成员 |
| POST | `/projects/{projectId}/templates` | 发布模板版本（FR-9、FR-46） | 需幂等键 | 项目负责人 |
| POST | `/projects/{projectId}/tasks` | 提交任务 | 需幂等键 | 提交者 |
| GET | `/projects/{projectId}/tasks` | 任务列表 | 是 | 项目成员 |
| GET | `/tasks/{taskId}` | 任务详情 | 是 | 项目成员 |
| PATCH | `/tasks/{taskId}` | 补分类并绑定模板（FR-7） | 是 | 提交者或负责人 |
| GET | `/tasks/{taskId}/attempts` | 尝试列表，含 Pod 名与 UID（FR-17、FR-18） | 是 | 项目成员 |
| GET | `/tasks/{taskId}/stages` | 阶段数组与时间戳（FR-50） | 是 | 项目成员 |
| GET | `/tasks/{taskId}/events` | 事件回放（`?after={cursor}&limit={n}`） | 是 | 项目成员 |
| GET | `/tasks/{taskId}/stream` | 事件流（SSE，支持 `Last-Event-ID`） | 是 | 项目成员 |
| POST | `/tasks/{taskId}/commands` | 取消/引导/审批 | 需命令 ID | 提交者或负责人 |
| GET | `/tasks/{taskId}/artifacts` | 产物清单 | 是 | 项目成员 |
| GET | `/artifacts/{artifactId}/download` | 签名下载 | 是 | 项目成员，短期有效 |
| POST | `/tasks/{taskId}/review` | 接受或驳回交付（FR-51） | 是 | 审阅者 |
| GET | `/tasks/{taskId}/diagnostics` | 四段诊断 | 是 | 项目成员或 SRE |
| GET | `/audit` | 审计检索 | 是 | 负责人 / 管理员 / 安全与合规（只读） |

运维动作（对账、优雅停机、Pod 强制回收）没有对外端点，由控制面内部任务执行；它们的证据是 `attempt_*` 事件与审计记录。


### 11.3 提交任务

```http
POST /api/v1/projects/proj-alpha/tasks
Authorization: Bearer <token>
Idempotency-Key: 6f1c9a2e-4b7d-4c1a-9e83-2d5b7a0c4f11
Content-Type: application/json

{
  "category": "bugfix",
  "description": "修复登录页在 Safari 下重复提交表单的问题",
  "baseCommit": "9f2c1ab",
  "resources": { "profile": "S" },
  "runBudgetSec": 1800
}
```

模板版本由项目的「分类 → 模板」映射决定并在受理时钉住，请求不能指定模板；请求只允许在模板上限内收窄（FR-7、FR-41）：

```http
HTTP/1.1 202 Accepted
Content-Type: application/json

{
  "taskId": "tsk_01J8Z4A",
  "status": "queued",
  "queueReason": "project_concurrency",
  "queuePosition": 2,
  "templateVersion": "patch-and-test@3",
  "createdAt": "2026-12-05T10:12:03Z"
}
```

- 分类无映射时返回 `202` 且 `status: "needs_classification"`，`templateVersion` 为 `null`；补分类走 `PATCH /tasks/{taskId}`，不重建任务。
- 配额已满不是错误：返回 `202` 且 `queueReason: "project_concurrency"`。
- 重复提交同一幂等键返回 `200` 与同一 `taskId`，并在响应头带 `Idempotent-Replay: true`；同键不同内容返回 `409 idempotency_conflict`。

### 11.4 事件流

```http
GET /api/v1/tasks/tsk_01J8Z4A/stream
Accept: text/event-stream
Last-Event-ID: 42
```

```
retry: 2000

id: 43
event: step_started
data: {"v":1,"taskId":"tsk_01J8Z4A","attemptId":"att_01J8Z5","cursor":43,"type":"step_started","at":"2026-12-05T10:18:11Z","step":"verify","turnId":"3","payload":{"tool":"edit"}}

: heartbeat

id: 44
event: source_gap
data: {"v":1,"taskId":"tsk_01J8Z4A","attemptId":"att_01J8Z5","cursor":44,"type":"source_gap","at":"2026-12-05T10:19:04Z","payload":{"from":"2026-12-05T10:19:00Z","to":"2026-12-05T10:19:04Z","reason":"source_gap"}}
```

游标语义：`cursor` 在单个任务内单调递增；`Last-Event-ID` 指向已收到的最后一条；服务端从 `cursor+1` 开始回放，超出保留期返回 `retention_reset` 事件而不是静默从头。


### 11.5 命令

```http
POST /api/v1/tasks/tsk_01J8Z4A/commands
Authorization: Bearer <token>
Content-Type: application/json

{
  "commandId": "cmd_01J8Z6A",
  "type": "cancel",
  "expectedAttemptId": "att_01J8Z5",
  "expectedTurnId": "3",
  "reason": "方向错误，先停"
}
```

```json
{ "commandId": "cmd_01J8Z6A", "state": "recorded", "recordedAt": "2026-12-05T10:20:01Z" }
```

回执推进：`recorded → accepted → (applied | rejected) → completed | unknown`，与 9.3 一致；无法确认时为 `unknown` 并进入对账。`expectedAttemptId` 与 `expectedTurnId` 任一不匹配返回 `409 command_conflict` 并附带当前值。


### 11.6 错误码

| 码 | HTTP | 含义 | 客户端动作 |
|---|---|---|---|
| `project_not_allowed` | 403 | 仓库或项目不在白名单 | 联系负责人接入 |
| `project_suspended` | 403 | 项目已停用，拒绝新提交 | 联系负责人 |
| `forbidden` | 403 | 角色不足 | 申请权限 |
| `idempotency_conflict` | 409 | 同键不同内容 | 换键或放弃 |
| `command_conflict` | 409 | 期望尝试/回合不匹配 | 刷新后重试 |
| `task_terminal` | 409 | 任务已终态 | 新建任务 |
| `task_not_classified` | 409 | 任务尚未补分类，不能启动 | 先补分类 |
| `project_limit_reached` | 422 | 已开通项目数达到平台上限（默认 2） | 停用一个项目或申请扩容 |
| `exceeds_template_limit` | 422 | 请求超出模板上限（FR-41） | 收窄后重试 |
| `invalid_security_override` | 422 | 请求试图改写令牌、端口或回调目标（FR-42） | 移除该字段 |
| `missing_impact_list` | 422 | 模板发布缺少影响清单（FR-46） | 补清单后重试 |
| `artifact_expired` | 410 | 下载链接过期 | 重新签发 |
| `rate_limited` | 429 | 触发限流 | 退避重试 |

**配额与分类都不是错误码。** 项目配额已满返回 `202 + status=queued`（FR-4、FR-14），分类无映射返回 `202 + status=needs_classification`（FR-7）。只有项目停用、鉴权不足或请求本身非法才返回 4xx。

### 11.7 身份与会话

控制面是唯一身份权威，不依赖外部身份提供方。用户记录保存在 13.1 的 `users` 表：`id` 即 JWT 的 `sub`，`email` 唯一，`password_hash` 只保存 argon2id 编码串（memory/time/parallelism 参数随哈希保存，验证时按参数重算），`status` 为 `active` 或 `disabled`，`created_at`/`updated_at` 由服务端维护。密码明文、refresh token 明文与签名私钥不落库、不回显、不进日志。

- **登录**：`POST /auth/login` 接受 `email` 与 `password`，校验 argon2id 后签发短期 access JWT 与 refresh token。失败统一返回 401 `unauthenticated`，不区分账号不存在与密码错误；连续失败按 11.6 的 `rate_limited` 退避。
- **Access JWT**：`alg=EdDSA`（Ed25519，按 `kid` 轮换），有效期 15 分钟。必填 claims：`iss=omo-controlplane`、`aud=omo-api`、`sub=users.id`、`sid=会话族 ID`、`jti`、`iat`、`exp`、`typ=access`。令牌只证明身份，不携带项目角色；角色每次从 `project_members` 与 `PLATFORM_ADMIN_USER_IDS` 解析，角色词表保持 `owner / submitter / reviewer`。
- **刷新**：`POST /auth/refresh` 接受 refresh token。refresh token 为 256 位随机值，服务端只在 `users` 行的活动会话字段保存 SHA-256 哈希、`sid`、过期时间与轮换时间（不新增表；同一用户保留一个活动会话族），有效期 30 天，单次使用；每次刷新旋转出新 token，旧 token 立即失效。已旋转 token 再次出现视为泄漏，撤销整个会话族并要求重新登录。
- **登出**：`POST /auth/logout` 需要有效 access JWT 或有效 refresh token，撤销当前 `sid` 会话族；重复登出幂等，不产生新的撤销记录。
- **当前用户**：`GET /auth/me` 返回 `sub`、`email`、`status`、是否平台管理员及项目角色集合；不返回密码哈希或令牌。
- **校验边界**：除 `POST /auth/login` 与 `POST /auth/refresh` 外，所有面向用户的端点（含 SSE）在控制面校验 Bearer access JWT 的签名、`kid`、`iss`、`aud`、`exp`、`typ`，并检查 `users.status` 与 `sid` 未被撤销；失败在任何业务读取或流数据之前返回 401 `unauthenticated`。已认证但无项目权限返回 403 `forbidden`，且不泄露目标资源。控制面之外的组件不自行解析用户 JWT。内部 Worker 端点使用独立双向 TLS 身份，不接受用户 JWT，也不从公开监听暴露。

## 12. 事件模型

### 12.1 信封

```ts
type TaskEvent = {
  v: 1
  taskId: string
  attemptId: string | null  // 排队与补分类事件尚无尝试
  cursor: number        // 平台单调游标，单任务内递增
  type: TaskEventType
  at: string            // 服务端时间，ISO-8601
  step?: string         // 模板步骤
  turnId?: string       // 会话回合
  toolCallId?: string   // 工具调用关联
  payload: Record<string, unknown>
}
```


### 12.2 事件类型

| 类别 | 事件 | 说明 |
|---|---|---|
| 任务生命周期 | `task_queued`、`task_started`、`task_succeeded`、`task_failed`、`task_failed_verification`、`task_failed_start`、`task_cancelled`、`task_rejected`、`task_expired`、`task_classification_required` | 边界事件，与 9.1 的每个状态一一对应 |
| 尝试 | `attempt_launching`、`attempt_bound`、`attempt_completed`、`attempt_failed`、`attempt_aborted`、`attempt_lost`、`attempt_abandoned`、`attempt_launch_failed`、`attempt_superseded` | 与 Pod UID 绑定 |
| 步骤 | `step_started`、`step_finished`、`step_failed` | 对应模板步骤 |
| 推理摘要 | `plan_ready`、`progress_note` | 只放可公开摘要，不放原始推理 |
| 工具 | `tool_started`、`tool_finished`、`tool_failed` | 含工具名、耗时、结果摘要 |
| 命令 | `command_recorded`、`command_accepted`、`command_applied`、`command_completed`、`command_rejected`、`command_unknown` | 与命令 ID 关联，覆盖 9.3 的全部回执状态 |
| 人工 | `approval_requested`、`approval_resolved`、`approval_expired` | 含 TTL 与影响范围 |
| 缺口与系统 | `source_gap`、`retention_reset` | 缺口必须可见并落库 |
| 产物 | `artifact_ready`、`verification_finished` | 含校验和 |
| 审阅 | `review_recorded` | 人工接受或驳回，带原因 |

**心跳不是事件。** 心跳以 SSE 注释行（`: heartbeat`）发送，不分配游标、不落库、不参与回放，因此不出现在上表中。`types.ts:55` 里的 `heartbeat` 是现有代码的类型声明，v1.0 改为注释发送后应删除该类型。


### 12.3 不可变性

事件一旦落库不可修改；状态机由事件驱动，任何状态变更都能从事件序列重建。时间线就是事件序列的投影。

审计是**独立账本**，不是事件投影：`audit_log` 记录「谁、以什么角色、对什么、做了什么、被允许还是被拒绝」，包含被拒绝的越权尝试；这些尝试不会产生业务事件，因此不能由事件表重建。两者共用同一 `requestId` 与 `taskId` 关联，便于交叉检索，但不共享存储。

## 13. 数据模型

**数据库与迁移。** 生产环境使用 Postgres；本地开发与集成测试使用 SQLite，SQLite 只服务本地与测试，不作为生产后备。权威 DDL 只有一套：`db/migrations/0001_init.sql` 的 Postgres DDL。SQLite 夹具由该 DDL 派生（类型与默认值按 SQLite 能力映射），不单独手写；CI 逐项比较两端的表、列、主键、外键与 CHECK 约束，任何差异即失败。需要 Postgres 语义的本地测试可用容器启动同版本 Postgres，但测试不得依赖外部托管数据库。

### 13.1 核心表

核心表共 15 张：`users`、`projects`、`project_repos`、`project_members`、`project_credentials`、`project_template_map`、`templates`、`tasks`、`attempts`、`repo_locks`、`task_events`、`commands`、`artifacts`、`task_reviews`、`audit_log`。

```sql
-- 控制面用户（身份唯一来源；密码只存哈希）
CREATE TABLE users (
  id            text PRIMARY KEY,                -- JWT sub
  email         text NOT NULL UNIQUE,
  password_hash text NOT NULL,                   -- argon2id 编码串，永不回显
  status        text NOT NULL DEFAULT 'active'
                CHECK (status IN ('active', 'disabled')),
  refresh_token_hash text,                       -- 当前活动 refresh token 的 SHA-256
  refresh_token_sid  text,                       -- 会话族 ID（JWT sid）
  refresh_token_expires_at timestamptz,
  refresh_token_rotated_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);

-- 项目（含组织、信任域、状态与平台级开通信息）
CREATE TABLE projects (
  id            text PRIMARY KEY,
  name          text NOT NULL,
  org           text NOT NULL,
  trust_domain  text NOT NULL,
  status        text NOT NULL DEFAULT 'active',   -- active | suspended
  max_concurrency int NOT NULL DEFAULT 2,
  created_at    timestamptz NOT NULL DEFAULT now()
);

-- 项目仓库白名单
CREATE TABLE project_repos (
  project_id    text NOT NULL REFERENCES projects(id),
  repo_url      text NOT NULL,
  default_branch text NOT NULL,
  write_policy  text NOT NULL DEFAULT 'single_writer',  -- single_writer | parallel
  PRIMARY KEY (project_id, repo_url)
);

-- 项目成员与角色（FR-2）
CREATE TABLE project_members (
  project_id    text NOT NULL REFERENCES projects(id),
  user_id       text NOT NULL REFERENCES users(id),
  role          text NOT NULL,   -- owner | submitter | reviewer
  granted_by    text NOT NULL REFERENCES users(id),
  granted_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, user_id)
);

-- 项目凭证（只写不读；密文与指纹，明文永不入库）
CREATE TABLE project_credentials (
  project_id    text NOT NULL REFERENCES projects(id),
  name          text NOT NULL,
  cipher_ref    text NOT NULL,          -- 外部密钥管理的引用，不存明文
  fingerprint   text NOT NULL,          -- 用于回显「已配置」而不泄露内容
  updated_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, name)
);

-- 分类到模板的映射（FR-7）
CREATE TABLE project_template_map (
  project_id    text NOT NULL REFERENCES projects(id),
  category      text NOT NULL,
  template_id   text NOT NULL,
  template_version text NOT NULL,
  PRIMARY KEY (project_id, category)
);

-- 流程模板
CREATE TABLE templates (
  id            text NOT NULL,
  version       text NOT NULL,
  spec          jsonb NOT NULL,
  content_hash  text NOT NULL,
  impact_list   jsonb,
  published_at  timestamptz,
  PRIMARY KEY (id, version)
);

-- 任务（模板可为空：needs_classification 阶段尚未绑定）
CREATE TABLE tasks (
  id            text PRIMARY KEY,
  project_id    text NOT NULL REFERENCES projects(id),
  category      text,
  template_id   text,
  template_version text,
  template_hash text,
  status        text NOT NULL,
  queue_reason  text,
  base_commit   text,
  run_budget_sec int,
  requested_resources jsonb,
  idempotency_key text,
  version       bigint NOT NULL DEFAULT 0,
  created_at    timestamptz NOT NULL DEFAULT now(),
  queued_at     timestamptz,
  started_at    timestamptz,
  finished_at   timestamptz,
  UNIQUE (project_id, idempotency_key),
  CHECK (status <> 'needs_classification' OR template_id IS NULL)
);

-- 尝试（含启动意图、三段时钟与成本归因）
CREATE TABLE attempts (
  id            text PRIMARY KEY,
  task_id       text NOT NULL REFERENCES tasks(id),
  fence         bigint NOT NULL,
  status        text NOT NULL,
  pod_name      text,
  pod_uid       text,
  image_digest  text,
  launch_intent jsonb,          -- 已批准的 Pod 规格摘要，用于回执丢失后的接管校验
  durable_session_id text,
  queued_deadline  timestamptz,
  start_deadline   timestamptz,
  run_deadline     timestamptz,
  cpu_millicores   int,
  core_seconds     numeric(12,3),
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (task_id, fence)
);

-- 仓库写锁（FR-13）
CREATE TABLE repo_locks (
  project_id    text NOT NULL,
  repo_url      text NOT NULL,
  task_id       text NOT NULL REFERENCES tasks(id),
  acquired_at   timestamptz NOT NULL DEFAULT now(),
  released_at   timestamptz,
  PRIMARY KEY (project_id, repo_url, task_id)
);

-- 事件（attempt_id 可空：排队与补分类事件发生在尝试之前）
CREATE TABLE task_events (
  task_id       text NOT NULL,
  attempt_id    text,
  cursor        bigint NOT NULL,
  type          text NOT NULL,
  at            timestamptz NOT NULL,
  payload       jsonb NOT NULL,
  PRIMARY KEY (task_id, cursor)
);
CREATE INDEX ON task_events (task_id, cursor DESC);

-- 命令（attempt_id 可空：排队期取消发生在尝试之前）
CREATE TABLE commands (
  id            text PRIMARY KEY,
  task_id       text NOT NULL REFERENCES tasks(id),
  attempt_id    text,
  session_id    text,
  expected_turn text,
  type          text NOT NULL,
  state         text NOT NULL,
  reject_reason text,
  payload       jsonb,
  recorded_at   timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);

-- 产物（按尝试存储）
CREATE TABLE artifacts (
  id            text PRIMARY KEY,
  task_id       text NOT NULL REFERENCES tasks(id),
  attempt_id    text NOT NULL,
  kind          text NOT NULL,
  uri           text NOT NULL,
  sha256        text NOT NULL,
  bytes         bigint NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (task_id, attempt_id, kind)
);

-- 人工审阅（北极星口径的唯一来源）
CREATE TABLE task_reviews (
  id            text PRIMARY KEY,
  task_id       text NOT NULL REFERENCES tasks(id),
  reviewer_id   text NOT NULL REFERENCES users(id),
  decision      text NOT NULL,   -- accepted | rejected
  reason        text,
  at            timestamptz NOT NULL DEFAULT now(),
  UNIQUE (task_id, reviewer_id, decision)
);

-- 审计（写操作的独立账本，不由事件投影）
CREATE TABLE audit_log (
  id            bigserial PRIMARY KEY,
  actor         text NOT NULL,
  actor_role    text NOT NULL,
  project_id    text,
  task_id       text,
  action        text NOT NULL,
  command_id    text,
  outcome       text NOT NULL,   -- allowed | denied
  at            timestamptz NOT NULL DEFAULT now(),
  detail        jsonb
);
```


### 13.2 约束

1. `tasks.version` 用于乐观并发；终态写入必须带期望版本，版本不匹配返回 409。
2. `attempts.fence` 单调递增；旧 fence 的写入被拒绝但保留在审计。
3. `task_events.cursor` 由与插入同一事务的按任务加锁计数器分配；写入顺序即游标顺序。
4. `tasks.template_id` 与 `template_version` 可为空，仅 `needs_classification` 阶段为空；进入 `queued` 前必须补齐，由 CHECK 约束保证。
5. `task_events.attempt_id` 与 `commands.attempt_id` 可为空；空值只允许出现在尝试创建之前的事件与命令上。
6. `artifacts` 以 `(task_id, attempt_id, kind)` 唯一，重复写入返回 409。
7. 事件保留分两类：语义事件（任务生命周期、尝试、命令、产物、缺口）长期保留；过程摘要（步骤、工具、推理摘要）在任务终态后 30 天清理，可配置。
8. 原始推理、完整工具参数与完整输出不入库；超长输出以 `artifacts` 引用替代。
9. `users.email` 唯一；`users.password_hash` 只允许 argon2id 编码串，禁止明文或可逆加密；`users.status` 只允许 `active | disabled`。禁用用户或已撤销会话族的 access JWT 在下次请求即被拒绝。

### 13.3 保留与容量

单任务事件量的量级取决于步骤数与工具调用数；按「每步 20 至 200 条」估算，保留 30 天的存储成本可接受。超过阈值的输出以制品引用替代，事件只保留摘要与校验和。

### 13.4 对象存储

产物使用 S3 兼容对象存储：生产接 S3 兼容服务，本地开发与测试用 MinIO。桶必须私有，禁止公开读、公开列举和永久 URL。对象键固定为 `taskId/attemptId/{kind}`，`kind` 仅 `patch` 与 `report`；日志摘要并入报告，不单独作为成功交付物。上传时计算 SHA-256 与字节数并与 `artifacts` 索引核对，下载前再次校验；`artifacts.uri` 只保存对象键或受控引用，不保存可直接访问的地址。下载只通过 `GET /api/v1/artifacts/{artifactId}/download` 授权后签发不超过 15 分钟的 presigned URL。产物在任务终态后保留 180 天（可配置），到期按任务前缀删除对象并标记索引，删除动作写审计。

---

## 14. 非功能需求

| 编号 | 类别 | 要求 | 验证方式 |
|---|---|---|---|
| NFR-1 | 可用性 | 控制面月度可用性 99.5%（v1.0） | 监控与月度统计 |
| NFR-2 | 恢复 | RPO ≤ 1 分钟（事件）；RTO ≤ 5 分钟（接管） | 故障演练 |
| NFR-3 | 延迟 | 提交到首个事件 p95 ≤ 3 秒（**不含排队时间**，与 15.1 护栏 5 同口径）；事件端到端延迟 p95 ≤ 1 秒 | 压测与埋点 |
| NFR-4 | 吞吐 | 单控制面支持 50 并发运行任务、200 排队任务 | 压测 |
| NFR-5 | 一致性 | 终态不可覆盖；同任务同时最多一个活跃尝试 | 注入测试 |
| NFR-6 | 安全 | 跨项目访问拒绝率 100%；审计覆盖所有写操作 | 权限矩阵测试 |
| NFR-7 | 隔离 | Worker 无集群凭证、出向白名单 | 启动断言与网络测试 |
| NFR-8 | 可观测 | 每任务四段耗时、失败原因可查；核心指标有告警 | 仪表盘与告警演练 |
| NFR-9 | 兼容 | 事件 `v` 向前兼容；新增字段不破坏旧客户端 | 契约测试 |
| NFR-10 | 可移植 | 不绑定特定模型供应商；模板可切换模型链 | 配置切换演练 |

上述为目标值，均需在真实集群实测后确认或调整；未实测前不得对外承诺。

---

## 15. 度量与上线门槛

### 15.1 北极星与护栏

- 北极星：每周被人工接受的已验证任务数。
- 护栏 1：任务成功率（成功 / 终态总数），目标 ≥ 70%（首版，随模板成熟提升）。
- 护栏 2：人工介入率（需要人干预的任务占比），目标 ≤ 20%。
- 护栏 3：误报完成率（被判成功但人工驳回），目标 ≤ 2%。
- 护栏 4：排队时长 p95，目标 ≤ 15 分钟。
- 护栏 5：首次可用时间（提交到首条事件，**不含排队时间**）p95 ≤ 3 秒，口径与 NFR-3 相同。
- 护栏 6：恢复演练通过率，目标 100%。
- 护栏 7：跨项目访问拒绝率，目标 100%。
- 护栏 8：单位任务成本（资源时长折算），按月跟踪；v1.2 起统计，依赖 FR-47。

### 15.2 上线门槛（MVP 必须全部满足）

1. 控制面重启注入测试：无重复工作负载、终态不被覆盖。
2. 断线重连测试：时间线无重复、无静默缺口。
3. 中止语义测试：中止任务不被上报为成功。
4. 跨项目权限矩阵：全部拒绝且留审计。
5. Worker 凭证断言：无服务账号令牌，出向白名单生效。
6. 真实集群至少 20 个任务的端到端演练，含一次资源不足与一次 Pod 驱逐。
7. 审计检索可用：任意写操作可在 1 分钟内查到。

---

### 15.3 补充护栏（来自头脑风暴）

下表补充 15.1 未覆盖的护栏。与 15.1 重叠的口径以 15.1 为准，此处不重复定义。

| 指标 | 定义 | 目标 |
|---|---|---|
| 取消生效时延 | 取消请求到观测到工作负载终止的 p95 | ≤ 5 秒 |
| 续传缺口率 | 重连时检测到游标缺号的比例 | 0 |
| 重复尝试率 | 同一幂等键产生多于 1 个尝试的比例 | 0 |
| 托管 Pod 泄漏数 | 带托管标签但无活跃尝试或已过期的 Pod 数 | 0 |
| 单次成本超支率（v1.2 起统计，依赖 FR-47） | 资源时长超模板预算 1.2 倍的尝试占比 | < 3% |
| 越权成功数 | 成功访问非白名单目标或读到令牌的次数 | 0 |
| 人工解锁率 | 需要人工删 Pod 或手动重排的尝试占比 | < 5% |
| 重启丢失尝试数 | 控制面重启后 5 分钟内仍不可查或卡在非终态的尝试数 | 0 |



## 16. 里程碑

每个 P0 需求只出现在一个里程碑里，且每个里程碑的退出标准只引用 15.2 的门槛编号。

| 里程碑 | 内容 | 覆盖的 P0 需求 | 依赖 | 退出标准 |
|---|---|---|---|---|
| M0（1 周） | 决策落定与接口冻结：本 PRD 评审通过，API、事件、状态机、数据模型契约冻结 | — | 本文件 | 评审记录与冻结版本号 |
| M1（2 周） | 持久闭环与准入：项目/成员/凭证/模板映射表、任务/尝试/命令表、事件落库、游标回放、三层时钟、准入与排队、对账、Worker 凭证边界 | FR-1、FR-3、FR-4、FR-5、FR-6、FR-7、FR-13、FR-14、FR-15、FR-18、FR-19、FR-22、FR-23、FR-24、FR-39、FR-40 | M0 | 门槛 1、2、5 通过 |
| M2（2 周） | 执行与验收：模板 v3、隔离执行、终止语义、心跳、脱敏、取消、产物与检查报告、请求收紧与安全参数 | FR-9、FR-10、FR-17、FR-20、FR-25、FR-26、FR-28、FR-29、FR-33、FR-34、FR-41、FR-42、FR-43、FR-44、FR-45 | M1 | 门槛 3 通过 |
| M3（1 周） | 权限与审计：成员角色、跨项目拒绝矩阵、审计检索、诊断视图、人工审阅 | FR-2、FR-36、FR-37、FR-51 | M2 | 门槛 4、7 通过 |
| M4（1 周） | 试运行：两个白名单项目、真实任务 20 个（含一次资源不足与一次 Pod 驱逐）、复盘 | — | M3 | 门槛 6 通过；北极星与护栏基线建立 |

门槛 6（真实集群 20 个任务的端到端演练）只在 M4 执行一次，M1 至 M3 不做重复演练。每个里程碑结束必须有一次真实环境演练，不接受仅单测通过。

## 17. 风险与缓解

| 编号 | 风险 | 影响 | 概率 | 缓解 |
|---|---|---|---|---|
| R1 | 上游 Senpi 版本升级破坏事件形状 | 时间线错乱、终态误判 | 中 | 钉版本 + 启动时能力协商 + 契约测试 |
| R2 | Pod 冷启动过慢导致超时误判 | 任务被判失败 | 高 | 启动预算与运行预算分离 + 预拉镜像 |
| R3 | 事件量导致存储与回放成本上升 | 成本超预期 | 中 | 摘要化 + 制品引用 + 保留策略 |
| R4 | 智能体产生越权修改 | 代码风险 | 中 | 路径白名单 + 工具白名单 + 人工审批 |
| R5 | 多项目共享节点导致噪声邻居 | 性能抖动 | 中 | 资源档位 + 配额 + 后续专用节点池 |
| R6 | 取消与终态竞态 | 状态不一致 | 中 | 状态机串行化 + 幂等命令 + 对账 |
| R7 | 分类误判导致错流程 | 产出不可用 | 中 | 人工选择优先 + 待分类兜底 |
| R8 | 凭证泄露到产物或日志 | 安全事故 | 低 | 落库前脱敏 + 产物扫描 + 最小权限 |
| R9 | 平台成为瓶颈（单副本） | 可用性 | 中 | 无状态 API + 租约 + 多副本 |
| R10 | 用户把「排队」误读为「故障」 | 信任下降 | 中 | 原因枚举 + 预计位置 + 通知 |
| R11 | 宿主 RPC 认证默认只记录不强制（研究 C1），同一 Pod 内任何进程可连上会话 | 越权操作会话 | 中 | Worker 内启动时强制 `SENPI_RPC_REQUIRE_TOKEN=1`，令牌按 Pod 下发且不落盘明文；启动自检失败即 Pod 失败 |
| R12 | `agent_end` 被当作任务结束，而它后面还可能有重试、压缩或排队续跑 | 任务提前判成功，后续输出丢失 | 高 | 终止判据改为「期望输入的成功结果 + 静默窗口 + 产物验证」，并识别 `aborted`/`willRetry` |
| R13 | 事件表按任务单写入者加锁，任务量上来后单点写入成为瓶颈 | 事件延迟上升 | 中 | 先按任务分片，观测到 p95 超 1 秒再引入分区写入 |

---

## 18. 开放问题与决策记录

| 编号 | 问题 | 当前决定 | 触发重新评估的条件 |
|---|---|---|---|
| Q1 | 是否首版就引入 Temporal | 否，自研状态机 | 单任务出现 3 次以上长时间等待或补偿 |
| Q2 | 是否首版接入 Kueue | 否，先做平台侧配额 | 两个以上项目出现配额争抢 |
| Q3 | 排队是否占用项目并发名额 | 否；只有运行中与待审批占用 | 出现并发名额被待审批长期占用 |
| Q4 | 检查报告是否包含完整日志 | 否，只含摘要与引用 | 审计要求完整日志留存 |
| Q5 | 是否允许提交者直接取消他人任务 | 否 | 团队提出协作需求 |
| Q6 | 过程摘要保留 30 天是否足够（语义事件长期保留，见 13.2） | 是 | 合规要求延长或存储成本超预算 |
| Q7 | 是否支持跨仓库任务 | 否 | 出现真实多仓库变更需求 |
| Q8 | 模型选择权归平台还是项目 | 项目可选模型链 | 成本或质量出现显著差异 |

**ADR 摘要**：ADR-001 持久状态机优先于工作流引擎；ADR-002 平台游标优先于源游标；ADR-003 三层时钟分离；ADR-004 成功判据三要素；ADR-005 首版单模板。每条 ADR 的完整论证见研究会话报告的「状态与持久化」「事件与交互」「隔离与对比」三节。

---

## 19. 术语表

| 术语 | 含义 |
|---|---|
| 任务（Task） | 用户提交的一次业务请求，拥有业务状态与归属项目 |
| 尝试（Attempt） | 任务的一次显式执行，绑定一个 Pod UID 与 fencing 令牌 |
| 命令（Command） | 一次控制动作，拥有命令 ID 与回执状态 |
| 平台游标（Cursor） | 平台事件表的单调序号，用于回放与续传 |
| 源游标（Source seq） | 上游订阅内的序号，只在一个订阅内单调，不可作全局游标 |
| 缺口（Gap） | 事件序列中无法补齐的区间，必须显式展示 |
| 准入（Admission） | 决定任务是否可以获得资源与开始执行，区别于节点放置 |
| 验收（Verification） | 由产物与检查结果判定的完成条件 |
| 模板（Template） | 版本化的步骤、工具、验收与失败策略定义 |
| 静默证据（Quiet evidence） | 回合结束后一段时间内不再有新事件这一事实本身；用来区分「真的结束」与「连接断了」 |
| fencing 令牌 | 尝试的单调编号，旧尝试的迟到写入据此被拒绝 |
| 排队原因（queueReason） | 可枚举的等待原因：项目并发、仓库写锁、集群容量、镜像未就绪 |
| 耗时段（Stage） | 排队、启动、运行、外部依赖四段耗时，回答「时间花在哪」 |
| 失败类（Failure class） | 调度、启动、执行、验收四类归因，回答「失败该找谁」 |

---

## 20. 附录


### 20.1 与研究结论的一致性

逐条比对 `.omo/ulw-research/20261204-234032/SYNTHESIS.md` 的六条核心结论：

| 研究结论 | PRD 落点 | 判定 |
|---|---|---|
| 持久状态机（C9、D1） | D1、FR-18、FR-39、第 13 章 | 一致 |
| 平台单调游标（C6、D3/D4） | D3、D4、FR-23、FR-24、13.2 | 一致 |
| 尝试绑定 Pod UID 与 fencing（C5、D7） | D7、FR-17、FR-18、9.2 | 一致 |
| 三层时钟分离（C14、FR-15） | FR-15、`attempts` 的 queued/start/run 三个截止时间 | 一致 |
| 项目级隔离（C11、C1） | FR-1、FR-2、FR-3、FR-19、FR-35；C1 的「宿主认证默认宽松」写入 FR-19 与 R8 | 一致，但实现面更宽 |
| 首版收窄（两个项目、一个模板、一次一个 Pod） | 第 6.1 的 MVP 需求集、FR-4 的平台级开通上限、FR-9 的单模板约束 | 一致 |

**与研究结论的差异（三条，均不改变架构）：**

1. **首版需求集比研究更宽。** 研究只列了 9 个能力主题，PRD 把其中隐含的工程前提（幂等、请求收紧、脱敏可证伪、交付契约、审计）显式化为 P0。这是补齐而非扩张范围。
2. **项目数量上限的落点。** 研究说「两个白名单项目」，PRD 把它写成可配置上限（FR-4 的平台级开通上限，默认 2），并在 M4 按 2 个执行。配置面放宽，行为不变。
3. **C12 未被当作依据。** 研究的 C12（相邻产品把交付物定为变更请求）是 `partial`、单源，PRD 的 FR-45「交付是补丁不是合并」不依赖它，而由 N1 与 R4 直接支撑。

**已知的研究未覆盖项**：真实集群容量、驱逐与冷启动、跨 Pod 会话恢复、镜像内 OmO 指令是否生效、交互回执在目标 Senpi 版本上的兼容性。这些在 PRD 中作为风险（R1、R2、R5）或上线门槛（15.2 第 6 条）出现，不作为已证明结论使用。

### 20.2 需求与现状缺口映射

| PRD 需求 | 修补的现状缺口 | 证据锚点 |
|---|---|---|
| FR-13 / FR-14 / FR-15 | 准入与放置混合（提交即建 Pod）、单一时钟 | `src/orchestrator/manager.ts:180`、`src/orchestrator/pod-spec.ts:25` |
| FR-17 / FR-18 / FR-39 | 状态不可持久 | `src/orchestrator/manager.ts:49`、`:135` |
| FR-22 / FR-23 / FR-24 | 事件不可续传 | `src/shared/sse.ts:4` |
| FR-25 | 心跳缺失 | `src/shared/types.ts:55` |
| FR-19 | 出向不受限；Pod 未设 `automountServiceAccountToken: false`，默认挂载服务账号令牌 | `k8s/worker-networkpolicy.yaml:11`、`src/orchestrator/pod-spec.ts:62`（`spec` 块内无 `automountServiceAccountToken`） |
| FR-20 | 中止被报为完成（`agent_end` 丢 `aborted` 后归一化为 `result`，再判完成） | `src/worker/senpi-rpc-client.ts:170`、`src/worker/gateway.ts:179` |
| FR-26 | 原始输出与思考随结果事件与回执外泄 | `src/orchestrator/manager.ts:351`、`:385`（结果事件与 webhook 体都带 `thinking`/`output`） |
| FR-41 / FR-42 | 请求环境变量在令牌之后追加，可覆盖 `PORT` 与 `WORKER_API_TOKEN`；回调地址无白名单校验 | `src/orchestrator/pod-spec.ts:33`、`:36`、`src/shared/types.ts:27` |
| FR-43 | 只按调用方传入的 taskId 在内存里判重，无幂等键 | `src/orchestrator/manager.ts:135` |
| FR-44 | 与 FR-26 同源：思考与输出进入结果事件与回执 | `src/orchestrator/manager.ts:351`、`:385` |
| FR-45 | 无交付契约约束：仓库只产出结果与回调，全文无推送分支或合并相关代码 | `README.md`（架构概览 1-2 节）、`src/orchestrator/manager.ts:372`（回调体为文本） |
| FR-49 | 清理非原子 | `src/orchestrator/manager.ts:436` |
| FR-50 | 只有单一 phase 字段 | `src/shared/types.ts:3` |

### 20.3 评审清单

评审时逐条打勾，任何一条打不上就不进入 M0 冻结。

- [ ] 每条 P0 需求都有验收标准，且验收标准不依赖主观判断（35/35，见 8 章）
- [ ] 每条 P0 需求在 20.4 落点矩阵里都有端点、存储与事件或证据
- [ ] 每个状态迁移都有触发事件与拒绝条件，且 9.1 的每个终态都有同名边界事件
- [ ] 需求正文引用的每个错误码都在 11.6 有定义、每个事件类型都在 12.2 有定义
- [ ] 每个错误码都有客户端动作；配额满与缺分类不是错误码
- [ ] 6.1 的版本划分与 8 章的 P0/P1/P2 集合逐条相等
- [ ] 里程碑的退出标准只引用 15.2 的门槛编号，不重复演练
- [ ] 与非目标不冲突；与安全评审的隔离要求一致
- [ ] 开放问题都有触发重新评估的条件；推迟项都有重启条件（6.2）
- [ ] 与本 PRD 相关的每条源码断言都有 `file:line` 锚点，且锚点在当前工作树中命中

### 20.4 P0 需求落点矩阵

每条 P0 需求必须在「端点 / 存储 / 事件或证据」三处都有落点，否则不允许进入 v1.0。本表是评审与测试的对照清单。

| 需求 | 端点 | 存储 | 事件或证据 |
|---|---|---|---|
| FR-1 | `POST /projects` | `projects, project_repos` | `audit_log（拒绝记录）` |
| FR-2 | `POST /projects/{projectId}/members, DELETE /projects/{projectId}/members/{userId}` | `project_members` | `audit_log` |
| FR-3 | `PUT /projects/{projectId}/credentials` | `project_credentials` | `audit_log` |
| FR-4 | `PATCH /projects/{projectId}` | `projects.max_concurrency` | `task_queued（queueReason）` |
| FR-5 | `POST /projects/{projectId}/tasks` | `tasks` | `task_queued` |
| FR-6 | `POST /projects/{projectId}/tasks` | `tasks（UNIQUE project_id+idempotency_key）` | `响应头 Idempotent-Replay` |
| FR-7 | `PATCH /tasks/{taskId}` | `project_template_map, tasks.template_id/version/hash` | `task_classification_required` |
| FR-9 | `POST /projects/{projectId}/templates` | `templates` | `audit_log` |
| FR-10 | `GET /tasks/{taskId}/artifacts` | `artifacts, tasks.status` | `task_failed_verification` |
| FR-13 | `POST /projects/{projectId}/tasks` | `repo_locks` | `task_queued（repo_write_lock）` |
| FR-14 | `GET /tasks/{taskId}` | `tasks.queue_reason` | `task_queued` |
| FR-15 | `GET /tasks/{taskId}/stages` | `attempts.queued_deadline/start_deadline/run_deadline` | `task_started` |
| FR-17 | `GET /tasks/{taskId}/attempts` | `attempts.pod_name, attempts.pod_uid` | `attempt_bound` |
| FR-18 | `POST /projects/{projectId}/tasks` | `attempts.launch_intent` | `attempt_launching` |
| FR-19 | `无对外端点（Pod 规格与 NetworkPolicy 声明）` | `Pod 规格与 k8s 清单` | `启动断言测试与审计` |
| FR-20 | `POST /tasks/{taskId}/commands` | `tasks.status` | `task_cancelled（不得出现 task_succeeded）` |
| FR-22 | `GET /tasks/{taskId}/events` | `task_events` | `全部事件先落库` |
| FR-23 | `GET /tasks/{taskId}/stream（Last-Event-ID）` | `task_events.cursor` | `游标回放` |
| FR-24 | `GET /tasks/{taskId}/stream` | `task_events` | `source_gap, retention_reset` |
| FR-25 | `GET /tasks/{taskId}/stream` | `不落库` | SSE 注释行 : heartbeat（无游标） |
| FR-26 | `无对外端点（归一化阶段）` | `task_events.payload` | `无原始推理字段` |
| FR-28 | `POST /tasks/{taskId}/commands` | `commands.state, tasks.status` | `command_applied, task_cancelled` |
| FR-29 | `POST /tasks/{taskId}/commands` | `commands` | `command_recorded/accepted/applied/completed/rejected/unknown` |
| FR-33 | `GET /tasks/{taskId}/artifacts` | `artifacts` | `artifact_ready` |
| FR-34 | `GET /tasks/{taskId}/artifacts` | `artifacts（kind=report）` | `verification_finished` |
| FR-36 | `GET /tasks/{taskId}/diagnostics` | `tasks.started_at, attempts 三段截止时间` | `task_failed_start, attempt_launch_failed` |
| FR-37 | `GET /audit` | `audit_log` | `audit_log` |
| FR-39 | `无对外端点（启动时对账）` | `attempts.status, task_events` | `attempt_lost, attempt_abandoned` |
| FR-40 | `无对外端点（停机路径）` | `task_events` | `先落库，重启不重复推送` |
| FR-41 | `POST /projects/{projectId}/tasks` | `tasks.run_budget_sec, tasks.requested_resources` | `422 exceeds_template_limit` |
| FR-42 | `POST /projects/{projectId}/tasks` | `tasks.requested_resources` | `422 invalid_security_override` |
| FR-43 | `POST /projects/{projectId}/tasks` | `tasks, attempts（UNIQUE task_id+fence）` | `task_queued` |
| FR-44 | `无对外端点（落库前脱敏）` | `task_events.payload` | `哨兵命中数为 0` |
| FR-45 | `GET /tasks/{taskId}/artifacts` | `artifacts（kind ∈ patch, report）` | `artifact_ready` |
| FR-51 | `POST /tasks/{taskId}/review` | `task_reviews` | `review_recorded` |

四条需求没有对外端点（FR-19、FR-26、FR-39、FR-40、FR-44），它们由启动断言、归一化管线与内部对账任务实现，证据是测试输出与审计记录，不是接口。这是有意的设计：运维与安全属性不应该暴露成可被业务调用的接口。
