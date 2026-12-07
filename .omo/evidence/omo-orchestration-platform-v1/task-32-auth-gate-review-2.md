# Task 32 - independent gate review (repaired cookie/memory auth)

- Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`
- Reviewer: independent senpi-task child `st_01a24972` (depth 1)
- Date: 2026-12-06
- Scope: task 32 card in `.omo/plans/omo-orchestration-platform-v1.md` (v1.1 wording), Repair section of `.omo/evidence/omo-orchestration-platform-v1/task-32-auth-jwt.txt`, `console/src/lib/{auth-api.ts,auth-core.ts,api.ts}`, `console/src/auth/{AuthProvider.tsx,RequireAuth.tsx}`, `console/src/pages/LoginPage.tsx`, `console/src/lib/{auth-api.test.ts,auth-core.test.ts,api.test.ts}`, `console/e2e/mock-control-plane.ts`, and recorded screenshots.
- Product files edited: none. No commit, no push, no delegation.

## Verdict

**confirmed**

- failure_class: none
- confidence: high

All seven verification items pass against the v1.1 task 32 card. The repaired console keeps the access JWT solely in module memory (`auth-api.ts`) and relies on the server-set `HttpOnly` refresh cookie (`Path=/api/v1/auth`, `credentials: "include"`) without ever persisting tokens to Web Storage or reading/writing `document.cookie`. The failed-refresh unit test exercises the exact `sessionAuthState` -> `setAuthState` -> `getAuthState` -> `resolveGuard` path used by `AuthProvider` and `RequireAuth`, and mutating a scratch copy to drop the redirect or `next` query fails immediately (`exit 1`). All five `sanitizeNextPath` probes stay same-origin, the live browser run against `e2e/mock-control-plane.ts` reproduces clean `/login`, cookie-backed reload restore on `/projects`, and `401` `/auth/refresh` redirect to `/login?next=%2Fprojects` with byte-identical screenshots (`9efe8daa...`, `41896420...`, `fd6120a2...`), `contract.ts` and its golden still hash to `1e213cd0...`, and the executor's disclosed limits belong to task 43 / task 45 rather than violating task 32.

---

## 1. Build, typecheck, and unit test suite

```
$ cd console && bun run build
$ tsc --noEmit && vite build
vite v8.4.1 building client environment for production...
44 modules transformed.
dist/index.html                   0.44 kB | gzip:  0.28 kB
dist/assets/index-nYvX3nA_.css   15.17 kB | gzip:  3.31 kB
dist/assets/index-BD5kt2Pe.js   284.07 kB | gzip: 89.42 kB
BUILD_EXIT=0

$ cd console && bun run typecheck
$ tsc --noEmit
TYPECHECK_EXIT=0

$ cd console && bun test
33 pass
0 fail
291 expect() calls
Ran 33 tests across 7 files. [128.00ms]
TEST_EXIT=0
```

First failure: none (clean run across build, typecheck, and all 7 test files).

---

## 2. Token storage & httpOnly cookie invariants

Static greps in `console/`:

```
$ grep -rn "localStorage" src --include="*.ts" --include="*.tsx" | grep -v "\.test\."
(no output)
EXIT=1

$ grep -rn "sessionStorage" src --include="*.ts" --include="*.tsx" | grep -v "\.test\."
src/lib/auth-core.ts:66:    globalThis.sessionStorage?.setItem(SESSION_ACTIVITY_KEY, "1")
src/lib/auth-core.ts:74:    globalThis.sessionStorage?.removeItem(SESSION_ACTIVITY_KEY)
src/lib/auth-core.ts:82:    return globalThis.sessionStorage?.getItem(SESSION_ACTIVITY_KEY) === "1"
src/lib/auth-core.ts:90:    globalThis.sessionStorage?.setItem(SESSION_EXPIRED_NOTICE, "1")
src/lib/auth-core.ts:91:    globalThis.sessionStorage?.removeItem(SESSION_ACTIVITY_KEY)
src/pages/LoginPage.tsx:21:      if (window.sessionStorage.getItem(SESSION_EXPIRED_NOTICE) === "1") {
src/pages/LoginPage.tsx:22:        window.sessionStorage.removeItem(SESSION_EXPIRED_NOTICE)
EXIT=0

$ grep -rn "omo-console-auth" src e2e dist README.md .env.example
(no output)
EXIT=1

$ grep -rn "refreshToken" src --include="*.ts" --include="*.tsx" | grep -v "\.test\."
src/lib/auth-api.ts:108:// Login and refresh responses may still carry a refreshToken field for older
EXIT=0

$ grep -rnE "DATABASE_URL|JWT_SECRET|PRIVATE_KEY" dist/
(no output)
EXIT=1
```

Built bundle (`console/dist/assets/index-BD5kt2Pe.js`) inspection:
- `localStorage`: 0 matches.
- `document.cookie`: 0 matches.
- `omo-console-auth`: 0 matches.
- `sessionStorage`: only the two non-secret `"1"` marker keys (`omo-console-session-active` and `omo-console-session-expired`). Neither holds any JWT, refresh token, or user data.

Adapter and runtime verification:
- `console/src/lib/auth-api.ts` stores `MemorySession` (`{ accessToken, expiresAt, user }`) in a module closure variable `session` (`let session: MemorySession | null = null`).
- `parseLogin` and `refreshInternal` extract only `accessToken` and `user`; any `refreshToken` field returned by an older server is ignored.
- `login`, `refresh`, and `logout` pass `credentials: "include"` so the browser sends/stores the `HttpOnly` cookie; JavaScript never reads `document.cookie` or sets a `Cookie` header.
- Verified at runtime in `Bun.WebView` against the built `console/dist`: after sign-in and reload on `/projects`, `document.cookie === ""`, `localStorage` is empty (`[]`), and `sessionStorage` contains only `[["omo-console-session-active", "1"]]`.

---

## 3. Failed-refresh test sensitivity (scratch mutation)

Inspection of `console/src/lib/auth-api.test.ts` (`a 401 from /auth/refresh clears the session, flags expiry and redirects to login`):
- Calls `rememberSessionActivity()`, injects `401` (`unauthenticated`) from `/api/v1/auth/refresh`.
- Hooks `adapter.onChange((session) => { states.push(session); setAuthState(sessionAuthState(session)) })`, matching `AuthProvider.tsx` (`applySession` -> `setAuthState(sessionAuthState(session))`).
- Asserts `adapter.getSession()` resolves `null`, `states` equals `[null]`, `getAuthState()` equals `{ status: "signed-out", session: null }`, `sessionStorage` has `[SESSION_EXPIRED_NOTICE, "1"]` (and no tokens), and `resolveGuard(getAuthState(), "/projects")` equals `{ action: "redirect", to: "/login?next=%2Fprojects" }`, matching `RequireAuth.tsx` (`resolveGuard(state, location.pathname)`).

Scratch copy mutations in `C:/Users/Administrator/AppData/Local/Temp/qa-task32-review-st01a24972` (copied `auth-api.ts`, `auth-core.ts`, `auth-adapter.ts`, `auth-api.test.ts`):

1. **Baseline scratch run**: `8 pass, 0 fail, 51 expect() calls`, `BASELINE_EXIT=0`.
2. **Mutation 1 — remove redirect in `resolveGuard`** (`return { action: "redirect", to: loginRedirect(pathname) }` -> `return { action: "allow" }`):
   - `6 pass, 2 fail`, `MUTATED1_EXIT=1`.
   - First failure at `auth-api.test.ts:299`:
     `error: expect(received).toEqual(expected)` — expected `{ "action": "redirect", "to": "/login?next=%2Fprojects" }`, received `{ "action": "allow" }` in `(fail) control-plane auth adapter > a 401 from /auth/refresh clears the session, flags expiry and redirects to login`.
3. **Mutation 2 — remove `?next=...` in `loginRedirect`** (`return \`${LOGIN_PATH}?next=${encodeURIComponent(next)}\`` -> `return LOGIN_PATH`):
   - `6 pass, 2 fail`, `MUTATED2_EXIT=1`.
   - First failure at `auth-api.test.ts:299`:
     `error: expect(received).toEqual(expected)` — expected `{ "action": "redirect", "to": "/login?next=%2Fprojects" }`, received `{ "action": "redirect", "to": "/login" }`.

---

## 4. `sanitizeNextPath` probes

Executed directly against `sanitizeNextPath` imported from `console/src/lib/auth-core.ts`:

| Input | Output | Result |
|---|---|---|
| `"//evil.example"` | `"/projects"` | Rejected (protocol-relative) |
| `"\\\\evil.example"` | `"/projects"` | Rejected (does not start with `/`, contains `\`) |
| `"https://evil.example"` | `"/projects"` | Rejected (scheme + `://`) |
| `"/\t/evil"` | `"/projects"` | Rejected (control char `\u0009`) |
| `"/projects/p1/tasks/t1"` | `"/projects/p1/tasks/t1"` | Preserved (same-origin path) |

`LoginPage.tsx` passes both `?next=` (`params.get("next")`) and `location.state.from` through `sanitizeNextPath` before calling `<Navigate>` or `navigate()`. None of the escape probes escape same-origin.

---

## 5. Real app vs `e2e/mock-control-plane.ts` (Bun.WebView, 1440x900)

Server started with `PORT=5185 bun e2e/mock-control-plane.ts` serving `console/dist` (`bash_19`, killed after run):

1. **(a) Clean `/login` (fresh browser context, no cookie, no session marker)**:
   - Mock saw `POST /api/v1/auth/refresh` (`cookiePresent=false -> 401`).
   - Observed: `href=http://127.0.0.1:5185/login`, `heading="Sign in"`, `notices=[]`, `documentCookie=""`, `localStorageKeys=[]`, `sessionStorageKeys=[]`, `scrollWidth=1416 === clientWidth=1416`.
   - Screenshot SHA-256: `9efe8daa7388ecb2f8e3fbcffca7e95de748f02bde1af5c387e5a9a1abd12d7b` — byte-identical to recorded `task-32-auth-cookie-login.png`.

2. **(b) Sign in + reload restore `/projects`**:
   - Submitted `e2e@example.test` -> mock returned `{ accessToken: "access-1", user: { id: "u-e2e", email: "e2e@example.test" } }` with `Set-Cookie: omo_refresh=refresh-1; HttpOnly; SameSite=Strict; Path=/api/v1/auth; Max-Age=2592000`.
   - Navigated again to `http://127.0.0.1:5185/projects` (full page reload wiping JS memory).
   - Mock logs proved reload round-trip: `POST /api/v1/auth/refresh` (`cookiePresent=true -> 200`, rotated cookie `refresh-2`, returned `{ accessToken: "access-2" }`) followed by `GET /api/v1/auth/me` (`authorization=Bearer access-2 -> 200`).
   - Observed: `href=http://127.0.0.1:5185/projects`, `pageTitle="Projects"`, `identity="e2e@example.test"`, `documentCookie=""`, `localStorageKeys=[]`, `sessionStorageEntries=[["omo-console-session-active","1"]]`, `scrollWidth=1416 === clientWidth=1416`.
   - Screenshot SHA-256: `418964203d52b21abaaf90e1205b80922fea9a73c6d92d40de5ea94c1bd28935` — byte-identical to recorded `task-32-auth-cookie.png` (and `task-32-auth-cookie-signed-in.png`).

3. **(c) 401 from `/api/v1/auth/refresh` -> `/login?next=%2Fprojects` + expired notice**:
   - Triggered `fetch("/__expire")` (`204`, cleared cookie and set `forceRefresh401=true`), then reloaded `http://127.0.0.1:5185/projects`.
   - Mock logs: `POST /api/v1/auth/refresh` (`cookiePresent=false force401=true -> 401`).
   - Observed: `href=http://127.0.0.1:5185/login?next=%2Fprojects`, `pathname="/login"`, `search="?next=%2Fprojects"`, `notices=["Your session expired. Sign in again to continue."]`, `documentCookie=""`, `localStorageKeys=[]`, `sessionStorageKeys=[]`, `scrollWidth=1416 === clientWidth=1416`.
   - Screenshot SHA-256: `fd6120a2bccd1289b5de4d8166164cf3b5d80f2145a1ab79f72f14a49b5604d5` — byte-identical to recorded `task-32-auth-cookie-refresh-401.png`.

Visual inspection of all three PNGs via `read` confirms clean split login view, clean Projects shell (`e2e@example.test`), and red-bordered `"Your session expired. Sign in again to continue."` banner with no layout clipping.

---

## 6. Frozen contract hash & Supabase removal

```
$ sha256sum console/src/lib/contract.ts controlplane/internal/contract/testdata/contract.ts.golden
1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5 *console/src/lib/contract.ts
1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5 *controlplane/internal/contract/testdata/contract.ts.golden

$ cd controlplane && go test ./internal/contract/ -count=1
ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract 0.509s
CONTRACT_GO_EXIT=0

$ cd controlplane && go test ./internal/api/ -run TestStaticHosting -count=1
ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api 0.361s
STATIC_HOST_EXIT=0

$ cd console && grep -rni "supabase" . --exclude-dir=node_modules
(no output)
EXIT=1
```

Note on `console/node_modules/@supabase`: `package.json`, `bun.lock`, `src/`, `e2e/`, `dist/`, `README.md`, `.env.example`, `index.html`, `tsconfig.json`, and `vite.config.ts` contain zero references to `supabase` (`EXIT=1`). Unpruned files from pre-migration (`Dec 6 10:07`) remain inside `console/node_modules/@supabase/*` on disk, unreferenced by `bun.lock`, `package.json`, or the built bundle.

---

## 7. Assessment of executor's disclosed limits

| Disclosed limit | Verdict vs Task 32 card | Belongs to |
|---|---|---|
| Mock stands in for real Go auth handler | **Within Task 32 scope (no violation).** Task 32 depends only on Task 1 and runs in parallel with Task 43; Task 32 QA explicitly limits auth 401 testing to client/injected responses (`仅在客户端测试中注入 401 响应`). | **Task 43** (Go endpoints + middleware) & **Task 45 / F3** (live Go integration) |
| `Secure` cookie attribute & split-origin CORS untested | **Within Task 32 scope (no violation).** `Secure` and CORS response headers are Go server / TLS deployment concerns; the console adapter already sets `credentials: "include"` and supports `VITE_API_BASE_URL`, while Task 32 targets same-origin Go static hosting (`/`). | **Task 43** (Go CORS / `Set-Cookie`) & **Task 44** (TLS deployment) |
| Proactive refresh timer untested in a real browser | **Within Task 32 scope (no violation).** Reload rotation is browser-verified; JWT `exp` parsing and manual `refresh()` are unit-tested (`autoRefresh: false` in `auth-api.test.ts`, so timer firing itself is only code-inspected). Live expired/rotated control-plane JWT browser testing is explicitly assigned downstream. | **Task 45** (`带过期 JWT 访问真实受保护接口的浏览器联调归任务 45`) & **Task 43** |

---

## Cleanup

- Background mock control plane (`bash_19` on port `5185`) terminated via `kill_bash`; `netstat -ano` confirms no listener on `5180` or `5185`.
- Temporary mutation scratch directory `C:/Users/Administrator/AppData/Local/Temp/qa-task32-review-st01a24972` removed and confirmed absent.
- `git status --short` confirms no product files were modified; `task-32-auth-gate-review-2.md` is the only file added by this review.
