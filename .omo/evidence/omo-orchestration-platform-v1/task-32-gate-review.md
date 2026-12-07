# Task 32 gate review - console skeleton

- Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`
- Reviewer: independent senpi-task child `st_01a24931` (depth 1)
- Date: 2026-12-06
- Scope: task 32 card in `.omo/plans/omo-orchestration-platform-v1.md` (lines 578-584),
  executor evidence `.omo/evidence/omo-orchestration-platform-v1/task-32-console.txt`,
  `console/`, and `controlplane/internal/api/`.
- Product files edited: none. No commit, no push, no delegation.
- Verdict: **confirmed**
- failure_class: **none**
- confidence: **high** (all acceptance commands, the guard-injection proof, and the browser paths were reproduced in this session)

## Acceptance summary

| Acceptance item | Result |
|---|---|
| `cd console && bun run build` exits 0 with no type errors | PASS, exit 0 |
| client tests pass | PASS, 22 pass / 0 fail, 6 files |
| `typecheck` script exists and passes | PASS, exit 0 |
| `cd controlplane && go build ./...` | PASS, exit 0 |
| `cd controlplane && go vet ./...` | PASS, exit 0 |
| `go test ./internal/api/ -run TestStaticHosting -count=1` | PASS, exit 0; 8/8 subtests pass |
| `grep -rn "service_role" console/src console/dist` finds nothing | PASS, exit 1 (no match) |
| no service-role key/secret in the built bundle | PASS, no JWT or `sk-` strings |
| env usage is anon-key only | PASS, only `VITE_SUPABASE_URL`, `VITE_SUPABASE_ANON_KEY`, `VITE_API_BASE_URL` |
| app imports error/event vocabulary from `./contract`; no copied literals | PASS; guard test proven to fail on an injected literal |
| 8 plan routes as distinct components, plus `/login`, `/` redirect, 404 | PASS |
| built app and a deep client route render in a real browser; deep route not 404 | PASS |
| 401 test exercises the wrapper and clears session + redirects | PASS; browser harness reached the exact URL |
| two screenshots exist and show the claimed states | PASS (content); viewport claim explained below |
| `contract.ts` and golden unchanged at `1e213cd0...c4cb5` | PASS, exact SHA-256 match |
| no second state library / duplicated vocabulary | PASS |
| no leftover dev servers or task-32 scratch files | PASS after reviewer cleanup |

## Commands and exits

### Console build, tests, typecheck

```
$ cd C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1/console
$ bun run build
$ tsc --noEmit && vite build
vite v8.4.1 building client environment for production...
88 modules transformed.
dist/index.html                   0.44 kB | gzip: 0.28 kB
dist/assets/index-nYvX3nA_.css   15.17 kB | gzip: 3.31 kB
dist/assets/index-Cid1pTvo.js   281.71 kB | gzip: 88.59 kB
built in 246ms
EXIT=0

$ bun test
22 pass
 0 fail
 223 expect() calls
Ran 22 tests across 6 files. [306.00ms]
EXIT=0

$ bun run typecheck
$ tsc --noEmit
EXIT=0
```

Build output names and sizes match the executor evidence exactly.

### Go build, vet, static hosting

```
$ cd C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1/controlplane
$ go build ./...
BUILD_OK
EXIT=0

$ go vet ./...
VET_OK
EXIT=0

$ go test ./internal/api/ -run TestStaticHosting -count=1
ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api  0.251s
EXIT=0

$ go test -v ./internal/api/ -run TestStaticHosting -count=1
=== RUN   TestStaticHosting
    --- PASS: TestStaticHosting/root_serves_index.html
    --- PASS: TestStaticHosting/unknown_client_route_serves_index.html
    --- PASS: TestStaticHosting/built_assets_are_served_from_disk_with_immutable_caching
    --- PASS: TestStaticHosting/api_and_probe_paths_are_not_swallowed_by_the_SPA_fallback
    --- PASS: TestStaticHosting/path_traversal_cannot_escape_the_build_directory
    --- PASS: TestStaticHosting/non-GET_methods_are_rejected
    --- PASS: TestStaticHosting/missing_index.html_fails_construction
    --- PASS: TestStaticHosting/serves_the_real_console_build_when_present
PASS
ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api  0.255s
EXIT=0
```

The real-dist subtest did not skip: `console/dist/index.html` existed and the handler served `/projects/p1/tasks/t1` as `index.html` with the root div.

### First failures

No unexpected failure occurred.

- The intended negative checks produced non-zero exits:
  - `grep -rn "service_role" src dist` -> exit 1 because there is no match (this is the pass condition).
  - Injected guard test -> exit 1 with the expected offender, proving the guard is real (details below).
- The restored guard test and every normal command exited 0.
- `go test -v` showed all eight subtests passing, so there was no skipped real-dist check.

## Service-role and secret scan

Run from `console/`:

```
$ grep -rn "service_role" src dist
(no output)
EXIT=1

$ grep -rno "serviceRole" src dist
(no output)
EXIT=1

$ grep -rno "SUPABASE_SERVICE" . --exclude-dir=node_modules
(no output)
EXIT=1

$ grep -oE "eyJ[A-Za-z0-9_-]{10,}" dist/assets/*.js | wc -l
0

$ grep -oE "sk-[A-Za-z0-9_-]{16,}" dist/assets/*.js | wc -l
0

$ grep -oE "eyJhbGciOi[A-Za-z0-9_-]*" dist/assets/*.js | wc -l
0

$ grep -o "no service role" dist/assets/*.js | wc -l
1
```

- The single `no service role` hit is the visible login-page disclaimer ("anon key only / no service role"), not a key or a service-role path. The exact token the plan gates on, `service_role`, has zero hits in source and dist.
- `dist/` contains only `index.html`, `assets/index-Cid1pTvo.js`, and `assets/index-nYvX3nA_.css`; the dev-only e2e harnesses are not in the bundle.
- Env usage is anon-key only:
  - `src/lib/supabase.ts`: `VITE_SUPABASE_URL` and `VITE_SUPABASE_ANON_KEY`.
  - `src/lib/api.ts`: `VITE_API_BASE_URL` (same-origin default).
  - `src/pages/LoginPage.tsx`: reads the two Supabase variable names only for the "not configured" notice.
  - `.env.example` documents the anon key and explicitly forbids a service role key.
- Only `console/.env.example` exists; there is no `.env` or `.env.local` in the worktree.

## Type reuse and guard proof

Source inspection:

- `src/lib/api.ts` imports `ApiError` and `ApiErrorBody` from `./contract`.
- `src/lib/events.ts` imports `TASK_EVENT_TYPES`, `TRANSITION_EVENT_TYPES`, `isPlainProgressNote`, `isTransitionEvent`, and `transitionOf` from `./contract`.
- `src/pages/TaskListPage.tsx` imports `TASK_STATUSES` and `TERMINAL_TASK_STATUSES` from `../lib/contract`.
- `src/pages/TaskDetailPage.tsx` consumes `EVENT_VOCABULARY` from `../lib/events`, which itself comes from the contract.
- No app source contains a copied event list, task-status list, or API error-code map.

Guard test proof (scratch copy, no product edit):

```
$ mkdir .task32-gate-st_01a24931
$ cp -r console/src .task32-gate-st_01a24931/src
$ cp console/package.json .task32-gate-st_01a24931/package.json
$ printf '\nexport const injectedCopy = "task_queued"\n' >> .task32-gate-st_01a24931/src/pages/ProjectsPage.tsx
$ cd .task32-gate-st_01a24931 && bun test ./src/lib/contract-usage.test.ts
...
error: expect(received).toEqual(expected)
  "src/pages/ProjectsPage.tsx: task_queued",
(fail) contract vocabulary reuse > no app source duplicates an event type or API error code literal
 1 pass
 1 fail
EXIT=1
```

After removing the injected copy (the scratch root was deleted), the same guard test in the real worktree passed:

```
$ cd console && bun test ./src/lib/contract-usage.test.ts
 2 pass
 0 fail
 4 expect() calls
EXIT=0
```

Scratch cleanup: `rm -rf .task32-gate-st_01a24931`; `test ! -e .task32-gate-st_01a24931` printed `SCRATCH_DELETED=yes`.

## Routes and browser verification

Route table in `src/App.tsx` and `src/routes.ts`:

| Level | Route | Distinct page component | Rendered title |
|---|---|---|---|
| L1 | `/projects` | `src/pages/ProjectsPage.tsx` | Projects |
| L2 | `/projects/:projectId` | `src/pages/ProjectOverviewPage.tsx` | Project overview |
| L2 | `/projects/:projectId/tasks` | `src/pages/TaskListPage.tsx` | Task list |
| L3 | `/projects/:projectId/tasks/new` | `src/pages/SubmitTaskPage.tsx` | Submit task |
| L3 | `/projects/:projectId/tasks/:taskId` | `src/pages/TaskDetailPage.tsx` | Task detail |
| L3 | `/templates/:templateId` | `src/pages/TemplateDetailPage.tsx` | Template detail |
| L3 | `/approvals` | `src/pages/ApprovalsPage.tsx` | Approval center |
| L4 | `/settings` | `src/pages/PlatformSettingsPage.tsx` | Platform settings |
| - | `/login` | `src/pages/LoginPage.tsx` | Sign in |
| - | `/` | index route -> `Navigate to="/projects"` | Projects when signed in |
| - | `*` | `src/pages/NotFoundPage.tsx` | No such route |

There are eight distinct page modules plus LoginPage and NotFoundPage. `src/routes.test.tsx` also asserts exactly eight declared routes with unique paths and each route's own title; it passed in the 22-test run.

Browser runs (real `Bun.WebView` engine):

Built app served by `bun run preview -- --host 127.0.0.1 --port 4173 --strictPort`:

| Request | Server | Client result |
|---|---|---|
| `GET /` | 200 | final URL `http://127.0.0.1:4173/login?next=%2F`; `h2` = "Sign in" |
| `GET /login` | 200 | `h2` = "Sign in"; login form visible |
| `GET /projects/p1/tasks/t1` | 200, `text/html`, body contains `<div id="root">` | final URL `/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1`; `h2` = "Sign in"; no server 404 |

Signed-in dev harness (`http://127.0.0.1:5173/e2e/shell.html?path=...`), which seeds the shared auth store and mounts the real `App`:

| Harness path | Result |
|---|---|
| `/projects/proj-1/tasks/task-9` | `h1` = "Task detail"; 8 nav links |
| `/settings` | `h1` = "Platform settings"; 8 nav links |
| `/nope` | `h1` = "No such route"; 8 nav links |
| `/` | `h1` = "Projects"; 8 nav links (index redirect worked) |

The built app is intentionally unconfigured without Supabase env, so protected routes correctly land on login. The signed-in page render is proved with the executor's documented dev harness, which mounts the real application and real page components.

## 401 path

Unit test `src/lib/api.test.ts`, test "401 clears the session and redirects to login with the requested route":

- It builds the client with `onUnauthorized: createUnauthorizedHandler(...)`, not a stub.
- `getAccessToken` reads the shared auth store.
- It asserts `getAuthState()` equals `{ status: "signed-out", session: null }`, the wrapper was called once, and `assigned` equals the encoded target `"/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1%3Ftab%3Dtimeline"`.
- This directly exercises `clearSession`, `markSessionExpired`, and `loginRedirect` inside the wrapper.

Browser harness `console/e2e/401-harness.html`:

- Seeds a signed-in session, overrides fetch for `/__e2e/unauthorized` with a contract-shaped 401, and calls the app's real `api` singleton.
- Result: final URL `http://127.0.0.1:5173/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1`.
- The page shows `Your session expired. Sign in again to continue.`.
- `sessionStorage.getItem("omo-console-session-expired")` is `null` after the login page consumed the one-shot marker.
- This proves the app-side redirect and the cross-module session clear, not just a unit mock.

Screenshots:

- `.omo/evidence/omo-orchestration-platform-v1/task-32-console.png` exists and shows the login surface with "Sign in", "anon key only", and "no service role"; no expired notice.
- `.omo/evidence/omo-orchestration-platform-v1/task-32-console-401.png` exists and shows the same login surface with the danger notice "Your session expired. Sign in again to continue.".
- Both PNGs are 1416x808. The evidence says "at 1440x900"; I reproduced a fresh `Bun.WebView({ width: 1440, height: 900 })` screenshot of the login page and it also produced a 1416x808 PNG. The 1440x900 claim is the viewport request, not the PNG pixel size, so the screenshot content is consistent.
- The mobile login screenshot is 390x844, matching the stated 390px check.

## Frozen inputs and state-library check

```
$ sha256sum console/src/lib/contract.ts console/src/lib/contract.test.js controlplane/internal/contract/testdata/contract.ts.golden
1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5 *console/src/lib/contract.ts
48013b4049d5c56269d4bb1d0281bbdcaee52a1629a8b83ed2b708badb3843e9 *console/src/lib/contract.test.js
1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5 *controlplane/internal/contract/testdata/contract.ts.golden

$ diff -q console/src/lib/contract.ts controlplane/internal/contract/testdata/contract.ts.golden
EXIT=0
```

- The pin `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` matches task-1 evidence line 158 and both current files exactly.
- The frozen task-1 runtime test `src/lib/contract.test.js` ran in the 22-test suite and passed its runtime checks.

Caveat: the executor's `git diff --stat -- console/src/lib/contract.ts console/src/lib/contract.test.js ...` is not meaningful in this worktree because `console/` is untracked (`git status` shows `?? console/`). The SHA-256 pin is the valid evidence, and it matches.

Second state library:

```
$ grep -cE "redux|zustand|jotai|recoil|mobx|valtio|effector|xstate" console/package.json
0
$ grep -rcE "redux|zustand|jotai|recoil|mobx|valtio|effector|xstate" console/src
(no non-zero file counts)
$ grep -cE "redux|zustand|jotai|recoil|mobx|valtio|effector|xstate" console/bun.lock
0
```

Dependencies are `react`, `react-dom`, `react-router-dom`, and `@supabase/supabase-js` only. Auth state is React context plus `useState` over the framework-free `auth-core.ts` store; no second state library was introduced. No duplicated event/status/error vocabulary was found in app source; the guard test plus the injected-literal failure proves the guard works.

## Worktree hygiene and cleanup

Reviewer processes and artifacts:

- Started `bun run preview` on 4173 and `bun run dev` on 5173 for the browser checks, then killed both background sessions.
- `netstat -ano | grep LISTENING` after the kills: no listener on 5173, 4173, or 8099.
- Port 8099 (the executor's throwaway Go server) was not listening.
- Process scan for `platform-v1-wave1` after the kills matched only the scanner's own bash command; no `vite.exe` or Go server remained.
- The scratch root `.task32-gate-st_01a24931` was deleted; `test ! -e` passed.
- The temporary screenshot `omo-t32-view-check-01a24931.png` was deleted; `fs.existsSync` returned false.
- No `*.tmp`, `*.log`, `*.pid`, `*scratch*`, or `.task32*` files remain (excluding node_modules, dist, .git).
- The only `main.go` is the legitimate `controlplane/internal/contract/cmd/contractgen/main.go`.
- The only env file is `console/.env.example`.

Existing, not task-32, worktree state:

- `git status` shows modified root `package.json` and root `bun.lock`. The diff adds root `devDependencies.supabase: 2.122.1` and 31 lock lines (`@supabase/cli-*`, `@ecies/ciphers`, `@noble/*`). The plan's task 4 owns the root Supabase CLI pin (`supabase` CLI / local stack). This is not a console dependency and is not part of task 32; it appears to be concurrent task-4 work. No service-role key or console dependency was added at root.
- Empty directories `final-b2`, `final-b3`, `final-b4`, `final-b5`, `final-b6` exist at the worktree root. Each has 0 files and mtime 2026-12-06 00:29, which pre-dates the console files (10:07+). They are pre-existing empty leftovers, not task-32 scratch.
- `console/` and `controlplane/` are untracked in this worktree; no commit was made, per the task instruction.
- `console/dist/`, `console/node_modules/`, and `.env*` are gitignored by `console/.gitignore`.
- The 11 `task-32-*.png` evidence files exist; `console/e2e/` harnesses are documented dev-only files and are absent from `dist/`.

## What I did not run

- No live Supabase sign-in, session refresh, or logout; there is no Supabase instance in this worktree. The task card defers real auth/browser integration to tasks 43/45.
- No real expired-JWT request against a running authenticated Go API; no API routes exist in this worktree. The task card explicitly scopes the 401 proof to client-side injection, which I ran.
- No live Go control-plane process hosting the dist: there is no `cmd/` package in this worktree (task 2 not present). I verified the Go static handler with `TestStaticHosting`, including its real-dist subtest, and used Vite preview for the built-app browser checks; the task verification allowed either preview or the Go static server.
- No `go test ./...` full-suite run; the requested commands were `go build ./...`, `go vet ./...`, and `go test ./internal/api/ -run TestStaticHosting -count=1`, all of which I ran.
- No re-run of the executor's 390px/1280px `scrollWidth == clientWidth` assertions; I checked the mobile screenshot dimensions (390x844), the desktop screenshots, and the browser render paths required by this gate.
- No commit or push; no product-file edit.

## Verdict

**confirmed**

- failure_class: none
- confidence: high

The acceptance criteria are reproduced: build and typecheck pass with no errors, all client tests pass, Go build/vet and all eight static-hosting subtests pass, the bundle contains no `service_role` token or JWT/secret-like key, env usage is anon-key only, contract types are imported rather than copied (guard proven by injection), all eight routes plus login/redirect/404 exist, the built app and a deep route render through the browser with no server 404, the 401 wrapper clears the session and redirects, and the contract hash is exactly the frozen pin. The only discrepancies are evidence wording (1440x900 viewport vs 1416x808 PNG), a vacuous `git diff` claim for untracked console files (the hash pin is the real proof), absence of a live Go main/Supabase (disclosed and deferred by the plan), and unrelated root/empty-dir hygiene items that predate or belong to other tasks.
