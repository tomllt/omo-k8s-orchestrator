import { useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"
import { EVENT_VOCABULARY } from "../lib/events"

export function TaskDetailPage() {
  const { projectId = "unknown", taskId = "unknown" } = useParams()

  return (
    <>
      <PageHeader
        eyebrow={`L3 · Task ${taskId}`}
        title="Task detail"
        lede="Top to bottom: status bar with queue reason and run budget, current step, timeline, artifacts, diagnostics and audit."
        actions={
          <>
            <span className="badge badge-info">project {projectId}</span>
            <span className="badge">state —</span>
          </>
        }
      />
      <div className="panel">
        <div className="panel-head">
          <h2 className="panel-title">Status bar</h2>
          <span className="panel-note">
            {EVENT_VOCABULARY.total} contract event types · {EVENT_VOCABULARY.transitionMarkers} transition markers
          </span>
        </div>
        <PendingPanel
          title="Current state"
          body="State, queue reason, elapsed run budget and the cancel command live here. The status vocabulary comes from the generated contract."
        />
      </div>
      <div className="panel-grid">
        <PendingPanel title="Current step" body="Step name, start time, tool summary and the action in flight." />
        <PendingPanel title="Timeline" body="Grouped events with explicit gaps, paused auto-scroll and expandable summaries; no raw reasoning surface." />
        <PendingPanel title="Artifacts" body="Patch, check report and log summary with download links and hashes." />
        <PendingPanel title="Diagnostics" body="Queue, start, run and dependency durations; missing segments render as not reached, never zero." />
        <PendingPanel title="Audit" body="Authorized audit records for this task only, with actor, action and time." />
      </div>
    </>
  )
}
