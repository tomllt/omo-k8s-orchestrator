import { describe, expect, test } from "bun:test"
import { contractEventType, ObservationReporter } from "../src/worker/observation-reporter.ts"

interface RecordedRequest {
  method: string
  path: string
  auth: string | null
  contentType: string | null
  body: Record<string, unknown>
}

/**
 * Event-driven mock control plane: tests wait on observed requests via
 * waitForRequests (a bounded waiter resolved by the server itself), never on
 * fixed sleeps.
 */
class MockControlPlane {
  requests: RecordedRequest[] = []
  handler: (rec: RecordedRequest) => Response | Promise<Response> = () =>
    Response.json({ acked: true, deduped: false })
  private waiters: Array<{ n: number; resolve: (r: RecordedRequest[]) => void; timer: ReturnType<typeof setTimeout> }> = []
  readonly server: ReturnType<typeof Bun.serve>

  constructor() {
    this.server = Bun.serve({
      hostname: "127.0.0.1",
      port: 0,
      fetch: async (req) => {
        const body = (await req.json()) as Record<string, unknown>
        const rec: RecordedRequest = {
          method: req.method,
          path: new URL(req.url).pathname,
          auth: req.headers.get("authorization"),
          contentType: req.headers.get("content-type"),
          body,
        }
        this.requests.push(rec)
        this.waiters = this.waiters.filter((w) => {
          if (this.requests.length >= w.n) {
            clearTimeout(w.timer)
            w.resolve(this.requests.slice(0, w.n))
            return false
          }
          return true
        })
        return await this.handler(rec)
      },
    })
  }

  get url(): string {
    return `http://127.0.0.1:${this.server.port}`
  }

  async waitForRequests(n: number, timeoutMs = 5_000): Promise<RecordedRequest[]> {
    if (this.requests.length >= n) return this.requests.slice(0, n)
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.waiters = this.waiters.filter((w) => w.timer !== timer)
        reject(new Error(`timeout waiting for ${n} requests; got ${this.requests.length}`))
      }, timeoutMs)
      this.waiters.push({ n, resolve, timer })
    })
  }

  stop(): void {
    this.server.stop(true)
  }
}

function makeReporter(mock: MockControlPlane, attemptId = "att_42", taskId = "tsk_42"): ObservationReporter {
  return new ObservationReporter({
    controlPlaneUrl: mock.url,
    workerToken: "wk-token-123",
    attemptId,
    taskId,
    initialBackoffMs: 1,
    maxBackoffMs: 5,
  })
}

describe("ObservationReporter", () => {
  test("contractEventType maps every worker StreamEventType into the frozen contract vocabulary", () => {
    const mapping: Record<string, string> = {
      tool_start: "tool_started",
      tool_update: "progress_note",
      tool_end: "tool_finished",
      bash_start: "tool_started",
      bash_update: "progress_note",
      bash_end: "tool_finished",
      turn_start: "progress_note",
      thinking_start: "progress_note",
      thinking: "progress_note",
      thinking_end: "progress_note",
      text: "progress_note",
      result: "progress_note",
      pod_status: "progress_note",
      heartbeat: "progress_note",
    }
    for (const [workerType, expected] of Object.entries(mapping)) {
      expect(contractEventType(workerType)).toBe(expected)
    }
    expect(contractEventType("error")).toBe("progress_note")
    expect(contractEventType("error", true)).toBe("tool_failed")
    // Unknown worker types still land on a vocabulary the control plane accepts.
    expect(contractEventType("something_new")).toBe("progress_note")
  })

  test("enqueue of tool_end produces a wire body whose observation.type is tool_finished", async () => {
    const mock = new MockControlPlane()
    try {
      const reporter = makeReporter(mock)
      reporter.enqueue({ type: "tool_end", tool: "bash", durationMs: 12, summary: "done" })
      reporter.enqueue({ type: "error", tool: "bash", phase: "failed", summary: "exit 1" })
      reporter.enqueue({ type: "error", phase: "failed", summary: "aborted" })
      await reporter.flush()

      const reqs = await mock.waitForRequests(3)
      expect(reqs[0]!.body.observation).toEqual({
        attemptId: "att_42",
        taskId: "tsk_42",
        type: "tool_finished",
        tool: "bash",
        durationMs: 12,
        summary: "done",
      })
      expect((reqs[1]!.body.observation as Record<string, unknown>).type).toBe("tool_failed")
      expect((reqs[2]!.body.observation as Record<string, unknown>).type).toBe("progress_note")
      reporter.stop()
    } finally {
      mock.stop()
    }
  })
  test("posts to /internal/attempts/{id}/observations with bearer auth, bound identity, and stable unique deliveryIds", async () => {
    const mock = new MockControlPlane()
    try {
      const reporter = makeReporter(mock, "att_42", "tsk_42")
      const d1 = reporter.enqueue({
        type: "tool_start",
        phase: "running",
        tool: "bash",
        durationMs: 42,
        summary: "running bash",
      })
      const d2 = reporter.enqueue({ type: "text", phase: "running", summary: "delta" })
      expect(d1).toBe("att_42:1")
      expect(d2).toBe("att_42:2")
      expect(d1).not.toBe(d2)

      await reporter.flush()

      const reqs = await mock.waitForRequests(2)
      expect(reqs.length).toBe(2)
      for (const rec of reqs) {
        expect(rec.method).toBe("POST")
        expect(rec.path).toBe("/internal/attempts/att_42/observations")
        expect(rec.auth).toBe("Bearer wk-token-123")
        expect(rec.contentType).toBe("application/json")
        const obs = rec.body.observation as Record<string, unknown>
        expect(obs.attemptId).toBe("att_42")
        expect(obs.taskId).toBe("tsk_42")
      }
      expect(reqs[0]!.body.deliveryId).toBe("att_42:1")
      expect((reqs[0]!.body.observation as Record<string, unknown>).type).toBe("tool_started")
      expect((reqs[0]!.body.observation as Record<string, unknown>).tool).toBe("bash")
      expect((reqs[0]!.body.observation as Record<string, unknown>).durationMs).toBe(42)
      expect(reqs[1]!.body.deliveryId).toBe("att_42:2")
      expect(reporter.pending).toBe(0)
      expect(reporter.rejected).toBe(0)
      await reporter.stop()
    } finally {
      mock.stop()
    }
  })

  test("retries a 500 with the same deliveryId and delivers the observation once the retry succeeds", async () => {
    const mock = new MockControlPlane()
    try {
      let calls = 0
      mock.handler = (rec) => {
        calls++
        if (calls === 1) return Response.json({ error: "boom" }, { status: 500 })
        expect(rec.body.deliveryId).toBe("att_42:1")
        return Response.json({ acked: true })
      }
      const reporter = makeReporter(mock)
      const id = reporter.enqueue({ type: "tool_update", phase: "running", summary: "partial" })
      expect(id).toBe("att_42:1")

      await reporter.flush()

      const reqs = await mock.waitForRequests(2)
      expect(reqs.length).toBe(2)
      expect(reqs[0]!.body.deliveryId).toBe("att_42:1")
      expect(reqs[1]!.body.deliveryId).toBe("att_42:1")
      expect(mock.requests.length).toBe(2)
      expect(reporter.pending).toBe(0)
      expect(reporter.rejected).toBe(0)
      await reporter.stop()
    } finally {
      mock.stop()
    }
  })

  test("does NOT retry a 400/403 and drops the observation as permanently rejected (counter visible)", async () => {
    const mock = new MockControlPlane()
    try {
      mock.handler = (rec) => {
        const first = mock.requests.length === 1
        return first ? Response.json({ error: "bad" }, { status: 400 }) : Response.json({ error: "no" }, { status: 403 })
      }
      const reporter = makeReporter(mock)
      reporter.enqueue({ type: "result", phase: "completed" })
      reporter.enqueue({ type: "error", phase: "failed" })

      await reporter.flush()

      expect(mock.requests.length).toBe(2)
      expect(reporter.pending).toBe(0)
      expect(reporter.rejected).toBe(2)
      await reporter.stop()
    } finally {
      mock.stop()
    }
  })

  test("keeps FIFO order and acks each observation before sending the next", async () => {
    const mock = new MockControlPlane()
    try {
      let releaseFirst!: () => void
      const firstGate = new Promise<void>((resolve) => {
        releaseFirst = resolve
      })
      mock.handler = () => {
        // First request is held until the test releases it: the reporter must
        // not send the second observation before the first is acked.
        if (mock.requests.length === 1) {
          return firstGate.then(() => Response.json({ acked: true }))
        }
        return Response.json({ acked: true })
      }
      const reporter = makeReporter(mock)
      reporter.enqueue({ type: "tool_start", summary: "first" })
      reporter.enqueue({ type: "tool_end", summary: "second" })

      const flushPromise = reporter.flush()
      const first = await mock.waitForRequests(1)
      expect(first[0]!.body.deliveryId).toBe("att_42:1")
      // Single-flight: the second observation cannot be in flight while the
      // first response is still gated.
      expect(mock.requests.length).toBe(1)

      releaseFirst()
      await flushPromise
      const reqs = await mock.waitForRequests(2)
      expect(reqs.map((r) => r.body.deliveryId)).toEqual(["att_42:1", "att_42:2"])
      expect(reporter.pending).toBe(0)
      await reporter.stop()
    } finally {
      mock.stop()
    }
  })

  test("never drains on its own: a burst of 3 observations is delivered only by an explicit flush()", async () => {
    const mock = new MockControlPlane()
    try {
      const reporter = makeReporter(mock)
      reporter.enqueue({ type: "thinking", summary: "a" })
      reporter.enqueue({ type: "text", summary: "b" })
      reporter.enqueue({ type: "bash_update", summary: "c" })

      expect(reporter.pending).toBe(3)
      expect(mock.requests.length).toBe(0)

      const flushPromise = reporter.flush()
      const reqs = await mock.waitForRequests(3)
      await flushPromise
      expect(reqs.map((r) => r.body.deliveryId)).toEqual(["att_42:1", "att_42:2", "att_42:3"])
      expect(reporter.pending).toBe(0)
      expect(mock.requests.length).toBe(3)
      await reporter.stop()
    } finally {
      mock.stop()
    }
  })

  test("refuses an observation whose attemptId differs from the bound identity", async () => {
    const mock = new MockControlPlane()
    try {
      const reporter = makeReporter(mock, "att_42", "tsk_42")
      expect(() => reporter.enqueue({ type: "text", attemptId: "att_other" })).toThrow()
      expect(reporter.pending).toBe(0)
      expect(mock.requests.length).toBe(0)
      await reporter.stop()
    } finally {
      mock.stop()
    }
  })
})
