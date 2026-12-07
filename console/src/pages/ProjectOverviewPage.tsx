import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { routes } from "../routes"

export interface ProjectMemberItem {
  userId: string
  role: "owner" | "submitter" | "reviewer"
}

export interface TemplateMappingItem {
  category: string
  templateId: string
  templateVersion: string
}

export interface ProjectOverviewPageProps {
  projectName?: string
  maxConcurrency?: number
  runningCount?: number
  members?: ProjectMemberItem[]
  mappings?: TemplateMappingItem[]
}

export function ProjectOverviewPage({
  projectName,
  maxConcurrency = 4,
  runningCount = 1,
  members = [{ userId: "u_owner", role: "owner" }],
  mappings = [{ category: "bugfix", templateId: "tpl-standard", templateVersion: "v3" }],
}: ProjectOverviewPageProps) {
  const { projectId = "demo" } = useParams()
  const displayName = projectName ?? projectId

  return (
    <>
      <PageHeader
        eyebrow={`L2 · Project · ${displayName}`}
        title="Project overview"
        lede="Concurrency quota, mapped templates, and project members."
        actions={
          <Link className="button button-primary" to={routes.newTask(projectId)}>
            Submit task
          </Link>
        }
      />

      <div className="stat-grid" aria-live="polite">
        <div className="stat">
          <span className="stat-value">
            {runningCount}/{maxConcurrency}
          </span>
          <span className="stat-label">active concurrency</span>
        </div>
        <div className="stat">
          <span className="stat-value">{mappings.length}</span>
          <span className="stat-label">mapped categories</span>
        </div>
        <div className="stat">
          <span className="stat-value">{members.length}</span>
          <span className="stat-label">project members</span>
        </div>
      </div>

      <div className="panel-grid">
        <section className="panel" aria-label="Mapped templates">
          <h2>Template mappings</h2>
          <ul>
            {mappings.map((m) => (
              <li key={m.category}>
                <strong>{m.category}</strong> →{" "}
                <Link to={routes.template(m.templateId)}>
                  {m.templateId} ({m.templateVersion})
                </Link>
              </li>
            ))}
          </ul>
        </section>

        <section className="panel" aria-label="Project members">
          <h2>Members</h2>
          <ul>
            {members.map((m) => (
              <li key={m.userId}>
                <code>{m.userId}</code> — <span>{m.role}</span>
              </li>
            ))}
          </ul>
        </section>
      </div>
    </>
  )
}
