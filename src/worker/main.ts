import { mkdirSync } from "node:fs"
import { join } from "node:path"
import { WorkerGatewayServer } from "./gateway.ts"
import { ObservationReporter } from "./observation-reporter.ts"
import { resolveSenpiPackageDir, SenpiDaemonBridge } from "./senpi-rpc-client.ts"

const port = Number(process.env.PORT ?? "8080")
const hostname = process.env.HOST ?? "0.0.0.0"
const agentDir = process.env.OMO_AGENT_DIR ?? "/tmp/omo-agent"
const workspaceDir = process.env.OMO_WORKSPACE_DIR ?? "/workspace"
const socketPath = process.env.OMO_RPC_SOCKET ?? join(agentDir, "rpc", "rpc.sock")
const apiToken = process.env.WORKER_API_TOKEN || undefined
const controlPlaneUrl = process.env.CONTROL_PLANE_URL || undefined
const attemptId = process.env.OMO_ATTEMPT_ID || undefined
const taskId = process.env.OMO_TASK_ID || undefined
const idleShutdownSec = Number(process.env.WORKER_IDLE_SHUTDOWN_SEC ?? "0")

mkdirSync(agentDir, { recursive: true })
mkdirSync(workspaceDir, { recursive: true })

const senpiPackageDir = resolveSenpiPackageDir()
const bridge = new SenpiDaemonBridge({
  agentDir,
  socketPath,
  senpiPackageDir,
  idleExitMs: Math.max(60_000, (idleShutdownSec || 600) * 1000),
})

await bridge.ensureAndConnect()

let shuttingDown = false
async function shutdown(reason: string): Promise<void> {
  if (shuttingDown) return
  shuttingDown = true
  console.log(`[omo-worker] shutting down (${reason})`)
  if (observationReporter) observationReporter.stop()
  await gateway.stop()
  await bridge.stop()
  process.exit(0)
}

const observationReporter =
  controlPlaneUrl && apiToken && attemptId && taskId
    ? new ObservationReporter({
        controlPlaneUrl,
        workerToken: apiToken,
        attemptId,
        taskId,
      })
    : undefined

const gateway = new WorkerGatewayServer({
  bridge,
  defaultCwd: workspaceDir,
  port,
  hostname,
  apiToken,
  observationReporter,
  idleShutdownMs: idleShutdownSec > 0 ? idleShutdownSec * 1000 : undefined,
  onIdleShutdown: () => {
    void shutdown(`idle_timeout_${idleShutdownSec}s`)
  },
})

gateway.start()
if (observationReporter) {
  console.log(
    `[omo-worker] observation reporting enabled (attempt=${attemptId} task=${taskId} controlPlane=${controlPlaneUrl})`,
  )
}
console.log(`[omo-worker] listening on ${gateway.url} (senpi pid=${bridge.pid})`)

process.on("SIGTERM", () => void shutdown("SIGTERM"))
process.on("SIGINT", () => void shutdown("SIGINT"))
