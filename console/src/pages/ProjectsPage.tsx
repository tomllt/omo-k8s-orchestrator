import { Link } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { routes } from "../routes"

export interface ProjectSummary {
  id: string
  name: string
  org: string
  trustDomain: string
  status: string
  maxConcurrency: number
  runningCount: number
}

export interface ProjectsPageProps {
  projects?: ProjectSummary[]
  loading?: boolean
  error?: string | null
}

const DEFAULT_PROJECTS: ProjectSummary[] = [
  {
    id: "demo",
    name: "Demo Platform",
    org: "platform-eng",
    trustDomain: "prod-east",
    status: "active",
    maxConcurrency: 4,
    runningCount: 1,
  },
]

export function ProjectsPage({ projects = DEFAULT_PROJECTS, loading = false, error = null }: ProjectsPageProps) {
  const totalRunning = projects.reduce((sum, p) => sum + p.runningCount, 0)
  const totalQuota = projects.reduce((sum, p) => sum + p.maxConcurrency, 0)
  const quotaPct = totalQuota > 0 ? Math.round((totalRunning / totalQuota) * 100) : 0

  return (
    <>
      <PageHeader
        eyebrow="L1 · Projects"
        title="Projects"
        lede="Visible projects with live running task counts and concurrency quota usage."
        actions={
          projects.length > 0 ? (
            <Link className="button button-primary" to={routes.newTask(projects[0]!.id)}>
              Submit task
            </Link>
          ) : null
        }
      />

      <div className="stat-grid" aria-live="polite">
        <div className="stat">
          <span className="stat-value">{projects.length}</span>
          <span className="stat-label">visible projects</span>
        </div>
        <div className="stat">
          <span className="stat-value">{totalRunning}</span>
          <span className="stat-label">running tasks</span>
        </div>
        <div className="stat">
          <span className="stat-value">{totalQuota > 0 ? `${totalRunning}/${totalQuota} (${quotaPct}%)` : "0/0"}</span>
          <span className="stat-label">quota used</span>
        </div>
      </div>

      {error ? (
        <section className="panel" role="alert">
          <h2>Unable to load projects</h2>
          <p>{error}</p>
        </section>
      ) : loading ? (
        <section className="panel" aria-busy="true">
          <p>Loading visible projects…</p>
        </section>
      ) : projects.length === 0 ? (
        <section className="panel" data-testid="projects-empty">
          <h2>No projects assigned</h2>
          <p>Your account is not a member of any active project yet. Ask a project owner to grant access.</p>
        </section>
      ) : (
        <section className="panel-grid" aria-label="Visible projects">
          {projects.map((proj) => {
            const pct = proj.maxConcurrency > 0 ? Math.min(100, Math.round((proj.runningCount / proj.maxConcurrency) * 100)) : 0
            return (
              <article key={proj.id} className="panel" data-testid={`project-card-${proj.id}`}>
                <header>
                  <h2>{proj.name}</h2>
                  <span className="badge">{proj.status}</span>
                </header>
                <p>
                  Org: <strong>{proj.org}</strong> · Domain: <strong>{proj.trustDomain}</strong>
                </p>
                <div className="quota-meter" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} aria-label={`${proj.name} quota usage`}>
                  <span>
                    Running {proj.runningCount} / {proj.maxConcurrency} ({pct}%)
                  </span>
                </div>
                <div className="card-actions">
                  <Link className="button" to={routes.project(proj.id)}>
                    Overview
                  </Link>
                  <Link className="button" to={routes.tasks(proj.id)}>
                    Tasks
                  </Link>
                  <Link className="button button-primary" to={routes.newTask(proj.id)}>
                    New task
                  </Link>
                </div>
              </article>
            )
          })}
        </section>
      )}
    </>
  )
}
