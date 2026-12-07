import { describe, expect, test } from "bun:test"
import {
  clearSession,
  getAuthState,
  resolveGuard,
  sanitizeNextPath,
  setAuthState,
} from "./auth-core"

const signedIn = {
  status: "signed-in" as const,
  session: { accessToken: "t", expiresAt: null, user: { id: "u", email: "u@example.test" } },
}

describe("route guard", () => {
  test("waits while the stored session is still being restored", () => {
    setAuthState({ status: "loading", session: null })
    expect(resolveGuard(getAuthState(), "/projects")).toEqual({ action: "wait" })
  })

  test("redirects a signed-out visitor to login with the requested route", () => {
    clearSession()
    expect(resolveGuard(getAuthState(), "/projects/p1/tasks/t1")).toEqual({
      action: "redirect",
      to: "/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1",
    })
  })

  test("allows a signed-in session and keeps it on the login page away", () => {
    setAuthState(signedIn)
    expect(resolveGuard(getAuthState(), "/settings")).toEqual({ action: "allow" })
    expect(resolveGuard(getAuthState(), "/login")).toEqual({ action: "redirect", to: "/projects" })
  })

  test("treats an unconfigured deployment as signed out but still renders login", () => {
    setAuthState({ status: "unconfigured", session: null })
    expect(resolveGuard(getAuthState(), "/login")).toEqual({ action: "allow" })
    expect(resolveGuard(getAuthState(), "/projects")).toMatchObject({ action: "redirect" })
  })
})

describe("next parameter", () => {
  test("keeps same-origin absolute paths", () => {
    expect(sanitizeNextPath("/projects/p1/tasks/t1?tab=timeline")).toBe(
      "/projects/p1/tasks/t1?tab=timeline",
    )
    expect(sanitizeNextPath("/approvals")).toBe("/approvals")
    expect(sanitizeNextPath("/projects#recent")).toBe("/projects#recent")
  })

  test("rejects protocol-relative, backslash and scheme-carrying values", () => {
    expect(sanitizeNextPath("//evil.example/approvals")).toBe("/projects")
    expect(sanitizeNextPath("///evil.example")).toBe("/projects")
    expect(sanitizeNextPath("/\\\\evil.example")).toBe("/projects")
    expect(sanitizeNextPath("\\\\evil.example")).toBe("/projects")
    expect(sanitizeNextPath("https://evil.example/approvals")).toBe("/projects")
    expect(sanitizeNextPath("javascript:alert(1)")).toBe("/projects")
    expect(sanitizeNextPath("/redirect?to=https://evil.example")).toBe("/projects")
    expect(sanitizeNextPath(" /projects")).toBe("/projects")
    expect(sanitizeNextPath("/projects\u0000evil")).toBe("/projects")
  })

  test("falls back to /projects for missing or unusable values", () => {
    expect(sanitizeNextPath(null)).toBe("/projects")
    expect(sanitizeNextPath(undefined)).toBe("/projects")
    expect(sanitizeNextPath("")).toBe("/projects")
    expect(sanitizeNextPath("projects")).toBe("/projects")
    expect(sanitizeNextPath("//evil", "/approvals")).toBe("/approvals")
  })
})
