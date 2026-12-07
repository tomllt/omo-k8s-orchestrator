export interface ConsoleRoute {
  path: string
  level: "L1" | "L2" | "L3" | "L4"
  title: string
  purpose: string
  group: "Workspace" | "Operations" | "Platform"
}

// PRD 10.1 page list. Each entry is a real route rendered by its own page
// component; the console never collapses these into one catch-all.
export const CONSOLE_ROUTES: readonly ConsoleRoute[] = [
  {
    path: "/projects",
    level: "L1",
    title: "Projects",
    purpose: "Visible projects, running task counts and quota usage",
    group: "Workspace",
  },
  {
    path: "/projects/:projectId",
    level: "L2",
    title: "Project overview",
    purpose: "Quota, template versions, members and recent tasks",
    group: "Workspace",
  },
  {
    path: "/projects/:projectId/tasks",
    level: "L2",
    title: "Task list",
    purpose: "Filter by status, classification and time; queue reasons in the open",
    group: "Workspace",
  },
  {
    path: "/projects/:projectId/tasks/new",
    level: "L3",
    title: "Submit task",
    purpose: "Project, classification, description, baseline, resource tier, idempotency key",
    group: "Workspace",
  },
  {
    path: "/projects/:projectId/tasks/:taskId",
    level: "L3",
    title: "Task detail",
    purpose: "Status bar, timeline, current step, artifacts, diagnostics, audit",
    group: "Workspace",
  },
  {
    path: "/templates/:templateId",
    level: "L3",
    title: "Template detail",
    purpose: "Steps, tool allowlist, acceptance checks and version history",
    group: "Operations",
  },
  {
    path: "/approvals",
    level: "L3",
    title: "Approval center",
    purpose: "Actions awaiting my approval with impact scope and TTL",
    group: "Operations",
  },
  {
    path: "/settings",
    level: "L4",
    title: "Platform settings",
    purpose: "Cluster access, resource tiers, global policy and audit search",
    group: "Platform",
  },
] as const

export const NAV_GROUPS = ["Workspace", "Operations", "Platform"] as const

// Route builders keep links type-safe and consistent with the route table.
export const routes = {
  projects: () => "/projects",
  project: (projectId: string) => `/projects/${encodeURIComponent(projectId)}`,
  tasks: (projectId: string) => `/projects/${encodeURIComponent(projectId)}/tasks`,
  newTask: (projectId: string) => `/projects/${encodeURIComponent(projectId)}/tasks/new`,
  task: (projectId: string, taskId: string) =>
    `/projects/${encodeURIComponent(projectId)}/tasks/${encodeURIComponent(taskId)}`,
  template: (templateId: string) => `/templates/${encodeURIComponent(templateId)}`,
  approvals: () => "/approvals",
  settings: () => "/settings",
}
