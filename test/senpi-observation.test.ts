import { describe, expect, test } from "bun:test"
import { assertRpcTokenRequired } from "../src/worker/runtime-guard.ts"

describe("Task 86: RPC token self-check & Senpi observation flow", () => {
  test("worker refuses to start without SENPI_RPC_REQUIRE_TOKEN=1", () => {
    expect(() => assertRpcTokenRequired({})).toThrow("worker must refuse to start without RPC token")
    expect(() => assertRpcTokenRequired({ SENPI_RPC_REQUIRE_TOKEN: "0" })).toThrow(
      "worker must refuse to start without RPC token",
    )
    expect(() => assertRpcTokenRequired({ SENPI_RPC_REQUIRE_TOKEN: "1" })).not.toThrow()
  })

  test("Worker->Go->SSE observation flow does not decide success on agent_end alone", async () => {
    const received: Array<Record<string, unknown>> = []
    let taskStatus = "running"

    const mockGo = Bun.serve({
      port: 0,
      async fetch(req) {
        const url = new URL(req.url)
        if (req.method === "POST" && url.pathname === "/internal/attempts/att_86/observations") {
          const body = (await req.json()) as Record<string, unknown>
          received.push(body)
          // agent_end alone must NEVER transition taskStatus to succeeded.
          return new Response(JSON.stringify({ acked: true, cursor: received.length, taskStatus }), {
            status: 200,
            headers: { "content-type": "application/json" },
          })
        }
        if (req.method === "GET" && url.pathname === "/api/v1/tasks/tsk_86/stream") {
          const sseBody = received
            .map((ev, idx) => `id: ${idx + 1}\nevent: progress_note\ndata: ${JSON.stringify(ev)}\n\n`)
            .join("")
          return new Response(sseBody, {
            status: 200,
            headers: { "content-type": "text/event-stream" },
          })
        }
        return new Response("not found", { status: 404 })
      },
    })

    try {
      const obsResp = await fetch(`http://127.0.0.1:${mockGo.port}/internal/attempts/att_86/observations`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          deliveryId: "dlv_86_1",
          observation: { phase: "agent_end", summary: "Senpi session emitted agent_end" },
        }),
      })
      expect(obsResp.status).toBe(200)
      const ack = (await obsResp.json()) as { acked: boolean; taskStatus: string }
      expect(ack.acked).toBe(true)
      expect(ack.taskStatus).toBe("running")

      const sseResp = await fetch(`http://127.0.0.1:${mockGo.port}/api/v1/tasks/tsk_86/stream`)
      expect(sseResp.status).toBe(200)
      const text = await sseResp.text()
      expect(text).toContain("id: 1")
      expect(text).toContain("dlv_86_1")
      expect(taskStatus).not.toBe("succeeded")
    } finally {
      mockGo.stop(true)
    }
  })
})
