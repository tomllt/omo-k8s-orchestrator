## Final verification wave

> Runs in parallel after ALL todos. ALL must APPROVE. Surface results and wait for the user's explicit okay before declaring complete. The real-evidence release verdict (the production run of task 144's gate against .omo/evidence) runs only AFTER F1-F4 all approve; task 144 itself proves the gate logic with fixtures.

- [ ] F1. Plan compliance audit
  Verify every todo 1–192 is implemented or explicitly carried as a recorded exception, every GAP-1…GAP-10 closed by the named todo, and no Must-NOT violated. Allow only the three recorded P1/P2 exceptions: FR-35 controlled download, FR-49 cancel force-stop, and FR-8 `baseCommit` intake, persistence and checkout. Confirm FR-8 does not accept caller-supplied path allowlists or verification commands. Also confirm no todo was silently merged: the unit list must still contain 192 impl rows and every original task 1–46 must map to at least one row. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F1-compliance.md`. Recommended task executor category: unspecified-high.
- [ ] F2. Code quality review
  Review Go/TS diffs for duplicated state paths, swallowed errors, dead code, and test that cannot fail. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F2-quality.md`. Recommended task executor category: deep-low.
- [ ] F3. Real manual QA
  在隔离 QA 环境启动真实数据库（SQLite 测试库或可选本地 Postgres 容器，任务 4 的 `scripts/db-test.sh`）、Go 控制面和控制台，用控制面账号登录。先提交真实任务，观察时间线，运行中停止并重启控制面，验证按原游标续传。随后在真实浏览器中对以下八个页面逐个执行 1280px 和 390px 两档检查：
  - 项目列表（项目成员）：只见有权限的项目，可打开项目。
  - 项目概览（项目成员）：配额、模板版本、成员和最近任务可读，可跳转任务列表。
  - 任务列表（项目成员）：状态、分类、时间筛选生效，排队原因可读。
  - 任务提交（提交者）：必填表单可操作，能够提交或看到相应字段校验。
  - 任务详情（提交者、审阅者各验权限内的操作）：状态、步骤、时间线、产物和诊断可读；可暂停滚动、展开摘要，打开取消或审阅确认；产物下载可用。
  - 模板详情（项目成员）：可查看步骤、验收和版本历史。
  - 审批中心（审阅者）：导航可用，服务端确认该版本未启用审批时展示明确空态；不要求 v1 新增审批动作。
  - 平台设置（平台管理员）：能查看集群、资源档位与策略并使用审计检索；普通项目成员访问被拒。
  每个页面在两档宽度都断言主要内容可见、上述操作可用、页面 `scrollWidth <= clientWidth` 且主要按钮未被裁切。保存至少 16 张有页面与宽度标识的截图；`route-matrix.json` 必须有 16 条通过记录，逐条关联路由、角色、宽度、内容与操作断言及截图。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/route-matrix.json` 和同目录截图、重启续传记录。Recommended task executor category: unspecified-high.
  全链路脱敏：任务 19、25、26、30 交付后，用白名单测试接收器提交可确定生成补丁和报告的真实任务，在原始提示与工具输出注入独立哨兵及模拟密钥。先逐项确认相同任务 ID 的事件与审计记录非空、诊断与任务详情返回 200 且有正文、SSE 实际收到该任务事件、接收器捕获非空终态 webhook 请求体、签名接口可下载非空补丁与报告；再断言各载荷中两种测试串和原始推理字段均为零命中。任一载荷缺失即失败。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/redaction-surfaces.json`。
  阶段证据：在真实集群先阻住调度，使 Pod UID 已绑定但任务仍为 `queued`，再放开容量让同一 UID 调度并等到镜像可用或就绪证据，随后接单、运行至终态。以平台管理员或部署授权的合规只读身份（不是“授权运维”：项目负责人只能读本项目）调用 `GET /api/v1/audit` 查询 `state_transition`，按任务版本和游标核对事件回放中的 `payload.transition`。断言 `attempt_bound` 不带迁移标记、早于 `queued→starting` 的 `progress_note`，其后 `starting→running` 的 `task_started` 使用不同任务版本和游标。逐条确认起止状态相接、真实触发者有稳定标识、命令/观察/验证报告或持久化的脱敏事实能指回同一任务。并同时断言三条权限语义：写入后 60 秒内可检索到该条记录；项目负责人查询同一接口只得到本项目记录；普通项目成员得到 403 且无任何记录。记录缺失、证据串任务、越权可见或迟到观察改写终态均失败。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/stage-evidence.json`。
  查询路由：任务 30、43 完成后，以本项目成员的 JWT 请求真实 attempts 路由，将返回的 Pod 名和 UID 与实际已绑定 Pod 对照；用 `after/limit` 对真实 events 路由连续取两页，与已知事件按游标比对。再以无目标项目成员资格的另一项目 JWT 请求两个相同 URL，均返回 403，响应无尝试或事件数据。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-queries.json`。
  诊断浏览器验收：真实项目成员登录，在 1280px 和 390px 分别打开已完成任务与启动失败任务的详情。记录浏览器实际发出的诊断请求及 200 响应，逐项比对 UI 四段耗时与失败点；启动失败时运行段显示「未发生」。截图及脱敏 API/UI 对照关联到该宽度的任务详情验收，不记录 JWT。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-diagnostics.json`。
  管理员验收：用控制面签发的平台管理员 JWT 完成空库首项目创建（任务 65）后，浏览器打开平台设置并取得授权数据；普通项目成员访问相同页面及其数据接口被拒。证据记录发出的请求、状态码及角色，不记录 JWT。Evidence: `.omo/evidence/omo-orchestration-platform-v1/F3-qa/platform-admin.json`。
- [ ] F4. Ideal-state fidelity
  Check each IS-1…IS-7 against delivered behavior 1:1; any shortfall becomes a new `- [ ] N.` row, never a note. Evidence: `.omo/evidence/omo-orchestration-platform-v1/F4-ideal-state.md`. Recommended task executor category: deep-low.

## Commit strategy

- 每个任务一个原子提交，提交信息按每个 todo 的 `Commit:` 行。
- 迁移文件单独提交（任务 3、4），不与业务代码混合。
- 任务 39 的删除必须独立成一个提交，便于回滚。
- 波次结束时打 tag：`m1-persist`、`m2-execute`、`m3-authz`、`m4-drill`。
- 实现时先检查工作树和历史。无基线提交时也只暂存本次获授权的文件，不把整棵工作树作为首次提交；提交、打标签及发布另按当次执行授权办理。

## Success criteria

> One row per IS row. The plan is complete only when every IS row has a delivering todo and a proving QA scenario; F4 checks the delivered behavior against these rows 1:1, and a shortfall becomes new `- [ ] N.` rows, never a note.

| IS | Delivering todo(s) | Proving QA scenario | Evidence |
| --- | --- | --- | --- |
| IS-1 | 3（3、47–51）、5（5、56–60）、9（9、68–72）、12（12、77–78）、14（14、80–82）、16（16、88–93）、21、27（27、110–114）、42（42、96–99） | 任务 27 门槛 1 验证收到 202 后无 attempt 重启仍按原输入执行且仅启动一次，以及接单确认丢失后复用原会话；单元 77/78 验证创建回执丢失恰一个 Pod；任务 21 验证同内容重放与不同内容冲突 | `.omo/evidence/omo-orchestration-platform-v1/gates-m1.json`、`.omo/evidence/omo-orchestration-platform-v1/m2.json`、`.omo/evidence/omo-orchestration-platform-v1/task-21-idem.txt` |
| IS-2 | 5（5、56–60）、6（6、61–62）、7（7、63–64）、15（15、83–87）、18、27（27、110–114）、36（36、131）、37（37、138–140）、46（46、148） | 单元 83/84/85 验证跨订阅序号复用、重投去重和缺口；任务 113 验证真实 Worker 在 Go 停机期间产生的观测恢复后恰好入库并在 SSE 出现一次；单元 7/36 验证有序续传；单元 46/148 验证保留期重置 | `.omo/evidence/omo-orchestration-platform-v1/task-83-receipt.txt`、`.omo/evidence/omo-orchestration-platform-v1/m2.json`、`.omo/evidence/omo-orchestration-platform-v1/m2-idem.json` |
| IS-3 | 5（5、56–60）、16（16、88–93）、17（17、94–95）、29（29、117）、F3 | 单元 59 原子写迁移证据；F3 用授权审计查询与回放逐条核对真实任务每次阶段推进的触发者和证据；单元 17/94 与门槛 3 验证中止不判成功 | `.omo/evidence/omo-orchestration-platform-v1/F3-qa/transition-evidence.json`、`.omo/evidence/omo-orchestration-platform-v1/task-17-terminal.txt` |
| IS-4 | 3（3、47–51）、9（9、68–72）、10（10、73–74）、11（11、75–76）、16、22（22、100）、27（27、110–114）、30（30、118–119）、37（37、138–140） | 单元 75 验证无 attempt 的排队任务重启后按原截止时间超时；单元 76 验证运行超时且 Go 重启后原 Worker 仍被停掉；单元 90/37 验证真实容量排队及原 UID 恢复；单元 119 验证耗时与原因一致 | `.omo/evidence/omo-orchestration-platform-v1/task-75-queue-expire.txt`、`.omo/evidence/omo-orchestration-platform-v1/m2-capacity.json`、`.omo/evidence/omo-orchestration-platform-v1/m4.json` |
| IS-5 | 13（13、79）、25（25、105–107）、26（26、108–109）、31（31、120–121）、37（37、138–140）、42（42、96–99）、44（44、145–147） | 任务 37 核对发布版 Worker 的真实模型调用及非空产物；产物 hash 一致；人工接受计数 +1；驳回后的关联任务收到存档原因且原终态不变 | `.omo/evidence/omo-orchestration-platform-v1/drill-20.json`、`.omo/evidence/omo-orchestration-platform-v1/task-25-artifacts.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-31-review.txt` |
| IS-6 | 13、15（15、83–87）、16、20、28（28、115–116）、37、41、42、43（43、132–136）、44 | 任务 37 在发布版 Worker 验证可上报本 attempt、无法跨 attempt 或访问用户接口，且未注入控制面凭证；单元 79/89 验证 Pod 隔离与叶身份；单元 20/115/136 验证令牌覆盖及跨项目拒绝 | `.omo/evidence/omo-orchestration-platform-v1/task-89-leaf.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-20-tighten.txt`、`.omo/evidence/omo-orchestration-platform-v1/task-136-authcode.txt` |
| IS-7 | 8（8、65–67）、28（28、115–116）、30（30、118–119）、32、33（33、122–123）、34（34、124–126）、35（35、127–130）、36（36、131）、43（43、132–136）、45（45、137）、F3 | 单元 65 从空库创建项目及首位负责人，单元 43/132 实测负责人授予提交和审阅权限；单元 126 接入四段诊断，F3 按真实角色验收八页 × 1280/390 并比对诊断页面和真实响应；单元 45 验证过期 JWT，单元 36 验证断线续传 | `.omo/evidence/omo-orchestration-platform-v1/task-65-create.txt`、`.omo/evidence/omo-orchestration-platform-v1/F3-qa/route-matrix.json`、`.omo/evidence/omo-orchestration-platform-v1/F3-qa/task-diagnostics.json`、`.omo/evidence/omo-orchestration-platform-v1/task-36-sse.txt` |
