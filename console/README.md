# Console

Hand-written Vite + React + TypeScript console for the orchestration platform.

## Commands

```bash
bun install
bun run dev       # http://localhost:5173
bun run build     # tsc --noEmit && vite build -> dist/
bun run preview
bun test
```

## Configuration

Copy `.env.example` to `.env.local` and set:

- `VITE_API_BASE_URL` - control-plane origin for `/api/v1/auth/*` and
  `/api/v1/*`; empty means same-origin, which is how the Go control plane
  serves `console/dist`. Set an absolute origin only for split hosting.

The console never reads or ships a server secret. The control plane returns the
short-lived access JWT in the login/refresh response and sets the rotating
refresh token as an httpOnly, SameSite=Strict cookie under `/api/v1/auth`. The
access token lives only in page memory; a reload restores the session by
rotating the cookie and then calling `GET /api/v1/auth/me`. No token is written
to localStorage or sessionStorage.

## Structure

- `src/lib/contract.ts` - generated from `controlplane/internal/contract`
  (task 1). Frozen: do not edit. All task, event and error vocabulary is
  imported from here.
- `src/lib/auth-core.ts` - framework-free auth store plus the route-guard
  decision. React subscribes through `AuthProvider`; nothing else holds state.
- `src/lib/api.ts` - fetch wrapper: Bearer JWT from the auth store, 401 clears
  the session and redirects to `/login?next=...`.
- `src/lib/auth-api.ts` - control-plane auth adapter: `/api/v1/auth/login`,
  `/api/v1/auth/refresh`, `/api/v1/auth/logout`, `/api/v1/auth/me`, cookie-backed
  refresh rotation and in-memory session restore.
- `src/routes.ts` - the eight PRD 10.1 routes; each has its own page component.
- `e2e/` - dev-only harnesses for screenshots (not part of the build output).

## Hosting

`controlplane/internal/api` serves `console/dist` at `/` and returns
`index.html` for client routes; `/api/*`, `/internal/*`, `/healthz` and
`/readyz` are never swallowed by that fallback.
