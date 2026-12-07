import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { TaskDetailPage } from "./TaskDetailPage"

describe("TaskDetailPage 4-segment diagnostics (Task 126)", () => {
  test("renders em-dash for null unstarted segments (never 0ms) and shows imagePullFailure", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskDetailPage
          status="failed_start"
          diagnostics={{
            taskId: "tsk_img",
            status: "failed_start",
            terminalReason: "image_pull_failed",
            awaitingStopProof: false,
            errorSummary: "ErrImagePull: redacted",
            errorTruncated: true,
            segments: {
              queue: { name: "queue", startedAt: "2026-12-06T00:00:00Z", endedAt: "2026-12-06T00:00:02Z", durationMs: 2000 },
              start: {
                name: "start",
                startedAt: "2026-12-06T00:00:02Z",
                endedAt: null,
                durationMs: null,
                imagePullFailure: {
                  image: "registry.local/worker:bad",
                  container: "worker",
                  reason: "ErrImagePull: denied",
                },
              },
              run: { name: "run", startedAt: null, endedAt: null, durationMs: null },
              external: { name: "external", startedAt: null, endedAt: null, durationMs: null },
            },
          }}
        />
      </MemoryRouter>,
    )
    expect(html).toContain("2.0s")
    expect(html).toContain('data-testid="diag-dur-run">—</p>')
    expect(html).toContain('data-testid="diag-dur-external">—</p>')
    expect(html).toContain('data-testid="image-pull-failure"')
    expect(html).toContain("registry.local/worker:bad")
    expect(html).toContain("truncated at 4KB")
  })
})
