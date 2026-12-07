import { describe, expect, test } from "bun:test"
import { setAuthState } from "./auth-core"
import type { TaskEvent } from "./contract"
import { TaskEventStream } from "./sse"

describe("TaskEventStream weak network & gap recovery (Task 131)", () => {
  test("retries transient failures, flags source_gap and triggers retention_reset resync", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "tok_gap", expiresAt: null, user: { id: "u1", email: "u1@example.com" } },
    })

    let attempts = 0
    const gapEv: TaskEvent = {
      v: 1,
      taskId: "tsk_gap",
      attemptId: null, cursor: 10,
      type: "source_gap",
      at: "2026-12-06T00:01:00Z",
      payload: { missingFrom: 4, missingTo: 9 },
    }
    const resetEv: TaskEvent = {
      v: 1,
      taskId: "tsk_gap",
      attemptId: null, cursor: 11,
      type: "retention_reset",
      at: "2026-12-06T00:01:05Z",
      payload: { prunedThrough: 10 },
    }

    let gapSeen = false
    let resetSeen = false
    const received: TaskEvent[] = []

    const stream = new TaskEventStream(
      {
        taskId: "tsk_gap",
        retryBaseMs: 5,
        maxRetries: 2,
        fetchImpl: (async () => {
          attempts += 1
          if (attempts === 1) {
            throw new Error("network reset")
          }
          const body = `id: 10\ndata: ${JSON.stringify(gapEv)}\n\nid: 11\ndata: ${JSON.stringify(resetEv)}\n\n`
          return new Response(body, { status: 200 })
        }) as unknown as typeof fetch,
      },
      {
        onEvent: (e) => received.push(e),
        onSourceGap: () => {
          gapSeen = true
        },
        onRetentionReset: () => {
          resetSeen = true
        },
      },
    )

    await stream.connect()
    await stream.done
    expect(attempts).toBe(2)
    expect(gapSeen).toBe(true)
    expect(resetSeen).toBe(true)
    expect(stream.hasSourceGap).toBe(true)
    expect(stream.needsFullResync).toBe(true)
    expect(received.map((e) => e.cursor)).toEqual([10])
  })
})
