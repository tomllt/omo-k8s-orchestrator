import {
  clearSession,
  forgetSessionActivity,
  getAuthState,
  loginRedirect,
  markSessionExpired,
  rememberSessionActivity,
  resolveGuard,
  setAuthState,
  type AuthSession,
  type AuthState,
} from "./auth-core"

export interface LoginCredentials {
  email: string
  password: string
}

export interface AuthFlowOptions {
  baseUrl?: string
  fetchImpl?: typeof fetch
}

/**
 * End-to-end console auth flow helper:
 * - Access tokens stay strictly in memory (never written to localStorage/sessionStorage).
 * - Refresh tokens travel exclusively in HttpOnly cookies via credentials: "include".
 */
export class ConsoleAuthFlow {
  private readonly baseUrl: string
  private readonly fetchImpl: typeof fetch

  constructor(opts: AuthFlowOptions = {}) {
    this.baseUrl = (opts.baseUrl ?? "").replace(/\/$/, "")
    this.fetchImpl = opts.fetchImpl ?? fetch
  }

  async login(creds: LoginCredentials): Promise<AuthSession> {
    const res = await this.fetchImpl(`${this.baseUrl}/api/v1/auth/login`, {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(creds),
    })
    if (!res.ok) {
      throw new Error(`Login failed with status ${res.status}`)
    }
    const body = (await res.json()) as {
      accessToken: string
      expiresIn?: number
      user: { id: string; email: string | null }
    }
    const session: AuthSession = {
      accessToken: body.accessToken,
      expiresAt: body.expiresIn ? Date.now() + body.expiresIn * 1000 : null,
      user: body.user,
    }
    rememberSessionActivity()
    setAuthState({ status: "signed-in", session })
    return session
  }

  async refresh(): Promise<AuthSession | null> {
    const res = await this.fetchImpl(`${this.baseUrl}/api/v1/auth/refresh`, {
      method: "POST",
      credentials: "include",
    })
    if (res.status === 401) {
      markSessionExpired()
      clearSession()
      return null
    }
    if (!res.ok) {
      clearSession()
      return null
    }
    const body = (await res.json()) as {
      accessToken: string
      expiresIn?: number
      user?: { id: string; email: string | null }
    }
    let user = body.user ?? getAuthState().session?.user ?? null
    if (!user) {
      const meRes = await this.fetchImpl(`${this.baseUrl}/api/v1/auth/me`, {
        method: "GET",
        credentials: "include",
        headers: { Authorization: `Bearer ${body.accessToken}` },
      })
      if (!meRes.ok) {
        clearSession()
        return null
      }
      user = (await meRes.json()) as { id: string; email: string | null }
    }
    const session: AuthSession = {
      accessToken: body.accessToken,
      expiresAt: body.expiresIn ? Date.now() + body.expiresIn * 1000 : null,
      user,
    }
    rememberSessionActivity()
    setAuthState({ status: "signed-in", session })
    return session
  }

  async logout(): Promise<void> {
    try {
      await this.fetchImpl(`${this.baseUrl}/api/v1/auth/logout`, {
        method: "POST",
        credentials: "include",
      })
    } finally {
      forgetSessionActivity()
      clearSession()
    }
  }

  guardPath(pathname: string): ReturnType<typeof resolveGuard> {
    return resolveGuard(getAuthState(), pathname)
  }

  redirectTarget(pathname: string, search = ""): string {
    return loginRedirect(pathname, search)
  }

  state(): AuthState {
    return getAuthState()
  }
}
