- [ ] 3. `db/migrations/0001_init.sql`：`tasks` 补齐 6 个已签收字段
  Do: 在已落地的 `tasks` 表上补 `terminal_reason`、`queued_deadline`、`execution_input`（jsonb）、`submission_fingerprint`、`submitted_by`（REFERENCES users）、`retries_review_id`（REFERENCES task_reviews），两份方言 DDL 同步。先通过 Verification strategy 的「实现基线」预检；不要把仅含旧代码的 `1f744b0` 当成已含迁移的提交。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestTasksCarrySignedSubmissionColumns$' -count=1` → `tasks.submission_fingerprint missing in postgres DDL`
  Min: 改工作树 `omo-k8s-orchestrator-wt/platform-v1-wave1` 的 `db/migrations/0001_init.sql` 与 `db/migrations/sqlite/0001_init.sql`；`internal/testdb/columns_test.go` 的期望列集加入这 6 列（现期望集缺它们，所以旧测试会绿）。
  Closes: GAP-1 | Dep: — | Blocks: 47,48,49,50,51,68,88
  Ref: M0 §4（提交、幂等响应与交付）；PRD:721-742；`db/migrations/0001_init.sql:101-131`
  QA: + 15 表列集与 M0 §4 逐列一致且负向插入被拒；- 从夹具临时删一列，断言测试变红并报出列名。Ev `.omo/evidence/omo-orchestration-platform-v1/task-3-columns.txt`
  Commit: `feat(db): add signed task submission and deadline columns` | Category: deep-high — 一份 DDL 加一张列测试，按协议改用 deep-high 通道。

- [ ] 47. 模板绑定 CHECK 改为签收真值表
  Do: 把单向 `tasks_template_binding_check` 改成真值表：`needs_classification` 与分类超时的 `rejected` 允许三字段全空；其余状态必须 `template_id`、`template_version`、`template_hash` 同时非空，且禁止 SQL NULL 逃逸。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestTemplateBindingTruthTable$' -count=1` → `unbound queued row must be rejected`
  Min: 两份 DDL 的 CHECK 表达式改写；`internal/testdb/columns_test.go:158-177` 现把错误单向约束钉成期望值，改为签收真值表。
  Closes: GAP-1 | Dep: 3 | Blocks: 68,100
  Ref: M0 §3（状态、时钟与终态仲裁）；PRD:721-742
  QA: + 未绑定的 `queued` 行被拒、两个签收允许的空绑定用例通过；- 去掉 CHECK 后断言测试变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-47-binding.txt`
  Commit: `fix(db): enforce the signed template-binding truth table` | Category: deep-high — 一条约束加一张表测试，按协议改用 deep-high 通道。

- [ ] 48. 单把未释放仓库锁 + 每任务一次接受
  Do: `repo_locks` 加部分唯一索引 `UNIQUE (project_id, repo_url) WHERE released_at IS NULL`，同一仓库两条未释放锁被拒、释放后可再获取。审阅唯一键由 160。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestSingleUnreleasedRepoLock$' -count=1` → `two unreleased locks on one repo must be rejected`
  Min: 两份 DDL 加部分唯一索引。
  Closes: GAP-1 | Dep: 3 | Blocks: 73,120
  Ref: M0 §3；PRD:721-742；`db/migrations/0001_init.sql:162-169,223-232`
  QA: + 第二个未释放锁被拒、释放后可再获取；- 删除索引后断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-48-unique.txt`
  Commit: `fix(db): single unreleased repo lock and single accepted review` | Category: deep-high — 两条索引，按协议改用 deep-high 通道。

- [ ] 49. `projects`/`project_repos` 已签收状态列
  Do: `projects` 加 `version bigint NOT NULL DEFAULT 0`、`allowed_resource_profiles jsonb`、`status`；`project_repos` 加 `allowed boolean NOT NULL DEFAULT true`。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestProjectVersionAndRepoAllowlist$' -count=1` → `projects.version missing`
  Min: 两份 DDL；期望列集补 4 列。
  Closes: GAP-1 | Dep: 3 | Blocks: 66,69,71
  Ref: M0 §2（路由、权限与可观察副作用）；PRD:721-742
  QA: + 列存在且默认值正确；- 去掉 `allowed` 断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-49-project-cols.txt`
  Commit: `feat(db): project version, resource profiles and repo allowlist` | Category: deep-high。

- [ ] 50. 命令与事件的 attempt 关联约束
  Do: `commands.attempt_id` 与 `task_events.attempt_id` 在有 attempt 时必须非空，且必须指向同一任务的 attempt（CHECK + 触发器），两份方言同步。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestCommandEventAttemptAssociation$' -count=1` → `cross-task attempt must be rejected`
  Min: DDL 约束与触发器；夹具用例。
  Closes: GAP-1 | Dep: 3 | Blocks: 60,104
  Ref: M0 §5（事件信封）；PRD 12.1
  QA: + 同 attempt 写入通过、跨任务 attempt 被拒；- 去掉约束后断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-50-assoc.txt`
  Commit: `feat(db): bind commands and events to the owning attempt` | Category: deep-high。

- [ ] 51. 迁移独立裁决与真实 15 表平价
  Do: 逐条对照 M0 §3/§4 与 PRD 13.1/13.2 出裁决表（列、约束、负向写入各一行），并让平价比较器跑真实 15 表；不写新行为代码。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/testdb -run '^TestParityRealTables$' -count=1` → 新列未同步时 `column set differs for tasks`
  Min: 只补裁决表与平价用例；任何 FAIL 行开新单元，不在此处顺手改。
  Closes: GAP-1 | Dep: 3,47,48,49,50 | Blocks: 82
  Ref: M0 §3 §4；PRD:721-742；`controlplane/internal/testdb/parity/parity.go:24-102`
  QA: + 裁决表每行 PASS 且命令可复跑；- 临时改一列类型断言平价变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-51-verdict.md`
  Commit: `test(db): independent migration verdict over the signed column set` | Category: deep-high — 需要读契约与实现两端并给裁决。

- [ ] 52. Postgres 容器生命周期与连通性
  Do: `scripts/db-test.sh` 与 `internal/testdb` 接受 `postgres://`；容器起停脚本固定镜像与端口；配置了但连不上必须显式失败，绝不回退 SQLite。
  Red: `bash scripts/db-test.sh`（未设 `POSTGRES_URL`）→ 退出 2 且打印 `db-test: postgres path not configured`
  Min: `internal/testdb/testdb.go:63-85` 的 Postgres 分支 + 容器脚本。
  Closes: GAP-1 | Dep: 4 | Blocks: 53,54,55
  Ref: M0 §7（v1.1：生产 Postgres）；`controlplane/cmd/controld/db.go:39-74`
  QA: + 未配置时退出 2 并给出该提示；容器起后 `go test ./internal/testdb -run '^TestPostgresPing$'` 绿；- 未配置却静默回退 SQLite、或端口被占用/镜像缺失时退出 0 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-52-pg.txt`
  Commit: `feat(testdb): postgres container lifecycle` | Category: unspecified-low。

- [ ] 53. 每个测试独立 Postgres schema
  Do: 每个测试建独立 `t_<random>` schema 并在结束时 drop；失败时保留 schema 名并打印。
  Red: `go test ./internal/testdb -run '^TestPostgresPerTestSchema$' -count=1` → `two tests must not share a schema`
  Min: `internal/testdb` 的 per-test fixture 加 PG 分支。
  Closes: GAP-1 | Dep: 52 | Blocks: 54,55
  Ref: M0 §7；`controlplane/internal/testdb/testdb.go:225-241`
  QA: + 并行两测试各得独立 schema；- 复用同一 schema 时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-53-schema.txt`
  Commit: `feat(testdb): per-test postgres schema` | Category: unspecified-low。

- [ ] 54. 实时 Postgres schema 读取器接入比较器
  Do: 扩展 `internal/testdb/parity` 从 live PG 读表/列/PK/FK/CHECK；对合成 schema 注入一处变异必须红。
  Red: `go test ./internal/testdb/parity -run '^TestLivePostgresReader$' -count=1` → `live postgres reader must report a dropped column`
  Min: 新增 `parity/load_postgres.go`，复用现有 `Table` 模型。
  Closes: GAP-1 | Dep: 52,53 | Blocks: 55
  Ref: `controlplane/internal/testdb/parity/parity.go:24-102`、`load_sqlite.go:14-179`
  QA: + 真实 PG 读取与合成变异均正确；- 未连接 PG 时返回明确错误而非空表。Ev `.omo/evidence/omo-orchestration-platform-v1/task-54-reader.txt`
  Commit: `feat(parity): read live postgres schema` | Category: unspecified-low。

- [ ] 55. 真实 15 表跨方言平价与控制面写权限
  Do: 用 PG 与 SQLite 逐列比较全部 15 表的结构，任何差异输出表名与列名。控制面写权限由 161。
  Red: `go test ./internal/testdb -run '^TestParityPostgres15$' -count=1` → `postgres and sqlite column sets differ`
  Min: 复用 54 的读取器 + 一个角色授权脚本。
  Closes: GAP-1 | Dep: 51,53,54 | Blocks: 114
  Ref: M0 §7；PRD 13.1；`controlplane/internal/testdb/parity/parity.go`
  QA: + 15 表全等；- 改一列类型后断言报出表名与列名。Ev `.omo/evidence/omo-orchestration-platform-v1/task-55-parity.txt`
  Commit: `test(db): real cross-dialect parity and write boundary` | Category: unspecified-high。

- [ ] 5. 调用方事务内 `Append` 与游标分配
  Do: `internal/events.Append(tx, ev)` 在调用方事务内 `UPDATE tasks SET last_event_cursor = last_event_cursor + 1 RETURNING last_event_cursor` 取游标并插入事件；不提交、不通知。信封必含 `v/type/taskId/attemptId(可空)/cursor/at/payload`。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/events -run '^TestAppendUsesTaskCounter$' -count=1` → `Append must allocate from tasks.last_event_cursor`
  Min: `internal/events/append.go`，`task_events` 主键 `(task_id, cursor)` 已存在。
  Closes: GAP-2 | Dep: 3 | Blocks: 56,59,61,83
  Ref: M0 §5；PRD 12.1；`db/migrations/0001_init.sql:98-100,171-181`
  QA: + 同一事务两次 Append 得连续游标；- 事务回滚后事件与计数都不存在。Ev `.omo/evidence/omo-orchestration-platform-v1/task-5-append.txt`
  Commit: `feat(events): caller-owned append with task-row cursor` | Category: deep-low — 一个函数加一张事务测试。

- [ ] 56. 任务迁移边表与触发者/证据
  Do: `internal/store` 任务边表（PRD 9.1 全边）；非法边返回 `ErrIllegalTransition`；每次迁移必须带 actor 与独立 trigger evidence。
  Red: `go test ./internal/store -run '^TestTaskEdgesMatchSignedTable$' -count=1` → `queued→succeeded must be rejected`
  Min: 由 M0 §3 生成边表；`transition(...)` 校验 from/版本。
  Closes: GAP-1 | Dep: 5 | Blocks: 57,59,60
  Ref: M0 §3；PRD 9.1
  QA: + 合法边全部通过；- 注入一条未签收边断言被拒且无副作用。Ev `.omo/evidence/omo-orchestration-platform-v1/task-56-edges.txt`
  Commit: `feat(store): signed task transition table` | Category: deep-low。

- [ ] 57. attempt 与 command 边表
  Do: attempt 边表（PRD 9.2，含 `launching→launch_failed`）逐条接受合法边、拒绝非法边。command 六态边由 162。
  Red: `go test ./internal/store -run '^TestAttemptEdges$' -count=1` → `bound→running must be rejected`
  Min: 复用 56 的机制，两张表。
  Closes: GAP-3 | Dep: 56 | Blocks: 58,89,104
  Ref: M0 §3；PRD 9.2、9.3
  QA: + 合法边逐条通过；- 注入一条非法 attempt 边时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-57-ee.txt`
  Commit: `feat(store): attempt and command transition tables` | Category: deep-low。

- [ ] 58. fence 单调递增与陈旧拒绝
  Do: 同一任务下新 attempt 的 fence 必须大于上一条；写入前校验 `(attemptId, fence)` 与当前绑定一致；保留 `UNIQUE(task_id, fence)`。
  Red: `go test ./internal/store -run '^TestFencePreviousValueCannotWriteCurrentAttempt$' -count=1` → `the previous fence must not authorize a write to the current attempt`
  Min: 分配在任务行锁下串行；写入前置比较。
  Closes: GAP-3 | Dep: 57 | Blocks: 83,88
  Ref: M0 §3；`db/migrations/0001_init.sql:133-154`
  QA: + 陈旧 fence 被拒且目标行不变；- 去掉 fence 比较断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-58-fence.txt`
  Commit: `feat(store): monotonic fence and stale rejection` | Category: deep-low。

- [ ] 59. 状态 + 事件 + 审计同事务回滚
  Do: 迁移事务内更新 version/status、用共享 `Append` 写映射事件（`payload.transition`）、写 `audit_log` 引用返回的游标；审计写入失败必须整体回滚。
  Red: `go test ./internal/store -run '^TestTransitionEvidenceAuditFailureRollsBack$' -count=1` → `a failed matching transition audit must roll back state, version, cursor and event`
  Min: 审计探针只在看到期望 actor/attempt/evidence/version/cursor 时抛 `audit_probe`。
  Closes: GAP-6 | Dep: 5,56 | Blocks: 60,117
  Ref: M0 §3；PRD 8.9；`db/migrations/0001_init.sql:235-247`
  QA: + 正常迁移三者同时提交；- 审计失败后状态/版本/游标/事件/审计均为 0 增量。Ev `.omo/evidence/omo-orchestration-platform-v1/task-59-atomic.txt`
  Commit: `feat(store): atomic transition, event and audit` | Category: ultrabrain — 事务边界最容易写错。

- [ ] 60. 终态仲裁与迟到证据只记审计
  Do: 锁内重读任务；已终态禁止再迁移、禁新终态事件、禁 webhook 决策；迟到 refs 差异只写一条去重 `delivery_contract_violated` 审计；`willRetry` 与续跑不是停止证据。
  Red: `go test ./internal/store -run '^TestTerminalImmutableLateRefsAuditOnly$' -count=1` → `late ref evidence must add one violation audit without replacing the committed terminal result`
  Min: 仲裁函数在 `transition` 前执行；复用 59 的事务。
  Closes: GAP-5 | Dep: 59 | Blocks: 17,94,108
  Ref: M0 §3（终态仲裁）；PRD 8.6、FR-21
  QA: + 迟到证据只加一条审计、终态与版本不变；- 允许第二次终态时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-60-terminal-arb.txt`
  Commit: `feat(store): terminal arbitration with late-evidence audit` | Category: ultrabrain — 竞态与证据语义交织。

- [ ] 6. 并发游标连续
  Do: 两个独立连接并发追加同一任务事件，提交游标为 1..2 无空洞；夹具必须用独立连接，`testdb` 的 `SetMaxOpenConns(1)` 会让竞争退化为串行。50 写者版本由 151 承接。
  Red: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./internal/events -run '^TestCursorConcurrentTwoWriters$' -count=1` → `two appends must commit cursors [1 2] and leave the gap list empty`
  Min: 复用 5 的 Append，不动实现。
  Closes: GAP-2 | Dep: 5 | Blocks: 61,62
  Ref: M0 §5；`controlplane/internal/testdb/testdb.go:225-241`
  QA: + 两写者游标连续；- 换成共享单连接夹具后断言不再能探测竞争（记录为反例）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-6-cursor.txt`
  Commit: `test(events): contiguous cursors under real contention` | Category: deep-low。

- [ ] 61. 有序回放与排他游标
  Do: `Replay(taskId, after, limit)` 严格升序、排他于 `after`；两页边界与 `limit` 校验。
  Red: `go test ./internal/events -run '^TestReplayOrderedExclusive$' -count=1` → `replay must start strictly after the supplied cursor`
  Min: 一条 SQL 查询 + 参数校验。
  Closes: GAP-2 | Dep: 6 | Blocks: 63,64,119
  Ref: M0 §5；PRD 11.4
  QA: + 两页拼接无重无漏；- `after` 改为包含式断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-61-replay.txt`
  Commit: `feat(events): ordered exclusive replay` | Category: deep-low。

- [ ] 62. 提交后唤醒、回滚不唤醒
  Do: 只有提交成功后才发唤醒；回滚不留事件也不唤醒；提交后、通知前崩溃，重连仍能回放。
  Red: `go test ./internal/events -run '^TestNotifyAfterCommitOnly$' -count=1` → `rollback must not notify`
  Min: `Append` 保持不通知；调用方在 commit 后调用 `Notify(taskId)`。
  Closes: GAP-2 | Dep: 6 | Blocks: 63,84
  Ref: M0 §5
  QA: + 回滚无唤醒、提交有唤醒；- 崩溃后重连仍取到事件。Ev `.omo/evidence/omo-orchestration-platform-v1/task-62-notify.txt`
  Commit: `feat(events): notify only after commit` | Category: deep-low。

- [ ] 7. 真实 SSE 响应 + 先订阅后快照
  Do: `GET /api/v1/tasks/{id}/stream`：先建立订阅、再读水位与保留行、单发送循环按库序发送；`Last-Event-ID` 排他续传；响应无 `Connection` 头且 `no-cache`。
  Red: `go test ./internal/sse -run '^TestHandoffRaceReconnectUsesLastDeliveredCursor$' -count=1` → `handoff and reconnect must deliver client cursors [5 6] exactly once`
  Min: `internal/sse` 单发送循环 + 真实 `httptest` 流；不得用通知携带事件。
  Closes: GAP-2 | Dep: 61,62 | Blocks: 63,64,131
  Ref: M0 §5；PRD 11.4、FR-23
  QA: + 快照边界后提交的 5/6 恰好各一次；- 把事件挂在通知上时，收到 6 后重连会永久丢 5（记录为反例断言）。Ev `.omo/evidence/omo-orchestration-platform-v1/task-7-sse.txt`
  Commit: `feat(sse): subscribe-before-replay with single sender` | Category: deep-low。

- [ ] 63. 丢失唤醒的有界补齐
  Do: 唯一唤醒丢失时按库补齐（可配置有界间隔）；不得依赖通知携带事件。
  Red: `go test ./internal/sse -run '^TestLostWakeupCatchUp$' -count=1` → `a lost wakeup must still deliver the committed row`
  Min: 发送循环等待超时后重读库。
  Closes: GAP-2 | Dep: 7 | Blocks: 113
  Ref: M0 §5
  QA: + 丢弃唤醒后仍收到事件；- 关闭补齐后断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-63-catchup.txt`
  Commit: `feat(sse): bounded catch-up when a wakeup is lost` | Category: deep-low。

- [ ] 64. `source_gap` 与 `retention_reset` 回放
  Do: 回放 `source_gap`（边界可空）；客户端游标低于水位时先送 `retention_reset` 再补保留的语义事件由 163。
  Red: `go test ./internal/sse -run '^TestGapReplay$' -count=1` → `a client beyond the retained range must receive source_gap`
  Min: 在回放路径读取任务水位与保留事件。
  Closes: GAP-2 | Dep: 7,61 | Blocks: 148
  Ref: M0 §5（恢复）；PRD 11.4
  QA: + 断点以 `source_gap` 形式送达且边界可空；- 直接跳过断点时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-64-gap.txt`
  Commit: `feat(sse): replay gaps and retention resets` | Category: deep-low。
