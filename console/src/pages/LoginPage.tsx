import { useEffect, useState, type FormEvent } from "react"
import { Navigate, useLocation, useNavigate, useSearchParams } from "react-router-dom"
import { useAuth } from "../auth/AuthProvider"
import { SESSION_EXPIRED_NOTICE, sanitizeNextPath } from "../lib/auth-core"

export function LoginPage() {
  const { state, signIn } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const [params] = useSearchParams()
  const [email, setEmail] = useState("")
  const [password, setPassword] = useState("")
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [expired, setExpired] = useState(false)

  // A 401 from the API client leaves this flag; consume it once so a refresh
  // does not keep claiming an expired session.
  useEffect(() => {
    try {
      if (window.sessionStorage.getItem(SESSION_EXPIRED_NOTICE) === "1") {
        window.sessionStorage.removeItem(SESSION_EXPIRED_NOTICE)
        setExpired(true)
      }
    } catch {
      // Storage unavailable: nothing to consume.
    }
  }, [])

  const next = sanitizeNextPath(params.get("next"))

  if (state.status === "signed-in") {
    const from = (location.state as { from?: unknown } | null)?.from
    const target = sanitizeNextPath(typeof from === "string" ? from : null, next)
    return <Navigate to={target} replace />
  }

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await signIn(email.trim(), password)
      navigate(next, { replace: true })
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Sign-in failed")
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="login">
      <section className="login-brand" aria-label="About the control room">
        <div className="login-brand-top">
          <span className="brand-mark" aria-hidden="true">
            OMO
          </span>
          <div>
            <span className="brand-name">Control Room</span>
            <span className="brand-sub">orchestration v1.0</span>
          </div>
        </div>

        <div>
          <span className="eyebrow">Signed-out surface</span>
          <h1 className="login-title">
            Every task has a state, a reason, and a <em>timeline</em>.
          </h1>
          <p className="login-copy">
            Submit, watch and review orchestration runs. This console reads the frozen
            v1.0 contract and authenticates against the control plane; access tokens are
            short-lived and refresh tokens rotate on every use.
          </p>
        </div>

        <div className="login-facts">
          <div>
            <div className="login-fact-value">8</div>
            <div className="login-fact-label">pages</div>
          </div>
          <div>
            <div className="login-fact-value">Bearer</div>
            <div className="login-fact-label">api auth</div>
          </div>
          <div>
            <div className="login-fact-value">401</div>
            <div className="login-fact-label">session reset</div>
          </div>
        </div>
      </section>

      <section className="login-panel" aria-label="Sign in">
        <form className="login-form" onSubmit={onSubmit}>
          <div>
            <span className="eyebrow">Authentication</span>
            <h2>Sign in</h2>
            <p className="lede">Use your workspace account to reach the control room.</p>
          </div>

          {state.status === "unconfigured" ? (
            <p className="notice notice-info" role="status">
              Authentication is not configured in this build. Check the console API
              configuration.
            </p>
          ) : null}

          {expired && !error ? (
            <p className="notice notice-danger" role="status">
              Your session expired. Sign in again to continue.
            </p>
          ) : null}

          {error ? (
            <p className="notice notice-danger" role="alert">
              {error}
            </p>
          ) : null}

          <label className="field">
            <span className="field-label">Email</span>
            <input
              className="input"
              type="email"
              autoComplete="email"
              required
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              placeholder="you@example.com"
            />
          </label>

          <label className="field">
            <span className="field-label">Password</span>
            <input
              className="input"
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="••••••••"
            />
          </label>

          <button className="button button-primary button-block" type="submit" disabled={busy}>
            {busy ? "Signing in…" : "Sign in"}
          </button>

          <div className="login-meta">
            <span>short-lived access</span>
            <span>rotating refresh</span>
          </div>
        </form>
      </section>
    </div>
  )
}
