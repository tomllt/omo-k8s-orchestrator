import { existsSync, mkdirSync, readdirSync, readFileSync } from "node:fs"
import { join, resolve } from "node:path"
import { spawnSync } from "node:child_process"
import { pathToFileURL } from "node:url"
import type { Socket } from "node:net"
import type { StreamEventType } from "../shared/types.ts"

export interface SenpiDaemonConfig {
  agentDir: string
  socketPath: string
  senpiPackageDir: string
  idleExitMs?: number
  rpcTimeoutMs?: number
  /** Upper bound for `senpi host ensure`, which cold-starts a fresh daemon. */
  ensureTimeoutMs?: number
}

export interface NormalizedSenpiEvent {
  type: StreamEventType
  sessionId?: string
  data: Record<string, unknown>
}

export const DEFAULT_MIRROR_TYPES = [
  "turn_start",
  "turn_end",
  "message_start",
  "message_update",
  "message_end",
  "tool_execution_start",
  "tool_execution_update",
  "tool_execution_end",
  "bash_start",
  "bash_execution_update",
  "bash_end",
  "agent_end",
  "session_abort",
] as const

type ConnectRpcClientFn = (socketPath: string, options: { keyRoot?: string }) => Promise<Socket>

let cachedConnectClient: ConnectRpcClientFn | null = null

export function resolveSenpiPackageDir(explicitDir?: string): string {
  const candidates = [
    explicitDir,
    process.env.SENPI_PACKAGE_DIR,
    resolve(process.cwd(), "node_modules/@code-yeongyu/senpi"),
    resolve(import.meta.dir, "../../node_modules/@code-yeongyu/senpi"),
  ].filter((v): v is string => Boolean(v))

  for (const dir of candidates) {
    if (existsSync(join(dir, "dist/bundle/cli.js"))) {
      return dir
    }
  }
  throw new Error(`Unable to locate @code-yeongyu/senpi dist/bundle/cli.js in: ${candidates.join(", ")}`)
}

async function loadConnectRpcClientSocket(senpiPackageDir: string): Promise<ConnectRpcClientFn> {
  if (cachedConnectClient) return cachedConnectClient
  const chunksDir = join(senpiPackageDir, "dist/bundle/chunks")
  for (const file of readdirSync(chunksDir).filter((f) => f.endsWith(".js"))) {
    const content = readFileSync(join(chunksDir, file), "utf8")
    if (!content.includes("connectRpcClientSocket")) continue
    let mod: Record<string, unknown>
    try {
      mod = (await import(pathToFileURL(join(chunksDir, file)).href)) as Record<string, unknown>
    } catch {
      continue
    }
    if (typeof mod.connectRpcClientSocket === "function") {
      cachedConnectClient = mod.connectRpcClientSocket as ConnectRpcClientFn
      return cachedConnectClient
    }
  }
  throw new Error(`connectRpcClientSocket not found in ${chunksDir}`)
}

/**
 * Normalizes raw `@code-yeongyu/senpi` daemon NDJSON push records into unified
 * Worker Gateway stream events (thinking, tool execution, bash, text, lifecycle).
 */
export function normalizeSenpiPushRecord(msg: Record<string, unknown>): NormalizedSenpiEvent | null {
  const rawType = typeof msg.type === "string" ? msg.type : ""
  const sessionId = typeof msg.sessionId === "string" ? msg.sessionId : undefined

  if (rawType === "turn_start") {
    return { type: "turn_start", sessionId, data: { turn: msg.turn ?? null } }
  }
  if (rawType === "turn_end") {
    return { type: "turn_end", sessionId, data: { turn: msg.turn ?? null } }
  }
  if (rawType === "message_update") {
    const ev = (msg.assistantMessageEvent ?? msg.event ?? {}) as Record<string, unknown>
    const subType = typeof ev.type === "string" ? ev.type : ""
    if (subType === "thinking_start") {
      return { type: "thinking_start", sessionId, data: {} }
    }
    if (subType === "thinking_delta") {
      return { type: "thinking", sessionId, data: { delta: String(ev.delta ?? "") } }
    }
    if (subType === "thinking_end") {
      return { type: "thinking_end", sessionId, data: {} }
    }
    if (subType === "text_delta") {
      return { type: "text", sessionId, data: { delta: String(ev.delta ?? "") } }
    }
    return null
  }
  if (rawType === "tool_execution_start") {
    return {
      type: "tool_start",
      sessionId,
      data: {
        toolCallId: msg.toolCallId ?? null,
        toolName: msg.toolName ?? "unknown",
        args: msg.args ?? null,
      },
    }
  }
  if (rawType === "tool_execution_update") {
    return {
      type: "tool_update",
      sessionId,
      data: {
        toolCallId: msg.toolCallId ?? null,
        toolName: msg.toolName ?? "unknown",
        partialResult: msg.partialResult ?? msg.update ?? null,
      },
    }
  }
  if (rawType === "tool_execution_end") {
    return {
      type: "tool_end",
      sessionId,
      data: {
        toolCallId: msg.toolCallId ?? null,
        toolName: msg.toolName ?? "unknown",
        isError: Boolean(msg.isError),
        result: msg.result ?? null,
      },
    }
  }
  if (rawType === "bash_start") {
    return {
      type: "bash_start",
      sessionId,
      data: { command: msg.command ?? "" },
    }
  }
  if (rawType === "bash_execution_update") {
    return {
      type: "bash_update",
      sessionId,
      data: { chunk: msg.chunk ?? msg.output ?? msg.delta ?? "" },
    }
  }
  if (rawType === "bash_end") {
    return {
      type: "bash_end",
      sessionId,
      data: {
        exitCode: msg.exitCode ?? (msg.result as Record<string, unknown> | undefined)?.exitCode ?? 0,
        output: msg.output ?? (msg.result as Record<string, unknown> | undefined)?.output ?? "",
      },
    }
  }
  if (rawType === "agent_end") {
    return {
      type: "result",
      sessionId,
      data: { messages: msg.messages ?? [] },
    }
  }
  if (rawType === "session_abort") {
    return {
      type: "error",
      sessionId,
      data: { code: "aborted", message: "Session aborted" },
    }
  }
  return null
}

export class SenpiDaemonBridge {
  private readonly cfg: SenpiDaemonConfig
  private readonly env: Record<string, string | undefined>
  private daemonPid: number | null = null
  private socket: Socket | null = null
  private protocolInfo: Record<string, unknown> = {}
  private buffer = ""
  private seq = 0
  private pending = new Map<string, { resolve: (v: Record<string, unknown>) => void; reject: (e: Error) => void }>()
  private listeners = new Set<(msg: Record<string, unknown>) => void>()

  constructor(cfg: SenpiDaemonConfig) {
    this.cfg = cfg
    this.env = {
      ...process.env,
      TMPDIR: cfg.agentDir,
      OMO_CODING_AGENT_DIR: cfg.agentDir,
      SENPI_CODING_AGENT_DIR: cfg.agentDir,
      PI_CODING_AGENT_DIR: cfg.agentDir,
      SENPI_RPC_KEY_ROOT: cfg.agentDir,
      SENPI_RPC_HOST_COLD_START: "transient",
      SENPI_RPC_HOST_IDLE_EXIT_MS: String(cfg.idleExitMs ?? 300_000),
    }
  }

  get pid(): number | null {
    return this.daemonPid
  }

  get protocol(): Record<string, unknown> {
    return this.protocolInfo
  }

  isConnected(): boolean {
    return this.socket !== null && !this.socket.destroyed
  }

  async ensureAndConnect(): Promise<void> {
    mkdirSync(join(this.cfg.agentDir, "rpc"), { recursive: true, mode: 0o700 })
    const cliPath = join(this.cfg.senpiPackageDir, "dist/bundle/cli.js")
    const ensure = (): { pid?: number } => {
      const res = spawnSync(process.execPath, [cliPath, "host", "ensure", "--json", "--socket", this.cfg.socketPath], {
        env: this.env,
        encoding: "utf8",
        timeout: this.cfg.ensureTimeoutMs ?? 180_000,
      })
      if (res.status !== 0) {
        const detail = res.signal
          ? `killed by ${res.signal} before the ${this.cfg.ensureTimeoutMs ?? 180_000}ms bound elapsed (an enclosing timeout may have fired first)`
          : res.stderr || res.stdout
        throw new Error(`senpi host ensure failed (exit=${res.status}): ${detail}`)
      }
      return JSON.parse(res.stdout) as { pid?: number }
    }
    this.daemonPid = ensure().pid ?? null

    const connectClient = await loadConnectRpcClientSocket(this.cfg.senpiPackageDir)
    let socket: Socket
    try {
      socket = await connectClient(this.cfg.socketPath, { keyRoot: this.cfg.agentDir })
    } catch (cause) {
      // A cold host can publish its endpoint before its per-attempt key record is
      // readable; re-ensuring makes the record visible and the second connect
      // succeeds. Any other failure is rethrown unchanged.
      if (!String(cause).includes("host_identity_unproven")) throw cause
      this.daemonPid = ensure().pid ?? null
      socket = await connectClient(this.cfg.socketPath, { keyRoot: this.cfg.agentDir })
    }
    this.socket = socket

    socket.on("data", (chunk: Buffer) => {
      this.buffer += chunk.toString("utf8")
      for (let idx = this.buffer.indexOf("\n"); idx !== -1; idx = this.buffer.indexOf("\n")) {
        const line = this.buffer.slice(0, idx)
        this.buffer = this.buffer.slice(idx + 1)
        if (!line.trim()) continue
        let msg: Record<string, unknown>
        try {
          msg = JSON.parse(line) as Record<string, unknown>
        } catch {
          continue
        }
        if (msg.type === "response" && typeof msg.id === "string" && this.pending.has(msg.id)) {
          const entry = this.pending.get(msg.id)!
          this.pending.delete(msg.id)
          entry.resolve(msg)
        } else {
          for (const listener of this.listeners) {
            try {
              listener(msg)
            } catch {}
          }
        }
      }
    })

    socket.on("close", () => {
      for (const [, entry] of this.pending) {
        entry.reject(new Error("senpi RPC socket closed"))
      }
      this.pending.clear()
    })

    const protocol = await this.rpc({ type: "get_protocol_info" }, this.cfg.rpcTimeoutMs ?? 10_000)
    this.protocolInfo = (protocol.data as Record<string, unknown> | undefined) ?? {}
  }

  onPush(listener: (msg: Record<string, unknown>) => void): () => void {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  async rpc(command: Record<string, unknown>, timeoutMs?: number): Promise<Record<string, unknown>> {
    if (!this.socket || this.socket.destroyed) {
      throw new Error("senpi RPC socket is not connected")
    }
    const id = `gw-${++this.seq}`
    const limit = timeoutMs ?? this.cfg.rpcTimeoutMs ?? 30_000
    return new Promise<Record<string, unknown>>((resolveReq, rejectReq) => {
      const timer = setTimeout(() => {
        this.pending.delete(id)
        rejectReq(new Error(`senpi RPC timeout after ${limit}ms: ${String(command.type)}`))
      }, limit)
      this.pending.set(id, {
        resolve: (v) => {
          clearTimeout(timer)
          resolveReq(v)
        },
        reject: (e) => {
          clearTimeout(timer)
          rejectReq(e)
        },
      })
      this.socket!.write(`${JSON.stringify({ id, ...command })}\n`)
    })
  }

  async openSession(cwd: string): Promise<string> {
    const res = await this.rpc({ type: "open_session", cwd, retain_on_disconnect: false })
    if (!res.success) {
      throw new Error(`open_session failed: ${String(res.error ?? "unknown")}`)
    }
    const data = res.data as { sessionId?: string } | undefined
    if (!data?.sessionId) throw new Error("open_session response missing sessionId")
    return data.sessionId
  }

  async subscribeSession(sessionId: string, mirror: "all" | "none" | string[] = [...DEFAULT_MIRROR_TYPES]): Promise<void> {
    const res = await this.rpc({
      type: "subscribe_sessions",
      sessions: { ids: [sessionId] },
      mirror,
    })
    if (!res.success) {
      throw new Error(`subscribe_sessions failed: ${String(res.error ?? "unknown")}`)
    }
  }

  async closeSession(sessionId: string): Promise<void> {
    if (!this.isConnected()) return
    try {
      await this.rpc({ type: "close_session", sessionId }, 5_000)
    } catch {}
  }

  async stop(): Promise<void> {
    if (this.socket && !this.socket.destroyed) {
      this.socket.destroy()
      this.socket = null
    }
    const cliPath = join(this.cfg.senpiPackageDir, "dist/bundle/cli.js")
    try {
      spawnSync(process.execPath, [cliPath, "host", "stop", "--socket", this.cfg.socketPath], {
        env: this.env,
        timeout: 5_000,
      })
    } catch {}
    if (this.daemonPid) {
      try {
        process.kill(this.daemonPid, "SIGTERM")
      } catch {}
      this.daemonPid = null
    }
  }
}
