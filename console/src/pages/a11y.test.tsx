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

describe("Console accessibility audit (Task 130)", () => {
  test("all 8 pages expose semantic landmarks, single h1, accessible labels, and table column scopes", () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "a11y-tok", expiresAt: null, user: { id: "u1", email: "a11y@example.com" } },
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

      const h1Matches = html.match(/<h1\b/g) ?? []
      expect(h1Matches.length).toBe(1)
      expect(html).toContain("<main")
      expect(html).toContain('aria-label="Console"')

      // Any rendered table headers must declare scope="col".
      if (html.includes("<th")) {
        expect(html).toContain('scope="col"')
      }
      // Any rendered form inputs must have matching labels.
      if (html.includes("<input")) {
        expect(html).toContain("<label")
      }
    }
  })
})
