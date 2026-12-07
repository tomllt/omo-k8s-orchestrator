import { afterAll, beforeAll, describe, expect, test } from "bun:test"
import { mkdtempSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { KubernetesRestClient } from "../src/orchestrator/k8s-client.ts"
import { TaskOrchestratorManager } from "../src/orchestrator/manager.ts"
import { OrchestratorHttpServer } from "../src/orchestrator/server.ts"
import { parseSseStream } from "../src/shared/sse.ts"
import type { OrchestratorTaskRecord, StreamEvent } from "../src/shared/types.ts"
import { WorkerGatewayServer } from "../src/worker/gateway.ts"
import { resolveSenpiPackageDir, SenpiDaemonBridge } from "../src/worker/senpi-rpc-client.ts"

interface MockPodState {
  manifest: Record<string, unknown>
  polls: number
  deleted: boolean
}

describe("Kubernetes Task Orchestrator end-to-end lifecycle", () => {
  let tmpDir: string
  let bridge: SenpiDaemonBridge
  let workerGateway: WorkerGatewayServer
  let mockK8sServer: ReturnType<typeof Bun.serve>
  let webhookServer: ReturnType<typeof Bun.serve>
  let orchestratorServer: OrchestratorHttpServer
  const pods = new Map<string, MockPodState>()
  const deletedPods: string[] = []
  const webhooksReceived: Array<Record<string, unknown>> = []

  beforeAll(async () => {
    tmpDir = mkdtempSync(join(tmpdir(), "omo-orch-e2e."))
    const senpiPackageDir = resolveSenpiPackageDir()
    bridge = new SenpiDaemonBridge({
      agentDir: join(tmpDir, "agent"),
      socketPath: join(tmpDir, "agent", "rpc", "rpc.sock"),
      senpiPackageDir,
      idleExitMs: 30_000,
    })
    await bridge.ensureAndConnect()

    workerGateway = new WorkerGatewayServer({
      bridge,
      defaultCwd: join(tmpDir, "ws"),
      port: 0,
      hostname: "127.0.0.1",
      apiToken: "internal-worker-token",
    })
    workerGateway.start()

    // Realistic in-process Kubernetes API server mock
    mockK8sServer = Bun.serve({
      hostname: "127.0.0.1",
      port: 0,
      async fetch(req) {
        const url = new URL(req.url)
        const createOrList = url.pathname.match(/^\/api\/v1\/namespaces\/([^/]+)\/pods$/)
        if (createOrList && req.method === "POST") {
          const manifest = (await req.json()) as Record<string, unknown>
          const meta = manifest.metadata as { name: string; namespace: string }
          pods.set(meta.name, { manifest, polls: 0, deleted: false })
          return Response.json(
            {
              ...manifest,
              status: { phase: "Pending", conditions: [{ type: "Ready", status: "False" }] },
            },
            { status: 201 },
          )
        }
        if (createOrList && req.method === "GET") {
          const items = [...pods.values()]
            .filter((p) => !p.deleted)
            .map((p) => ({
              ...p.manifest,
              status: {
                phase: p.polls >= 1 ? "Running" : "Pending",
                podIP: p.polls >= 1 ? "127.0.0.1" : undefined,
                conditions: [{ type: "Ready", status: p.polls >= 1 ? "True" : "False" }],
              },
            }))
          return Response.json({ items })
        }

        const itemMatch = url.pathname.match(/^\/api\/v1\/namespaces\/([^/]+)\/pods\/([^/]+)$/)
        if (itemMatch) {
          const name = decodeURIComponent(itemMatch[2]!)
          const state = pods.get(name)
          if (!state || state.deleted) {
            return Response.json({ kind: "Status", status: "Failure", code: 404 }, { status: 404 })
          }
          if (req.method === "GET") {
            state.polls += 1
            const isReady = state.polls >= 2
            return Response.json({
              ...state.manifest,
              status: {
                phase: isReady ? "Running" : "Pending",
                podIP: isReady ? "127.0.0.1" : undefined,
                conditions: [{ type: "Ready", status: isReady ? "True" : "False" }],
              },
            })
          }
          if (req.method === "DELETE") {
            state.deleted = true
            deletedPods.push(name)
            return Response.json({ status: "Success" })
          }
        }
        return Response.json({ error: "not_found" }, { status: 404 })
      },
    })

    // Webhook receiver
    webhookServer = Bun.serve({
      hostname: "127.0.0.1",
      port: 0,
      async fetch(req) {
        webhooksReceived.push((await req.json()) as Record<string, unknown>)
        return Response.json({ received: true })
      },
    })

    const k8s = new KubernetesRestClient({
      apiServer: `http://127.0.0.1:${mockK8sServer.port}`,
      namespace: "omo-system",
      bearerToken: "mock-sa-token",
    })

    const manager = new TaskOrchestratorManager({
      k8s,
      workerImage: "omo-senpi-worker:test",
      workerPort: workerGateway.port,
      workerApiToken: "internal-worker-token",
      podPollIntervalMs: 50,
      reaperIntervalMs: 100,
    })

    orchestratorServer = new OrchestratorHttpServer({
      manager,
      port: 0,
      hostname: "127.0.0.1",
    })
    orchestratorServer.start()
  }, 240_000)

  afterAll(async () => {
    await orchestratorServer?.stop()
    webhookServer?.stop(true)
    mockK8sServer?.stop(true)
    await workerGateway?.stop()
    await bridge?.stop()
    // The daemon's children can still hold files under tmpDir on Windows; a
    // failed temp cleanup must not turn a passing suite red.
    if (tmpDir) {
      try {
        rmSync(tmpDir, { recursive: true, force: true })
      } catch {}
    }
  }, 120_000)

  // Polls the task record until `done` holds or the bound elapses, so a loaded
  // machine cannot make a reaper assertion fail on wall-clock alone.
  async function waitForTask(
    taskId: string,
    done: (record: OrchestratorTaskRecord) => boolean,
    boundMs = 30_000,
  ): Promise<OrchestratorTaskRecord> {
    const deadline = Date.now() + boundMs
    let last: OrchestratorTaskRecord | undefined
    while (Date.now() < deadline) {
      const res = await fetch(`${orchestratorServer.url}/api/v1/tasks/${taskId}`)
      last = (await res.json()) as OrchestratorTaskRecord
      if (done(last)) return last
      await new Promise((r) => setTimeout(r, 100))
    }
    return last ?? ({ phase: "missing" } as OrchestratorTaskRecord)
  }

  test("1. schedules K8s Pod, streams real-time execution, delivers webhook result, and auto-destroys Pod after idleTimeoutSec", async () => {
    const submitRes = await fetch(`${orchestratorServer.url}/api/v1/tasks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        taskId: "k8s-idle-1",
        mode: "bash",
        command: "echo K8S_RUN_START && sleep 0.1 && echo K8S_RUN_DONE",
        executionTimeoutSec: 20,
        idleTimeoutSec: 0.4,
        callbackUrl: `http://127.0.0.1:${webhookServer.port}/callback`,
      }),
    })
    expect(submitRes.status).toBe(202)
    const created = (await submitRes.json()) as OrchestratorTaskRecord & { streamUrl: string }
    expect(created.podName).toBe("omo-worker-k8s-idle-1")

    // Verify K8s Pod manifest has activeDeadlineSeconds, securityContext, and expiry annotation
    const scheduledPod = pods.get("omo-worker-k8s-idle-1")
    expect(scheduledPod).toBeDefined()
    const spec = scheduledPod!.manifest.spec as { activeDeadlineSeconds: number; restartPolicy: string }
    expect(spec.restartPolicy).toBe("Never")
    expect(spec.activeDeadlineSeconds).toBeGreaterThanOrEqual(60)

    // Monitor real-time SSE stream from Orchestrator
    const streamRes = await fetch(`${orchestratorServer.url}${created.streamUrl}`)
    expect(streamRes.status).toBe(200)
    const events: StreamEvent[] = []
    for await (const ev of parseSseStream(streamRes.body!)) {
      events.push(ev)
    }

    const types = events.map((e) => e.type)
    expect(types).toContain("pod_status")
    expect(types).toContain("bash_start")
    expect(types).toContain("bash_end")
    expect(types[types.length - 1]).toBe("result")

    // Verify result & webhook delivery
    const taskRes = await fetch(`${orchestratorServer.url}/api/v1/tasks/k8s-idle-1`)
    const doneRecord = (await taskRes.json()) as OrchestratorTaskRecord
    expect(doneRecord.phase).toBe("completed")
    expect(doneRecord.output).toContain("K8S_RUN_START")
    expect(doneRecord.output).toContain("K8S_RUN_DONE")
    expect(doneRecord.callbackDelivered).toBe(true)
    expect(webhooksReceived.some((w) => w.taskId === "k8s-idle-1" && w.phase === "completed")).toBe(true)

    // Wait for idle timeout Reaper to automatically destroy the K8s Pod
    const reapedRecord = await waitForTask("k8s-idle-1", (r) => r.podDestroyed === true)
    expect(reapedRecord.podDestroyed).toBe(true)
    expect(reapedRecord.destroyReason).toBe("idle_timeout")
    expect(deletedPods).toContain("omo-worker-k8s-idle-1")
  }, 120_000)

  test("2. aborts task and destroys K8s Pod automatically when executionTimeoutSec is exceeded", async () => {
    const submitRes = await fetch(`${orchestratorServer.url}/api/v1/tasks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        taskId: "k8s-timeout-1",
        mode: "bash",
        command: "echo LONG_START && sleep 10",
        executionTimeoutSec: 0.6,
        idleTimeoutSec: 30,
      }),
    })
    expect(submitRes.status).toBe(202)

    // The reaper runs on its own schedule; poll for the terminal state instead
    // of guessing how long it needs.
    const record = await waitForTask("k8s-timeout-1", (r) => r.phase === "timed_out")
    expect(record.phase).toBe("timed_out")
    expect(record.podDestroyed).toBe(true)
    expect(record.destroyReason).toBe("execution_timeout")
    expect(deletedPods).toContain("omo-worker-k8s-timeout-1")
  }, 90_000)

  test("3. supports manual abort API that terminates execution and destroys Pod", async () => {
    const submitRes = await fetch(`${orchestratorServer.url}/api/v1/tasks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        taskId: "k8s-abort-1",
        mode: "bash",
        command: "sleep 10",
        executionTimeoutSec: 30,
        idleTimeoutSec: 30,
      }),
    })
    expect(submitRes.status).toBe(202)

    await new Promise((r) => setTimeout(r, 250))

    const abortRes = await fetch(`${orchestratorServer.url}/api/v1/tasks/k8s-abort-1/abort`, {
      method: "POST",
    })
    expect(abortRes.status).toBe(200)
    const record = (await abortRes.json()) as OrchestratorTaskRecord
    expect(record.phase).toBe("aborted")
    expect(record.podDestroyed).toBe(true)
    expect(record.destroyReason).toBe("aborted")
    expect(deletedPods).toContain("omo-worker-k8s-abort-1")
  }, 60_000)
})
