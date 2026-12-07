import type { ApiError, ApiErrorBody } from "./contract"
import { clearSession, getAuthState, loginRedirect, markSessionExpired } from "./auth-core"

export interface ApiRequestOptions {
  method?: string
  body?: unknown
  headers?: Record<string, string>
  signal?: AbortSignal
}

// The subset of fetch the client needs; tests inject a plain function.
export type FetchLike = (url: string, init: RequestInit) => Promise<Response>

export interface ApiClientOptions {
  baseUrl?: string
  getAccessToken: () => string | null
  onUnauthorized: (error: ApiError | null) => void
  fetchImpl?: FetchLike
}

export class ApiRequestError extends Error {
  readonly status: number
  readonly code: string | null

  constructor(status: number, message: string, code: string | null) {
    super(message)
    this.name = "ApiRequestError"
    this.status = status
    this.code = code
  }
}

function readErrorBody(value: unknown): ApiErrorBody | null {
  if (value === null || typeof value !== "object") return null
  const error = (value as { error?: unknown }).error
  if (error === null || typeof error !== "object") return null
  const candidate = error as Record<string, unknown>
  if (typeof candidate.code !== "string" || typeof candidate.message !== "string") return null
  return value as ApiErrorBody
}

export interface NavigationTarget {
  pathname: string
  search?: string
  assign: (url: string) => void
}

// 401 handling shared by the app binding and the tests: drop the session
// first, then send the browser to /login?next=<requested route>.
export function createUnauthorizedHandler(navigate: () => NavigationTarget) {
  return (_error: ApiError | null): void => {
    clearSession()
    markSessionExpired()
    const target = navigate()
    if (target.pathname === "/login") return
    target.assign(loginRedirect(target.pathname, target.search ?? ""))
  }
}

export function createApiClient(options: ApiClientOptions) {
  const baseUrl = (options.baseUrl ?? "").replace(/\/$/, "")
  const doFetch: FetchLike = options.fetchImpl ?? ((url, init) => fetch(url, init))

  async function request<T>(path: string, init: ApiRequestOptions = {}): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json", ...init.headers }
    const token = options.getAccessToken()
    if (token) headers.Authorization = `Bearer ${token}`
    let body: string | undefined
    if (init.body !== undefined) {
      headers["Content-Type"] = "application/json"
      body = JSON.stringify(init.body)
    }

    const response = await doFetch(baseUrl + path, {
      method: init.method ?? "GET",
      headers,
      body,
      signal: init.signal,
    })

    if (response.status === 401) {
      // PRD 11.1/M0: a missing or expired credential answers 401
      // unauthenticated. Drop the session so every consumer (guard, nav,
      // stream) observes signed-out, then redirect.
      const parsed = readErrorBody(await response.json().catch(() => null))
      options.onUnauthorized(parsed?.error ?? null)
      throw new ApiRequestError(
        401,
        parsed?.error.message ?? `Request failed with status ${response.status}`,
        parsed?.error.code ?? null,
      )
    }

    if (!response.ok) {
      const parsed = readErrorBody(await response.json().catch(() => null))
      throw new ApiRequestError(
        response.status,
        parsed?.error.message ?? `Request failed with status ${response.status}`,
        parsed?.error.code ?? null,
      )
    }

    if (response.status === 204) return undefined as T
    return (await response.json()) as T
  }

  return {
    request,
    get: <T>(path: string, init?: Omit<ApiRequestOptions, "method" | "body">) =>
      request<T>(path, { ...init, method: "GET" }),
    post: <T>(path: string, body: unknown, init?: Omit<ApiRequestOptions, "method" | "body">) =>
      request<T>(path, { ...init, method: "POST", body }),
  }
}

export type ApiClient = ReturnType<typeof createApiClient>

// Application binding: the token comes from the shared auth store, and a 401
// clears it and sends the browser to the login page.
export const api: ApiClient = createApiClient({
  baseUrl: import.meta.env.VITE_API_BASE_URL ?? "",
  getAccessToken: () => getAuthState().session?.accessToken ?? null,
  onUnauthorized: createUnauthorizedHandler(() => ({
    pathname: typeof window === "undefined" ? "/login" : window.location.pathname,
    search: typeof window === "undefined" ? "" : window.location.search,
    assign: (url) => {
      if (typeof window !== "undefined") window.location.assign(url)
    },
  })),
})
