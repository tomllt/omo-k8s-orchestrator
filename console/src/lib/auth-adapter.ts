import type { AuthSession } from "./auth-core"

// AuthAdapter is the seam between the console and control-plane auth. The
// provider uses the control-plane implementation in production; tests inject a
// fake so the guard and routes are exercised without a network or a second
// state library.
export interface AuthAdapter {
  configured: boolean
  getSession: () => Promise<AuthSession | null>
  onChange: (listener: (session: AuthSession | null) => void) => () => void
  signIn: (email: string, password: string) => Promise<AuthSession>
  signOut: () => Promise<void>
}
