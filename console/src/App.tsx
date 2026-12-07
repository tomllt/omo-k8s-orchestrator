import { Navigate, Route, Routes } from "react-router-dom"
import { AppShell } from "./components/AppShell"
import { RequireAuth } from "./auth/RequireAuth"
import { LoginPage } from "./pages/LoginPage"
import { ProjectsPage } from "./pages/ProjectsPage"
import { ProjectOverviewPage } from "./pages/ProjectOverviewPage"
import { TaskListPage } from "./pages/TaskListPage"
import { SubmitTaskPage } from "./pages/SubmitTaskPage"
import { TaskDetailPage } from "./pages/TaskDetailPage"
import { TemplateDetailPage } from "./pages/TemplateDetailPage"
import { ApprovalsPage } from "./pages/ApprovalsPage"
import { PlatformSettingsPage } from "./pages/PlatformSettingsPage"
import { NotFoundPage } from "./pages/NotFoundPage"

// Eight PRD 10.1 pages, each a distinct route under the authenticated shell.
export function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route
        element={
          <RequireAuth>
            <AppShell />
          </RequireAuth>
        }
      >
        <Route index element={<Navigate to="/projects" replace />} />
        <Route path="/projects" element={<ProjectsPage />} />
        <Route path="/projects/:projectId" element={<ProjectOverviewPage />} />
        <Route path="/projects/:projectId/tasks" element={<TaskListPage />} />
        <Route path="/projects/:projectId/tasks/new" element={<SubmitTaskPage />} />
        <Route path="/projects/:projectId/tasks/:taskId" element={<TaskDetailPage />} />
        <Route path="/templates/:templateId" element={<TemplateDetailPage />} />
        <Route path="/approvals" element={<ApprovalsPage />} />
        <Route path="/settings" element={<PlatformSettingsPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  )
}
