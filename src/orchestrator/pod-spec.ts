import type { TaskSubmitRequest } from "../shared/types.ts"

export interface WorkerPodBuildOptions {
  taskId: string
  namespace: string
  image: string
  workerPort: number
  workerApiToken?: string
  executionTimeoutSec: number
  idleTimeoutSec: number
  request: TaskSubmitRequest
}

export function sanitizeK8sName(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48)
}

export function buildWorkerPodManifest(opts: WorkerPodBuildOptions): Record<string, unknown> {
  const podName = `omo-worker-${sanitizeK8sName(opts.taskId)}`
  // K8s-native safety net: executionTimeout + idleTimeout + 60s startup/drain buffer
  const activeDeadlineSeconds = Math.max(60, opts.executionTimeoutSec + opts.idleTimeoutSec + 60)
  const expiresAtIso = new Date(Date.now() + activeDeadlineSeconds * 1000).toISOString()

  const envList: Array<{ name: string; value: string }> = [
    { name: "PORT", value: String(opts.workerPort) },
    { name: "OMO_TASK_ID", value: opts.taskId },
    { name: "WORKER_IDLE_SHUTDOWN_SEC", value: String(Math.max(10, opts.idleTimeoutSec)) },
  ]
  if (opts.workerApiToken) {
    envList.push({ name: "WORKER_API_TOKEN", value: opts.workerApiToken })
  }
  if (opts.request.env) {
    for (const [k, v] of Object.entries(opts.request.env)) {
      envList.push({ name: k, value: String(v) })
    }
  }

  return {
    apiVersion: "v1",
    kind: "Pod",
    metadata: {
      name: podName,
      namespace: opts.namespace,
      labels: {
        ...(opts.request.labels ?? {}),
        app: "omo-worker",
        "app.kubernetes.io/name": "omo-worker",
        "app.kubernetes.io/managed-by": "omo-orchestrator",
        "omo.dev/task-id": sanitizeK8sName(opts.taskId),
      },
      annotations: {
        "omo.dev/created-at": new Date().toISOString(),
        "omo.dev/expires-at": expiresAtIso,
        "omo.dev/execution-timeout-sec": String(opts.executionTimeoutSec),
        "omo.dev/idle-timeout-sec": String(opts.idleTimeoutSec),
      },
    },
    spec: {
      restartPolicy: "Never",
      activeDeadlineSeconds,
      terminationGracePeriodSeconds: 10,
      securityContext: {
        runAsNonRoot: true,
        runAsUser: 1000,
        fsGroup: 1000,
        seccompProfile: { type: "RuntimeDefault" },
      },
      containers: [
        {
          name: "omo-worker",
          image: opts.image,
          imagePullPolicy: "IfNotPresent",
          ports: [{ name: "http", containerPort: opts.workerPort, protocol: "TCP" }],
          env: envList,
          resources: {
            requests: {
              cpu: opts.request.resources?.cpuRequest ?? "250m",
              memory: opts.request.resources?.memoryRequest ?? "512Mi",
            },
            limits: {
              cpu: opts.request.resources?.cpuLimit ?? "2",
              memory: opts.request.resources?.memoryLimit ?? "2Gi",
            },
          },
          readinessProbe: {
            httpGet: { path: "/readyz", port: "http" },
            initialDelaySeconds: 1,
            periodSeconds: 2,
            failureThreshold: 30,
          },
          livenessProbe: {
            httpGet: { path: "/healthz", port: "http" },
            initialDelaySeconds: 5,
            periodSeconds: 10,
            failureThreshold: 3,
          },
          volumeMounts: [
            { name: "workspace", mountPath: "/workspace" },
            { name: "agent-runtime", mountPath: "/tmp/omo-agent" },
          ],
        },
      ],
      volumes: [
        { name: "workspace", emptyDir: { sizeLimit: "2Gi" } },
        { name: "agent-runtime", emptyDir: { sizeLimit: "512Mi" } },
      ],
    },
  }
}
