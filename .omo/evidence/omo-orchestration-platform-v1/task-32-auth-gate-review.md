# Task 32 - independent gate review: console auth JWT migration

- Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`
- Reviewer: independent senpi-task child `st_01a24956` (depth 1)
- Date: 2026-12-06
- Scope: `.omo/evidence/omo-orchestration-platform-v1/task-32-auth-jwt.txt`,
  `console/src/lib/auth-api.ts`, `auth-core.ts`, `api.ts`,
  `console/src/auth/AuthProvider.tsx`, `console/src/auth/RequireAuth.tsx`,
  `console/.env.example`, `console/package.json`, the recorded screenshots,
  the contract hash, `controlplane/`, and both lockfiles.
- Product files edited: none. No commit, no push, no delegation.
- Verdict: **needs-fix**
- failure_class: **test-gap**
- confidence: **high**

The migration's behavior is confirmed end-to-end. One named gate item is not
met: the failed-refresh unit test asserts storage clearing, the one-shot
expiry flag, and the null listener emission, but it does not assert the
`/login?next=...` redirect. That redirect is asserted separately in
`auth-core.test.ts` / `api.test.ts` and I reproduced it in a real browser, so
this is a test-assertion gap, not a product defect. It still means the
brief's item 3 is only partially satisfied, so the gate is not "confirmed"
as written.

## Acceptance summary

| # | Check | Result |
|---|---|---|
| 1 | `bun run build`, `bun run typecheck`, `bun test` | PASS, all exit 0; 27 pass / 0 fail |
| 2 | no `supabase` in `console/src`, `package.json`, `.env.example`, `bun.lock`; none in `dist`; no service-role key | PASS, grep exit 1 everywhere |
| 3 | four auth endpoints are the only auth surface; tests exercise login/refresh/logout/me; failed-refresh test asserts clearing plus redirect | PARTIAL: four endpoints and four deep tests confirmed; failed-refresh test asserts clearing + notice + null emission, not the redirect |
| 4 | 401 from `/auth/refresh` clears the session and lands on `/login?next=...` | PASS, reproduced live; fresh screenshot is byte-identical to the recorded PNG |
| 5 | `contract.ts` and golden hash to `1e213cd...`; `controlplane/` untouched; no Supabase in lockfile | PASS (hash exact; no controlplane edit in the change window; both lockfiles clean) |
| 6 | leftover Supabase-era localStorage session discarded, not crashed or half-kept | PASS, reproduced live (key removed, redirect to login, no crash) |

## Commands and exits

### Build, typecheck, tests

```
$ cd console
$ bun run build
$ tsc --noEmit && vite build
vite v8.4.1 building client environment for production...
✓ 44 modules transformed.
dist/index.html                   0.44 kB │ gzip:  0.28 kB
dist/assets/index-nYvX3nA_.css   15.17 kB │ gzip:  3.31 kB
dist/assets/index-CHJTiXtn.js   284.12 kB │ gzip: 89.40 kB
✓ built in 220ms
BUILD_EXIT=0

$ bun run typecheck
$ tsc --noEmit
TYPECHECK_EXIT=0

$ bun test
27 pass
0 fail
244 expect() calls
Ran 27 tests across 7 files. [116.00ms]
TEST_EXIT=0
```

First failure: none. There was no failing build, typecheck, or test run to
record. The recorded build artifact name/size matches the executor evidence.

### Supabase removal

```
$ grep -rn "supabase" src package.json .env.example bun.lock
(no output)
GREP_EXIT=1                         # 1 = no match, the pass condition

$ grep -rni "supabase" dist
(no output)
DIST_EXIT=1

$ grep -rni "service_role\|servicerole\|service-role" dist
(no output)
SR_EXIT=1

$ grep -c "eyJ" dist/assets/*.js src/lib/*.ts
0 for every file (exit 1)
```

Root-level checks, outside the console package but relevant to "remains in
the lockfile":

```
$ grep -ni supabase bun.lock package.json
ROOT_GREP_EXIT=1

$ grep -ni supabase console/bun.lock console/package.json
CONSOLE_GREP_EXIT=1
```

### Environment and bundle

```
$ grep -rhn "VITE_[A-Z_]*" src .env.example | sort -u
121:  baseUrl: import.meta.env.VITE_API_BASE_URL ?? "",
1:# Console build-time configuration. Only VITE_ variables reach the browser.
445:// Production adapter. VITE_API_BASE_URL is empty for the Go-hosted console
448:  baseUrl: import.meta.env.VITE_API_BASE_URL ?? "",
4:  readonly VITE_API_BASE_URL?: string
4:VITE_API_BASE_URL=
```

Only `VITE_API_BASE_URL` remains; no `VITE_SUPABASE_*`. The built bundle
contains the storage key `omo-console-auth` (the same key used by the adapter
and the failed-refresh harness) and no Supabase/secret/JWT-looking literal.

## Auth surface and test depth

`grep -rn '"/auth/' src` returns exactly four request paths, all in
`src/lib/auth-api.ts`:

- `POST /auth/login` (line 394) - login stores access + refresh + user.
- `POST /auth/refresh` (line 289) - refresh rotates both tokens.
- `POST /auth/logout` (line 411) - logout sends `{ refreshToken }`.
- `GET /auth/me` (line 324) - restore validates the Bearer token and adopts
  the returned user.

No other module issues an auth request; `api.ts` only calls `/api/v1/*`.
`controlplane/` has no `/auth/` route at all (`grep` exit 1), which matches the
executor's disclosure that the Go control plane in this worktree does not yet
implement the four endpoints.

Test depth in `console/src/lib/auth-api.test.ts` is real, not shallow:

- sign-in: asserts URL, `POST`, JSON body `{email,password}`, and both tokens
  plus the user in storage.
- restore: asserts `GET /auth/me`, exact `Authorization: Bearer ...`, user
  adoption, and persistence of the refreshed user.
- refresh: seeds an already-expired stored session, asserts
  `POST /auth/refresh` with `{refreshToken}`, and asserts both tokens in
  storage were replaced.
- failed refresh: injects a 401 with the frozen `unauthenticated` envelope and
  asserts `getSession()` returns null, the storage key is gone, the listener
  received `[null]`, and `sessionStorage["omo-console-session-expired"]` is
  `"1"`.
- logout: asserts `POST /auth/logout` with the refresh token, 204 handling,
  storage removal, and `[null]` emission.

The fetch function is a boundary stub; the adapter under test is the real
implementation (URL construction, JSON parsing, JWT exp decoding, storage
state machine, generation guard, 401 handling). This is not a shallow mock.

The gap: the failed-refresh test does not itself assert the login redirect.
The redirect is covered by `auth-core.test.ts` (`resolveGuard` returns
`/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1` for signed-out) and by
`api.test.ts` (API 401 clears the session and assigns the same URL), and I
reproduced the composed path live. If the gate requires the failed-refresh
test to assert the redirect, the fix is to add that assertion or an
integration test that renders the provider plus `RequireAuth` with the failing
adapter. No product code change is needed.

## Live browser reproduction (failed refresh)

Method: `bun run dev -- --port 5179 --strictPort`, Chrome-backed
`Bun.WebView` at 1440x900, page `/e2e/auth-refresh-harness.html`. The harness
seeds an already-expired session under `omo-console-auth`, replaces only
`/auth/refresh` with a 401 `unauthenticated` envelope, starts the real app on
`/projects/p1/tasks/t1`, and lets the real `AuthProvider` + `authAdapter` +
`RequireAuth` run.

Observed in this session:

```
href       = http://localhost:5179/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1
pathname   = /login
search     = ?next=%2Fprojects%2Fp1%2Ftasks%2Ft1
stored     = null
noticeFlag = null            # login page consumed the one-shot flag
heading    = Sign in
notice     = Your session expired. Sign in again to continue.
```

A fresh screenshot captured from that live state has SHA-256
`fd6120a2bccd1289b5de4d8166164cf3b5d80f2145a1ab79f72f14a49b5604d5`, exactly
equal to the recorded `task-32-auth-jwt.png`. The image is 1416x808 (the
requested 1440x900 viewport renders to that PNG size, as the prior review also
noted). It displays the split login page: left brand panel with "Every task
has a state, a reason, and a timeline.", the signed-out copy about
short-lived access and rotating refresh, and the 8 pages / Bearer / 401 stat
row; right panel "AUTHENTICATION / Sign in" with a red-bordered notice
"Your session expired. Sign in again to continue.", email and password
fields, the orange "Sign in" button, and "short-lived access" / "rotating
refresh" below it. The image has no browser chrome or address bar, so the
`?next=` URL is proven by the live run above, not by the pixels.

## Legacy Supabase-era session

Seeded a Supabase v2-shaped value under the same key (`access_token`,
`refresh_token`, `expires_at`, `expires_in`, `token_type`, `user`) and loaded
`/projects/p1/tasks/t1`:

```
seeded  = {"access_token":"legacy-access","refresh_token":"...","expires_at":...,"user":{...}}
after   = href http://localhost:5179/login?next=%2Fprojects%2Fp1%2Ftasks%2Ft1
          stored = null
          notice = null
          heading = Sign in
          shell = false
```

A corrupt value (`"{not-json"`) behaved the same: storage key removed and a
redirect to `/login?next=%2Fprojects`. Both runs rendered the sign-in page; no
crash, no half-session, and no misleading expiry notice (the discard path is
silent, as declared).

Mechanism: `parseStored` requires `accessToken`, `refreshToken`, and a
`user.id`; the Supabase shape uses `access_token` / `refresh_token`, so it
returns null and `readStored` removes the key before returning null.

## Frozen inputs, controlplane, lockfiles

```
$ sha256sum console/src/lib/contract.ts controlplane/internal/contract/testdata/contract.ts.golden
1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5 *console/src/lib/contract.ts
1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5 *controlplane/internal/contract/testdata/contract.ts.golden
```

`find controlplane -type f -newermt '2026-12-06 10:30'` is empty. All
controlplane file mtimes are 00:01-10:14; the auth migration files are
11:08-11:09. `grep -rn '"/auth/' controlplane` exits 1. `go test
./internal/contract/ -run 'TestGolden|TestContract' -count=1` passes (exit 0).
Caveat: this worktree's baseline commit does not track `console/` or
`controlplane/` at all (`git status` shows both as untracked), so a git diff
cannot prove this; the mtime window plus the absence of auth code and the
contract test are the available evidence.

Neither `console/bun.lock` nor the root `bun.lock` contains a Supabase entry,
and neither package.json does either.

## Findings

1. **Gate-blocking (test-gap).** The failed-refresh test does not assert the
   login redirect. It asserts storage clearing, the expiry flag, and the null
   listener emission. Add the redirect assertion (or an integration test that
   composes the provider and guard) before calling item 3 fully met. Behavior
   itself is confirmed live.
2. **Non-blocking (documentation drift).** The plan still describes task 32 as
   "Supabase Auth 登录态" (`.omo/plans/omo-orchestration-platform-v1.md`
   lines 578-585), while the delivered stack replaces Supabase with
   control-plane-issued JWTs and the brief requires no Supabase dependency.
   The plan and stack decision should be reconciled so the next executor does
   not reintroduce Supabase.
3. **Non-blocking, out of this migration's four-endpoint surface.** The login
   page accepts any `next` value starting with `/`, including `//host/path`.
   In a clean browser run, a normal `next=/approvals` login reached
   `/approvals` ("Approval center"), while `next=//127.0.0.1:5182/approvals`
   left the app on `/login?next=...` with an empty root (blank page) rather
   than a cross-origin redirect. The check is pre-existing login-page code,
   not the new adapter; recommend rejecting `//` and `/\` and adding a unit
   test for `next` sanitization.

## What I did not run

- Real `POST /auth/login`, `/auth/refresh`, `/auth/logout`, and `GET /auth/me`
  against a live control plane: there is no auth handler or server in this
  worktree (`controlplane/` contains only the frozen contract and static
  host). The browser harness injects only the refresh 401.
- No real credentials or JWTs were used or recorded.
- Full `go test ./...`; I ran only the contract golden test plus the console
  suite.
- The `/auth/me` 401 -> refresh -> retry branch and the "logout while the
  control plane is unreachable" branch: implemented and read, but not
  exercised by a test or a live run.
- Mobile viewport and the other task-32 screenshots; this review only needs
  the failed-refresh and login images.
- The protocol-relative `next` edge was characterized only to the point above
  (blank page, no off-origin redirect observed); it is not fully understood
  and is not counted in the verdict.

## Cleanup

- Dev servers on 5179, 5180, 5181, and 5182 were killed; `netstat` shows no
  LISTENING socket on any of them.
- Temporary reviewer screenshots were deleted; no `task-32-auth-gate-review*.png`
  remains.
- No scratch root was created (`ls -d .task32*` finds nothing).
- `console/src`, `console/e2e`, `console/package.json`, and `console/bun.lock`
  have no mtime after 11:10; the only product-side write was the requested
  `bun run build` regenerating `console/dist`.
- The only file added by this review is this report.

## Verdict

**needs-fix**

- failure_class: test-gap
- confidence: high

The console auth migration itself is sound: build, typecheck, and all 27
tests pass; the bundle and lockfiles are Supabase-free; the four control-plane
auth endpoints are the only auth surface; login persists the pair, refresh
rotates it, logout revokes it, `/auth/me` restores a session; a refresh 401
clears storage, flags expiry, and lands on `/login?next=...` (reproduced with
a screenshot byte-identical to the recorded evidence); the contract and
golden still hash to the frozen pin; controlplane was untouched in the change
window; and a legacy Supabase-shaped localStorage value is discarded cleanly
without a crash or half-session. The single gate miss is the missing redirect
assertion in the failed-refresh test (the redirect is covered by other tests
and by the live run). Add that assertion and the gate can be re-run as
confirmed.
