import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { App } from "../App"
import { AuthProvider } from "../auth/AuthProvider"
import type { AuthAdapter } from "../lib/auth-adapter"
import { setAuthState } from "../lib/auth-core"
import { CONSOLE_ROUTES } from "../routes"

const adapter: AuthAdapter = {
  configured: true,
  getSession: async () => null,
  onChange: () => () => {},
  signIn: async () => {
    throw new Error("unused")
  },
  signOut: async () => {},
}

describe("Console navigation & zero placeholders (Task 123)", () => {
  test("all 8 PRD routes render real content with navigation landmarks and zero PendingPanel text", () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "nav-tok", expiresAt: null, user: { id: "u1", email: "nav@example.com" } },
    })

    const params: Record<string, string> = { projectId: "proj-1", taskId: "tsk-1", templateId: "tpl-1" }
    for (const route of CONSOLE_ROUTES) {
      const url = route.path.replace(/:([A-Za-z]+)/g, (_m, k: string) => params[k] ?? "x")
      const html = renderToString(
        <MemoryRouter initialEntries={[url]}>
          <AuthProvider adapter={adapter}>
            <App />
          </AuthProvider>
        </MemoryRouter>,
      )
      expect(html).toContain(`<h1 class="page-title">${route.title}</h1>`)
      expect(html).toContain('aria-label="Console"')
      expect(html).not.toContain("Data wiring lands")
      expect(html).not.toContain("PendingPanel")
    }
  })
})
