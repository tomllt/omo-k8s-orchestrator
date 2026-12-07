import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { ApprovalsPage } from "./ApprovalsPage"

describe("ApprovalsPage review center (Task 127)", () => {
  test("renders reviewer accept/reject form for awaiting_review tasks", () => {
    const html = renderToString(
      <MemoryRouter>
        <ApprovalsPage
          viewerRole="reviewer"
          items={[
            {
              taskId: "tsk_rev_1",
              projectId: "proj-1",
              summary: "Add RBAC audit coverage",
              status: "awaiting_review",
            },
          ]}
        />
      </MemoryRouter>,
    )
    expect(html).toContain("Accept")
    expect(html).toContain("Reject")
    expect(html).toContain("Rejection reason (required when rejecting)")
  })

  test("renders submitter retry link for rejected reviews without reviewer controls", () => {
    const html = renderToString(
      <MemoryRouter>
        <ApprovalsPage
          viewerRole="submitter"
          items={[
            {
              taskId: "tsk_rev_2",
              projectId: "proj-1",
              summary: "Fix pagination edge case",
              status: "rejected",
              reviewId: "rev_99",
              rejectionReason: "Missing limit=501 test",
            },
          ]}
        />
      </MemoryRouter>,
    )
    expect(html).toContain("Missing limit=501 test")
    expect(html).toContain("Retry from rejected review")
    expect(html).toContain("retriesReviewId=rev_99")
    expect(html).not.toContain(">Accept<")
  })
})
