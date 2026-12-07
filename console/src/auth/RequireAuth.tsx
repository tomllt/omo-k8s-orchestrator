import { Navigate, useLocation } from "react-router-dom"
import type { ReactNode } from "react"
import { useAuth } from "./AuthProvider"
import { resolveGuard } from "../lib/auth-core"
import { BootScreen } from "../components/BootScreen"

// Guard for every authenticated route: loading waits, signed-out redirects to
// /login with the requested path, signed-in renders.
export function RequireAuth({ children }: { children: ReactNode }) {
  const { state } = useAuth()
  const location = useLocation()
  const decision = resolveGuard(state, location.pathname)
  if (decision.action === "wait") return <BootScreen label="Restoring session" />
  if (decision.action === "redirect") return <Navigate to={decision.to} replace />
  return <>{children}</>
}
