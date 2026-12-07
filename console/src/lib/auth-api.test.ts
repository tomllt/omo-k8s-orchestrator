import { beforeEach, describe, expect, test } from "bun:test"
import { createAuthAdapter } from "./auth-api"
import {
  SESSION_ACTIVITY_KEY,
  SESSION_EXPIRED_NOTICE,
  getAuthState,
  rememberSessionActivity,
  resolveGuard,
  sessionAuthState,
  setAuthState,
  type AuthSession,
} from "./auth-core"

const NOW = 1_800_000_000_000
const USER = { id: "u-1", email: "operator@example.test" }
const LOGIN_URL = "https://cp.example.test/api/v1/auth/login"
const REFRESH_URL = "https://cp.example.test/api/v1/auth/refresh"
const LOGOUT_URL = "https://cp.example.test/api/v1/auth/logout"
const ME_URL = "https://cp.example.test/api/v1/auth/me"

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
}

function unauthorized(): Response {
  return jsonResponse(401, {
    error: {
      code: "unauthenticated",
      message: "Authentication required",
      details: {},
      requestId: "req-1",
    },
  })
}

function base64Url(value: string): string {
  return btoa(value).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "")
}

function jwtWithExp(exp: number): string {
  const header = base64Url(JSON.stringify({ alg: "EdDSA", typ: "JWT" }))
  const payload = base64Url(JSON.stringify({ exp }))
  return `${header}.${payload}.signature`
}

interface FetchCall {
  url: string
  init: RequestInit
}

type StorageName = "localStorage" | "sessionStorage"

// A storage spy proves the adapter never persists a token. Any setItem would
// show up in writes, so the assertions fail if localStorage/sessionStorage
// storage ever comes back.
function installStorageSpy(
  name: StorageName,
  writes: Array<[string, string]>,
): () => void {
  const globals = globalThis as unknown as Record<string, unknown>
  const previous = Object.getOwnPropertyDescriptor(globalThis, name)
  const values = new Map<string, string>()
  const fake = {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      writes.push([key, value])
      values.set(key, value)
    },
    removeItem: (key: string) => {
      values.delete(key)
    },
    clear: () => values.clear(),
    key: (index: number) => [...values.keys()][index] ?? null,
    get length() {
      return values.size
    },
  }
  Object.defineProperty(globals, name, {
    value: fake,
    configurable: true,
    writable: true,
  })
  return () => {
    if (previous) Object.defineProperty(globals, name, previous)
    else delete globals[name]
  }
}

function installBothStorageSpies(): {
  writes: Array<[string, string]>
  restore: () => void
} {
  const writes: Array<[string, string]> = []
  const restoreLocal = installStorageSpy("localStorage", writes)
  const restoreSession = installStorageSpy("sessionStorage", writes)
  return {
    writes,
    restore: () => {
      restoreSession()
      restoreLocal()
    },
  }
}

beforeEach(() => {
  setAuthState({ status: "loading", session: null })
})

describe("control-plane auth adapter", () => {
  test("sign-in posts credentials to /api/v1/auth/login and keeps tokens in memory only", async () => {
    const storage = installBothStorageSpies()
    try {
      const calls: FetchCall[] = []
      const adapter = createAuthAdapter({
        baseUrl: "https://cp.example.test/",
        now: () => NOW,
        autoRefresh: false,
        fetchImpl: async (url, init) => {
          calls.push({ url, init })
          return jsonResponse(200, {
            accessToken: "access-1",
            // Deliberately present: the adapter must ignore it and rely on the
            // httpOnly cookie instead of persisting a refresh token.
            refreshToken: "refresh-1",
            user: USER,
          })
        },
      })

      const session = await adapter.signIn("operator@example.test", "secret")

      expect(session).toEqual({
        accessToken: "access-1",
        expiresAt: null,
        user: USER,
      })
      expect(session).not.toHaveProperty("refreshToken")
      expect(JSON.stringify(session)).not.toContain("refresh-1")
      const first = calls[0]
      if (!first) throw new Error("expected a login request")
      expect(first.url).toBe(LOGIN_URL)
      expect(first.init.method).toBe("POST")
      expect(first.init.credentials).toBe("include")
      expect(new Headers(first.init.headers).get("Cookie")).toBeNull()
      expect(JSON.parse(String(first.init.body))).toEqual({
        email: "operator@example.test",
        password: "secret",
      })
      // The only stored value is the non-secret per-tab activity marker. No
      // access or refresh token is written anywhere.
      expect(storage.writes).toEqual([[SESSION_ACTIVITY_KEY, "1"]])
      expect(JSON.stringify(storage.writes)).not.toContain("access-1")
      expect(JSON.stringify(storage.writes)).not.toContain("refresh-1")
    } finally {
      storage.restore()
    }
  })

  test("reads the access JWT exp claim for refresh scheduling", async () => {
    const storage = installBothStorageSpies()
    try {
      const expSeconds = Math.floor(NOW / 1000) + 900
      const adapter = createAuthAdapter({
        baseUrl: "https://cp.example.test",
        now: () => NOW,
        autoRefresh: false,
        fetchImpl: async () =>
          jsonResponse(200, { accessToken: jwtWithExp(expSeconds), user: USER }),
      })

      const session = await adapter.signIn("operator@example.test", "secret")

      expect(session.expiresAt).toBe(expSeconds * 1000)
      expect(storage.writes.every(([key]) => key === SESSION_ACTIVITY_KEY)).toBe(true)
    } finally {
      storage.restore()
    }
  })

  test("a reload rotates the cookie and then restores the user through /auth/me", async () => {
    const calls: FetchCall[] = []
    const adapter = createAuthAdapter({
      baseUrl: "https://cp.example.test",
      now: () => NOW,
      autoRefresh: false,
      fetchImpl: async (url, init) => {
        calls.push({ url, init })
        if (url === REFRESH_URL) {
          return jsonResponse(200, {
            accessToken: "access-2",
            refreshToken: "refresh-2",
          })
        }
        if (url === ME_URL) {
          return jsonResponse(200, { user: { id: "u-1", email: "fresh@example.test" } })
        }
        throw new Error(`unexpected request to ${url}`)
      },
    })

    const session = await adapter.getSession()

    expect(calls.map((call) => call.url)).toEqual([REFRESH_URL, ME_URL])
    const refresh = calls[0]
    if (!refresh) throw new Error("expected a refresh request")
    expect(refresh.init.method).toBe("POST")
    expect(refresh.init.credentials).toBe("include")
    expect(refresh.init.body).toBeUndefined()
    expect(new Headers(refresh.init.headers).get("Authorization")).toBeNull()
    expect(new Headers(refresh.init.headers).get("Cookie")).toBeNull()

    const me = calls[1]
    if (!me) throw new Error("expected a me request")
    expect(me.init.method).toBe("GET")
    expect(new Headers(me.init.headers).get("Authorization")).toBe(
      "Bearer access-2",
    )
    expect(session).toEqual({
      accessToken: "access-2",
      expiresAt: null,
      user: { id: "u-1", email: "fresh@example.test" },
    })
  })

  test("refresh rotates the access token without sending a refresh-token body", async () => {
    const storage = installBothStorageSpies()
    try {
      const calls: FetchCall[] = []
      const adapter = createAuthAdapter({
        baseUrl: "https://cp.example.test",
        now: () => NOW,
        autoRefresh: false,
        fetchImpl: async (url, init) => {
          calls.push({ url, init })
          if (url === LOGIN_URL) {
            return jsonResponse(200, {
              accessToken: "access-1",
              refreshToken: "refresh-1",
              user: USER,
            })
          }
          if (url === REFRESH_URL) {
            return jsonResponse(200, {
              accessToken: "access-2",
              refreshToken: "refresh-2",
            })
          }
          throw new Error(`unexpected request to ${url}`)
        },
      })

      await adapter.signIn("operator@example.test", "secret")
      const rotated = await adapter.refresh()

      expect(rotated?.accessToken).toBe("access-2")
      const refresh = calls[1]
      if (!refresh) throw new Error("expected a refresh request")
      expect(refresh.url).toBe(REFRESH_URL)
      expect(refresh.init.credentials).toBe("include")
      expect(refresh.init.body).toBeUndefined()
      expect(new Headers(refresh.init.headers).get("Cookie")).toBeNull()
      expect(JSON.stringify(calls)).not.toContain("refresh-1")
      expect(storage.writes.every(([key]) => key === SESSION_ACTIVITY_KEY)).toBe(true)
    } finally {
      storage.restore()
    }
  })

  test("a 401 from /auth/refresh clears the session, flags expiry and redirects to login", async () => {
    const storage = installBothStorageSpies()
    try {
      const calls: FetchCall[] = []
      const states: (AuthSession | null)[] = []
      // This tab held a session before the reload; the refresh cookie is now
      // rejected, so the login page must explain the expiry.
      rememberSessionActivity()
      const adapter = createAuthAdapter({
        baseUrl: "https://cp.example.test",
        now: () => NOW,
        autoRefresh: false,
        fetchImpl: async (url, init) => {
          calls.push({ url, init })
          return unauthorized()
        },
      })
      // This is the provider's exact adapter-to-store seam: a null result is
      // written as signed-out, and the route guard then has to redirect.
      adapter.onChange((session) => {
        states.push(session)
        setAuthState(sessionAuthState(session))
      })

      expect(await adapter.getSession()).toBeNull()
      expect(states).toEqual([null])
      expect(getAuthState()).toEqual({ status: "signed-out", session: null })
      expect(resolveGuard(getAuthState(), "/projects")).toEqual({
        action: "redirect",
        to: "/login?next=%2Fprojects",
      })

      const first = calls[0]
      if (!first) throw new Error("expected a refresh request")
      expect(first.url).toBe(REFRESH_URL)
      expect(first.init.credentials).toBe("include")
      expect(first.init.body).toBeUndefined()
      expect(storage.writes).toContainEqual([SESSION_EXPIRED_NOTICE, "1"])
      expect(
        storage.writes.every(
          ([key]) => key === SESSION_ACTIVITY_KEY || key === SESSION_EXPIRED_NOTICE,
        ),
      ).toBe(true)
    } finally {
      storage.restore()
    }
  })

  test("a page reload with no refresh cookie lands on /login without a crash", async () => {
    const storage = installBothStorageSpies()
    try {
      const adapter = createAuthAdapter({
        baseUrl: "https://cp.example.test",
        now: () => NOW,
        autoRefresh: false,
        fetchImpl: async () => unauthorized(),
      })

      const restored = await adapter.getSession()

      expect(restored).toBeNull()
      // A no-cookie reload is a normal state, not an exception. It must not
      // pretend a session expired when this tab never had one.
      expect(storage.writes).toEqual([])
      // The provider writes the null result and RequireAuth redirects.
      setAuthState(sessionAuthState(restored))
      expect(getAuthState()).toEqual({ status: "signed-out", session: null })
      expect(resolveGuard(getAuthState(), "/projects")).toEqual({
        action: "redirect",
        to: "/login?next=%2Fprojects",
      })
    } finally {
      storage.restore()
    }
  })

  test("a network failure during reload signs out instead of throwing", async () => {
    const states: (AuthSession | null)[] = []
    const adapter = createAuthAdapter({
      baseUrl: "https://cp.example.test",
      now: () => NOW,
      autoRefresh: false,
      fetchImpl: async () => {
        throw new Error("control plane offline")
      },
    })
    adapter.onChange((session) => states.push(session))

    await expect(adapter.getSession()).resolves.toBeNull()
    expect(states).toEqual([null])
  })

  test("sign-out posts to the cookie-backed /auth/logout and clears memory", async () => {
    const storage = installBothStorageSpies()
    try {
      const calls: FetchCall[] = []
      const states: (AuthSession | null)[] = []
      const adapter = createAuthAdapter({
        baseUrl: "https://cp.example.test",
        now: () => NOW,
        autoRefresh: false,
        fetchImpl: async (url, init) => {
          calls.push({ url, init })
          if (url === LOGIN_URL) {
            return jsonResponse(200, {
              accessToken: "access-1",
              refreshToken: "refresh-1",
              user: USER,
            })
          }
          return new Response(null, { status: 204 })
        },
      })
      adapter.onChange((session) => states.push(session))

      await adapter.signIn("operator@example.test", "secret")
      await adapter.signOut()

      expect(calls.map((call) => call.url)).toEqual([LOGIN_URL, LOGOUT_URL])
      const logout = calls[1]
      if (!logout) throw new Error("expected a logout request")
      expect(logout.init.method).toBe("POST")
      expect(logout.init.credentials).toBe("include")
      expect(logout.init.body).toBeUndefined()
      expect(new Headers(logout.init.headers).get("Cookie")).toBeNull()
      expect(states.at(-1)).toBeNull()
      expect(storage.writes.every(([key]) => key === SESSION_ACTIVITY_KEY)).toBe(true)
    } finally {
      storage.restore()
    }
  })
})
