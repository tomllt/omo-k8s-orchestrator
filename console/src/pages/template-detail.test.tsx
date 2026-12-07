import { describe, expect, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { TemplateDetailPage } from "./TemplateDetailPage"

describe("TemplateDetailPage (Task 35)", () => {
  test("renders v3 schema limits, content hash, steps, tools, and impact list", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <TemplateDetailPage
          template={{
            id: "tpl-go-ci",
            version: "v3.2",
            schemaVersion: 3,
            validated: true,
            contentHash: "sha256:deadbeef",
            limits: { maxRunBudgetSec: 900, maxCpuMillicores: 2000, maxMemoryMb: 4096 },
            tools: ["go", "git"],
            steps: ["checkout", "test"],
            impactList: ["workspace:write"],
          }}
        />
      </MemoryRouter>,
    )
    expect(html).toContain("tpl-go-ci@v3.2")
    expect(html).toContain("900s")
    expect(html).toContain("2000m / 4096MB")
    expect(html).toContain("sha256:deadbeef")
    expect(html).toContain("workspace:write")
  })
})
