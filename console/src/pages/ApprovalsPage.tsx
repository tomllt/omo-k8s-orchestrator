import { Link } from "react-router-dom"
import { PageHeader } from "../components/PageHeader"
import { routes } from "../routes"

export interface ReviewQueueItem {
  taskId: string
  projectId: string
  summary: string
  status: "awaiting_review" | "accepted" | "rejected"
  reviewId?: string
  rejectionReason?: string | null
  expiresAt?: string
}

export interface ApprovalsPageProps {
  items?: ReviewQueueItem[]
  viewerRole?: "reviewer" | "submitter" | "owner"
}

const DEFAULT_ITEMS: ReviewQueueItem[] = [
  {
    taskId: "tsk_review_1",
    projectId: "demo",
    summary: "Fix retry backoff jitter in scheduler",
    status: "awaiting_review",
    expiresAt: "2026-12-07T00:00:00Z",
  },
]

export function ApprovalsPage({ items = DEFAULT_ITEMS, viewerRole = "reviewer" }: ApprovalsPageProps) {
  return (
    <>
      <PageHeader
        eyebrow="L3 · Operations · Review & Approvals"
        title="Approval center"
        lede="Review succeeded task deliverables, record accept/reject decisions, or spawn linked retries."
      />

      <section className="panel" aria-label="Review queue" aria-live="polite">
        {items.length === 0 ? (
          <p data-testid="reviews-empty">No tasks are currently awaiting review.</p>
        ) : (
          <ul className="review-list">
            {items.map((item) => (
              <li key={item.taskId} className="review-card" data-testid={`review-item-${item.taskId}`}>
                <div>
                  <h2>
                    <Link to={routes.task(item.projectId, item.taskId)}>{item.taskId}</Link>
                  </h2>
                  <p>{item.summary}</p>
                  <span className="badge">{item.status}</span>
                  {item.rejectionReason ? (
                    <p data-testid={`rejection-reason-${item.taskId}`}>Rejection reason: {item.rejectionReason}</p>
                  ) : null}
                </div>

                {item.status === "awaiting_review" && viewerRole === "reviewer" ? (
                  <form aria-label={`Review decision for ${item.taskId}`}>
                    <label htmlFor={`reason-${item.taskId}`}>Rejection reason (required when rejecting)</label>
                    <input id={`reason-${item.taskId}`} name="reason" type="text" placeholder="Explain what must change" />
                    <button type="submit" className="button button-primary">
                      Accept
                    </button>
                    <button type="button" className="button">
                      Reject
                    </button>
                  </form>
                ) : null}

                {item.status === "rejected" && (viewerRole === "submitter" || viewerRole === "owner") && item.reviewId ? (
                  <Link
                    className="button button-primary"
                    to={`${routes.newTask(item.projectId)}?retriesReviewId=${encodeURIComponent(item.reviewId)}`}
                  >
                    Retry from rejected review
                  </Link>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </section>
    </>
  )
}
