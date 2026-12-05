import { mkdirSync } from "node:fs"
import { join } from "node:path"
import { WorkerGatewayServer } from "./gateway.ts"
import { resolveSenpiPackageDir, SenpiDaemonBridge } from "./senpi-rpc-client.ts"

const port = Number(process.env.PORT ?? "8080")
const hostname = process.env.HOST ?? "0.0.0.0"
const agentDir = process.env.OMO_AGENT_DIR ?? "/tmp/omo-agent"
const workspaceDir = process.env.OMO_WORKSPACE_DIR ?? "/workspace"
const socketPath = process.env.OMO_RPC_SOCKET ?? join(agentDir, "rpc", "rpc.sock")
const apiToken = process.env.WORKER_API_TOKEN || undefined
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
  await gateway.stop()
  await bridge.stop()
  process.exit(0)
}

const gateway = new WorkerGatewayServer({
  bridge,
  defaultCwd: workspaceDir,
  port,
  hostname,
  apiToken,
  idleShutdownMs: idleShutdownSec > 0 ? idleShutdownSec * 1000 : undefined,
  onIdleShutdown: () => {
    void shutdown(`idle_timeout_${idleShutdownSec}s`)
  },
})

gateway.start()
console.log(`[omo-worker] listening on ${gateway.url} (senpi pid=${bridge.pid})`)

process.on("SIGTERM", () => void shutdown("SIGTERM"))
process.on("SIGINT", () => void shutdown("SIGINT"))
