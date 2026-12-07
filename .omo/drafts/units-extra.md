- [ ] 20. 请求只能收紧 + 安全参数不可改写
  Do: 用真实提交端点验收：请求只能收紧模板上限，越界返回 422 `exceeds_template_limit` 且不写任务不建 Pod；合法请求持久化实际收紧值。安全参数覆盖与回调白名单由 155、156。
  Red: `go test ./internal/api -run '^TestTightenOnly$' -count=1` → `a widened budget must return exceeds_template_limit`
  Min: 共享校验器（22/72 复用同一实现，不另写）。
  Closes: GAP-4 | Dep: 9,69 | Blocks: 72,124
  Ref: M0 §6；PRD FR-41/FR-42；`src/orchestrator/pod-spec.ts:33-36`
  QA: + 收紧被接受且值等于请求值；- 放宽被接受时断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-20-tighten.txt`
  Commit: `feat(api): reject widened and security-overriding requests` | Category: deep-low。

- [ ] 39. 旧 Bun 控制面退役与迁移说明
  Do: 退役 `src/orchestrator/` 的控制面职责（保留 Worker 侧），把入口指向 Go 控制面；写迁移说明：旧表/旧事件/旧 SSE 与新契约的对照、兼容期与不可迁移项。
  Red: `bun test test/legacy-retirement.test.ts` → `the legacy orchestrator entry must not start the old control plane`
  Min: 只删控制面路径与新增说明，不改 Worker 行为。
  Closes: GAP-8 | Dep: 2,32,147 | Blocks: —
  Ref: PRD 7.4；`src/orchestrator/manager.ts`；退役排在 M4 演练、回滚门与发布判定之后
  QA: + 旧入口不再起控制面、Worker 测试仍绿；- 迁移说明缺不可迁移项断言变红。Ev `.omo/evidence/omo-orchestration-platform-v1/task-39-retire.txt`
  Commit: `refactor: retire the legacy bun control plane` | Category: unspecified-low。
