// Framework-free auth state. The React provider and the fetch wrapper share this
// store, so a 401 from any request clears exactly the session the guard reads.

export interface SessionUser {
  id: string
  email: string | null
}

export interface AuthSession {
  accessToken: string
  expiresAt: number | null
  user: SessionUser
}

export interface AuthState {
  status: "loading" | "unconfigured" | "signed-out" | "signed-in"
  session: AuthSession | null
}

export const LOGIN_PATH = "/login"

type Listener = (state: AuthState) => void

const listeners = new Set<Listener>()
let state: AuthState = { status: "loading", session: null }

export function getAuthState(): AuthState {
  return state
}

export function setAuthState(next: AuthState): void {
  state = next
  for (const listener of listeners) listener(state)
}

export function subscribeAuth(listener: Listener): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

// clearSession is the single write path used by logout and by the 401 handler.
export function clearSession(): void {
  setAuthState({ status: "signed-out", session: null })
}

// sessionAuthState is the provider's adapter-to-store seam: an adapter result
// of null always lands as signed-out, which makes RequireAuth redirect.
export function sessionAuthState(session: AuthSession | null): AuthState {
  return session ? { status: "signed-in", session } : { status: "signed-out", session: null }
}

// SESSION_EXPIRED_NOTICE is written when the server rejects the session and
// read once by the login page, so a bounced user sees why.
export const SESSION_EXPIRED_NOTICE = "omo-console-session-expired"

// SESSION_ACTIVITY_KEY is a non-secret, per-tab marker that says this tab has
// held a live session. It never contains a token: it only lets a rejected
// refresh distinguish "my session expired" from "this browser has no session"
// so a first visit to /login stays quiet.
export const SESSION_ACTIVITY_KEY = "omo-console-session-active"

export function rememberSessionActivity(): void {
  try {
    globalThis.sessionStorage?.setItem(SESSION_ACTIVITY_KEY, "1")
  } catch {
    // Storage can be unavailable (privacy mode); the session still works.
  }
}

export function forgetSessionActivity(): void {
  try {
    globalThis.sessionStorage?.removeItem(SESSION_ACTIVITY_KEY)
  } catch {
    // Nothing to clear.
  }
}

export function wasSessionActive(): boolean {
  try {
    return globalThis.sessionStorage?.getItem(SESSION_ACTIVITY_KEY) === "1"
  } catch {
    return false
  }
}

export function markSessionExpired(): void {
  try {
    globalThis.sessionStorage?.setItem(SESSION_EXPIRED_NOTICE, "1")
    globalThis.sessionStorage?.removeItem(SESSION_ACTIVITY_KEY)
  } catch {
    // Storage can be unavailable (privacy mode); the redirect still happens.
  }
}

const SCHEME_PATTERN = /^[a-zA-Z][a-zA-Z0-9+.-]*:/
const CONTROL_PATTERN = /[\u0000-\u001f\u007f]/

// sanitizeNextPath accepts only same-origin absolute paths. Protocol-relative
// values (//evil.example), backslash variants (\\evil.example), and anything
// carrying a URL scheme are rejected so a crafted login link cannot bounce the
// browser off-origin.
export function sanitizeNextPath(
  value: string | null | undefined,
  fallback = "/projects",
): string {
  if (!value) return fallback
  if (!value.startsWith("/")) return fallback
  if (value.startsWith("//")) return fallback
  if (value.includes("\\")) return fallback
  if (SCHEME_PATTERN.test(value)) return fallback
  if (value.includes("://")) return fallback
  if (CONTROL_PATTERN.test(value)) return fallback
  return value
}

// loginRedirect keeps the requested route so the guard can send the user back
// after a successful login. It is pure so tests can pin the exact target.
export function loginRedirect(pathname: string, search = ""): string {
  const next = pathname + search
  if (pathname === LOGIN_PATH) return LOGIN_PATH
  return `${LOGIN_PATH}?next=${encodeURIComponent(next)}`
}

// resolveGuard is the guard decision itself, separated from the component so
// the redirect rule is testable without a DOM.
export function resolveGuard(
  current: AuthState,
  pathname: string,
): { action: "wait" } | { action: "allow" } | { action: "redirect"; to: string } {
  if (pathname === LOGIN_PATH) {
    return current.status === "signed-in" ? { action: "redirect", to: "/projects" } : { action: "allow" }
  }
  if (current.status === "loading") return { action: "wait" }
  if (current.status === "signed-in" && current.session) return { action: "allow" }
  return { action: "redirect", to: loginRedirect(pathname) }
}
