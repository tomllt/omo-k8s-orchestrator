/**
 * Worker-side observation reporter: delivers sanitized Senpi progress
 * observations to the Go control plane at
 * POST /internal/attempts/{attemptId}/observations (ObservationRequest).
 *
 * - Delivery is explicit: `enqueue()` only buffers; `flush()` drains the FIFO
 *   queue single-flight (one in-flight request, acked before the next is sent).
 * - The reporter is bound to one attempt/task identity; a stray event carrying
 *   a different attemptId is refused so it cannot post into another attempt's stream.
 * - Network errors and 5xx are retried with exponential backoff (bounded by
 *   maxAttempts) reusing the same deliveryId, which the control plane dedupes.
 * - 4xx is permanent: the observation is dropped and counted in `rejected`.
 */

export interface Observation {
  type: string
  phase?: string
  tool?: string
  durationMs?: number
  summary?: string
  redactedSummary?: string
  /** When set, must equal the reporter's bound attemptId or enqueue() throws. */
  attemptId?: string
}

export interface ObservationReporterOptions {
  controlPlaneUrl: string
  workerToken: string
  attemptId: string
  taskId: string
  fetchImpl?: typeof fetch
  /** Total delivery attempts per observation (default 5). */
  maxAttempts?: number
  /** Backoff before the 2nd attempt (default 100ms); doubles per attempt. */
  initialBackoffMs?: number
  /** Upper bound for a single backoff wait (default 5s). */
  maxBackoffMs?: number
}

interface PendingDelivery {
  deliveryId: string
  observation: Observation
}

const DEFAULT_MAX_ATTEMPTS = 5
const DEFAULT_INITIAL_BACKOFF_MS = 100
const DEFAULT_MAX_BACKOFF_MS = 5_000

// Maps the worker's StreamEventType dialect (tool_start, bash_end, thinking, ...)
// onto the frozen contract.EventTypes vocabulary (tool_started, tool_finished,
// tool_failed, progress_note, ...): the control plane's ValidateEvent rejects
// any other observation type with a 500, so this is the only accepted wire vocabulary.
const CONTRACT_EVENT_TYPES: Record<string, string> = {
  tool_start: "tool_started",
  tool_update: "progress_note",
  tool_end: "tool_finished",
  bash_start: "tool_started",
  bash_update: "progress_note",
  bash_end: "tool_finished",
}

/**
 * Translates a worker stream event type into the control plane's frozen
 * contract.EventType vocabulary. `error` maps to tool_failed when the
 * observation carries a tool, otherwise progress_note; every other worker
 * type (turn_*, thinking*, text, result, pod_status, heartbeat, unknown)
 * maps to progress_note.
 */
export function contractEventType(workerType: string, hasTool = false): string {
  if (workerType === "error") return hasTool ? "tool_failed" : "progress_note"
  return CONTRACT_EVENT_TYPES[workerType] ?? "progress_note"
}

export class ObservationReporter {
  private readonly controlPlaneUrl: string
  private readonly workerToken: string
  private readonly attemptId: string
  private readonly taskId: string
  private readonly fetchImpl: typeof fetch
  private readonly maxAttempts: number
  private readonly initialBackoffMs: number
  private readonly maxBackoffMs: number

  private readonly queue: PendingDelivery[] = []
  private rejectedCount = 0
  private seq = 0
  private draining: Promise<void> | null = null
  private stopped = false
  private readonly sleepers = new Map<ReturnType<typeof setTimeout>, () => void>()

  constructor(opts: ObservationReporterOptions) {
    this.controlPlaneUrl = opts.controlPlaneUrl.replace(/\/+$/, "")
    this.workerToken = opts.workerToken
    this.attemptId = opts.attemptId
    this.taskId = opts.taskId
    this.fetchImpl = opts.fetchImpl ?? fetch
    this.maxAttempts = opts.maxAttempts ?? DEFAULT_MAX_ATTEMPTS
    this.initialBackoffMs = opts.initialBackoffMs ?? DEFAULT_INITIAL_BACKOFF_MS
    this.maxBackoffMs = opts.maxBackoffMs ?? DEFAULT_MAX_BACKOFF_MS
  }

  /** Number of buffered, unacknowledged observations. */
  get pending(): number {
    return this.queue.length
  }

  /** Number of observations permanently rejected by the control plane (4xx). */
  get rejected(): number {
    return this.rejectedCount
  }

  /**
   * Buffers an observation and returns its stable, unique deliveryId.
   * Throws when the observation names a different attempt than the bound one.
   * Nothing is sent until flush() is called.
   */
  enqueue(obs: Observation): string {
    if (obs.attemptId !== undefined && obs.attemptId !== this.attemptId) {
      throw new Error(
        `observation attemptId "${obs.attemptId}" does not match reporter attemptId "${this.attemptId}"`,
      )
    }
    const deliveryId = `${this.attemptId}:${++this.seq}`
    this.queue.push({ deliveryId, observation: obs })
    return deliveryId
  }

  /**
   * Drains the queue in FIFO order, one request at a time. Resolves when the
   * queue is empty. Concurrent calls share the in-flight drain.
   */
  async flush(): Promise<void> {
    while (!this.stopped && (this.queue.length > 0 || this.draining)) {
      if (this.draining) {
        await this.draining
        continue
      }
      this.draining = this.drain().finally(() => {
        this.draining = null
      })
    }
  }

  /** Clears pending backoff timers; an in-flight drain stops after its current attempt. */
  stop(): void {
    this.stopped = true
    for (const [timer, resolve] of this.sleepers) {
      clearTimeout(timer)
      resolve()
    }
    this.sleepers.clear()
  }

  private async drain(): Promise<void> {
    while (this.queue.length > 0 && !this.stopped) {
      await this.deliver(this.queue[0]!)
    }
  }

  private async deliver(item: PendingDelivery): Promise<void> {
    for (let attempt = 1; attempt <= this.maxAttempts; attempt++) {
      if (this.stopped) return
      const outcome = await this.attemptOnce(item)
      if (outcome === "acked" || outcome === "rejected") {
        this.dequeue(item)
        if (outcome === "rejected") this.rejectedCount++
        return
      }
      if (attempt < this.maxAttempts) {
        await this.sleep(Math.min(this.initialBackoffMs * 2 ** (attempt - 1), this.maxBackoffMs))
      }
    }
    if (!this.stopped) {
      this.dequeue(item)
      console.warn(
        `[omo-worker] observation ${item.deliveryId} dropped after ${this.maxAttempts} attempts (control plane unavailable)`,
      )
    }
  }

  private async attemptOnce(item: PendingDelivery): Promise<"acked" | "rejected" | "retryable"> {
    try {
      const res = await this.fetchImpl(
        `${this.controlPlaneUrl}/internal/attempts/${encodeURIComponent(this.attemptId)}/observations`,
        {
          method: "POST",
          headers: {
            authorization: `Bearer ${this.workerToken}`,
            "content-type": "application/json",
          },
          body: JSON.stringify({ deliveryId: item.deliveryId, observation: this.toWireObservation(item.observation) }),
        },
      )
      if (res.status >= 200 && res.status < 300) return "acked"
      if (res.status >= 400 && res.status < 500) return "rejected"
      return "retryable"
    } catch {
      // Network error: retry with the same deliveryId.
      return "retryable"
    }
  }

  private toWireObservation(obs: Observation): Record<string, unknown> {
    const wire: Record<string, unknown> = {
      attemptId: this.attemptId,
      taskId: this.taskId,
      type: contractEventType(obs.type, obs.tool !== undefined),
    }
    if (obs.phase !== undefined) wire.phase = obs.phase
    if (obs.tool !== undefined) wire.tool = obs.tool
    if (obs.durationMs !== undefined) wire.durationMs = obs.durationMs
    if (obs.summary !== undefined) wire.summary = obs.summary
    if (obs.redactedSummary !== undefined) wire.redactedSummary = obs.redactedSummary
    return wire
  }

  private dequeue(item: PendingDelivery): void {
    const idx = this.queue.indexOf(item)
    if (idx >= 0) this.queue.splice(idx, 1)
  }

  private sleep(ms: number): Promise<void> {
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        this.sleepers.delete(timer)
        resolve()
      }, ms)
      this.sleepers.set(timer, resolve)
    })
  }
}
