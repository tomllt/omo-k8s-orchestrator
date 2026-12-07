import { beforeEach, describe, expect, test } from "bun:test"
import { ApiRequestError, createApiClient, createUnauthorizedHandler, type FetchLike } from "./api"
import { clearSession, getAuthState, loginRedirect, setAuthState } from "./auth-core"

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  })
}

const UNAUTHENTICATED_BODY = {
  error: {
    code: "unauthenticated",
    message: "Authentication required",
    details: {},
    requestId: "r2",
  },
}

beforeEach(() => {
  clearSession()
})

describe("api client", () => {
  test("attaches the Bearer token from the session and JSON-encodes bodies", async () => {
    let seen: { url: string; init: RequestInit } | null = null
    const client = createApiClient({
      baseUrl: "https://api.example.test/",
      getAccessToken: () => "token-abc",
      onUnauthorized: () => {
        throw new Error("must not run")
      },
      fetchImpl: (async (url: string | URL | Request, init?: RequestInit) => {
        seen = { url: String(url), init: init ?? {} }
        return jsonResponse(201, { ok: true })
      }) as FetchLike,
    })

    const result = await client.post<{ ok: boolean }>("/api/v1/projects", { name: "p" })

    expect(result).toEqual({ ok: true })
    expect(seen).not.toBeNull()
    expect(seen!.url).toBe("https://api.example.test/api/v1/projects")
    expect(new Headers(seen!.init.headers).get("Authorization")).toBe("Bearer token-abc")
    expect(new Headers(seen!.init.headers).get("Content-Type")).toBe("application/json")
    expect(seen!.init.body).toBe('{"name":"p"}')
  })

  test("sends no Authorization header when there is no session", async () => {
    let authorization: string | null = "unset"
    const client = createApiClient({
      getAccessToken: () => null,
      onUnauthorized: () => {},
      fetchImpl: (async (_url: string | URL | Request, init?: RequestInit) => {
        authorization = new Headers(init?.headers).get("Authorization")
        return jsonResponse(200, {})
      }) as FetchLike,
    })

    await client.get("/api/v1/projects")
    expect(authorization).toBeNull()
  })

  test("401 clears the session and redirects to login with the requested route", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "expired", expiresAt: 0, user: { id: "u1", email: "u@example.test" } },
    })
    const assigned: string[] = []
    let unauthorizedCalls = 0
    const client = createApiClient({
      getAccessToken: () => getAuthState().session?.accessToken ?? null,
      onUnauthorized: createUnauthorizedHandler(() => ({
        pathname: "/projects/p1/tasks/t1",
        search: "?tab=timeline",
        assign: (url) => assigned.push(url),
      })),
      fetchImpl: (async () => {
        unauthorizedCalls += 1
        return jsonResponse(401, UNAUTHENTICATED_BODY)
      }) as FetchLike,
    })

    const failure = client.get("/api/v1/tasks/t1")
    await expect(failure).rejects.toBeInstanceOf(ApiRequestError)
    await expect(failure).rejects.toMatchObject({ status: 401, code: "unauthenticated" })

    // The session is gone before anything else observes the failure.
    expect(getAuthState()).toEqual({ status: "signed-out", session: null })
    expect(unauthorizedCalls).toBe(1)
    expect(assigned).toEqual(["/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1%3Ftab%3Dtimeline"])
  })

  test("a 401 on the login page does not redirect onto itself", async () => {
    const assigned: string[] = []
    const client = createApiClient({
      getAccessToken: () => "expired",
      onUnauthorized: createUnauthorizedHandler(() => ({
        pathname: "/login",
        search: "?next=%2Fprojects",
        assign: (url) => assigned.push(url),
      })),
      fetchImpl: (async () => jsonResponse(401, UNAUTHENTICATED_BODY)) as FetchLike,
    })

    await expect(client.get("/api/v1/projects")).rejects.toMatchObject({ status: 401 })
    expect(getAuthState().status).toBe("signed-out")
    expect(assigned).toEqual([])
  })

  test("non-401 errors keep the session and surface the frozen error code", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "good", expiresAt: null, user: { id: "u1", email: null } },
    })
    const client = createApiClient({
      getAccessToken: () => "good",
      onUnauthorized: () => {
        throw new Error("must not run for 409")
      },
      fetchImpl: (async () =>
        jsonResponse(409, {
          error: {
            code: "idempotency_conflict",
            message: "Idempotency key reused with different content",
            details: {},
            requestId: "r9",
          },
        })) as FetchLike,
    })

    await expect(client.get("/api/v1/tasks/t1")).rejects.toMatchObject({
      status: 409,
      code: "idempotency_conflict",
    })
    expect(getAuthState().status).toBe("signed-in")
  })

  test("loginRedirect keeps an encoded next target and never nests /login", () => {
    expect(loginRedirect("/projects/p1/tasks")).toBe("/login?next=%2Fprojects%2Fp1%2Ftasks")
    expect(loginRedirect("/login")).toBe("/login")
  })
})
