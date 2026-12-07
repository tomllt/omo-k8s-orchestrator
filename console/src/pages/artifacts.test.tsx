import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { TaskDetailPage } from "./TaskDetailPage"

describe("TaskDetailPage artifacts panel (Task 129)", () => {
  test("renders verified patch/report artifacts with sha256, presigned download, and 410 expired state", () => {
    const html = renderToString(
      <MemoryRouter>
        <TaskDetailPage
          artifacts={[
            {
              id: "art_1",
              kind: "patch",
              sha256: "abc123def456",
              bytes: 2048,
              downloadUrl: "https://storage.local/presigned?ttl=900",
            },
            {
              id: "art_2",
              kind: "report",
              sha256: "fff999000111",
              bytes: 512,
              expired: true,
            },
          ]}
        />
      </MemoryRouter>,
    )
    expect(html).toContain("abc123def456")
    expect(html).toContain("2.0 KB")
    expect(html).toContain("Download (15m URL)")
    expect(html).toContain('data-testid="artifact-expired-art_2"')
  })
})
