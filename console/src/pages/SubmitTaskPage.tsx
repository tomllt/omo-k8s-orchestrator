import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { routes } from "../routes"

export interface SubmitWizardProps {
  repos?: string[]
  categories?: string[]
  resourceProfiles?: string[]
  maxRunBudgetSec?: number
  idempotencyKey?: string
  retriesReviewId?: string | null
  retriesReviewReason?: string | null
  validationError?: string | null
}

export function SubmitTaskPage({
  repos = ["https://git.example.com/demo.git"],
  categories = ["bugfix", "feature"],
  resourceProfiles = ["small", "medium"],
  maxRunBudgetSec = 1800,
  idempotencyKey = "idem-auto-001",
  retriesReviewId = null,
  retriesReviewReason = null,
  validationError = null,
}: SubmitWizardProps) {
  const { projectId = "demo" } = useParams()

  return (
    <>
      <PageHeader
        eyebrow={`L3 · Submit · ${projectId}`}
        title="Submit task"
        lede="Configure repository baseline, category mapping, tighten-only budget, and idempotency key."
        actions={
          <Link className="button" to={routes.tasks(projectId)}>
            Back to tasks
          </Link>
        }
      />

      {retriesReviewId ? (
        <section className="panel" role="status" data-testid="retry-review-banner">
          <h2>Retrying rejected review {retriesReviewId}</h2>
          <p>Original rejection reason: {retriesReviewReason ?? "See parent task review"}</p>
        </section>
      ) : null}

      {validationError ? (
        <section className="panel" role="alert">
          <p>{validationError}</p>
        </section>
      ) : null}

      <form className="panel" aria-label="Submit task wizard">
        <div className="field">
          <label htmlFor="submit-repo">Repository</label>
          <select id="submit-repo" name="repoUrl" defaultValue={repos[0] ?? ""}>
            {repos.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </div>

        <div className="field">
          <label htmlFor="submit-commit">Base commit (optional)</label>
          <input id="submit-commit" name="baseCommit" type="text" placeholder="Default branch HEAD" />
        </div>

        <div className="field">
          <label htmlFor="submit-category">Category</label>
          <select id="submit-category" name="category" defaultValue={categories[0] ?? ""}>
            <option value="">Unclassified (needs classification)</option>
            {categories.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
        </div>

        <div className="field">
          <label htmlFor="submit-profile">Resource profile</label>
          <select id="submit-profile" name="resourceProfile" defaultValue={resourceProfiles[0] ?? "small"}>
            {resourceProfiles.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </select>
        </div>

        <div className="field">
          <label htmlFor="submit-budget">Run budget (seconds, max {maxRunBudgetSec}s)</label>
          <input
            id="submit-budget"
            name="runBudgetSec"
            type="number"
            min={60}
            max={maxRunBudgetSec}
            defaultValue={Math.min(900, maxRunBudgetSec)}
          />
        </div>

        <div className="field">
          <label htmlFor="submit-description">Task description</label>
          <textarea id="submit-description" name="description" rows={4} required placeholder="Describe the change and acceptance criteria" />
        </div>

        <div className="field">
          <label htmlFor="submit-idempotency">Idempotency key</label>
          <input id="submit-idempotency" name="idempotencyKey" type="text" defaultValue={idempotencyKey} readOnly />
        </div>

        <button type="submit" className="button button-primary">
          Submit task
        </button>
      </form>
    </>
  )
}
