import { useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"

export function TemplateDetailPage() {
  const { templateId = "unknown" } = useParams()

  return (
    <>
      <PageHeader
        eyebrow={`L3 · Template ${templateId}`}
        title="Template detail"
        lede="Read-only view of steps, tool allowlist, acceptance checks and version history. v1.0 ships no template editor."
        actions={<span className="badge">read-only</span>}
      />
      <div className="panel-grid">
        <PendingPanel title="Steps" body="Ordered steps with timeout, resource tier and failure policy." />
        <PendingPanel title="Tool allowlist" body="Exactly the tools a worker may call for this template version." />
        <PendingPanel title="Acceptance" body="Machine-checkable commands and expected exit codes." />
        <PendingPanel title="Version history" body="Published versions with content hash and the projects bound to each." />
      </div>
    </>
  )
}
