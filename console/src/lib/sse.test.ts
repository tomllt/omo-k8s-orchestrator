import { describe, expect, test } from "bun:test"
import { setAuthState } from "./auth-core"
import type { TaskEvent } from "./contract"
import { parseSseChunk, TaskEventStream } from "./sse"

describe("TaskEventStream SSE client (Task 36)", () => {
  test("parses frames, sends Last-Event-ID, and deduplicates cursors", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "tok_sse_1", expiresAt: null, user: { id: "u1", email: "u1@example.com" } },
    })

    const seenHeaders: Headers[] = []
    const ev1: TaskEvent = {
      v: 1,
      taskId: "tsk_1",
      attemptId: null, cursor: 1,
      type: "task_queued",
      at: "2026-12-06T00:00:00Z",
      payload: {},
    }
    const ev2: TaskEvent = {
      v: 1,
      taskId: "tsk_1",
      attemptId: null, cursor: 2,
      type: "task_started",
      at: "2026-12-06T00:00:05Z",
      payload: {},
    }

    const body = [
      `id: 1\ndata: ${JSON.stringify(ev1)}\n\n`,
      `id: 1\ndata: ${JSON.stringify(ev1)}\n\n`, // duplicate
      `id: 2\ndata: ${JSON.stringify(ev2)}\n\n`,
    ].join("")

    const received: TaskEvent[] = []
    const stream = new TaskEventStream(
      {
        taskId: "tsk_1",
        initialCursor: 0,
        fetchImpl: (async (_url: RequestInfo | URL, init?: RequestInit) => {
          seenHeaders.push(new Headers(init?.headers))
          return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } })
        }) as unknown as typeof fetch,
      },
      { onEvent: (e) => received.push(e) },
    )

    await stream.connect()
    await stream.done
    expect(received.map((e) => e.cursor)).toEqual([1, 2])
    expect(stream.cursor).toBe(2)
    expect(seenHeaders[0]?.get("Authorization")).toBe("Bearer tok_sse_1")

    // Reconnect sends Last-Event-ID: 2
    await stream.connect()
    await stream.done
    expect(seenHeaders[1]?.get("Last-Event-ID")).toBe("2")
  })

  test("reports a clear error once and gives up when the 200 response has no body", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "tok_nobody", expiresAt: null, user: { id: "u1", email: "u1@example.com" } },
    })
    const errors: string[] = []
    let attempts = 0
    const stream = new TaskEventStream(
      {
        taskId: "tsk_nobody",
        retryBaseMs: 1,
        maxRetries: 1,
        fetchImpl: (async () => {
          attempts += 1
          return new Response(null, { status: 200 })
        }) as unknown as typeof fetch,
      },
      {
        onEvent: () => {},
        onError: (err) => errors.push(err.message),
      },
    )
    await stream.connect()
    await stream.done
    expect(attempts).toBe(1)
    expect(errors).toEqual(["SSE stream response has no body"])
  })

  test("parseSseChunk ignores comment keepalives", () => {
    const frames = parseSseChunk(": keepalive\n\nid: 5\ndata: {\"cursor\":5}\n\n")
    expect(frames).toHaveLength(1)
    expect(frames[0]?.id).toBe("5")
  })
})
