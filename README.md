# omo-k8s-orchestrator

将 `omo` + `@code-yeongyu/senpi` 守护进程完整封装为 Docker 镜像并暴露 HTTP/SSE 实时流式接口，提供基于 Kubernetes 的按需服务调度、任务提交、思考/执行过程实时监控、结果接收（含 Webhook 回调）以及超时/空闲自动销毁能力。

## 架构概览

1. **Worker 容器 (`Dockerfile.worker` + `src/worker/`)**
   - 容器内拉起 `@code-yeongyu/senpi` 守护进程，通过 HMAC 认证的 Unix Domain Socket (`rpc.sock`) 建立长连接，并调用 `subscribe_sessions` (`mirror: string[]`) 实时订阅 `thinking_*`、`tool_execution_*`、`bash_*`、`text_delta`、`agent_end` 事件。
   - 对外暴露 HTTP/SSE 网关（默认 `:8080`）：
     - `GET /healthz` / `GET /readyz`：存活与就绪探针（校验 `senpi` 守护进程连接状态）。
     - `POST /v1/tasks`：打开独立会话并异步提交任务（支持 `prompt` 与 `bash` 模式）。
     - `GET /v1/tasks/:taskId/stream`：实时推送 SSE（或 `?format=ndjson`）流式事件。
     - `GET /v1/tasks/:taskId`：查询任务状态与最终结果。
     - `POST /v1/tasks/:taskId/abort`：中止执行中的任务。
   - 支持 `WORKER_IDLE_SHUTDOWN_SEC` 空闲自毁与 `SIGTERM` 优雅停机。

2. **K8S 任务编排控制面 (`Dockerfile.orchestrator` + `src/orchestrator/`)**
   - **服务调度**：收到 `POST /api/v1/tasks` 后，通过 K8S REST API（In-Cluster ServiceAccount 认证）动态创建隔离的 Worker Pod，自动注入 `activeDeadlineSeconds`、安全上下文、资源配额与过期注解 `omo.dev/expires-at`。
   - **过程监控**：等待 Pod 就绪后转发任务，并将 Pod 生命周期事件（`pod_status`）与 Worker 实时流事件合并透传给客户端 (`GET /api/v1/tasks/:taskId/stream`)。
   - **结果接收**：捕获终态事件（`result` / `error`），保存结构化结果，并在配置 `callbackUrl` 时自动推送 Webhook（含重试）。
   - **双层超时自动销毁**：
     - 控制面 Reaper 定时扫描：执行超期（`executionTimeoutSec`）立即中止并删除 Pod；任务完成后等待空闲窗口（`idleTimeoutSec`）自动删除 Pod；同时清理带过期注解的孤儿 Pod。
     - K8S 原生兜底：Worker Pod 携带 `spec.activeDeadlineSeconds`，即使控制面重启也能保证资源回收。

## 构建 Docker 镜像

```bash
docker build -f Dockerfile.worker -t omo-senpi-worker:latest .
docker build -f Dockerfile.orchestrator -t omo-k8s-orchestrator:latest .
```

## 部署到 Kubernetes

```bash
kubectl apply -f k8s/namespace.yaml
kubectl apply -f k8s/rbac.yaml
kubectl apply -f k8s/worker-networkpolicy.yaml
kubectl apply -f k8s/orchestrator-deployment.yaml
```

## 提交任务与实时监听示例

```bash
# 1. 提交任务并调度独立 Worker Pod
curl -sS -X POST http://omo-orchestrator.omo-system.svc/api/v1/tasks \
  -H "Content-Type: application/json" \
  -d '{
    "mode": "bash",
    "command": "echo hello && sleep 1 && echo done",
    "executionTimeoutSec": 60,
    "idleTimeoutSec": 15,
    "callbackUrl": "https://your-service/webhook/omo"
  }'

# 2. 实时订阅思考/工具/命令执行流（SSE）
curl -N http://omo-orchestrator.omo-system.svc/api/v1/tasks/<taskId>/stream

# 3. 查询最终结果与 Pod 回收状态
curl -sS http://omo-orchestrator.omo-system.svc/api/v1/tasks/<taskId>
```

## 本地测试

```bash
bun test test/
```
