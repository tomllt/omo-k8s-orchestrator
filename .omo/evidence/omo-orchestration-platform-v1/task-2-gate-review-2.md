# Task 2 gate re-review - controlplane Go module and run skeleton

Date: 2026-12-06
Reviewer: independent gate re-review (senpi task st_01a24abf), read-only on product code
Worktree: C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1
Card: .omo/plans/omo-orchestration-platform-v1.md lines 209-216 (task 2), v1.1 wording
Prior verdict: .omo/evidence/omo-orchestration-platform-v1/task-2-gate-review.md
  (needs-fix / spec-mismatch; two failed items: production-only Postgres, missing DATABASE_URL)
Host toolchain: go1.27.1 windows/amd64; go.mod declares go 1.23; Docker server 29.9.2

VERDICT: confirmed
failure_class: none
confidence: high

Both items the prior review failed are genuinely fixed at the process boundary, not only
in unit tests. A production environment now refuses sqlite:, mysql: and scheme-less
DATABASE_URLs before listening and names both the environment and the offending scheme;
a missing/empty/whitespace DATABASE_URL exits non-zero and names DATABASE_URL; and the
full acceptance/regression suite plus the live SIGTERM surface are green.

## What changed since the prior review

- controlplane/cmd/controld/config.go adds `startConfigFromEnv`: a blank DATABASE_URL
  returns `errDatabaseURLUnset`, and `validateProductionDatabaseURL` enforces Postgres
  when `ENVIRONMENT` is production. main.go logs the error and exits 1.
- Production is matched as `strings.EqualFold(strings.TrimSpace(env), "production")`.
  The scheme is parsed, never dialed, so unreachable Postgres still starts.
- New tests: config_test.go (missing variable, production reject/accept, other
  environments), dsn_test.go (driver selection, unreachable Postgres readiness).
- This review edited no product file, made no commit, and delegated no child task.

## Command ledger (all exits recorded in this session)

Commands 1-5 run from `controlplane/`. First failure column is "none" throughout:
every command exited 0 and no probe deviated from its expected outcome. The only
non-zero process codes in this review were expected: exit 1 from the three startup
gate probes, and 143 from force-killing a process that was supposed to stay up.

| # | Command | Exit | Result | First failure |
|---|---|---|---|---|
| 1 | `go build ./...` | 0 | no output | none |
| 2 | `go vet ./...` | 0 | no output | none |
| 3 | `go test ./cmd/... -run TestHealth -count=1 -v` | 0 | exactly TestHealth ran; 3/3 subtests PASS | none |
| 4 | `TEST_DATABASE_URL=sqlite:<temp>/test.sqlite go test ./... -count=1` | 0 | cmd/controld 0.674s, internal/api 0.407s, internal/contract 0.466s, internal/testdb 6.740s; 2 packages no test files | none |
| 5 | `gofmt -l .` | 0 | zero output (clean) | none |
| 6 | `go test ./cmd/controld/ -run 'TestStartConfigFromEnv\|TestOpenDatabaseSelectsDriver\|TestReadyzUnreachablePostgres' -count=1 -v` | 0 | all 5 top-level tests and every subtest PASS (0.442s) | none |
| 7 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o <temp>/controld-linux ./cmd/controld` | 0 | no output | none |

TestHealth output (exit 0):

```
=== RUN   TestHealth
=== RUN   TestHealth/healthz_answers_200
=== RUN   TestHealth/readyz_answers_200_against_a_live_database
=== RUN   TestHealth/unknown_path_answers_404
--- PASS: TestHealth (0.00s)
    --- PASS: TestHealth/healthz_answers_200 (0.00s)
    --- PASS: TestHealth/readyz_answers_200_against_a_live_database (0.00s)
    --- PASS: TestHealth/unknown_path_answers_404 (0.00s)
PASS
ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/cmd/controld  0.423s
```

The readyz subtest uses `openTempDB` (a real SQLite file) and pings it; the 404 subtest
hits the real router. The acceptance criterion is still met against a live handle.

## Item 1 - production only accepts Postgres

Probe method: build the real Windows binary, spawn it with an explicit environment and
PORT, and observe the real exit code, stderr JSON, and HTTP probes. A "start" row means
the process logged `control plane listening` and `/healthz` answered 200; it was then
force-terminated for the probe (exit 143), which is expected. Graceful SIGTERM is covered
by the container run below. `sqlite:<temp>` is a throwaway file under the review temp dir.

Policy actually implemented and observed: `ENVIRONMENT` is trimmed and compared
case-insensitively to the exact word `production`; the DATABASE_URL scheme is lowercased
and compared to `postgres` / `postgresql`. `Production` and `" production "` therefore
enforce; `prod`, `""` and unset do not. This matches the code's claim ("when ENVIRONMENT
is production") and is a deliberate exact-name policy, not a bug. It is fail-open if an
operator sets `ENVIRONMENT=prod` or forgets the variable; see residual notes.

Matrix (observed, 20 process probes; `/readyz` shown only for starts):

| DATABASE_URL | production | Production | " production " | prod | "" (empty) | development | test | unset |
|---|---|---|---|---|---|---|---|---|
| `sqlite:<temp>/env.db` | exit 1, reject | exit 1, reject | exit 1, reject | start 200/200 | start 200/200 | start 200/200 | start 200/200 | start 200/200 |
| `mysql://u:p@127.0.0.1:3306/db` | exit 1, reject | exit 1, reject | exit 1, reject | start 200/503 | start 200/503 | - | - | - |
| `relative-dir/data.db` (no colon) | exit 1, reject | exit 1, reject | exit 1, reject | start 200/503 | start 200/503 | - | - | - |
| `postgres://u:p@127.0.0.1:1/db` | start 200/503, 43 ms | start 200/503, 42 ms | start 200/503, 43 ms | start 200/503 | start 200/503 | start 200/503 | - | start 200/503 |

Production rejection messages (stderr `err` field, JSON wrapper omitted):

```
production + sqlite:      ENVIRONMENT=production requires a postgres:// or postgresql:// DATABASE_URL; got scheme "sqlite"
production + mysql:       ENVIRONMENT=production requires a postgres:// or postgresql:// DATABASE_URL; got scheme "mysql"
production + no-colon:    ENVIRONMENT=production requires a postgres:// or postgresql:// DATABASE_URL: DATABASE_URL "relative-dir/data.db" has no scheme; want sqlite:, postgres:// or postgresql://
```

Each rejection exited 1 and produced no listener; the error names `ENVIRONMENT=production`
and, where one exists, the offending scheme. The no-colon case names the environment and
states the URL has no scheme (there is no scheme to name), with the offending URL quoted.

Production + Postgres started and answered `/healthz` 200 while 127.0.0.1:1 refused
connections. An eager dial would have failed; startup succeeded, so construction is lazy.
`/readyz` correctly reported 503 for that unreachable server. `postgresql://` is accepted
by the same branch and by `TestOpenDatabaseSelectsDriver`.

## Item 2 - missing DATABASE_URL and unreachable URLs

| DATABASE_URL input | Exit | stderr `err` field | Names DATABASE_URL |
|---|---|---|---|
| unset (`env -u`) | 1 | `DATABASE_URL is unset or blank; set DATABASE_URL to a sqlite: or postgres:// URL` | yes |
| empty (`DATABASE_URL=`) | 1 | same | yes |
| whitespace only (`"   \t "`) | 1 | same | yes |

Full log line shape (one line per case):

```
{"time":"...","level":"ERROR","msg":"invalid startup configuration","err":"DATABASE_URL is unset or blank; set DATABASE_URL to a sqlite: or postgres:// URL"}
```

No listener was opened in any of the three cases. This is the card's failure QA scenario
("remove DATABASE_URL, startup exits non-zero and prints the missing variable name").

Well-formed but unreachable Postgres (`postgres://u:p@127.0.0.1:1/db`):

| ENVIRONMENT | Start | /healthz | /readyz | Body |
|---|---|---|---|---|
| development | yes, listening in 42 ms | 200 | 503 | `not ready` |
| unset | yes, listening in 43 ms | 200 | 503 | `not ready` |

The 503 body is the fixed string `not ready`; no driver error or DSN reaches the client.

## Item 3 - acceptance and regression

Covered by the command ledger above. All five card/regression commands exited 0:
build, vet, TestHealth (3/3 subtests), full `go test ./...` with a real SQLite
`TEST_DATABASE_URL`, and `gofmt -l .` with empty output. The fix-specific unit tests
also pass: missing/blank DATABASE_URL, production rejection of sqlite/mysql, production
acceptance of postgres/postgresql without dialing, and unset/development/test sqlite
starts.

## Item 4 - live surface and SIGTERM

Native win32 cannot deliver SIGTERM to a Windows process, so the binary was cross-built
`CGO_ENABLED=0 GOOS=linux GOARCH=amd64` and run in Docker (alpine:latest), the same
approach as the prior review.

Run: `docker run -d --name gate2-controld -p 127.0.0.1:54448:8080 -e
DATABASE_URL=sqlite:/tmp/probe.db -e SHUTDOWN_TIMEOUT=10s -v <temp>:/probe:ro
--entrypoint /probe/controld-linux alpine:latest`

| Check | Result |
|---|---|
| container start | running, PID 18858 |
| GET /healthz | HTTP 200 |
| GET /readyz (live sqlite file) | HTTP 200 |
| docker stop -t 10 | STOP_EXIT=0, 526 ms |
| container State.ExitCode | 0, State.Status=exited, State.Error empty |
| logs | `control plane listening` then `control plane stopped` |
| host port after stop | curl HTTP 000; `netstat -ano \| grep LISTENING \| grep :54448` = no listener |
| cleanup | container removed; `docker ps -a --filter name=gate2-controld` empty |

The exit code 0 after a real SIGTERM to PID 1 confirms the graceful path, and the port
was released.

## Item 5 - Must-NOT audit

| Requirement | Status | Evidence |
|---|---|---|
| net/http only (no heavy framework) | PASS | cmd/controld uses net/http ServeMux; grep for gin/chi/echo/gorilla/labstack in *.go returned none; go.mod direct deps are pgx/v5 and modernc.org/sqlite only |
| no config in package-level globals | PASS | the only package-level vars in cmd/controld are the two immutable error sentinels `errDatabaseURLUnset` and `errProductionRequiresPostgres`; DATABASE_URL/ENVIRONMENT/PORT/LOG_LEVEL/SHUTDOWN_TIMEOUT are read at call sites and passed in (startConfig, newLogger, shutdownGrace) |
| no hardcoded DSN or credentials | PASS | non-test sources contain no DSN or credential literal; schemes appear only in error text/comments. Test fixtures use loopback fake DSNs (127.0.0.1:1, 127.0.0.1:3306) |
| readiness depends on DB, no business tables | PASS | readyHandler calls the injected pinger with a 2 s bound; sqlite uses PingContext, postgres uses pool.Ping; no SQL beyond the driver ping |
| structured slog | PASS | slog.NewJSONHandler(os.Stderr); live lines are JSON |

The prior review's minor note remains: SHUTDOWN_TIMEOUT is read inside `shutdownGrace()`
rather than injected, but it is not package-level state and does not violate the Must-NOT.

## Item 6 - evidence inventory

- `task-2-gate-review.md` exists (prior verdict, 11,739 bytes).
- `task-2-gate-review-2.md` is this file.
- The card-required `.omo/evidence/omo-orchestration-platform-v1/task-2-boot.txt` still
  does not exist. Per the re-review brief this stays a recorded evidence gap, not a
  blocker for the two fixes.
- `controlplane/` is still untracked and `git log -- controlplane/` is empty, so the
  card's "Commit: Y" entry remains unfulfilled. That is a card-level gap outside the two
  re-reviewed items; this review was instructed not to commit.

## Residual notes (non-blocking)

1. `ENVIRONMENT` is not named in the plan or PRD; the fix introduced the signal in code
   and tests only. The behavior is correct, but documenting the signal (or signing the
   choice) would prevent a deployment from using a different variable name and silently
   skipping the production gate.
2. Because the match is exact, `ENVIRONMENT=prod` and unset are not production and accept
   sqlite. That is consistent with the implemented/claimed policy, but it is fail-open
   for a misconfigured production deployment. Requiring an explicit environment in
   production manifests, or accepting a documented alias set, would close it.
3. The card's `task-2-boot.txt` evidence file and the task 2 commit are still missing
   (see Item 6).

## Cleanup

- Review temp dir `C:/Users/Administrator/AppData/Local/Temp/omo-task2-gate2` (Windows
  and linux binaries, probe SQLite files) deleted; TEMP_DELETED.
- No `controld` process remains (NO_CONTROLD_PROCESS); no gate2 container remains
  (NO_GATE2_CONTAINER).
- No scratch test files in the repo (`find` for `zz_*` / `*gate_probe*` empty); no
  `controlplane/relative-dir` was created by the no-colon probes.
- No product file was edited, no commit was made, no child task was delegated.

## Not run

- Race detector: unavailable on this host (no cgo/gcc), same limitation as the prior
  review.
- Live positive Postgres server: not run. Task 2 needs only scheme selection and lazy
  construction; the unreachable-Postgres path exercises startup and /readyz 503.
- Native win32 SIGTERM: not deliverable by the OS; the Linux container covers the signal
  contract.
- Task 3 business tables, console, and later-wave code: out of scope.
