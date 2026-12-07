import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { TASK_STATUSES } from "../lib/contract"
import { TaskListPage } from "./TaskListPage"

describe("TaskListPage (Task 122)", () => {
  test("renders status filter chips for all frozen statuses and queue position", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskListPage
          tasks={[
            {
              id: "tsk_q1",
              projectId: "proj-1",
              category: "bugfix",
              status: "queued",
              queueReason: "repo_lock",
              queuePosition: 3,
              createdAt: "2026-12-06T00:00:00Z",
            },
          ]}
        />
      </MemoryRouter>,
    )
    for (const st of TASK_STATUSES) {
      expect(html).toContain(`>${st}<`)
    }
    expect(html).toContain("repo_lock (#3)")
  })

  test("renders empty state when filter matches no tasks", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskListPage tasks={[]} selectedStatus="running" />
      </MemoryRouter>,
    )
    expect(html).toContain('data-testid="tasks-empty"')
  })
})
