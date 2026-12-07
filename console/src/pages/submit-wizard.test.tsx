import { describe, expect, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { SubmitTaskPage } from "./SubmitTaskPage"

describe("SubmitTaskPage wizard (Task 34)", () => {
  test("renders repo, category, tighten-only budget ceiling, and idempotency key", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <SubmitTaskPage
          repos={["https://git.example.com/a.git"]}
          categories={["bugfix", "refactor"]}
          maxRunBudgetSec={1200}
          idempotencyKey="idem-xyz-99"
        />
      </MemoryRouter>,
    )
    expect(html).toContain("https://git.example.com/a.git")
    expect(html).toContain("max 1200s")
    expect(html).toContain("idem-xyz-99")
    expect(html).toContain('aria-label="Submit task wizard"')
  })

  test("renders linked retry banner when retrying a rejected review", () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <SubmitTaskPage retriesReviewId="rev_42" retriesReviewReason="Add edge-case coverage" />
      </MemoryRouter>,
    )
    expect(html).toContain('data-testid="retry-review-banner"')
    expect(html).toContain("rev_42")
    expect(html).toContain("Add edge-case coverage")
  })
})
