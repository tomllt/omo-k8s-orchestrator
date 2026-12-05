import { randomUUID } from "node:crypto"
import { parseSseStream } from "../shared/sse.ts"
import type {
  K8sPodSummary,
  OrchestratorTaskRecord,
  StreamEvent,
  TaskPhase,
  TaskSubmitRequest,
} from "../shared/types.ts"
import type { KubernetesRestClient } from "./k8s-client.ts"
import { buildWorkerPodManifest } from "./pod-spec.ts"

export interface OrchestratorManagerOptions {
  k8s: KubernetesRestClient
  workerImage: string
  workerPort?: number
  workerApiToken?: string
  defaultExecutionTimeoutSec?: number
  defaultIdleTimeoutSec?: number
  podReadyTimeoutMs?: number
  podPollIntervalMs?: number
  reaperIntervalMs?: number
  /** Optional override for mapping a ready K8s Pod to an HTTP endpoint (useful for local/test environments). */
  resolveWorkerEndpoint?: (pod: K8sPodSummary, workerPort: number) => string
}

interface InternalTaskEntry {
  record: OrchestratorTaskRecord
  events: StreamEvent[]
  subscribers: Set<(ev: StreamEvent | null) => void>
  seq: number
  streamAbortController?: AbortController
}

export class TaskOrchestratorManager {
  private readonly opts: Required<
    Pick<
      OrchestratorManagerOptions,
      | "workerPort"
      | "defaultExecutionTimeoutSec"
      | "defaultIdleTimeoutSec"
      | "podReadyTimeoutMs"
      | "podPollIntervalMs"
      | "reaperIntervalMs"
    >
  > &
    OrchestratorManagerOptions

  private readonly tasks = new Map<string, InternalTaskEntry>()
  private reaperTimer: ReturnType<typeof setInterval> | null = null

  constructor(opts: OrchestratorManagerOptions) {
    this.opts = {
      workerPort: 8080,
      defaultExecutionTimeoutSec: 300,
      defaultIdleTimeoutSec: 30,
      podReadyTimeoutMs: 60_000,
      podPollIntervalMs: 500,
      reaperIntervalMs: 1_000,
      ...opts,
    }
  }

  startReaper(): void {
    if (this.reaperTimer) return
    this.reaperTimer = setInterval(() => {
      void this.runReaperCycle()
    }, this.opts.reaperIntervalMs)
  }

  async stop(): Promise<void> {
    if (this.reaperTimer) {
      clearInterval(this.reaperTimer)
      this.reaperTimer = null
    }
    for (const entry of this.tasks.values()) {
      entry.streamAbortController?.abort()
      for (const sub of entry.subscribers) sub(null)
      entry.subscribers.clear()
    }
  }

  getTask(taskId: string): OrchestratorTaskRecord | null {
    return this.tasks.get(taskId)?.record ?? null
  }

  listTasks(): OrchestratorTaskRecord[] {
    return [...this.tasks.values()].map((e) => e.record)
  }

  subscribe(taskId: string, listener: (ev: StreamEvent | null) => void): (() => void) | null {
    const entry = this.tasks.get(taskId)
    if (!entry) return null
    for (const past of entry.events) {
      listener(past)
    }
    if (entry.record.finishedAt) {
      listener(null)
      return () => {}
    }
    entry.subscribers.add(listener)
    return () => {
      entry.subscribers.delete(listener)
    }
  }

  private emit(entry: InternalTaskEntry, type: StreamEvent["type"], data: Record<string, unknown>): StreamEvent {
    const now = new Date().toISOString()
    entry.record.lastActivityAt = now
    const ev: StreamEvent = {
      seq: ++entry.seq,
      timestamp: now,
      taskId: entry.record.taskId,
      sessionId: entry.record.sessionId,
      type,
      data,
    }
    entry.events.push(ev)
    for (const sub of entry.subscribers) {
      sub(ev)
    }
    return ev
  }

  private workerHeaders(): Record<string, string> {
    const h: Record<string, string> = { "Content-Type": "application/json" }
    if (this.opts.workerApiToken) {
      h.Authorization = `Bearer ${this.opts.workerApiToken}`
    }
    return h
  }

  async submitTask(req: TaskSubmitRequest): Promise<OrchestratorTaskRecord> {
    const taskId = req.taskId?.trim() || `job-${randomUUID().slice(0, 8)}`
    if (this.tasks.has(taskId)) {
      throw new Error(`duplicate_task_id: ${taskId}`)
    }

    const executionTimeoutSec = req.executionTimeoutSec ?? this.opts.defaultExecutionTimeoutSec
    const idleTimeoutSec = req.idleTimeoutSec ?? this.opts.defaultIdleTimeoutSec
    const now = Date.now()
    const nowIso = new Date(now).toISOString()

    const manifest = buildWorkerPodManifest({
      taskId,
      namespace: this.opts.k8s.cfg.namespace,
      image: this.opts.workerImage,
      workerPort: this.opts.workerPort,
      workerApiToken: this.opts.workerApiToken,
      executionTimeoutSec,
      idleTimeoutSec,
      request: req,
    })

    const podMeta = manifest.metadata as { name: string; namespace: string }
    const record: OrchestratorTaskRecord = {
      taskId,
      phase: "scheduling",
      output: "",
      startedAt: nowIso,
      createdAt: nowIso,
      lastActivityAt: nowIso,
      podName: podMeta.name,
      podNamespace: podMeta.namespace,
      podDestroyed: false,
      request: req,
      executionDeadlineMs: now + executionTimeoutSec * 1000,
      idleTimeoutMs: idleTimeoutSec * 1000,
    }

    const entry: InternalTaskEntry = {
      record,
      events: [],
      subscribers: new Set(),
      seq: 0,
    }
    this.tasks.set(taskId, entry)

    // Schedule Pod synchronously so caller receives podName immediately
    const pod = await this.opts.k8s.createPod(manifest, podMeta.namespace)
    this.emit(entry, "pod_status", {
      podName: pod.name,
      namespace: pod.namespace,
      phase: pod.phase,
      ready: pod.ready,
    })

    // Continue lifecycle (wait ready -> dispatch -> monitor stream -> collect result) asynchronously
    void this.driveTaskLifecycle(entry)

    return record
  }

  private async driveTaskLifecycle(entry: InternalTaskEntry): Promise<void> {
    const { record } = entry
    try {
      const readyPod = await this.waitForPodReady(entry)
      record.podIp = readyPod.podIP
      record.workerEndpoint = this.opts.resolveWorkerEndpoint
        ? this.opts.resolveWorkerEndpoint(readyPod, this.opts.workerPort)
        : `http://${readyPod.podIP}:${this.opts.workerPort}`

      record.phase = "starting"
      this.emit(entry, "pod_status", {
        podName: readyPod.name,
        namespace: readyPod.namespace,
        phase: readyPod.phase,
        podIP: readyPod.podIP,
        ready: true,
      })

      const submitRes = await fetch(`${record.workerEndpoint}/v1/tasks`, {
        method: "POST",
        headers: this.workerHeaders(),
        body: JSON.stringify({ ...record.request, taskId: record.taskId }),
      })
      if (!submitRes.ok) {
        const text = await submitRes.text()
        throw new Error(`Worker submit failed (${submitRes.status}): ${text}`)
      }
      const submitted = (await submitRes.json()) as { sessionId?: string }
      record.sessionId = submitted.sessionId
      record.phase = "running"

      const abortCtrl = new AbortController()
      entry.streamAbortController = abortCtrl

      const streamRes = await fetch(
        `${record.workerEndpoint}/v1/tasks/${encodeURIComponent(record.taskId)}/stream`,
        {
          headers: this.workerHeaders(),
          signal: abortCtrl.signal,
        },
      )
      if (!streamRes.ok || !streamRes.body) {
        throw new Error(`Worker stream failed (${streamRes.status})`)
      }

      for await (const ev of parseSseStream(streamRes.body)) {
        if (record.finishedAt) break
        if (ev.type === "thinking" && typeof ev.data.delta === "string") {
          record.thinking = (record.thinking ?? "") + ev.data.delta
        }
        if (ev.type === "text" && typeof ev.data.delta === "string") {
          record.output += ev.data.delta
        }
        if (ev.type === "bash_update" && typeof ev.data.chunk === "string") {
          record.output += ev.data.chunk
        }
        if (ev.type === "result") {
          if (typeof ev.data.output === "string" && ev.data.output) {
            record.output = ev.data.output
          }
          if (typeof ev.data.thinking === "string" && ev.data.thinking) {
            record.thinking = ev.data.thinking
          }
          const exitCode = typeof ev.data.exitCode === "number" ? ev.data.exitCode : 0
          await this.finalizeTask(entry, "completed", { exitCode })
          return
        }
        if (ev.type === "error") {
          const targetPhase = (ev.data.phase as TaskPhase | undefined) ?? "failed"
          const exitCode = typeof ev.data.exitCode === "number" ? ev.data.exitCode : 1
          await this.finalizeTask(entry, targetPhase, {
            exitCode,
            error: String(ev.data.error ?? ev.data.message ?? "worker error"),
          })
          return
        }
        this.emit(entry, ev.type, ev.data)
      }

      // Fallback: if stream closed cleanly without terminal event, poll Worker result endpoint
      if (!record.finishedAt && record.workerEndpoint) {
        const res = await fetch(`${record.workerEndpoint}/v1/tasks/${encodeURIComponent(record.taskId)}`, {
          headers: this.workerHeaders(),
        })
        if (res.ok) {
          const finalPayload = (await res.json()) as Partial<OrchestratorTaskRecord>
          if (finalPayload.output) record.output = finalPayload.output
          await this.finalizeTask(entry, finalPayload.phase ?? "completed", {
            exitCode: finalPayload.exitCode,
            error: finalPayload.error,
          })
          return
        }
        await this.finalizeTask(entry, "failed", { error: "Worker stream closed unexpectedly", exitCode: 1 })
      }
    } catch (err) {
      if (!record.finishedAt) {
        await this.finalizeTask(entry, "failed", {
          error: err instanceof Error ? err.message : String(err),
          exitCode: 1,
        })
        await this.destroyPod(entry, "failed")
      }
    }
  }

  private async waitForPodReady(entry: InternalTaskEntry): Promise<K8sPodSummary> {
    const { record } = entry
    const deadline = Math.min(Date.now() + this.opts.podReadyTimeoutMs, record.executionDeadlineMs)
    let lastPhase = ""

    while (Date.now() < deadline) {
      if (record.finishedAt) {
        throw new Error(`Task ${record.taskId} terminated while waiting for Pod`)
      }
      const pod = await this.opts.k8s.getPod(record.podName!, record.podNamespace)
      if (!pod) {
        throw new Error(`Scheduled Pod ${record.podName} disappeared before becoming Ready`)
      }
      if (pod.phase !== lastPhase) {
        lastPhase = pod.phase
        this.emit(entry, "pod_status", {
          podName: pod.name,
          namespace: pod.namespace,
          phase: pod.phase,
          podIP: pod.podIP,
          ready: pod.ready,
        })
      }
      if (pod.phase === "Failed") {
        throw new Error(`Scheduled Pod ${pod.name} entered Failed phase: ${pod.message ?? pod.reason ?? "unknown"}`)
      }
      if (pod.ready && pod.podIP) {
        return pod
      }
      await new Promise((r) => setTimeout(r, this.opts.podPollIntervalMs))
    }

    throw new Error(`Timed out waiting for Pod ${record.podName} to become Ready`)
  }

  private async finalizeTask(
    entry: InternalTaskEntry,
    phase: TaskPhase,
    extra?: { exitCode?: number; error?: string },
  ): Promise<void> {
    const { record } = entry
    if (record.finishedAt) return
    record.phase = phase
    record.finishedAt = new Date().toISOString()
    record.durationMs = Date.parse(record.finishedAt) - Date.parse(record.startedAt)
    if (extra?.exitCode !== undefined) record.exitCode = extra.exitCode
    if (extra?.error !== undefined) record.error = extra.error

    this.emit(entry, phase === "completed" ? "result" : "error", {
      phase: record.phase,
      output: record.output,
      thinking: record.thinking,
      exitCode: record.exitCode,
      error: record.error,
      durationMs: record.durationMs,
      podName: record.podName,
    })

    if (record.request.callbackUrl) {
      await this.deliverWebhook(record)
    }

    for (const sub of entry.subscribers) {
      sub(null)
    }
    entry.subscribers.clear()

    if (record.idleTimeoutMs <= 0) {
      await this.destroyPod(entry, "idle_timeout")
    }
  }

  private async deliverWebhook(record: OrchestratorTaskRecord): Promise<void> {
    const url = record.request.callbackUrl
    if (!url) return
    for (let attempt = 1; attempt <= 2; attempt++) {
      try {
        const res = await fetch(url, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            taskId: record.taskId,
            sessionId: record.sessionId,
            phase: record.phase,
            output: record.output,
            thinking: record.thinking,
            exitCode: record.exitCode,
            error: record.error,
            startedAt: record.startedAt,
            finishedAt: record.finishedAt,
            durationMs: record.durationMs,
            podName: record.podName,
          }),
        })
        if (res.ok) {
          record.callbackDelivered = true
          return
        }
        record.callbackError = `HTTP ${res.status}`
      } catch (err) {
        record.callbackError = err instanceof Error ? err.message : String(err)
      }
    }
    record.callbackDelivered = false
  }

  async abortTask(taskId: string): Promise<OrchestratorTaskRecord | null> {
    const entry = this.tasks.get(taskId)
    if (!entry) return null
    const wasRunning = !entry.record.finishedAt
    await this.finalizeTask(entry, "aborted", { error: "Aborted by orchestrator API", exitCode: 130 })
    entry.streamAbortController?.abort()
    if (entry.record.workerEndpoint && wasRunning) {
      try {
        await fetch(`${entry.record.workerEndpoint}/v1/tasks/${encodeURIComponent(taskId)}/abort`, {
          method: "POST",
          headers: this.workerHeaders(),
        })
      } catch {}
    }
    await this.destroyPod(entry, "aborted")
    return entry.record
  }

  async destroyTaskPodManual(taskId: string): Promise<boolean> {
    const entry = this.tasks.get(taskId)
    if (!entry) return false
    return this.destroyPod(entry, "manual")
  }

  private async destroyPod(
    entry: InternalTaskEntry,
    reason: NonNullable<OrchestratorTaskRecord["destroyReason"]>,
  ): Promise<boolean> {
    const { record } = entry
    if (record.podDestroyed || !record.podName) return false
    record.podDestroyed = true
    record.destroyReason = reason
    try {
      await this.opts.k8s.deletePod(record.podName, record.podNamespace)
      return true
    } catch {
      return false
    }
  }

  async runReaperCycle(): Promise<void> {
    const now = Date.now()
    for (const entry of this.tasks.values()) {
      const { record } = entry
      // 1. Execution timeout -> abort + immediate Pod destruction
      if (!record.finishedAt && now >= record.executionDeadlineMs) {
        await this.finalizeTask(entry, "timed_out", {
          error: "Task exceeded executionTimeoutSec",
          exitCode: 124,
        })
        entry.streamAbortController?.abort()
        if (record.workerEndpoint) {
          try {
            await fetch(`${record.workerEndpoint}/v1/tasks/${encodeURIComponent(record.taskId)}/abort`, {
              method: "POST",
              headers: this.workerHeaders(),
            })
          } catch {}
        }
        await this.destroyPod(entry, "execution_timeout")
        continue
      }

      // 2. Post-completion idle timeout -> auto-destroy Worker Pod
      if (record.finishedAt && !record.podDestroyed) {
        const finishedMs = Date.parse(record.finishedAt)
        if (now - finishedMs >= record.idleTimeoutMs) {
          await this.destroyPod(entry, "idle_timeout")
        }
      }
    }

    // 3. Orphan Pod reconciliation (survives orchestrator restarts)
    try {
      const pods = await this.opts.k8s.listManagedPods()
      for (const pod of pods) {
        const expiresAt = pod.annotations?.["omo.dev/expires-at"]
        if (expiresAt && Date.parse(expiresAt) <= now) {
          await this.opts.k8s.deletePod(pod.name, pod.namespace)
        }
      }
    } catch {}
  }
}
