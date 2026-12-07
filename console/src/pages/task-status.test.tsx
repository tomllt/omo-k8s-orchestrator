import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { TaskDetailPage } from "./TaskDetailPage"

describe("TaskDetailPage status & commands (Task 124)", () => {
  test("renders cancel_requested awaiting stop proof notice", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskDetailPage status="cancel_requested" version={3} />
      </MemoryRouter>,
    )
    expect(html).toContain("cancel_requested")
    expect(html).toContain('data-testid="awaiting-stop-proof"')
  })

  test("renders classification binding form when needs_classification", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskDetailPage status="needs_classification" templateId={null} />
      </MemoryRouter>,
    )
    expect(html).toContain('aria-label="Bind task classification"')
  })

  test("disables cancel and send buttons on terminal succeeded task", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskDetailPage status="succeeded" />
      </MemoryRouter>,
    )
    expect(html).toContain('disabled=""')
  })
})
