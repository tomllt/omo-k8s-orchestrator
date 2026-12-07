import { afterAll, beforeAll, describe, expect, test } from "bun:test"
import { mkdtempSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { parseSseStream } from "../src/shared/sse.ts"
import type { StreamEvent } from "../src/shared/types.ts"
import { WorkerGatewayServer } from "../src/worker/gateway.ts"
import {
  normalizeSenpiPushRecord,
  resolveSenpiPackageDir,
  SenpiDaemonBridge,
} from "../src/worker/senpi-rpc-client.ts"

const API_TOKEN = "test-worker-secret"

describe("WorkerGatewayServer with real @code-yeongyu/senpi daemon", () => {
  let tmpDir: string
  let bridge: SenpiDaemonBridge
  let gateway: WorkerGatewayServer

  beforeAll(async () => {
    tmpDir = mkdtempSync(join(tmpdir(), "omo-worker-e2e."))
    const senpiPackageDir = resolveSenpiPackageDir()
    bridge = new SenpiDaemonBridge({
      agentDir: join(tmpDir, "agent"),
      socketPath: join(tmpDir, "agent", "rpc", "rpc.sock"),
      senpiPackageDir,
      idleExitMs: 30_000,
    })
    await bridge.ensureAndConnect()

    gateway = new WorkerGatewayServer({
      bridge,
      defaultCwd: join(tmpDir, "ws"),
      port: 0,
      hostname: "127.0.0.1",
      apiToken: API_TOKEN,
    })
    gateway.start()
  }, 240_000)

  afterAll(async () => {
    await gateway?.stop()
    await bridge?.stop()
    if (tmpDir) rmSync(tmpDir, { recursive: true, force: true })
  }, 60_000)

  test("exposes /healthz and /readyz and enforces Bearer auth on /v1/*", async () => {
    const health = await fetch(`${gateway.url}/healthz`)
    expect(health.status).toBe(200)
    expect((await health.json()).ok).toBe(true)

    const ready = await fetch(`${gateway.url}/readyz`)
    expect(ready.status).toBe(200)
    const readyBody = (await ready.json()) as { ready: boolean; daemonPid: number }
    expect(readyBody.ready).toBe(true)
    expect(readyBody.daemonPid).toBeGreaterThan(0)

    const unauth = await fetch(`${gateway.url}/v1/tasks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mode: "bash", command: "echo nope" }),
    })
    expect(unauth.status).toBe(401)
  })

  test("executes real bash command via senpi daemon and streams SSE + NDJSON events", async () => {
    const submit = await fetch(`${gateway.url}/v1/tasks`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${API_TOKEN}`,
      },
      body: JSON.stringify({
        taskId: "worker-bash-1",
        mode: "bash",
        command: "echo STEP_1 && sleep 0.1 && echo STEP_2",
      }),
    })
    expect(submit.status).toBe(202)
    const submitted = (await submit.json()) as { taskId: string; sessionId: string }
    expect(submitted.taskId).toBe("worker-bash-1")
    expect(submitted.sessionId).toBeTruthy()

    const streamRes = await fetch(`${gateway.url}/v1/tasks/${submitted.taskId}/stream`, {
      headers: { Authorization: `Bearer ${API_TOKEN}` },
    })
    expect(streamRes.status).toBe(200)
    expect(streamRes.headers.get("content-type")).toContain("text/event-stream")

    const events: StreamEvent[] = []
    for await (const ev of parseSseStream(streamRes.body!)) {
      events.push(ev)
    }

    const types = events.map((e) => e.type)
    expect(types).toContain("bash_start")
    expect(types).toContain("bash_end")
    expect(types[types.length - 1]).toBe("result")

    const resultRes = await fetch(`${gateway.url}/v1/tasks/${submitted.taskId}`, {
      headers: { Authorization: `Bearer ${API_TOKEN}` },
    })
    expect(resultRes.status).toBe(200)
    const finalTask = (await resultRes.json()) as { phase: string; exitCode: number; output: string }
    expect(finalTask.phase).toBe("completed")
    expect(finalTask.exitCode).toBe(0)
    expect(finalTask.output).toContain("STEP_1")
    expect(finalTask.output).toContain("STEP_2")

    // Replay in NDJSON format
    const ndjsonRes = await fetch(`${gateway.url}/v1/tasks/${submitted.taskId}/stream?format=ndjson`, {
      headers: { Authorization: `Bearer ${API_TOKEN}` },
    })
    const lines = (await ndjsonRes.text()).trim().split("\n").map((l) => JSON.parse(l) as StreamEvent)
    expect(lines.length).toBe(events.length)
  }, 60_000)

  test("normalizes thinking and tool execution events from senpi push records", () => {
    expect(
      normalizeSenpiPushRecord({
        type: "message_update",
        sessionId: "s1",
        assistantMessageEvent: { type: "thinking_delta", delta: "Analyzing logs..." },
      }),
    ).toEqual({ type: "thinking", sessionId: "s1", data: { delta: "Analyzing logs..." } })

    expect(
      normalizeSenpiPushRecord({
        type: "tool_execution_start",
        sessionId: "s1",
        toolCallId: "tc-1",
        toolName: "read_file",
        args: { path: "README.md" },
      }),
    ).toEqual({
      type: "tool_start",
      sessionId: "s1",
      data: { toolCallId: "tc-1", toolName: "read_file", args: { path: "README.md" } },
    })

    expect(
      normalizeSenpiPushRecord({
        type: "message_update",
        sessionId: "s1",
        assistantMessageEvent: { type: "text_delta", delta: "Final answer" },
      }),
    ).toEqual({ type: "text", sessionId: "s1", data: { delta: "Final answer" } })
  })
})
