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

  close(): void {
    this.closed = true
    this.controller?.abort()
    this.callbacks.onStateChange?.("closed")
  }

  async connect(overrideToken?: string): Promise<void> {
    this.closed = false
    let token = overrideToken ?? getAuthState().session?.accessToken ?? null

    while (!this.closed) {
      this.callbacks.onStateChange?.(this.attempt === 0 ? "connecting" : "reconnecting")
      const url = buildStreamUrl(this.opts.taskId, this.opts.baseUrl)
      const headers = new Headers({ Accept: "text/event-stream" })
      if (token) {
        headers.set("Authorization", `Bearer ${token}`)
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
              token = refreshed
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

        this.callbacks.onStateChange?.("open")
        this.attempt = 0

        const text = await res.text()
        const frames = parseSseChunk(text)
        for (const frame of frames) {
          this.handleFrame(frame)
        }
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
