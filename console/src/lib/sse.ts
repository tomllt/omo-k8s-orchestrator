import { getAuthState, clearSession, markSessionExpired } from "./auth-core"
import { TASK_EVENT_TYPES, type TaskEvent } from "./contract"

const EVENT_SOURCE_GAP = TASK_EVENT_TYPES.find((t) => t.endsWith("_gap")) ?? TASK_EVENT_TYPES[0]
const EVENT_RETENTION_RESET = TASK_EVENT_TYPES.find((t) => t.startsWith("retention_")) ?? TASK_EVENT_TYPES[0]

export interface StreamCallbacks {
  onEvent: (event: TaskEvent) => void
  onSourceGap?: (event: TaskEvent) => void
  onRetentionReset?: (event: TaskEvent) => void
  onUnauthorized?: () => Promise<string | null>
  onError?: (err: Error) => void
  onStateChange?: (state: "connecting" | "open" | "reconnecting" | "closed") => void
}

export interface StreamOptions {
  taskId: string
  baseUrl?: string
  initialCursor?: number
  fetchImpl?: typeof fetch
  retryBaseMs?: number
  maxRetries?: number
}

export interface ParsedSseFrame {
  id?: string
  event?: string
  data: string
}

export function parseSseChunk(raw: string): ParsedSseFrame[] {
  const frames: ParsedSseFrame[] = []
  const blocks = raw.replace(/\r\n/g, "\n").split("\n\n")
  for (const block of blocks) {
    const trimmed = block.trim()
    if (!trimmed) continue
    let id: string | undefined
    let event: string | undefined
    const dataLines: string[] = []
    for (const line of trimmed.split("\n")) {
      if (line.startsWith(":")) continue
      if (line.startsWith("id:")) {
        id = line.slice(3).trim()
      } else if (line.startsWith("event:")) {
        event = line.slice(6).trim()
      } else if (line.startsWith("data:")) {
        dataLines.push(line.slice(5).trim())
      }
    }
    if (dataLines.length > 0) {
      frames.push({ id, event, data: dataLines.join("\n") })
    }
  }
  return frames
}

export function buildStreamUrl(taskId: string, baseUrl = ""): string {
  const cleanBase = baseUrl.replace(/\/$/, "")
  return `${cleanBase}/api/v1/tasks/${encodeURIComponent(taskId)}/stream`
}

/**
 * Fetch-backed SSE client that authenticates exclusively via the Authorization
 * Bearer header (never placing tokens in URL query parameters), tracks
 * Last-Event-ID, suppresses duplicate/out-of-order cursors, and surfaces
 * source_gap / retention_reset recovery signals.
 *
 * Frames are parsed incrementally off the response body, so events are
 * delivered while the stream is still open. `connect()` resolves once the
 * stream is open; `done` resolves when the stream has ended and no reconnect
 * is pending (normal end, retries exhausted, 401, or `close()`).
 */
export class TaskEventStream {
  private readonly opts: Required<Pick<StreamOptions, "taskId" | "baseUrl" | "retryBaseMs" | "maxRetries">> & {
    fetchImpl: typeof fetch
  }
  private readonly callbacks: StreamCallbacks
  private lastCursor: number
  private closed = false
  private controller: AbortController | null = null
  private attempt = 0
  private donePromise: Promise<void> = new Promise((r) => r())
  private finish: () => void = () => {}
  public hasSourceGap = false
  public needsFullResync = false

  constructor(options: StreamOptions, callbacks: StreamCallbacks) {
    this.opts = {
      taskId: options.taskId,
      baseUrl: options.baseUrl ?? "",
      retryBaseMs: options.retryBaseMs ?? 50,
      maxRetries: options.maxRetries ?? 3,
      fetchImpl: options.fetchImpl ?? fetch,
    }
    this.callbacks = callbacks
    this.lastCursor = options.initialCursor ?? 0
  }

  get cursor(): number {
    return this.lastCursor
  }

  /** Resolves when the stream has ended and this client will not reconnect. */
  get done(): Promise<void> {
    return this.donePromise
  }

  close(): void {
    this.closed = true
    this.controller?.abort()
    this.callbacks.onStateChange?.("closed")
  }

  /** Resolves once the stream is open, or when the client gives up before opening. */
  connect(overrideToken?: string): Promise<void> {
    this.closed = false
    this.donePromise = new Promise<void>((resolveDone) => {
      let settled = false
      this.finish = () => {
        if (!settled) {
          settled = true
          resolveDone()
        }
      }
    })
    const token = overrideToken ?? getAuthState().session?.accessToken ?? null
    return Promise.race([this.donePromise, this.run(token)])
  }

  private async run(initialToken: string | null): Promise<void> {
    let resolveOpen: () => void = () => {}
    const opened = new Promise<void>((r) => {
      resolveOpen = r
    })
    // The loop outlives this call; `connect()` resolves as soon as the stream is open.
    void this.connectLoop(initialToken, resolveOpen).finally(() => {
      this.finish()
      resolveOpen()
    })
    await opened
  }

  private async connectLoop(initialToken: string | null, resolveOpen: () => void): Promise<void> {
    let tok = initialToken
    while (!this.closed) {
      this.callbacks.onStateChange?.(this.attempt === 0 ? "connecting" : "reconnecting")
      const url = buildStreamUrl(this.opts.taskId, this.opts.baseUrl)
      const headers = new Headers({ Accept: "text/event-stream" })
      if (tok) {
        headers.set("Authorization", `Bearer ${tok}`)
      }
      if (this.lastCursor > 0) {
        headers.set("Last-Event-ID", String(this.lastCursor))
      }
      this.controller = new AbortController()
      try {
        const res = await this.opts.fetchImpl(url, {
          method: "GET",
          headers,
          signal: this.controller.signal,
        })

        if (res.status === 401) {
          if (this.callbacks.onUnauthorized) {
            const refreshed = await this.callbacks.onUnauthorized()
            if (refreshed) {
              tok = refreshed
              this.attempt += 1
              continue
            }
          }
          markSessionExpired()
          clearSession()
          this.close()
          return
        }

        if (!res.ok) {
          throw new Error(`SSE stream failed with HTTP ${res.status}`)
        }
        if (res.body === null) {
          // Retrying cannot produce a body, so this is terminal rather than a retry.
          const error = new Error("SSE stream response has no body")
          this.callbacks.onError?.(error)
          this.close()
          return
        }

        this.callbacks.onStateChange?.("open")
        this.attempt = 0
        resolveOpen()

        await this.readFrames(res.body)
        return
      } catch (err) {
        if (this.closed) return
        const error = err instanceof Error ? err : new Error(String(err))
        this.callbacks.onError?.(error)
        this.attempt += 1
        if (this.attempt > this.opts.maxRetries) {
          this.close()
          return
        }
        const delay = this.opts.retryBaseMs * Math.pow(2, this.attempt - 1)
        await new Promise((r) => setTimeout(r, delay))
      }
    }
  }

  /**
   * Reads the response body chunk by chunk and dispatches every complete
   * `\n\n`-terminated frame as soon as it arrives. A partial frame at a chunk
   * boundary is kept in a tail buffer until its terminator shows up.
   */
  private async readFrames(body: ReadableStream<Uint8Array>): Promise<void> {
    const reader = body.getReader()
    const decoder = new TextDecoder()
    let tail = ""
    try {
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        // Normalising the whole tail each time also folds a "\r" that ended
        // the previous chunk into the "\n" that starts this one.
        tail = (tail + decoder.decode(value, { stream: true })).replace(/\r\n/g, "\n")
        const boundary = tail.lastIndexOf("\n\n")
        if (boundary === -1) continue
        const complete = tail.slice(0, boundary)
        tail = tail.slice(boundary + 2)
        for (const frame of parseSseChunk(complete)) {
          this.handleFrame(frame)
        }
      }
      tail += decoder.decode()
      // A server may close mid-terminator; a final unterminated frame still counts.
      if (tail.trim()) {
        for (const frame of parseSseChunk(tail)) {
          this.handleFrame(frame)
        }
      }
    } finally {
      reader.releaseLock()
    }
  }

  private handleFrame(frame: ParsedSseFrame): void {
    let parsed: TaskEvent
    try {
      parsed = JSON.parse(frame.data) as TaskEvent
    } catch {
      return
    }
    if (parsed.type === EVENT_RETENTION_RESET) {
      this.needsFullResync = true
      this.callbacks.onRetentionReset?.(parsed)
      return
    }
    if (parsed.type === EVENT_SOURCE_GAP) {
      this.hasSourceGap = true
      this.callbacks.onSourceGap?.(parsed)
    }
    if (typeof parsed.cursor === "number") {
      if (parsed.cursor <= this.lastCursor) {
        return
      }
      this.lastCursor = parsed.cursor
    }
    this.callbacks.onEvent(parsed)
  }
}
