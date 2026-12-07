import { Link } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"
import { routes } from "../routes"

export function ProjectsPage() {
  return (
    <>
      <PageHeader
        eyebrow="L1 · Projects"
        title="Projects"
        lede="Every project you can see, with running task counts and quota usage. Data wiring lands with the project list task."
        actions={
          <Link className="button button-primary" to={routes.project("demo")}>
            Open demo project
          </Link>
        }
      />
      <div className="stat-grid">
        <div className="stat">
          <span className="stat-value">—</span>
          <span className="stat-label">visible projects</span>
        </div>
        <div className="stat">
          <span className="stat-value">—</span>
          <span className="stat-label">running tasks</span>
        </div>
        <div className="stat">
          <span className="stat-value">—</span>
          <span className="stat-label">quota used</span>
        </div>
      </div>
      <div className="panel-grid">
        <PendingPanel
          title="Project cards"
          body="One card per visible project with its running task count and quota bar. Empty state appears for accounts with no membership."
        />
        <PendingPanel
          title="Quota source"
          body="Quota and running counts come from GET /api/v1/projects once the project list page is wired to real authenticated data."
        />
      </div>
    </>
  )
}
