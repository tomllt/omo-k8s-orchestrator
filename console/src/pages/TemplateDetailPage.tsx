import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { routes } from "../routes"

export interface TemplateSpecView {
  id: string
  version: string
  schemaVersion: number
  validated: boolean
  contentHash: string
  limits: {
    maxRunBudgetSec: number
    maxCpuMillicores: number
    maxMemoryMb: number
  }
  tools: string[]
  steps: string[]
  impactList: string[]
}

export interface TemplateDetailPageProps {
  template?: TemplateSpecView
}

const DEFAULT_TEMPLATE: TemplateSpecView = {
  id: "tpl-standard",
  version: "v3",
  schemaVersion: 3,
  validated: true,
  contentHash: "sha256:9f86d081884c7d65",
  limits: {
    maxRunBudgetSec: 1800,
    maxCpuMillicores: 4000,
    maxMemoryMb: 8192,
  },
  tools: ["git", "go", "bun", "pytest"],
  steps: ["checkout", "plan", "implement", "verify", "publish_artifacts"],
  impactList: ["workspace:write", "git:diff"],
}

export function TemplateDetailPage({ template }: TemplateDetailPageProps) {
  const { templateId = "tpl-standard" } = useParams()
  const spec = template ?? { ...DEFAULT_TEMPLATE, id: templateId }

  return (
    <>
      <PageHeader
        eyebrow={`L3 · Template · ${spec.id}@${spec.version}`}
        title="Template detail"
        lede="Immutable v3 template specification, tighten-only limits, tool allowlist, and impact list."
        actions={
          <Link className="button" to={routes.projects()}>
            Back to projects
          </Link>
        }
      />

      <div className="stat-grid">
        <div className="stat">
          <span className="stat-value">v{spec.schemaVersion}</span>
          <span className="stat-label">{spec.validated ? "validated schema" : "unvalidated"}</span>
        </div>
        <div className="stat">
          <span className="stat-value">{spec.limits.maxRunBudgetSec}s</span>
          <span className="stat-label">max run budget</span>
        </div>
        <div className="stat">
          <span className="stat-value">
            {spec.limits.maxCpuMillicores}m / {spec.limits.maxMemoryMb}MB
          </span>
          <span className="stat-label">CPU / memory ceiling</span>
        </div>
      </div>

      <div className="panel-grid">
        <section className="panel" aria-label="Execution steps">
          <h2>Execution steps</h2>
          <ol>
            {spec.steps.map((step) => (
              <li key={step}>{step}</li>
            ))}
          </ol>
        </section>

        <section className="panel" aria-label="Tool allowlist and hash">
          <h2>Tool allowlist &amp; integrity</h2>
          <p>
            Content hash: <code>{spec.contentHash}</code>
          </p>
          <ul>
            {spec.tools.map((tool) => (
              <li key={tool}>
                <code>{tool}</code>
              </li>
            ))}
          </ul>
          <h3>Impact list</h3>
          <ul>
            {spec.impactList.map((imp) => (
              <li key={imp}>{imp}</li>
            ))}
          </ul>
        </section>
      </div>
    </>
  )
}
