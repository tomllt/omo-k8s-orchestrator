# omo-k8s-orchestrator

将 `omo` + `@code-yeongyu/senpi` 守护进程完整封装为 Docker 镜像，并由 Go 控制面（`controld`）提供任务提交、调度、实时观测流与产物交付能力。

## 架构概览

1. **Worker 容器 (`Dockerfile.worker` + `src/worker/`)**
   - 容器内拉起 `@code-yeongyu/senpi` 守护进程，通过 HMAC 认证的 Unix Domain Socket (`rpc.sock`) 建立长连接，并调用 `subscribe_sessions` (`mirror: string[]`) 实时订阅 `thinking_*`、`tool_execution_*`、`bash_*`、`text_delta`、`agent_end` 事件。
   - 对外暴露 HTTP/SSE 网关（默认 `:8080`）：
     - `GET /healthz` / `GET /readyz`：存活与就绪探针（校验 `senpi` 守护进程连接状态）。
     - `POST /v1/tasks`：打开独立会话并异步提交任务（支持 `prompt` 与 `bash` 模式）。
     - `GET /v1/tasks/:taskId/stream`：实时推送 SSE（或 `?format=ndjson`）流式事件。
     - `GET /v1/tasks/:taskId`：查询任务状态与最终结果。
     - `POST /v1/tasks/:taskId/abort`：中止执行中的任务。
   - 配置 `CONTROL_PLANE_URL`、`WORKER_API_TOKEN`、`OMO_ATTEMPT_ID`、`OMO_TASK_ID` 后，`src/worker/observation-reporter.ts` 以 FIFO 顺序把过程观测上报到控制面 `POST /internal/attempts/{attemptId}/observations`（网络错误与 5xx 按指数退避重试，4xx 判定为永久拒绝），由控制面转成任务事件进入 SSE 流。
   - 支持 `WORKER_IDLE_SHUTDOWN_SEC` 空闲自毁与 `SIGTERM` 优雅停机。

2. **Go 控制面 (`Dockerfile.controlplane` + `controlplane/`)**
   - 入口 `controlplane/cmd/controld`：装配认证服务、`/api/v1` 业务路由、任务 SSE 流、内部 Worker 路由、过期扫描器与产物保留清理。
   - **服务调度**：提交任务后通过 Kubernetes REST API 创建加固 Worker Pod（`automountServiceAccountToken=false`、`runAsNonRoot`、`readOnlyRootFilesystem`、per-attempt 身份卷），`409` 映射为已存在、删除带 UID 前置条件。
   - **过程监控**：Worker 上报的观测写入任务事件表并推送到 `GET /api/v1/tasks/{taskId}/stream`，支持 `Last-Event-ID` 与 `after` 游标续传。
   - **产物交付**：补丁与报告写入 S3 兼容存储（SigV4 签名，上传前校验 SHA-256，下载前 HEAD 校验后再签发预签名 URL）。
   - **数据库**：生产使用 Postgres（`pgx` stdlib 驱动 + `?`→`$n` 重写），测试使用 SQLite 夹具；`AUTO_MIGRATE=1` 在启动时应用带签名的 DDL 并跳过已存在的 schema。
   - **双层超时回收**：控制面过期扫描器与 Pod `activeDeadlineSeconds` 各自独立生效，控制面重启也不放过期资源。

## 构建 Docker 镜像

```bash
docker build -f Dockerfile.worker -t omo-senpi-worker:latest .
docker build -f Dockerfile.controlplane -t omo-controlplane:latest .
```

## 部署到 Kubernetes

```bash
kubectl apply -f k8s/namespace.yaml
kubectl apply -f k8s/rbac.yaml
kubectl apply -f k8s/worker-networkpolicy.yaml
kubectl apply -f k8s/controlplane-deployment.yaml
```

`k8s/controlplane-deployment.yaml` 引用 Secret `omo-controlplane-secrets` 中的 `database-url`、`jwt-secret`、`worker-api-token`（以及可选的 `s3-endpoint`、`s3-access-key`、`s3-secret-key`）。旧的 Bun 编排器镜像 `omo-k8s-orchestrator` 已退役，清单中不再部署它。

## 提交任务与实时监听示例

```bash
# 1. 登录取 JWT
TOKEN=$(curl -sS -X POST http://omo-controlplane.omo-system.svc/api/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"email":"you@example.test","password":"…"}' | jq -r .accessToken)

# 2. 提交任务（需要 Idempotency-Key，任务进入队列后由调度器创建 Worker Pod）
curl -sS -X POST http://omo-controlplane.omo-system.svc/api/v1/projects/<projectId>/tasks \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"repoUrl":"https://example.test/r.git","baseCommit":"<40-hex>","description":"fix the flaky test","category":"bugfix"}'

# 3. 实时订阅观测流（SSE，支持断线续传）
curl -N -H "Authorization: Bearer $TOKEN" \
  http://omo-controlplane.omo-system.svc/api/v1/tasks/<taskId>/stream

# 4. 查询任务状态
curl -sS -H "Authorization: Bearer $TOKEN" \
  http://omo-controlplane.omo-system.svc/api/v1/tasks/<taskId>
```

## 本地测试

```bash
cd controlplane && TEST_DATABASE_URL=sqlite:./.tmp/t.db go test ./...
cd console && bun test
bun test test/
```
