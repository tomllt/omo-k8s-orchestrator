import { describe, expect, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { ProjectsPage } from "./ProjectsPage"

describe("ProjectsPage (Task 33)", () => {
  test("renders visible project cards with running count and quota progressbar", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ProjectsPage
          projects={[
            {
              id: "proj-alpha",
              name: "Alpha Core",
              org: "core-eng",
              trustDomain: "prod-west",
              status: "active",
              maxConcurrency: 4,
              runningCount: 2,
            },
          ]}
        />
      </MemoryRouter>,
    )
    expect(html).toContain("Alpha Core")
    expect(html).toContain("Running 2 / 4 (50%)")
    expect(html).toContain('role="progressbar"')
    expect(html).not.toContain("PendingPanel")
  })

  test("renders empty state for accounts with zero project memberships", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ProjectsPage projects={[]} />
      </MemoryRouter>,
    )
    expect(html).toContain("data-testid=\"projects-empty\"")
    expect(html).toContain("No projects assigned")
  })
})
