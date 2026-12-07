import { Link } from "react-router-dom"

export function NotFoundPage() {
  return (
    <>
      <header className="page-header">
        <div>
          <span className="eyebrow">404</span>
          <h1 className="page-title">No such route</h1>
          <p className="page-lede">The console does not serve this path.</p>
        </div>
      </header>
      <Link className="button" to="/projects">
        Back to projects
      </Link>
    </>
  )
}
