import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { TaskDetailPage } from "./TaskDetailPage"

describe("TaskDetailPage event timeline (Task 125)", () => {
  test("renders ordered events and surfaces source_gap & retention_reset banners", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskDetailPage
          events={[
            { v: 1, taskId: "tsk_1", attemptId: null, cursor: 1, type: "task_queued", at: "2026-12-06T00:00:00Z", payload: {} },
            { v: 1, taskId: "tsk_1", attemptId: null, cursor: 5, type: "source_gap", at: "2026-12-06T00:01:00Z", payload: {} },
            { v: 1, taskId: "tsk_1", attemptId: null, cursor: 6, type: "retention_reset", at: "2026-12-06T00:02:00Z", payload: {} },
          ]}
        />
      </MemoryRouter>,
    )
    expect(html).toContain('data-testid="timeline-event-1"')
    expect(html).toContain('data-testid="timeline-event-5"')
    expect(html).toContain('data-testid="source-gap-banner"')
    expect(html).toContain('data-testid="retention-reset-banner"')
  })
})
