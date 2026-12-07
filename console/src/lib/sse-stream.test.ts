import { afterEach, describe, expect, test } from "bun:test"
import type { TaskEvent } from "./contract"
import { TaskEventStream } from "./sse"

/**
 * Live SSE server whose response is deliberately never ended: the test pushes
 * frame text through `push()` and the HTTP response stays open for the whole
 * test. A client that buffers until the stream ends never sees a frame here.
 */
interface OpenSseServer {
  baseUrl: string
  push: (chunk: string) => void
}

/** Records every event and resolves once `count` have arrived. */
interface EventSink {
  received: TaskEvent[]
  onEvent: (event: TaskEvent) => void
  all: Promise<TaskEvent[]>
}

const encoder = new TextEncoder()
const servers: ReturnType<typeof Bun.serve>[] = []
const streams: TaskEventStream[] = []

afterEach(() => {
  for (const stream of streams.splice(0)) {
    stream.close()
  }
  for (const server of servers.splice(0)) {
    server.stop(true)
  }
})

function startOpenStream(chunks: string[] = []): OpenSseServer {
  let controller: ReadableStreamDefaultController<Uint8Array> | undefined
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      controller = c
      for (const chunk of chunks) {
        c.enqueue(encoder.encode(chunk))
      }
    },
  })
  const server = Bun.serve({
    port: 0,
    hostname: "127.0.0.1",
    fetch() {
      return new Response(stream, {
        status: 200,
        headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
      })
    },
  })
  servers.push(server)
  return {
    baseUrl: `http://127.0.0.1:${server.port}`,
    push: (chunk) => controller?.enqueue(encoder.encode(chunk)),
  }
}

/** Rejects with a clear error instead of hanging when `promise` never settles. */
function within<T>(promise: Promise<T>, ms: number): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(`timed out after ${ms}ms waiting for promise`)), ms)
  })
  return Promise.race([promise, timeout]).finally(() => clearTimeout(timer))
}

function progressNote(cursor: number, note: string): TaskEvent {
  return {
    v: 1,
    taskId: "tsk_live",
    attemptId: null,
    cursor,
    type: "progress_note",
    at: "2026-12-07T00:00:00Z",
    payload: { note },
  }
}

function frame(event: TaskEvent): string {
  return `id: ${event.cursor}\nevent: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`
}

function sink(count: number): EventSink {
  const received: TaskEvent[] = []
  let resolve: (events: TaskEvent[]) => void = () => {}
  const all = new Promise<TaskEvent[]>((r) => {
    resolve = r
  })
  return {
    received,
    all,
    onEvent: (event) => {
      received.push(event)
      if (received.length === count) {
        resolve(received)
      }
    },
  }
}

/** `fetchImpl` that reports each response body chunk the client pulls off the network. */
function tappedFetch(onChunkRead: (index: number) => void): typeof fetch {
  return (async (input: RequestInfo | URL, init?: RequestInit) => {
    const res = await fetch(input, init)
    if (res.body === null) {
      throw new Error("test server returned no body")
    }
    let index = 0
    const body = res.body.pipeThrough(
      new TransformStream<Uint8Array, Uint8Array>({
        transform(chunk, controller) {
          controller.enqueue(chunk)
          index += 1
          onChunkRead(index)
        },
      }),
    )
    return new Response(body, { status: res.status, statusText: res.statusText, headers: res.headers })
  }) as unknown as typeof fetch
}

/** Builds a stream against `server`; `isDone()` is true once `stream.done` has settled. */
function liveStream(server: OpenSseServer, callbacks: { onEvent: (event: TaskEvent) => void }, fetchImpl?: typeof fetch) {
  const stream = new TaskEventStream(
    { taskId: "tsk_live", baseUrl: server.baseUrl, fetchImpl },
    callbacks,
  )
  streams.push(stream)
  // `done` is a fresh promise per connect(); watch whichever one is current.
  let watched: Promise<void> | undefined
  let settled = false
  const isDone = () => {
    const done = stream.done
    if (done !== watched) {
      watched = done
      settled = false
      void done.then(() => {
        settled = true
      })
    }
    return settled
  }
  return { stream, isDone }
}

describe("TaskEventStream against a stream that is never ended (H4)", () => {
  test("renders frames while the stream is still open", async () => {
    const server = startOpenStream([frame(progressNote(1, "first"))])
    const events = sink(1)
    const { stream, isDone } = liveStream(server, { onEvent: events.onEvent })

    // connect() resolves once the stream is open, long before it ends.
    await within(stream.connect(), 2000)
    expect(isDone()).toBe(false)

    const received = await within(events.all, 2000)
    expect(received).toHaveLength(1)
    expect(received[0]?.cursor).toBe(1)
    expect(received[0]?.payload).toEqual({ note: "first" })
    // The response is still open: nothing has ended the stream.
    expect(isDone()).toBe(false)

    stream.close()
    await within(stream.done, 2000)
    expect(isDone()).toBe(true)
  })

  test("assembles a frame split across two writes while the stream is open", async () => {
    const server = startOpenStream(['id: 1\nevent: progress_note\ndata: {"a":'])
    const events = sink(1)
    let chunkReads = 0
    const { stream, isDone } = liveStream(server, { onEvent: events.onEvent }, tappedFetch((index) => {
      chunkReads = index
      // The client has pulled the first half off the socket; only now is the
      // second half written, so the frame is split across two reads.
      if (index === 1) {
        server.push('1}\n\n')
      }
    }))

    await within(stream.connect(), 2000)
    const received = await within(events.all, 2000)
    expect(chunkReads).toBeGreaterThanOrEqual(2)
    expect(received as unknown[]).toEqual([{ a: 1 }])
    expect(stream.cursor).toBe(0)
    expect(isDone()).toBe(false)

    stream.close()
    await within(stream.done, 2000)
  })

  test("delivers two frames written in one chunk while the stream is open", async () => {
    const server = startOpenStream([frame(progressNote(1, "first")) + frame(progressNote(2, "second"))])
    const events = sink(2)
    const { stream, isDone } = liveStream(server, { onEvent: events.onEvent })

    await within(stream.connect(), 2000)
    const received = await within(events.all, 2000)
    expect(received.map((e) => e.cursor)).toEqual([1, 2])
    expect(received.map((e) => e.payload)).toEqual([{ note: "first" }, { note: "second" }])
    expect(stream.cursor).toBe(2)
    expect(isDone()).toBe(false)

    stream.close()
    await within(stream.done, 2000)
  })
})
