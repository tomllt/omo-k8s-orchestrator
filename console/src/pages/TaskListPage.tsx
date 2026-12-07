import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { PendingPanel } from "../components/PendingPanel"
import { routes } from "../routes"
import { TERMINAL_TASK_STATUSES, TASK_STATUSES } from "../lib/contract"

// Filter chips come from the generated contract so the console never keeps its
// own copy of the task-status vocabulary.
const FILTERS = [
  { key: "all", label: "all statuses" },
  ...TASK_STATUSES.map((status) => ({ key: status, label: status })),
]

export function TaskListPage() {
  const { projectId = "unknown" } = useParams()

  return (
    <>
      <PageHeader
        eyebrow={`L2 · Tasks in ${projectId}`}
        title="Task list"
        lede="Filter by status, classification and time. Queue reasons and estimated position stay visible in the row, never hidden in a tooltip."
        actions={
          <Link className="button button-primary" to={routes.newTask(projectId)}>
            Submit task
          </Link>
        }
      />
      <div className="panel">
        <div className="panel-head">
          <h2 className="panel-title">Filters</h2>
          <span className="panel-note">status · classification · time</span>
        </div>
        <div className="chip-row">
          {FILTERS.map((filter) => (
            <span
              key={filter.key}
              className={filter.key === "all" ? "badge badge-accent" : "badge"}
            >
              {filter.label}
            </span>
          ))}
        </div>
        <p className="panel-note">
          terminal states: {TERMINAL_TASK_STATUSES.join(" · ")}
        </p>
        <PendingPanel
          title="Task rows"
          body="Each row carries state, classification, created time, queue reason and queue position. Filtering is wired when the list page lands."
        />
      </div>
    </>
  )
}
