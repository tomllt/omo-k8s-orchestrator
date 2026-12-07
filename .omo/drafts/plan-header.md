# omo-orchestration-platform-v1 - Work Plan

## TL;DR (For humans)

**Who this is for and what changes for them:** 工程师提交后可以断线续看。数据库保存任务、事件及产物索引，对象存储保存补丁和报告；运维能解释任务为什么在等，审阅者接受已验证任务后才计为交付。

**What you'll get:** 一个 Go 写的持久化控制面（提交、排队、调度、取消、产物、审计、审阅），一套 Postgres 迁移与派生 SQLite 测试夹具、控制面自签身份，一个由 Pod 内适配层上报观测的执行边界，以及一个八页的 Web 控制台。

**Why this approach:** 先把身份与事件契约冻结，再动持久层——顺序反了就要返工；控制面用 Go 是因为它的重心是 Kubernetes 控制器与持久状态机，而 Pod 内适配层必须留在 Bun/TS，因为它拉起的是 JS 版 senpi CLI 并通过 Unix socket 桥接。

**What it will NOT do:** 不改 senpi 的 RPC 协议；不自动合并代码；不做多集群联邦、多级审批流和模板可视化编辑器。

**Effort:** XL
**Risk:** High - 前端从零起步，且游标并发与终态不可覆盖两处一旦写错是静默丢事件；单元过粗会让单个子智能体一次改八到十六个子契约，这也是 v1.1.2 重切的原因。
**Decisions to sanity-check:** 新控制面与旧 Bun 控制面并存到 M4 后才删；生产用 Postgres、本地与测试用 SQLite，控制面自签 JWT，产物走 S3 兼容存储（本地 MinIO），时间线自建 SSE。

执行入口是 M0（任务 41）：由产品与工程负责人确认下文列明的 PRD 差异并留下签收记录，再进入实现。计划审核不代替这次签收。

---

> TL;DR (machine): XL effort, high risk; 192 impl todos + 4 final verifiers; every impl todo is one behavior proven by one first-red command; Go control plane + Postgres DDL with derived SQLite fixture + control-plane JWT auth + S3-compatible storage + Bun worker adapter + 8-page React console; 35 P0 FRs, gates 1-7.
