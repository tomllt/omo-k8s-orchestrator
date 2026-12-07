import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"

export function ApprovalsPage() {
  return (
    <>
      <PageHeader
        eyebrow="L3 · Approvals"
        title="Approval center"
        lede="Actions awaiting my approval, each with impact scope and TTL. v1.0 only wires the surface: no new approval flow is introduced."
        actions={<span className="badge badge-danger">capability off</span>}
      />
      <div className="panel">
        <p className="notice notice-info" role="status">
          Server-side approval capability reports disabled for v1.0. This page shows the
          explanatory empty state and does not claim pending work.
        </p>
        <PendingPanel
          title="Awaiting me"
          body="When approvals are enabled, each row shows the action, the scope it would affect and its time to live."
        />
      </div>
    </>
  )
}
