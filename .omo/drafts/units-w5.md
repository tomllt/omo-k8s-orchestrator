- [ ] 30. 诊断视图：四段耗时
  Do: `GET /api/v1/tasks/{taskId}/diagnostics` 返回排队段、启动段、运行段、外部依赖段四段耗时（未发生的段为 null，不得用 0 代替）、最近失败原因与 Pod 摘要（不含凭证）；只读面，允许项目成员与获准的平台 SRE 读取其授权范围。
  Red: `go test ./internal/api -run '^TestDiagnosticsFourSegments$' -count=1` → `a never-started task must report a null start segment`
  Min: 只读查询；耗时由已提交时间戳相减，缺失段输出 null；`/attempts` 与 `/events` 的分页由 157、158 两行分别实现；获准 SRE 的授权判定取自 M0 §1 的可信部署身份，与 29、150 同源，复用 134 注入的主体。
  Closes: GAP-4 | Dep: 71,92,134 | Blocks: 118,119,123
  Ref: M0 §2（`/diagnostics`）；PRD FR-36。
  QA: + 四段名称与签收一致、缺失段为 null；无项目成员身份但获准的平台 SRE 得到 200，授权域外得到 403；- 用 0 代替 null、或普通成员读到其他项目的诊断时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-30-diagnostics.txt`
  Commit: `feat(api): four-segment task diagnostics` | Category: deep-low。

- [ ] 118. 诊断不含凭证与原始日志
  Do: 诊断响应字段白名单校验：不得出现 token、私钥、环境变量值、完整工具参数；超长错误按 4KB 截断并标注。
  Red: `go test ./internal/api -run '^TestDiagnosticsNoSecrets$' -count=1` → `diagnostics must not contain credential material`
  Min: 复用 19 的脱敏规则与 30 的响应构造。
  Closes: GAP-6 | Dep: 30,19 | Blocks: 123
  Ref: PRD FR-36、FR-44
  QA: + 注入哨兵后响应不含哨兵；- 超长错误未截断断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-118-nosecrets.txt`
  Commit: `test(api): diagnostics field allowlist` | Category: deep-low。

- [ ] 119. 取消与超时的诊断一致性
  Do: 诊断段与终态/原因一致：`cancel_requested` 显示「等待停止证明」，`queue_timeout` 的排队段结束于截止时间，超时清理段以停止证明时间收尾。
  Red: `go test ./internal/api -run '^TestDiagnosticsMatchTerminalReason$' -count=1` → `a queue-timeout task must end its queue segment at the deadline`
  Min: 复用 30 的构造与 75/76 的时间戳。
  Closes: GAP-4 | Dep: 30,75,76,103 | Blocks: 126
  Ref: PRD FR-36；M0 §3
  QA: + 三种原因各自一致；- 段与终态矛盾断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-119-diag-consistency.txt`
  Commit: `test(api): diagnostics agree with terminal reason` | Category: deep-low。

- [ ] 31. 人工审阅：对已验证成功任务接受或驳回
  Do: `POST /api/v1/tasks/{taskId}/review` 只对 `succeeded` 任务可用（M0 §2：对已验证成功任务接受或驳回），角色限本项目 `reviewer`；`accepted` 无需理由，`rejected` 必填原因；同一任务只能有一条 `accepted`；每次决策写一条 `task_reviews` 并追加 `review_recorded` 事件与审计。
  Red: `go test ./internal/api -run '^TestReviewOnlyOnSucceeded$' -count=1` → `a queued task must not be reviewable`
  Min: 复用 48 的唯一索引与 59 的事务；不引入 `awaiting_review` 状态（PRD 9.1 规则 6：v1.0 不产生该进入路径）。
  Closes: GAP-10 | Dep: 48,95 | Blocks: 38,115,117,120,121,127
  Ref: M0 §2（review 路由：已验证成功任务、本项目审阅者）；PRD:424-425（FR-51 验收）
  QA: + `succeeded` 任务可接受且只计一次，驳回写入必填原因与 `review_recorded`；- 非 `succeeded` 任务可审阅或非 `reviewer` 可审阅断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-31-review.txt`
  Commit: `feat(api): reviewer decision on verified successes` | Category: deep-low。

- [ ] 120. 驳回后重提：新键 + `retriesReviewId` 关联新任务
  Do: 获准提交者可用新幂等键与同项目 `retriesReviewId` 创建关联新任务（M0 §4：不自动重排、不改写原终态）；新任务写入 `tasks.retries_review_id`、沿用服务端存档的驳回原因作为输入；跨项目或已接受/非驳回的审阅 ID 返回 422 `invalid_request`；原任务的 ID、终态与审阅记录保持不变。
  Red: `go test ./internal/api -run '^TestRejectedReviewSpawnsLinkedTask$' -count=1` → `a linked retry must keep the original task id and terminal state`
  Min: 复用 9 的受理事务（新任务走同一条提交路径，不另开派发分支）。
  Closes: GAP-10 | Dep: 31,9,48 | Blocks: —
  Ref: M0 §4（获准提交者可用新键及同项目 `retriesReviewId` 创建关联新任务）；PRD:424-425
  QA: + 新任务落库且 `retries_review_id` 指向驳回记录，原任务终态与审阅记录不变；- 在同任务上开新 attempt 或改写原终态断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-120-retry.txt`
  Commit: `feat(api): linked retry task from a rejected review` | Category: deep-high。

- [ ] 121. 审阅可见性：能力信息与驳回原因可达
  Do: `GET /api/v1/tasks/{taskId}` 只向本项目成员返回审阅记录与驳回原因。其他项目的 `reviewer` 对此任务无读取权；本项目 `submitter` 可读原因并用 120 关联重提，但没有 `reviewer` 角色不能提交审阅。
  Red: `go test ./internal/api -run '^TestReviewVisibility$' -count=1` → `a project member must read the rejection reason but not submit a review`
  Min: 复用 9/71 的只读响应与 28 的授权。
  Closes: GAP-10 | Dep: 31,9,28 | Blocks: —
  Ref: M0 §2（能力信息随项目列表读取，不另开审批路由）；PRD:424-425
  QA: + 能力信息与驳回原因可读、非 `reviewer` 提交被拒；- 驳回原因对成员不可见或 `submitter` 可提交审阅断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-121-review-surface.txt`
  Commit: `feat(api): review capability and rejection visibility` | Category: deep-low。

- [ ] 33. 页面：项目列表与项目概览
  Do: 项目列表（真实 API、空/加载/错误三态、配额与运行中数量）与项目概览（模板版本、成员、最近任务）；无 `PendingPanel` 占位。
  Red: `bun test console/src/pages/projects.test.tsx` → `ProjectsPage must render real project rows from the API`
  Min: 复用 32 的类型与请求层；组件测试注入 mock 客户端。
  Closes: GAP-7 | Dep: 32,8 | Blocks: 123,124
  Ref: PRD 10.1；M0 §2
  QA: + 三态与真实字段渲染；- 接口失败时显示错误而非空白。Ev `.omo/evidence/omo-orchestration-platform-v1/task-33-projects.png`
  Commit: `feat(console): project list and overview` | Category: visual-engineering。

- [ ] 122. 页面：任务列表与状态筛选
  Do: 任务列表页支持状态/分类/时间筛选、分页、排队原因与位置列；筛选状态写入 URL 查询串并可在刷新后复原。
  Red: `bun test console/src/pages/tasks.test.tsx` → `TaskListPage must sync filters to the URL`
  Min: 复用 33 的页面骨架与 71 的查询参数。
  Closes: GAP-7 | Dep: 33,71 | Blocks: 124
  Ref: PRD 10.2
  QA: + 筛选/分页/URL 复原正确；- 刷新后筛选丢失断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-122-tasks.png`
  Commit: `feat(console): task list with URL-synced filters` | Category: visual-engineering。

- [ ] 123. 页面：项目概览→任务列表的钻取与诊断入口
  Do: 从项目概览进入任务列表再进入任务详情，面包屑与返回路径保持筛选上下文；诊断入口只在有 attempt 时可用。
  Red: `bun test console/src/pages/navigation.test.tsx` → `drill-down must preserve the active filters`
  Min: 路由与查询串透传；复用 30 的诊断接口。
  Closes: GAP-7 | Dep: 33,122,30 | Blocks: 125
  Ref: PRD 10.1/10.2
  QA: + 面包屑与返回保持上下文；- 无 attempt 时诊断可点断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-123-nav.png`
  Commit: `feat(console): filter-preserving drill-down` | Category: visual-engineering。

- [ ] 34. 页面：任务提交向导
  Do: 选择项目与模板、填分类与输入、展示实际生效上限（只收紧），提交后跳转任务详情并显示 202 与幂等键；越界在客户端先拦一次、服务端 422 时精确回显字段。
  Red: `bun test console/src/pages/submit-wizard.test.tsx` → `the wizard must show the effective tightened limits`
  Min: 复用 20 的校验器契约与 9 的提交接口。
  Closes: GAP-7 | Dep: 32,9,20 | Blocks: 125
  Ref: PRD 10.2
  QA: + 上限展示与 422 回显正确；- 提交按钮在越界时仍可用断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-34-wizard.png`
  Commit: `feat(console): task submission wizard` | Category: visual-engineering。

- [ ] 124. 页面：任务详情状态条
  Do: 状态条按终态/非终态分组显示当前状态与 `terminal_reason`，三截止时间展示剩余或「已过期」，`cancel_requested` 显示等待停止证明。
  Red: `bun test console/src/pages/task-status.test.tsx` → `the status bar must show terminal_reason for terminal tasks`
  Min: 复用 71 的详情响应。
  Closes: GAP-7 | Dep: 34,71 | Blocks: 125
  Ref: PRD 10.2；M0 §3
  QA: + 各状态文案与配色符合状态表；- 终态缺 reason 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-124-status.png`
  Commit: `feat(console): task status bar` | Category: visual-engineering。

- [ ] 125. 页面：任务时间线与事件流
  Do: 时间线按游标序渲染事件、支持断线续传后的合并去重、`source_gap`/`retention_reset` 显示为分隔条而非错误。
  Red: `bun test console/src/pages/task-timeline.test.tsx` → `the timeline must dedupe events after reconnect`
  Min: 复用 36 的客户端与 64 的回放。
  Closes: GAP-7 | Dep: 124,36,64 | Blocks: 126
  Ref: PRD 10.2、11.4
  QA: + 重连后无重复条目、缺口可见；- 缺口显示为加载失败断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-125-timeline.png`
  Commit: `feat(console): task timeline with gap markers` | Category: visual-engineering。

- [ ] 126. 页面：四段耗时可视化
  Do: 详情页展示四段耗时条形图与最近失败原因；缺失段留空而非 0；超长原因截断并可展开。
  Red: `bun test console/src/pages/task-diagnostics.test.tsx` → `a missing segment must render as empty, not zero`
  Min: 复用 30/118 的诊断响应。
  Closes: GAP-7 | Dep: 119,125 | Blocks: 130
  Ref: PRD 10.2、FR-36
  QA: + 四段与 null 语义正确；- 含密钥字段渲染断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-126-diag.png`
  Commit: `feat(console): four-segment diagnostics chart` | Category: visual-engineering。

- [ ] 35. 页面：模板详情
  Do: 模板详情页展示 v3 `spec`、`varSchema`、`tools`、`limits` 与已绑定任务数；未通过校验的模板标红并给出字段路径。
  Red: `bun test console/src/pages/template-detail.test.tsx` → `an invalid template must show its field path`
  Min: 复用 22 的校验输出。
  Closes: GAP-7 | Dep: 33,22 | Blocks: 127
  Ref: PRD 10.3；M0 §2 归属任务 35 的平台设置读取端点由本组 150 实现，128 消费。
  QA: + 合法/非法模板渲染正确；- 非法模板无提示断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-35-template.png`
  Commit: `feat(console): template detail page` | Category: visual-engineering。

- [ ] 127. 页面：审阅中心（交付接受/驳回）
  Do: 审阅中心列出本项目 `succeeded` 任务，`reviewer` 可接受或驳回（驳回必填原因，危险操作二次确认），提交后行内更新；非 `reviewer` 按钮禁用并给出原因；已接受任务显示不可重复接受。
  Red: `bun test console/src/pages/review-center.test.tsx` → `rejecting must require a reason`
  Min: 复用 31 的接口与 28 的 `reviewer` 角色。
  Closes: GAP-7 | Dep: 35,31 | Blocks: 130
  Ref: M0 §2（审阅路由与角色）；PRD:424-425、PRD 10.3
  QA: + 接受/驳回与越权禁用正确；- 空理由可提交断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-127-review.png`
  Commit: `feat(console): review center` | Category: visual-engineering。

- [ ] 150. 平台管理员读取非敏感的设置摘要
  Do: `GET /api/v1/platform/settings` 只返回集群标识、批准的资源档位和策略摘要。按可信部署身份识别平台管理员，不接受由项目角色推断的平台权限，不开放修改设置的路由。
  Red: `go test ./internal/api -run '^TestPlatformSettingsIsAdminReadOnly$' -count=1` → `authorized administrator must receive the read-only settings projection`
  Min: 通过已验证身份读部署配置的白名单字段，与 29 的审计检索权限分别判定。
  Closes: GAP-9 | Dep: 134 | Blocks: 128
  Ref: M0 §1、§2 的 `GET /platform/settings`（主管任务 35）。
  QA: + 平台管理员无项目成员资格也能得到 200，摘要中没有密钥；- 只获准查审计的合规身份或普通项目成员得到 403，无设置数据。Ev `.omo/evidence/omo-orchestration-platform-v1/task-150-settings-api.txt`
  Commit: `feat(api): expose read-only settings to platform administrators` | Category: deep-low。

- [ ] 128. 页面：从只读平台设置检索已授权的审计记录
  Do: 平台管理员进入设置页，`GET /api/v1/platform/settings` 只读集群、档位和策略摘要；审计检索调用 29 的 `GET /api/v1/audit`，把项目等筛选条件放在查询串，不拼成项目路由，不提供全局设置写操作。负责人或合规身份的审计读取权不赋予设置页的管理员权限。
  Red: `bun test console/src/pages/platform-settings.test.tsx` → `an audit search must request GET /api/v1/audit with the selected project filter`
  Min: 同源请求层读取两个签收端点；只呈现后端返回的授权结果。
  Closes: GAP-7 | Dep: 29,150,32 | Blocks: 133
  Ref: M0 §2（只读设置与审计检索的独立授权）；PRD FR-37。
  QA: + 管理员按项目筛选，看见本次写入的已知审计行；- 普通项目成员访问设置被拒，响应与页面不含审计数据。Ev `.omo/evidence/omo-orchestration-platform-v1/task-128-settings.png`
  Commit: `feat(console): search scoped audit from read-only settings` | Category: visual-engineering。

- [ ] 129. 页面：产物与报告区
  Do: 任务详情调用 `GET /api/v1/tasks/{taskId}/artifacts` 展示索引；用户点击后向控制面的 `GET /api/v1/artifacts/{artifactId}/download` 申请限时链接，再从签名 URL 取件，不向对象存储转发用户的控制面 JWT。无权取得链接时不发起对象 GET。
  Red: `bun test console/src/pages/artifacts.test.tsx` → `the artifact panel must render sha256 and size`
  Min: 复用 25/107 的接口与 106 的报告结构。
  Closes: GAP-7 | Dep: 35,25,106,107 | Blocks: 130
  Ref: PRD 10.3、FR-33/FR-34
  QA: + 实际网络记录依次为指定任务的索引、鉴权签发、私有对象取件；报告显示检查结果、失败定位和耗时；- 签发 403 时没有对象请求，到期时重新鉴权签发，不复用失效 URL。Ev `.omo/evidence/omo-orchestration-platform-v1/task-129-artifacts.png`
  Commit: `feat(console): artifacts and report panel` | Category: visual-engineering。

- [ ] 130. 页面：审阅与重启区的可访问性基线
  Do: 审批中心、产物区与设置页通过键盘可达、焦点可见、标签关联、对比度达标；`prefers-reduced-motion` 下关闭动画。
  Red: `bun test console/src/pages/a11y.test.tsx` → `every interactive control must have an accessible name`
  Min: 复用 127/129/128 的组件，只改可访问性属性。
  Closes: GAP-7 | Dep: 127,129,128 | Blocks: 141
  Ref: PRD 10.4；15.2 门槛 5
  QA: + 键盘全流程可完成审批；- 移除 label 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-130-a11y.txt`
  Commit: `fix(console): accessibility baseline for admin surfaces` | Category: visual-engineering。

- [ ] 36. SSE 客户端：续传与游标持久化
  Do: 用 `fetch` 流式读取替代 `EventSource`（浏览器鉴权头），持久化最后游标并在重连时以 `Last-Event-ID` 续传；同一任务只允许一个活动订阅。
  Red: `bun test console/src/lib/sse.test.ts` → `the client must resume from the persisted cursor`
  Min: 复用 7 的语义；解析 SSE 帧含注释行心跳。
  Closes: GAP-2 | Dep: 43,7 | Blocks: 125,137
  Ref: PRD 11.4、FR-23；M0 §5
  QA: + 断线重连无重无漏、单一订阅；- 心跳被当作事件断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-36-sse.txt`
  Commit: `feat(console): fetch-based resumable SSE client` | Category: deep-low。

- [ ] 131. SSE 客户端：缺口与弱网
  Do: 收到 `source_gap`/`retention_reset` 时先清空并按 `through_cursor` 重建；弱网下指数退避（有上限）、离线时暂停并在恢复后追上；错误不吞、暴露给 UI。
  Red: `bun test console/src/lib/sse-gap.test.ts` → `a retention_reset must rebuild the timeline from through_cursor`
  Min: 复用 36 的解析器与 64 的回放语义。
  Closes: GAP-2 | Dep: 36,64 | Blocks: 141
  Ref: PRD 11.4；M0 §5
  QA: + 缺口/重置/弱网三条路径正确；- 退避无上限断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-131-weaknet.txt`
  Commit: `feat(console): gap and weak-network handling` | Category: deep-low。
