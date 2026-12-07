import { describe, expect, test } from "bun:test"
import { clearSession, getAuthState } from "./auth-core"
import { ConsoleAuthFlow } from "./auth"

describe("ConsoleAuthFlow (Task 45)", () => {
  test("login keeps access token in memory only, refresh rotates via cookie, logout clears", async () => {
    clearSession()
    const calls: { url: string; method?: string; credentials?: RequestCredentials; auth?: string | null }[] = []

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const headers = new Headers(init?.headers)
      calls.push({ url, method: init?.method, credentials: init?.credentials, auth: headers.get("Authorization") })

      if (url.endsWith("/api/v1/auth/login")) {
        return new Response(
          JSON.stringify({ accessToken: "jwt_mem_1", expiresIn: 900, user: { id: "u1", email: "u1@example.com" } }),
          { status: 200 },
        )
      }
      if (url.endsWith("/api/v1/auth/refresh")) {
        return new Response(JSON.stringify({ accessToken: "jwt_mem_2", expiresIn: 900 }), { status: 200 })
      }
      if (url.endsWith("/api/v1/auth/me")) {
        return new Response(JSON.stringify({ id: "u1", email: "u1@example.com" }), { status: 200 })
      }
      if (url.endsWith("/api/v1/auth/logout")) {
        return new Response(null, { status: 204 })
      }
      return new Response("not found", { status: 404 })
    }) as unknown as typeof fetch

    const flow = new ConsoleAuthFlow({ fetchImpl: mockFetch })
    const session = await flow.login({ email: "u1@example.com", password: "correct-horse-battery-staple" })
    expect(session.accessToken).toBe("jwt_mem_1")
    expect(getAuthState().status).toBe("signed-in")
    expect(flow.guardPath("/projects")).toEqual({ action: "allow" })

    const rotated = await flow.refresh()
    expect(rotated?.accessToken).toBe("jwt_mem_2")
    expect(calls.every((c) => c.credentials === "include")).toBe(true)

    await flow.logout()
    expect(getAuthState().status).toBe("signed-out")
    expect(flow.guardPath("/projects")).toEqual({ action: "redirect", to: "/login?next=%2Fprojects" })
  })
})
