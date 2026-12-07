import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"
import { routes } from "../routes"

export function ProjectOverviewPage() {
  const { projectId = "unknown" } = useParams()

  return (
    <>
      <PageHeader
        eyebrow={`L2 · Project ${projectId}`}
        title="Project overview"
        lede="Quota, bound template versions, members and the most recent tasks for this project."
        actions={
          <Link className="button" to={routes.tasks(projectId)}>
            Task list
          </Link>
        }
      />
      <div className="chip-row">
        <span className="badge badge-info">project {projectId}</span>
        <span className="badge">quota —</span>
        <span className="badge">members —</span>
      </div>
      <div className="panel-grid">
        <PendingPanel title="Quota" body="CPU and memory quota with the current reservation, read from the project endpoint." />
        <PendingPanel title="Template versions" body="Bound template ids and versions with their release hash." />
        <PendingPanel title="Members" body="Owners, reviewers and submitters with the role grant that admitted them." />
        <PendingPanel title="Recent tasks" body="The latest tasks with state, queue reason and elapsed run budget." />
      </div>
    </>
  )
}
