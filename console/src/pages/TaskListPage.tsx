import { Link, useParams } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { TASK_STATUSES, type TaskStatus } from "../lib/contract"
import { routes } from "../routes"

export interface TaskListItem {
  id: string
  projectId: string
  category: string | null
  status: TaskStatus
  queueReason?: string | null
  queuePosition?: number | null
  createdAt: string
}

export interface TaskListPageProps {
  tasks?: TaskListItem[]
  selectedStatus?: TaskStatus | "all"
  page?: number
  hasMore?: boolean
}

const DEFAULT_TASKS: TaskListItem[] = [
  {
    id: "tsk_demo_1",
    projectId: "demo",
    category: "bugfix",
    status: TASK_STATUSES[1]!,
    queueReason: "project_concurrency_limit",
    queuePosition: 2,
    createdAt: "2026-12-06T12:00:00Z",
  },
]

export function TaskListPage({
  tasks = DEFAULT_TASKS,
  selectedStatus = "all",
  page = 1,
  hasMore = false,
}: TaskListPageProps) {
  const { projectId = "demo" } = useParams()
  const filtered = selectedStatus === "all" ? tasks : tasks.filter((t) => t.status === selectedStatus)

  return (
    <>
      <PageHeader
        eyebrow={`L2 · Tasks · ${projectId}`}
        title="Task list"
        lede="Filter tasks by frozen lifecycle status, classification, and queue reason."
        actions={
          <Link className="button button-primary" to={routes.newTask(projectId)}>
            Submit task
          </Link>
        }
      />

      <section className="panel" aria-label="Status filters">
        <div className="filter-bar" role="group" aria-label="Filter by status">
          <button type="button" className="chip" aria-pressed={selectedStatus === "all"}>
            All ({tasks.length})
          </button>
          {TASK_STATUSES.map((st) => (
            <button key={st} type="button" className="chip" aria-pressed={selectedStatus === st}>
              {st}
            </button>
          ))}
        </div>
      </section>

      <section className="panel" aria-live="polite">
        {filtered.length === 0 ? (
          <p data-testid="tasks-empty">No tasks match the current filter.</p>
        ) : (
          <table>
            <thead>
              <tr>
                <th scope="col">Task</th>
                <th scope="col">Category</th>
                <th scope="col">Status</th>
                <th scope="col">Queue reason</th>
                <th scope="col">Created</th>
              </tr>
            </thead>
            <tbody>
              {filtered.map((task) => (
                <tr key={task.id}>
                  <td>
                    <Link to={routes.task(projectId, task.id)}>{task.id}</Link>
                  </td>
                  <td>{task.category ?? "needs classification"}</td>
                  <td>
                    <span className="badge">{task.status}</span>
                  </td>
                  <td>
                    {task.queueReason
                      ? `${task.queueReason}${task.queuePosition ? ` (#${task.queuePosition})` : ""}`
                      : "—"}
                  </td>
                  <td>{task.createdAt}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}

        <nav aria-label="Task pagination" className="pagination">
          <span>Page {page}</span>
          <button type="button" disabled={page <= 1}>
            Previous
          </button>
          <button type="button" disabled={!hasMore}>
            Next
          </button>
        </nav>
      </section>
    </>
  )
}
