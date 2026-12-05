import { KubernetesRestClient, loadK8sConfigFromEnv } from "./k8s-client.ts"
import { TaskOrchestratorManager } from "./manager.ts"
import { OrchestratorHttpServer } from "./server.ts"

const k8sConfig = loadK8sConfigFromEnv()
const k8s = new KubernetesRestClient(k8sConfig)

const manager = new TaskOrchestratorManager({
  k8s,
  workerImage: process.env.WORKER_IMAGE ?? "omo-senpi-worker:latest",
  workerPort: Number(process.env.WORKER_PORT ?? "8080"),
  workerApiToken: process.env.WORKER_API_TOKEN || undefined,
  defaultExecutionTimeoutSec: Number(process.env.DEFAULT_EXECUTION_TIMEOUT_SEC ?? "300"),
  defaultIdleTimeoutSec: Number(process.env.DEFAULT_IDLE_TIMEOUT_SEC ?? "30"),
  podReadyTimeoutMs: Number(process.env.POD_READY_TIMEOUT_MS ?? "60000"),
  reaperIntervalMs: Number(process.env.REAPER_INTERVAL_MS ?? "2000"),
})

const server = new OrchestratorHttpServer({
  manager,
  port: Number(process.env.PORT ?? "8090"),
  hostname: process.env.HOST ?? "0.0.0.0",
  apiToken: process.env.ORCHESTRATOR_API_TOKEN || undefined,
})

server.start()
console.log(
  `[omo-orchestrator] listening on ${server.url} (k8s=${k8sConfig.apiServer}, namespace=${k8sConfig.namespace})`,
)

async function shutdown(signal: string): Promise<void> {
  console.log(`[omo-orchestrator] shutting down (${signal})`)
  await server.stop()
  process.exit(0)
}

process.on("SIGTERM", () => void shutdown("SIGTERM"))
process.on("SIGINT", () => void shutdown("SIGINT"))
