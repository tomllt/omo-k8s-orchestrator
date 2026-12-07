import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import {
  TASK_EVENT_TYPES,
  TASK_STATUSES,
  TERMINAL_TASK_STATUSES,
  type TaskEvent,
  type TaskStatus,
} from "../lib/contract"
import { routes } from "../routes"

const STATUS_NEEDS_CLASSIFICATION = TASK_STATUSES[0]!
const STATUS_CANCEL_REQUESTED = TASK_STATUSES[12]!
const EVENT_SOURCE_GAP = TASK_EVENT_TYPES.find((t) => t.endsWith("_gap")) ?? TASK_EVENT_TYPES[0]!
const EVENT_RETENTION_RESET = TASK_EVENT_TYPES.find((t) => t.startsWith("retention_")) ?? TASK_EVENT_TYPES[0]!

export interface DiagnosticSegment {
  name: "queue" | "start" | "run" | "external"
  startedAt: string | null
  endedAt: string | null
  durationMs: number | null
  awaitingStopProof?: boolean
  imagePullFailure?: {
    image: string
    container: string
    reason: string
    truncated?: boolean
  }
}

export interface TaskDiagnosticsData {
  taskId: string
  status: TaskStatus
  terminalReason: string | null
  awaitingStopProof: boolean
  errorSummary?: string
  errorTruncated?: boolean
  segments: {
    queue: DiagnosticSegment
    start: DiagnosticSegment
    run: DiagnosticSegment
    external: DiagnosticSegment
  }
}

export interface ArtifactItem {
  id: string
  kind: "patch" | "report"
  sha256: string
  bytes: number
  expired?: boolean
  downloadUrl?: string
}

export interface TaskDetailPageProps {
  status?: TaskStatus
  version?: number
  templateId?: string | null
  templateVersion?: string | null
  queueReason?: string | null
  queuePosition?: number | null
  events?: TaskEvent[]
  diagnostics?: TaskDiagnosticsData
  artifacts?: ArtifactItem[]
  hasSourceGap?: boolean
  needsFullResync?: boolean
  rejectionReason?: string | null
}

const DEFAULT_DIAGNOSTICS: TaskDiagnosticsData = {
  taskId: "task-1",
  status: TASK_STATUSES[3]!,
  terminalReason: null,
  awaitingStopProof: false,
  segments: {
    queue: { name: "queue", startedAt: "2026-12-06T00:00:00Z", endedAt: "2026-12-06T00:00:04Z", durationMs: 4000 },
    start: { name: "start", startedAt: "2026-12-06T00:00:04Z", endedAt: "2026-12-06T00:00:12Z", durationMs: 8000 },
    run: { name: "run", startedAt: "2026-12-06T00:00:12Z", endedAt: null, durationMs: null },
    external: { name: "external", startedAt: null, endedAt: null, durationMs: null },
  },
}

const DEFAULT_EVENTS: TaskEvent[] = [
  {
    v: 1,
    taskId: "task-1",
    attemptId: null, cursor: 1,
    type: TASK_EVENT_TYPES[0]!,
    at: "2026-12-06T00:00:00Z",
    payload: {},
  },
]

function formatDuration(ms: number | null): string {
  if (ms === null || ms === undefined) return "—"
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(1)}s`
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  return `${(bytes / 1024).toFixed(1)} KB`
}

export function TaskDetailPage({
  status = TASK_STATUSES[3]!,
  version = 1,
  templateId = "tpl-standard",
  templateVersion = "v3",
  queueReason = null,
  queuePosition = null,
  events = DEFAULT_EVENTS,
  diagnostics = DEFAULT_DIAGNOSTICS,
  artifacts = [],
  hasSourceGap = false,
  needsFullResync = false,
  rejectionReason = null,
}: TaskDetailPageProps) {
  const { projectId = "demo", taskId = "task-1" } = useParams()
  const isTerminal = TERMINAL_TASK_STATUSES.includes(status)
  const awaitingStopProof = status === STATUS_CANCEL_REQUESTED || diagnostics.awaitingStopProof
  const gapDetected = hasSourceGap || events.some((e) => e.type === EVENT_SOURCE_GAP)
  const resyncRequired = needsFullResync || events.some((e) => e.type === EVENT_RETENTION_RESET)

  return (
    <>
      <PageHeader
        eyebrow={`L3 · Task · ${taskId}`}
        title="Task detail"
        lede="Live lifecycle status, ordered event timeline, 4-segment diagnostics, and verified artifacts."
        actions={
          <Link className="button" to={routes.tasks(projectId)}>
            All tasks
          </Link>
        }
      />

      <section className="panel" aria-label="Task status and controls" aria-live="polite">
        <div className="status-row">
          <span className="badge" data-testid="task-status-badge">
            {status}
          </span>
          <span>Version {version}</span>
          {templateId ? (
            <Link to={routes.template(templateId)}>
              {templateId}@{templateVersion ?? "v3"}
            </Link>
          ) : null}
          {queueReason ? (
            <span>
              Queue: {queueReason}
              {queuePosition ? ` (#${queuePosition})` : ""}
            </span>
          ) : null}
        </div>

        {awaitingStopProof ? (
          <p role="status" data-testid="awaiting-stop-proof">
            Cancellation requested — awaiting worker stop proof before entering terminal state.
          </p>
        ) : null}

        {rejectionReason ? (
          <p role="status" data-testid="task-rejection-reason">
            Review rejected: {rejectionReason}
          </p>
        ) : null}

        {status === STATUS_NEEDS_CLASSIFICATION ? (
          <form aria-label="Bind task classification">
            <label htmlFor="classify-category">Bind category</label>
            <input id="classify-category" name="category" type="text" placeholder="e.g. bugfix" />
            <button type="submit" className="button button-primary">
              Bind classification
            </button>
          </form>
        ) : null}

        <div className="command-actions">
          <button type="button" className="button" disabled={isTerminal}>
            Cancel task
          </button>
          <button type="button" className="button" disabled={isTerminal}>
            Send instruction
          </button>
        </div>
      </section>

      <section className="panel" aria-label="Four-segment diagnostics" data-testid="diagnostics-panel">
        <h2>Diagnostics</h2>
        <div className="segment-grid">
          {(["queue", "start", "run", "external"] as const).map((key) => {
            const seg = diagnostics.segments[key]
            return (
              <div key={key} className="segment-card" data-testid={`diag-seg-${key}`}>
                <h3>{key}</h3>
                <p data-testid={`diag-dur-${key}`}>{formatDuration(seg.durationMs)}</p>
                {seg.imagePullFailure ? (
                  <div data-testid="image-pull-failure">
                    <p>Image: {seg.imagePullFailure.image}</p>
                    <p>Container: {seg.imagePullFailure.container}</p>
                    <p>Reason: {seg.imagePullFailure.reason}</p>
                  </div>
                ) : null}
              </div>
            )
          })}
        </div>
        {diagnostics.errorSummary ? (
          <p role="alert" data-testid="diag-error-summary">
            {diagnostics.errorSummary}
            {diagnostics.errorTruncated ? " (truncated at 4KB)" : ""}
          </p>
        ) : null}
      </section>

      <section className="panel" aria-label="Event timeline" data-testid="timeline-panel">
        <h2>Event timeline</h2>
        {gapDetected ? (
          <p role="status" data-testid="source-gap-banner">
            Event gap detected — some intermediate progress events were dropped.
          </p>
        ) : null}
        {resyncRequired ? (
          <p role="status" data-testid="retention-reset-banner">
            Retention window reset — full task state resync required.
          </p>
        ) : null}
        <ol className="timeline-list">
          {events.map((ev) => (
            <li key={ev.cursor} data-testid={`timeline-event-${ev.cursor}`}>
              <span>#{ev.cursor}</span> · <strong>{ev.type}</strong> · <time>{ev.at}</time>
            </li>
          ))}
        </ol>
      </section>

      <section className="panel" aria-label="Task artifacts" data-testid="artifacts-panel">
        <h2>Artifacts</h2>
        {artifacts.length === 0 ? (
          <p data-testid="artifacts-empty">No artifacts published for this task yet.</p>
        ) : (
          <table>
            <thead>
              <tr>
                <th scope="col">Kind</th>
                <th scope="col">SHA-256</th>
                <th scope="col">Size</th>
                <th scope="col">Action</th>
              </tr>
            </thead>
            <tbody>
              {artifacts.map((art) => (
                <tr key={art.id} data-testid={`artifact-row-${art.id}`}>
                  <td>{art.kind}</td>
                  <td>
                    <code>{art.sha256}</code>
                  </td>
                  <td>{formatBytes(art.bytes)}</td>
                  <td>
                    {art.expired ? (
                      <span className="badge" data-testid={`artifact-expired-${art.id}`}>
                        Expired (410)
                      </span>
                    ) : (
                      <a className="button" href={art.downloadUrl ?? `/api/v1/artifacts/${art.id}/download`}>
                        Download (15m URL)
                      </a>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </>
  )
}
