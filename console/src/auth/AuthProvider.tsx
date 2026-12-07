import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react"
import { authAdapter } from "../lib/auth-api"
import type { AuthAdapter } from "../lib/auth-adapter"
import {
  clearSession,
  getAuthState,
  sessionAuthState,
  setAuthState,
  subscribeAuth,
  type AuthSession,
  type AuthState,
} from "../lib/auth-core"

interface AuthContextValue {
  state: AuthState
  signIn: (email: string, password: string) => Promise<void>
  signOut: () => Promise<void>
}

const AuthContext = createContext<AuthContextValue | null>(null)

function applySession(session: AuthSession | null): void {
  setAuthState(sessionAuthState(session))
}

export function AuthProvider({
  children,
  adapter = authAdapter,
}: {
  children: ReactNode
  adapter?: AuthAdapter
}) {
  const [state, setState] = useState<AuthState>(() => getAuthState())

  useEffect(() => subscribeAuth(setState), [])

  useEffect(() => {
    if (!adapter.configured) {
      setAuthState({ status: "unconfigured", session: null })
      return
    }
    let active = true
    adapter
      .getSession()
      .then((session) => {
        if (active) applySession(session)
      })
      .catch(() => {
        // A reload must land on /login, never on an unhandled rejection.
        if (active) applySession(null)
      })
    const unsubscribe = adapter.onChange((session) => {
      applySession(session)
    })
    return () => {
      active = false
      unsubscribe()
    }
  }, [adapter])

  const value = useMemo<AuthContextValue>(
    () => ({
      state,
      async signIn(email: string, password: string) {
        applySession(await adapter.signIn(email, password))
      },
      async signOut() {
        try {
          await adapter.signOut()
        } finally {
          clearSession()
        }
      },
    }),
    [state, adapter],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext)
  if (!context) throw new Error("useAuth must be used inside AuthProvider")
  return context
}
