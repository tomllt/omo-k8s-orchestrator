import { useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"

const FIELDS = [
  ["Project", "Bound from the route; the API re-checks membership."],
  ["Classification", "Chosen from the frozen template vocabulary, never typed freehand."],
  ["Description", "What to run and what done means."],
  ["Baseline", "A commit inside the approved repository; invalid or ambiguous refs are rejected."],
  ["Resource tier", "CPU and memory tier offered by the deployment."],
  ["Idempotency key", "A client-generated UUID sent as Idempotency-Key."],
] as const

export function SubmitTaskPage() {
  const { projectId = "unknown" } = useParams()

  return (
    <>
      <PageHeader
        eyebrow={`L3 · Submit into ${projectId}`}
        title="Submit task"
        lede="The submission wizard: project, classification, description, baseline, resource tier and an idempotency key generated in the browser."
      />
      <div className="panel">
        <div className="panel-head">
          <h2 className="panel-title">Wizard fields</h2>
          <span className="panel-note">step 1 of 1</span>
        </div>
        <div className="panel-grid">
          {FIELDS.map(([label, body]) => (
            <PendingPanel key={label} title={label} body={body} />
          ))}
        </div>
      </div>
    </>
  )
}
