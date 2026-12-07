import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"

export function PlatformSettingsPage() {
  return (
    <>
      <PageHeader
        eyebrow="L4 · Platform"
        title="Platform settings"
        lede="Cluster access, resource tiers, global policy and audit search. Read-only: the console shows existing permissions and cannot grant them."
        actions={<span className="badge">platform admin only</span>}
      />
      <div className="panel-grid">
        <PendingPanel title="Cluster access" body="Cluster identifier and connection state from the deployment configuration." />
        <PendingPanel title="Resource tiers" body="Offered CPU and memory tiers, read from the server." />
        <PendingPanel title="Global policy" body="Policy summary; every change is audited server-side." />
        <PendingPanel title="Audit search" body="Filter audit records by project, task, actor, action and time." />
      </div>
    </>
  )
}
