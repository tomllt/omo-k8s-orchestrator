import { NavLink, Outlet } from "react-router-dom"
import { CONSOLE_ROUTES, NAV_GROUPS, routes } from "../routes"
import { useAuth } from "../auth/AuthProvider"

// Static links for the parameterised routes use a placeholder project id so the
// skeleton is navigable before task 33 wires real data.
const SAMPLE_PROJECT = "demo"

function navTarget(path: string): string {
  return path
    .replace(":projectId", SAMPLE_PROJECT)
    .replace(":taskId", "task-0001")
    .replace(":templateId", "tmpl-0001")
}

export function AppShell() {
  const { state, signOut } = useAuth()
  const email = state.session?.user.email ?? state.session?.user.id ?? "unknown"

  return (
    <div className="shell">
      <nav className="rail" aria-label="Console">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            OMO
          </span>
          <div>
            <span className="brand-name">Control Room</span>
            <span className="brand-sub">orchestration v1.0</span>
          </div>
        </div>

        <div className="rail-nav">
          {NAV_GROUPS.map((group) => (
            <div className="rail-group" key={group}>
              <span className="rail-label">{group}</span>
              {CONSOLE_ROUTES.filter((route) => route.group === group).map((route) => (
                <NavLink key={route.path} to={navTarget(route.path)} end className="rail-link">
                  <span className="rail-link-level">{route.level}</span>
                  <span>{route.title}</span>
                </NavLink>
              ))}
            </div>
          ))}
        </div>

        <div className="rail-footer">
          <div className="identity">
            <span className="identity-label">Signed in</span>
            <span className="identity-value" title={email}>
              {email}
            </span>
          </div>
          <button type="button" className="button button-quiet" onClick={() => void signOut()}>
            Sign out
          </button>
        </div>
      </nav>

      <main className="main">
        <div className="main-inner">
          <Outlet />
        </div>
      </main>
    </div>
  )
}

export const sampleProjectId = SAMPLE_PROJECT
export { routes }
