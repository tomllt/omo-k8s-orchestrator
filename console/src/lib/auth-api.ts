import type { AuthAdapter } from "./auth-adapter"
import type { AuthSession, SessionUser } from "./auth-core"
import {
  forgetSessionActivity,
  markSessionExpired,
  rememberSessionActivity,
  wasSessionActive,
} from "./auth-core"

// The control plane owns identity: it issues a short-lived access JWT and a
// rotating refresh token. The access token lives only in this module's memory
// for the lifetime of the page; the refresh token is an httpOnly cookie set by
// the control plane on /auth/login and /auth/refresh, so JavaScript neither
// reads nor persists it. A reload therefore restores the session by rotating
// the cookie-backed token and then asking /auth/me who the user is.
const AUTH_PATH = "/api/v1/auth"

const REFRESH_SKEW_MS = 60_000
const MIN_REFRESH_DELAY_MS = 1_000
const RETRY_REFRESH_DELAY_MS = 30_000
const MAX_TIMER_DELAY_MS = 2_147_483_647

export type AuthFetchLike = (url: string, init: RequestInit) => Promise<Response>

export interface ControlPlaneAuthAdapterOptions {
  baseUrl?: string
  configured?: boolean
  fetchImpl?: AuthFetchLike
  now?: () => number
  autoRefresh?: boolean
}

export interface ControlPlaneAuthAdapter extends AuthAdapter {
  // Exposed for tests and for callers that want to rotate immediately.
  refresh: () => Promise<AuthSession | null>
}

export class AuthRequestError extends Error {
  readonly status: number
  readonly code: string | null

  constructor(status: number, message: string, code: string | null = null) {
    super(message)
    this.name = "AuthRequestError"
    this.status = status
    this.code = code
  }
}

interface MemorySession {
  accessToken: string
  expiresAt: number | null
  user: SessionUser
}

interface RefreshedTokens {
  accessToken: string
  expiresAt: number | null
  user: SessionUser | null
}

type MeResult =
  | { kind: "ok"; user: SessionUser }
  | { kind: "unauthorized" }
  | { kind: "error" }

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object"
}

function normalizeUser(value: unknown): SessionUser | null {
  if (!isRecord(value)) return null
  if (typeof value.id !== "string" || value.id.length === 0) return null
  return { id: value.id, email: typeof value.email === "string" ? value.email : null }
}

function base64UrlDecode(value: string): string {
  const padded = value
    .replaceAll("-", "+")
    .replaceAll("_", "/")
    .padEnd(Math.ceil(value.length / 4) * 4, "=")
  return atob(padded)
}

// Access-token expiry is only used to schedule the client-side rotation; the
// control plane still verifies the JWT on every request.
function expiresAtFromJwt(token: string): number | null {
  const payload = token.split(".")[1]
  if (!payload) return null
  try {
    const binary = base64UrlDecode(payload)
    const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0))
    const claims: unknown = JSON.parse(new TextDecoder().decode(bytes))
    if (!isRecord(claims) || typeof claims.exp !== "number") return null
    return claims.exp * 1000
  } catch {
    return null
  }
}

function parseAccessToken(value: unknown): string | null {
  if (!isRecord(value)) return null
  const { accessToken } = value
  if (typeof accessToken !== "string" || accessToken.length === 0) return null
  return accessToken
}

// Login and refresh responses may still carry a refreshToken field for older
// control planes, but it is deliberately ignored: the token belongs only in
// the httpOnly cookie.
function parseLogin(value: unknown): { accessToken: string; user: SessionUser } | null {
  if (!isRecord(value)) return null
  const accessToken = parseAccessToken(value)
  const user = normalizeUser(value.user)
  if (!accessToken || !user) return null
  return { accessToken, user }
}

function unrefTimer(timer: ReturnType<typeof setTimeout>): void {
  const handle = timer as unknown as { unref?: () => void }
  handle.unref?.()
}

export function createAuthAdapter(
  options: ControlPlaneAuthAdapterOptions = {},
): ControlPlaneAuthAdapter {
  const baseUrl = (options.baseUrl ?? "").replace(/\/+$/, "")
  const doFetch: AuthFetchLike = options.fetchImpl ?? ((url, init) => fetch(url, init))
  const now = options.now ?? (() => Date.now())
  const autoRefresh = options.autoRefresh ?? true
  const listeners = new Set<(session: AuthSession | null) => void>()

  // The only place a token is kept: page memory. Tokens never touch Web
  // Storage or a JavaScript-readable cookie.
  let session: MemorySession | null = null
  let timer: ReturnType<typeof setTimeout> | null = null
  let refreshPromise: Promise<RefreshedTokens | null> | null = null
  let restorePromise: Promise<AuthSession | null> | null = null
  // Incremented whenever the local identity changes (sign-in / sign-out).
  // An in-flight rotation from an older generation must not write its result.
  let generation = 0

  function toSession(value: MemorySession): AuthSession {
    return {
      accessToken: value.accessToken,
      expiresAt: value.expiresAt,
      user: value.user,
    }
  }

  function emit(value: AuthSession | null): void {
    for (const listener of [...listeners]) listener(value)
  }

  function clearRefreshTimer(): void {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function armRefreshTimer(delay: number, task: () => void): void {
    if (!autoRefresh) return
    clearRefreshTimer()
    timer = setTimeout(() => {
      timer = null
      task()
    }, Math.min(delay, MAX_TIMER_DELAY_MS))
    unrefTimer(timer)
  }

  function scheduleRefresh(value: MemorySession): void {
    if (!autoRefresh) return
    if (value.expiresAt === null) {
      clearRefreshTimer()
      return
    }
    const delay = Math.max(
      value.expiresAt - now() - REFRESH_SKEW_MS,
      MIN_REFRESH_DELAY_MS,
    )
    armRefreshTimer(delay, () => {
      void refreshInternal().catch(() => {
        // Network or server failures are not credential rejections: keep the
        // session and retry while the in-memory session is still present.
        if (session) {
          armRefreshTimer(RETRY_REFRESH_DELAY_MS, () => {
            void refreshInternal().catch(() => {})
          })
        }
      })
    })
  }

  function discardSession(expired: boolean): void {
    generation += 1
    clearRefreshTimer()
    session = null
    if (expired) {
      // Only a tab that actually held a session gets the "expired" notice; a
      // first visit with no cookie is a plain signed-out visit.
      if (wasSessionActive()) markSessionExpired()
      else forgetSessionActivity()
    }
    emit(null)
  }

  async function toRequestError(response: Response): Promise<AuthRequestError> {
    const body: unknown = await response.json().catch(() => null)
    const envelope = isRecord(body) && isRecord(body.error) ? body.error : null
    const message =
      envelope && typeof envelope.message === "string"
        ? envelope.message
        : `Request failed with status ${response.status}`
    const code = envelope && typeof envelope.code === "string" ? envelope.code : null
    return new AuthRequestError(response.status, message, code)
  }

  async function request<T>(
    path: string,
    method: string,
    body?: unknown,
    accessToken?: string,
    credentials: RequestCredentials = "same-origin",
  ): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" }
    if (body !== undefined) headers["Content-Type"] = "application/json"
    if (accessToken) headers.Authorization = `Bearer ${accessToken}`

    const response = await doFetch(`${baseUrl}${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials,
    })

    if (!response.ok) throw await toRequestError(response)
    if (response.status === 204) return undefined as T
    const text = await response.text()
    if (text.length === 0) return undefined as T
    try {
      return JSON.parse(text) as T
    } catch {
      throw new AuthRequestError(response.status, "Authentication response was not valid JSON")
    }
  }

  // Rotates the refresh cookie and returns the new access token. When a
  // session is already in memory it is updated and broadcast; on a reload the
  // caller still has to resolve the user through /auth/me.
  function refreshInternal(): Promise<RefreshedTokens | null> {
    if (refreshPromise) return refreshPromise
    const startedAt = generation

    const task = (async () => {
      try {
        // credentials: "include" is what makes the browser send and accept the
        // httpOnly refresh cookie. No refresh token is read or written here.
        const payload = await request<unknown>(
          `${AUTH_PATH}/refresh`,
          "POST",
          undefined,
          undefined,
          "include",
        )
        const accessToken = parseAccessToken(payload)
        if (!accessToken) throw new Error("Refresh response is missing an access token")
        if (generation !== startedAt) return null

        const tokens: RefreshedTokens = {
          accessToken,
          expiresAt: expiresAtFromJwt(accessToken),
          user: isRecord(payload) ? normalizeUser(payload.user) : null,
        }
        if (session) {
          const next: MemorySession = {
            accessToken: tokens.accessToken,
            expiresAt: tokens.expiresAt,
            user: tokens.user ?? session.user,
          }
          session = next
          rememberSessionActivity()
          scheduleRefresh(next)
          emit(toSession(next))
        }
        return tokens
      } catch (error) {
        if (error instanceof AuthRequestError && error.status === 401) {
          if (generation !== startedAt) return null
          discardSession(true)
          return null
        }
        throw error
      } finally {
        refreshPromise = null
      }
    })()

    refreshPromise = task
    return task
  }

  async function fetchMe(accessToken: string): Promise<MeResult> {
    try {
      const payload = await request<unknown>(
        `${AUTH_PATH}/me`,
        "GET",
        undefined,
        accessToken,
      )
      const user = isRecord(payload) ? normalizeUser(payload.user) : null
      return user ? { kind: "ok", user } : { kind: "error" }
    } catch (error) {
      if (error instanceof AuthRequestError && error.status === 401) {
        return { kind: "unauthorized" }
      }
      return { kind: "error" }
    }
  }

  async function restore(): Promise<AuthSession | null> {
    const existing = session
    if (existing) return toSession(existing)

    let tokens: RefreshedTokens | null
    try {
      // Reload path: no access token is available, so the only credential is
      // the refresh cookie. A rejected or unavailable refresh means the page
      // stays signed out rather than crashing on a stale session.
      tokens = await refreshInternal()
    } catch {
      discardSession(false)
      return null
    }
    if (!tokens) return null

    const me = await fetchMe(tokens.accessToken)
    if (me.kind !== "ok") {
      discardSession(me.kind === "unauthorized")
      return null
    }

    const next: MemorySession = {
      accessToken: tokens.accessToken,
      expiresAt: tokens.expiresAt,
      user: me.user,
    }
    session = next
    rememberSessionActivity()
    scheduleRefresh(next)
    const restored = toSession(next)
    emit(restored)
    return restored
  }

  function getSession(): Promise<AuthSession | null> {
    if (restorePromise) return restorePromise
    const task = restore().finally(() => {
      restorePromise = null
    })
    restorePromise = task
    return task
  }

  async function signIn(email: string, password: string): Promise<AuthSession> {
    const payload = await request<unknown>(
      `${AUTH_PATH}/login`,
      "POST",
      { email, password },
      undefined,
      // The login response sets the httpOnly refresh cookie, so the browser
      // must be allowed to store it even when the console is split-hosted.
      "include",
    )
    const parsed = parseLogin(payload)
    if (!parsed) throw new Error("Login response is missing an access token or user")
    generation += 1
    const next: MemorySession = {
      accessToken: parsed.accessToken,
      expiresAt: expiresAtFromJwt(parsed.accessToken),
      user: parsed.user,
    }
    session = next
    rememberSessionActivity()
    scheduleRefresh(next)
    const signedIn = toSession(next)
    emit(signedIn)
    return signedIn
  }

  async function signOut(): Promise<void> {
    const accessToken = session?.accessToken
    generation += 1
    clearRefreshTimer()
    try {
      // The refresh cookie identifies the session family; no body token is
      // sent. Local sign-out remains authoritative on a control-plane outage.
      await request<unknown>(`${AUTH_PATH}/logout`, "POST", undefined, accessToken, "include")
    } catch {
      // Local sign-out is authoritative: a control-plane outage must not keep
      // this browser signed in.
    }
    session = null
    forgetSessionActivity()
    emit(null)
  }

  function onChange(listener: (session: AuthSession | null) => void): () => void {
    listeners.add(listener)
    return () => {
      listeners.delete(listener)
    }
  }

  return {
    // The control plane serves the console and its API from the same origin
    // by default, so a build is always configured for auth.
    configured: options.configured ?? true,
    getSession,
    onChange,
    signIn,
    signOut,
    refresh: async () => {
      if (!session) return getSession()
      await refreshInternal()
      return session ? toSession(session) : null
    },
  }
}

// Production adapter. VITE_API_BASE_URL is empty for the Go-hosted console
// (same origin) and absolute only for split hosting.
export const authAdapter: ControlPlaneAuthAdapter = createAuthAdapter({
  baseUrl: import.meta.env.VITE_API_BASE_URL ?? "",
})
