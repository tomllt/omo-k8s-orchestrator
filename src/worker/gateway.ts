import { randomUUID } from "node:crypto"
import { mkdirSync } from "node:fs"
import { formatNdjsonEvent, formatSseEvent } from "../shared/sse.ts"
import type { StreamEvent, TaskMode, TaskPhase, TaskResultPayload, TaskSubmitRequest } from "../shared/types.ts"
import { DEFAULT_MIRROR_TYPES, normalizeSenpiPushRecord, type SenpiDaemonBridge } from "./senpi-rpc-client.ts"
import type { ObservationReporter } from "./observation-reporter.ts"

interface WorkerTaskState {
  taskId: string
  sessionId?: string
  mode: TaskMode
  phase: TaskPhase
  output: string
  thinking: string
  exitCode?: number
  error?: string
  startedAt: string
  finishedAt?: string
  durationMs?: number
  events: StreamEvent[]
  subscribers: Set<(event: StreamEvent | null) => void>
  seq: number
  abortTimer?: ReturnType<typeof setTimeout>
}

export interface WorkerGatewayOptions {
  bridge: SenpiDaemonBridge
  defaultCwd: string
  port?: number
  hostname?: string
  /** Optional auth bearer token required on /v1/* endpoints. */
  apiToken?: string
  /** Optional observation reporter receiving every emitted stream event. */
  observationReporter?: ObservationReporter
  /** Optional idle auto-shutdown callback when no tasks are running for N ms. */
  idleShutdownMs?: number
  onIdleShutdown?: () => void
}

export class WorkerGatewayServer {
  private readonly opts: WorkerGatewayOptions
  private readonly tasks = new Map<string, WorkerTaskState>()
  private readonly sessionToTask = new Map<string, string>()
  private server: ReturnType<typeof Bun.serve> | null = null
  private unsubPush: (() => void) | null = null
  private lastActivityMs = Date.now()
  private idleTimer: ReturnType<typeof setInterval> | null = null

  constructor(opts: WorkerGatewayOptions) {
    this.opts = opts
  }

  get url(): string {
    if (!this.server) throw new Error("WorkerGatewayServer is not started")
    return `http://${this.server.hostname}:${this.server.port}`
  }

  get port(): number {
    if (!this.server) throw new Error("WorkerGatewayServer is not started")
    return this.server.port
  }

  start(): void {
    this.unsubPush = this.opts.bridge.onPush((msg) => this.handleSenpiPush(msg))

    this.server = Bun.serve({
      hostname: this.opts.hostname ?? "0.0.0.0",
      port: this.opts.port ?? 8080,
      idleTimeout: 255,
      fetch: (req) => this.handleRequest(req),
    })

    if (this.opts.idleShutdownMs && this.opts.idleShutdownMs > 0) {
      this.idleTimer = setInterval(() => {
        const hasActive = [...this.tasks.values()].some((t) => t.phase === "running" || t.phase === "starting")
        if (!hasActive && Date.now() - this.lastActivityMs >= this.opts.idleShutdownMs!) {
          this.opts.onIdleShutdown?.()
        }
      }, Math.min(5_000, Math.max(250, Math.floor(this.opts.idleShutdownMs / 4))))
    }
  }

  async stop(): Promise<void> {
    if (this.idleTimer) {
      clearInterval(this.idleTimer)
      this.idleTimer = null
    }
    if (this.unsubPush) {
      this.unsubPush()
      this.unsubPush = null
    }
    for (const task of this.tasks.values()) {
      if (task.abortTimer) clearTimeout(task.abortTimer)
      for (const sub of task.subscribers) sub(null)
      task.subscribers.clear()
    }
    if (this.server) {
      this.server.stop(true)
      this.server = null
    }
  }

  private emit(task: WorkerTaskState, type: StreamEvent["type"], data: Record<string, unknown>): StreamEvent {
    this.lastActivityMs = Date.now()
    const event: StreamEvent = {
      seq: ++task.seq,
      timestamp: new Date().toISOString(),
      taskId: task.taskId,
      sessionId: task.sessionId,
      type,
      data,
    }
    task.events.push(event)
    for (const sub of task.subscribers) {
      sub(event)
    }
    if (this.opts.observationReporter) {
      this.opts.observationReporter.enqueue({
        type,
        phase: typeof data.phase === "string" ? data.phase : undefined,
        tool: typeof data.toolName === "string" ? data.toolName : undefined,
        durationMs: typeof data.durationMs === "number" ? data.durationMs : undefined,
        summary: typeof data.summary === "string" ? data.summary : undefined,
      })
      void this.opts.observationReporter.flush()
    }
    return event
  }

  private finishTask(task: WorkerTaskState, phase: TaskPhase, extra?: { error?: string; exitCode?: number }): void {
    if (task.finishedAt) return
    if (task.abortTimer) {
      clearTimeout(task.abortTimer)
      task.abortTimer = undefined
    }
    task.phase = phase
    task.finishedAt = new Date().toISOString()
    task.durationMs = Date.parse(task.finishedAt) - Date.parse(task.startedAt)
    if (extra?.error !== undefined) task.error = extra.error
    if (extra?.exitCode !== undefined) task.exitCode = extra.exitCode

    this.emit(task, phase === "completed" ? "result" : "error", {
      phase: task.phase,
      output: task.output,
      thinking: task.thinking || undefined,
      exitCode: task.exitCode,
      error: task.error,
      durationMs: task.durationMs,
    })

    for (const sub of task.subscribers) {
      sub(null)
    }
    task.subscribers.clear()

    if (task.sessionId) {
      const sid = task.sessionId
      this.sessionToTask.delete(sid)
      void this.opts.bridge.closeSession(sid)
    }
  }

  private handleSenpiPush(msg: Record<string, unknown>): void {
    const normalized = normalizeSenpiPushRecord(msg)
    if (!normalized || !normalized.sessionId) return
    const taskId = this.sessionToTask.get(normalized.sessionId)
    if (!taskId) return
    const task = this.tasks.get(taskId)
    if (!task || task.finishedAt) return

    if (normalized.type === "thinking" && typeof normalized.data.delta === "string") {
      task.thinking += normalized.data.delta
    }
    if (normalized.type === "text" && typeof normalized.data.delta === "string") {
      task.output += normalized.data.delta
    }
    if (normalized.type === "bash_update" && typeof normalized.data.chunk === "string") {
      task.output += normalized.data.chunk
    }
    if (normalized.type === "bash_end") {
      const exitCode = typeof normalized.data.exitCode === "number" ? normalized.data.exitCode : 0
      const out = typeof normalized.data.output === "string" ? normalized.data.output : ""
      if (!task.output && out) task.output = out
      task.exitCode = exitCode
      this.emit(task, "bash_end", normalized.data)
      this.finishTask(task, exitCode === 0 ? "completed" : "failed", {
        exitCode,
        error: exitCode === 0 ? undefined : `Command exited with code ${exitCode}`,
      })
      return
    }
    if (normalized.type === "result") {
      this.finishTask(task, "completed", { exitCode: 0 })
      return
    }
    if (normalized.type === "error") {
      this.finishTask(task, "aborted", { error: String(normalized.data.message ?? "aborted") })
      return
    }

    this.emit(task, normalized.type, normalized.data)
  }

  private checkAuth(req: Request): Response | null {
    if (!this.opts.apiToken) return null
    const auth = req.headers.get("authorization") ?? ""
    const relayed = req.headers.get("x-omo-worker-token") ?? ""
    if (auth !== `Bearer ${this.opts.apiToken}` && relayed !== this.opts.apiToken) {
      return Response.json({ error: "unauthorized" }, { status: 401 })
    }
    return null
  }

  private async handleRequest(req: Request): Promise<Response> {
    const url = new URL(req.url)
    const { pathname } = url

    if (pathname === "/healthz") {
      return Response.json({ ok: true, pid: this.opts.bridge.pid })
    }
    if (pathname === "/readyz") {
      const connected = this.opts.bridge.isConnected()
      return Response.json(
        {
          ready: connected,
          daemonPid: this.opts.bridge.pid,
          protocol: this.opts.bridge.protocol,
          activeTasks: [...this.tasks.values()].filter((t) => !t.finishedAt).length,
        },
        { status: connected ? 200 : 503 },
      )
    }

    const authErr = this.checkAuth(req)
    if (authErr) return authErr

    if (req.method === "POST" && pathname === "/v1/tasks") {
      return this.handleSubmitTask(req)
    }

    const streamMatch = pathname.match(/^\/v1\/tasks\/([^/]+)\/stream$/)
    if (req.method === "GET" && streamMatch) {
      return this.handleStreamTask(decodeURIComponent(streamMatch[1]!), url)
    }

    const abortMatch = pathname.match(/^\/v1\/tasks\/([^/]+)\/abort$/)
    if (req.method === "POST" && abortMatch) {
      return this.handleAbortTask(decodeURIComponent(abortMatch[1]!))
    }

    const getMatch = pathname.match(/^\/v1\/tasks\/([^/]+)$/)
    if (req.method === "GET" && getMatch) {
      const task = this.tasks.get(decodeURIComponent(getMatch[1]!))
      if (!task) return Response.json({ error: "task_not_found" }, { status: 404 })
      return Response.json(this.toResultPayload(task))
    }

    return Response.json({ error: "not_found" }, { status: 404 })
  }

  private async handleSubmitTask(req: Request): Promise<Response> {
    let body: TaskSubmitRequest
    try {
      body = (await req.json()) as TaskSubmitRequest
    } catch {
      return Response.json({ error: "invalid_json" }, { status: 400 })
    }

    const mode: TaskMode = body.mode ?? (body.command ? "bash" : "prompt")
    if (mode === "bash" && !body.command?.trim()) {
      return Response.json({ error: "command is required for bash mode" }, { status: 400 })
    }
    if (mode === "prompt" && !body.prompt?.trim()) {
      return Response.json({ error: "prompt is required for prompt mode" }, { status: 400 })
    }

    const taskId = body.taskId?.trim() || `task-${randomUUID().slice(0, 8)}`
    if (this.tasks.has(taskId)) {
      return Response.json({ error: "duplicate_task_id", taskId }, { status: 409 })
    }

    const cwd = body.cwd?.trim() || this.opts.defaultCwd
    mkdirSync(cwd, { recursive: true })

    const task: WorkerTaskState = {
      taskId,
      mode,
      phase: "starting",
      output: "",
      thinking: "",
      startedAt: new Date().toISOString(),
      events: [],
      subscribers: new Set(),
      seq: 0,
    }
    this.tasks.set(taskId, task)
    this.lastActivityMs = Date.now()

    try {
      const sessionId = await this.opts.bridge.openSession(cwd)
      task.sessionId = sessionId
      this.sessionToTask.set(sessionId, taskId)

      const mirror = body.mirror ?? [...DEFAULT_MIRROR_TYPES]
      await this.opts.bridge.subscribeSession(sessionId, mirror)
      task.phase = "running"

      const timeoutSec = body.executionTimeoutSec ?? 300
      if (timeoutSec > 0) {
        task.abortTimer = setTimeout(() => {
          void this.abortTaskInternal(task, "timed_out", `Execution exceeded ${timeoutSec}s timeout`)
        }, timeoutSec * 1000)
      }

      // Dispatch asynchronously so POST returns immediately and clients can attach to /stream
      void this.dispatchRpcExecution(task, body)

      return Response.json(
        {
          taskId,
          sessionId,
          phase: task.phase,
          streamUrl: `/v1/tasks/${encodeURIComponent(taskId)}/stream`,
          resultUrl: `/v1/tasks/${encodeURIComponent(taskId)}`,
        },
        { status: 202 },
      )
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err)
      this.finishTask(task, "failed", { error: msg, exitCode: 1 })
      return Response.json({ error: msg, taskId }, { status: 500 })
    }
  }

  private async dispatchRpcExecution(task: WorkerTaskState, body: TaskSubmitRequest): Promise<void> {
    if (!task.sessionId) return
    const timeoutMs = Math.max(10_000, (body.executionTimeoutSec ?? 300) * 1000 + 5_000)
    try {
      if (task.mode === "bash") {
        const res = await this.opts.bridge.rpc(
          { type: "bash", sessionId: task.sessionId, command: body.command },
          timeoutMs,
        )
        if (!task.finishedAt) {
          const data = (res.data ?? {}) as Record<string, unknown>
          const exitCode = typeof data.exitCode === "number" ? data.exitCode : res.success ? 0 : 1
          if (!task.output && typeof data.output === "string") {
            task.output = data.output
          }
          this.finishTask(task, res.success && exitCode === 0 ? "completed" : "failed", {
            exitCode,
            error: res.success && exitCode === 0 ? undefined : String(res.error ?? `exitCode=${exitCode}`),
          })
        }
      } else {
        const res = await this.opts.bridge.rpc(
          {
            type: "prompt",
            sessionId: task.sessionId,
            message: body.prompt,
            clientMessageId: task.taskId,
          },
          timeoutMs,
        )
        if (!res.success && !task.finishedAt) {
          this.finishTask(task, "failed", { error: String(res.error ?? "prompt RPC failed"), exitCode: 1 })
        }
      }
    } catch (err) {
      if (!task.finishedAt) {
        this.finishTask(task, "failed", {
          error: err instanceof Error ? err.message : String(err),
          exitCode: 1,
        })
      }
    }
  }

  private async abortTaskInternal(task: WorkerTaskState, targetPhase: TaskPhase, reason: string): Promise<void> {
    if (task.finishedAt) return
    if (task.sessionId && this.opts.bridge.isConnected()) {
      try {
        await this.opts.bridge.rpc({ type: "abort", sessionId: task.sessionId }, 3_000)
      } catch {}
    }
    this.finishTask(task, targetPhase, { error: reason, exitCode: 124 })
  }

  private async handleAbortTask(taskId: string): Promise<Response> {
    const task = this.tasks.get(taskId)
    if (!task) return Response.json({ error: "task_not_found" }, { status: 404 })
    await this.abortTaskInternal(task, "aborted", "Aborted by client request")
    return Response.json(this.toResultPayload(task))
  }

  private handleStreamTask(taskId: string, url: URL): Response {
    const task = this.tasks.get(taskId)
    if (!task) return Response.json({ error: "task_not_found" }, { status: 404 })

    const format = url.searchParams.get("format") === "ndjson" ? "ndjson" : "sse"
    const encoder = new TextEncoder()
    const encode = (ev: StreamEvent) => encoder.encode(format === "ndjson" ? formatNdjsonEvent(ev) : formatSseEvent(ev))

    let unsub: (() => void) | null = null
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        for (const past of task.events) {
          controller.enqueue(encode(past))
        }
        if (task.finishedAt) {
          controller.close()
          return
        }
        const listener = (ev: StreamEvent | null) => {
          try {
            if (ev === null) {
              controller.close()
            } else {
              controller.enqueue(encode(ev))
            }
          } catch {}
        }
        task.subscribers.add(listener)
        unsub = () => task.subscribers.delete(listener)
      },
      cancel() {
        unsub?.()
      },
    })

    return new Response(stream, {
      headers: {
        "Content-Type": format === "ndjson" ? "application/x-ndjson; charset=utf-8" : "text/event-stream; charset=utf-8",
        "Cache-Control": "no-cache, no-transform",
        Connection: "keep-alive",
      },
    })
  }

  private toResultPayload(task: WorkerTaskState): TaskResultPayload {
    return {
      taskId: task.taskId,
      sessionId: task.sessionId,
      phase: task.phase,
      output: task.output,
      thinking: task.thinking || undefined,
      exitCode: task.exitCode,
      error: task.error,
      startedAt: task.startedAt,
      finishedAt: task.finishedAt,
      durationMs: task.durationMs,
    }
  }
}
