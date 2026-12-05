import { formatNdjsonEvent, formatSseEvent } from "../shared/sse.ts"
import type { StreamEvent, TaskSubmitRequest } from "../shared/types.ts"
import type { TaskOrchestratorManager } from "./manager.ts"

export interface OrchestratorServerOptions {
  manager: TaskOrchestratorManager
  port?: number
  hostname?: string
  apiToken?: string
}

export class OrchestratorHttpServer {
  private readonly opts: OrchestratorServerOptions
  private server: ReturnType<typeof Bun.serve> | null = null

  constructor(opts: OrchestratorServerOptions) {
    this.opts = opts
  }

  get url(): string {
    if (!this.server) throw new Error("OrchestratorHttpServer not started")
    return `http://${this.server.hostname}:${this.server.port}`
  }

  start(): void {
    this.opts.manager.startReaper()
    this.server = Bun.serve({
      hostname: this.opts.hostname ?? "0.0.0.0",
      port: this.opts.port ?? 8090,
      idleTimeout: 255,
      fetch: (req) => this.handleRequest(req),
    })
  }

  async stop(): Promise<void> {
    if (this.server) {
      this.server.stop(true)
      this.server = null
    }
    await this.opts.manager.stop()
  }

  private checkAuth(req: Request): Response | null {
    if (!this.opts.apiToken) return null
    if (req.headers.get("authorization") !== `Bearer ${this.opts.apiToken}`) {
      return Response.json({ error: "unauthorized" }, { status: 401 })
    }
    return null
  }

  private async handleRequest(req: Request): Promise<Response> {
    const url = new URL(req.url)
    const { pathname } = url

    if (pathname === "/healthz" || pathname === "/readyz") {
      return Response.json({ ok: true, tasks: this.opts.manager.listTasks().length })
    }

    const authErr = this.checkAuth(req)
    if (authErr) return authErr

    if (req.method === "POST" && pathname === "/api/v1/tasks") {
      let body: TaskSubmitRequest
      try {
        body = (await req.json()) as TaskSubmitRequest
      } catch {
        return Response.json({ error: "invalid_json" }, { status: 400 })
      }
      try {
        const record = await this.opts.manager.submitTask(body)
        return Response.json(
          {
            ...record,
            streamUrl: `/api/v1/tasks/${encodeURIComponent(record.taskId)}/stream`,
            resultUrl: `/api/v1/tasks/${encodeURIComponent(record.taskId)}`,
          },
          { status: 202 },
        )
      } catch (err) {
        return Response.json({ error: err instanceof Error ? err.message : String(err) }, { status: 400 })
      }
    }

    if (req.method === "GET" && pathname === "/api/v1/tasks") {
      return Response.json({ tasks: this.opts.manager.listTasks() })
    }

    const streamMatch = pathname.match(/^\/api\/v1\/tasks\/([^/]+)\/stream$/)
    if (req.method === "GET" && streamMatch) {
      const taskId = decodeURIComponent(streamMatch[1]!)
      if (!this.opts.manager.getTask(taskId)) {
        return Response.json({ error: "task_not_found" }, { status: 404 })
      }
      const format = url.searchParams.get("format") === "ndjson" ? "ndjson" : "sse"
      const encoder = new TextEncoder()
      const encode = (ev: StreamEvent) => encoder.encode(format === "ndjson" ? formatNdjsonEvent(ev) : formatSseEvent(ev))

      let unsub: (() => void) | null = null
      const stream = new ReadableStream<Uint8Array>({
        start: (controller) => {
          unsub = this.opts.manager.subscribe(taskId, (ev) => {
            try {
              if (ev === null) {
                controller.close()
              } else {
                controller.enqueue(encode(ev))
              }
            } catch {}
          })
        },
        cancel: () => {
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

    const abortMatch = pathname.match(/^\/api\/v1\/tasks\/([^/]+)\/abort$/)
    if (req.method === "POST" && abortMatch) {
      const record = await this.opts.manager.abortTask(decodeURIComponent(abortMatch[1]!))
      if (!record) return Response.json({ error: "task_not_found" }, { status: 404 })
      return Response.json(record)
    }

    const podMatch = pathname.match(/^\/api\/v1\/tasks\/([^/]+)\/pod$/)
    if (req.method === "DELETE" && podMatch) {
      const destroyed = await this.opts.manager.destroyTaskPodManual(decodeURIComponent(podMatch[1]!))
      return Response.json({ destroyed })
    }

    const getMatch = pathname.match(/^\/api\/v1\/tasks\/([^/]+)$/)
    if (req.method === "GET" && getMatch) {
      const record = this.opts.manager.getTask(decodeURIComponent(getMatch[1]!))
      if (!record) return Response.json({ error: "task_not_found" }, { status: 404 })
      return Response.json(record)
    }

    return Response.json({ error: "not_found" }, { status: 404 })
  }
}
