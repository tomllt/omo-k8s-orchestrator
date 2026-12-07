import { describe, expect, test } from "bun:test"
import { renderToString } from "react-dom/server"
import { MemoryRouter } from "react-router-dom"
import { App } from "./App"
import { AuthProvider } from "./auth/AuthProvider"
import type { AuthAdapter } from "./lib/auth-adapter"
import { getAuthState, resolveGuard, setAuthState } from "./lib/auth-core"
import { CONSOLE_ROUTES } from "./routes"

// The route list test mirrors plan task 35's acceptance: eight declared routes,
// each rendering its own page with a visible title.
const adapter: AuthAdapter = {
  configured: true,
  getSession: async () => null,
  onChange: () => () => {},
  signIn: async () => {
    throw new Error("not used")
  },
  signOut: async () => {},
}

setAuthState({
  status: "signed-in",
  session: { accessToken: "test-token", expiresAt: null, user: { id: "u1", email: "route-test@example.test" } },
})

function render(path: string): string {
  return renderToString(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider adapter={adapter}>
        <App />
      </AuthProvider>
    </MemoryRouter>,
  )
}

function samples(): Map<string, string> {
  const params: Record<string, string> = {
    projectId: "proj-1",
    taskId: "task-1",
    templateId: "tmpl-1",
  }
  const out = new Map<string, string>()
  for (const route of CONSOLE_ROUTES) {
    const path = route.path.replace(/:([A-Za-z]+)/g, (_m, key: string) => params[key] ?? "sample")
    out.set(route.path, path)
  }
  return out
}

describe("console routes", () => {
  test("declares exactly the eight PRD 10.1 pages with unique paths", () => {
    expect(CONSOLE_ROUTES).toHaveLength(8)
    const paths = CONSOLE_ROUTES.map((route) => route.path)
    expect(new Set(paths).size).toBe(8)
    for (const route of CONSOLE_ROUTES) {
      expect(route.title.length).toBeGreaterThan(0)
      expect(route.purpose.length).toBeGreaterThan(0)
    }
  })

  test("each route renders its own page title under the authenticated shell", () => {
    for (const [routePath, sample] of samples()) {
      const html = render(sample)
      const route = CONSOLE_ROUTES.find((entry) => entry.path === routePath)!
      expect(html).toContain(`<h1 class="page-title">${route.title}</h1>`)
      expect(html).toContain('aria-label="Console"')
    }
  })

  test("signed-out visitors get no page body and the guard points at login", () => {
    setAuthState({ status: "signed-out", session: null })
    // <Navigate> renders nothing on the server; the guard decision carries the
    // redirect target that the browser router then performs.
    expect(resolveGuard(getAuthState(), "/projects")).toEqual({
      action: "redirect",
      to: "/login?next=%2Fprojects",
    })
    const html = render("/projects")
    expect(html).not.toContain('class="page-title">Projects<')
    expect(html).not.toContain('aria-label="Console"')
  })
})
