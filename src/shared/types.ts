export type TaskMode = "prompt" | "bash"

export type TaskPhase =
  | "pending"
  | "scheduling"
  | "starting"
  | "running"
  | "completed"
  | "failed"
  | "timed_out"
  | "aborted"

export interface TaskSubmitRequest {
  taskId?: string
  mode?: TaskMode
  prompt?: string
  command?: string
  cwd?: string
  mirror?: "all" | "none" | string[]
  showThinking?: boolean
  showTools?: boolean
  /** Max execution time before abort + Pod destruction (seconds). */
  executionTimeoutSec?: number
  /** Idle wait after task completion before auto-destroying Pod (seconds). */
  idleTimeoutSec?: number
  /** Optional webhook URL to receive terminal result payload. */
  callbackUrl?: string
  /** Optional custom labels/env passed to scheduled K8s worker Pod. */
  labels?: Record<string, string>
  env?: Record<string, string>
  resources?: {
    cpuRequest?: string
    cpuLimit?: string
    memoryRequest?: string
    memoryLimit?: string
  }
}

export type StreamEventType =
  | "pod_status"
  | "turn_start"
  | "thinking_start"
  | "thinking"
  | "thinking_end"
  | "tool_start"
  | "tool_update"
  | "tool_end"
  | "bash_start"
  | "bash_update"
  | "bash_end"
  | "text"
  | "turn_end"
  | "result"
  | "error"
  | "heartbeat"

export interface StreamEvent {
  seq: number
  timestamp: string
  taskId: string
  sessionId?: string
  type: StreamEventType
  data: Record<string, unknown>
}

export interface TaskResultPayload {
  taskId: string
  sessionId?: string
  phase: TaskPhase
  output: string
  thinking?: string
  exitCode?: number
  error?: string
  startedAt: string
  finishedAt?: string
  durationMs?: number
  podName?: string
  podNamespace?: string
  podDestroyed?: boolean
  destroyReason?: "idle_timeout" | "execution_timeout" | "aborted" | "manual" | "failed"
}

export interface OrchestratorTaskRecord extends TaskResultPayload {
  request: TaskSubmitRequest
  podIp?: string
  workerEndpoint?: string
  createdAt: string
  lastActivityAt: string
  executionDeadlineMs: number
  idleTimeoutMs: number
  callbackDelivered?: boolean
  callbackError?: string
}

export interface K8sPodSummary {
  name: string
  namespace: string
  uid?: string
  phase: "Pending" | "Running" | "Succeeded" | "Failed" | "Unknown"
  podIP?: string
  ready: boolean
  reason?: string
  message?: string
  labels?: Record<string, string>
  annotations?: Record<string, string>
}
