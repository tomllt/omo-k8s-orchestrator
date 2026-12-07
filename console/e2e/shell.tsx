// Dev-only preview harness: seeds a signed-in session in the shared auth store
// and mounts the real app at a given route so the shell can be inspected
// without a live control plane. Not part of the production build.
import { createRoot } from "react-dom/client"
import { MemoryRouter } from "react-router-dom"
import { App } from "../src/App"
import { AuthProvider } from "../src/auth/AuthProvider"
import type { AuthAdapter } from "../src/lib/auth-adapter"
import { setAuthState } from "../src/lib/auth-core"
import "../src/styles/app.css"

const previewSession = {
  accessToken: "preview",
  expiresAt: null,
  user: { id: "preview-user", email: "operator@example.test" },
}

const adapter: AuthAdapter = {
  configured: true,
  getSession: async () => previewSession,
  onChange: () => () => {},
  signIn: async () => {
    throw new Error("preview harness")
  },
  signOut: async () => {},
}

setAuthState({ status: "signed-in", session: previewSession })

const path = new URLSearchParams(location.search).get("path") ?? "/projects"
const root = document.getElementById("root")
if (!root) throw new Error("missing #root")

createRoot(root).render(
  <MemoryRouter initialEntries={[path]}>
    <AuthProvider adapter={adapter}>
      <App />
    </AuthProvider>
  </MemoryRouter>,
)
