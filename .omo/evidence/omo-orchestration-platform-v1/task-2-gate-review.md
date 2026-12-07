# Task 2 gate review - controlplane Go module and run skeleton

Date: 2026-12-06
Reviewer: independent gate review (senpi task st_01a24a5f), read-only on product code
Worktree: C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1
Card: .omo/plans/omo-orchestration-platform-v1.md lines 209-216 (task 2), v1.1 wording
Host toolchain: go1.27.1 windows/amd64; go.mod declares go 1.23

VERDICT: needs-fix
failure_class: spec-mismatch
confidence: high

The three acceptance commands pass, and the live probes behave as the card wants
except for two explicit card requirements that are not implemented: (1) a missing
DATABASE_URL does not fail startup with the variable name, and (2) "production only
accepts Postgres" has no enforcement or production signal anywhere. The task 2
evidence file was never written, and no commit touches controlplane/.

## Card requirements reviewed

What to do: cmd/controld/main.go with env config, /healthz, /readyz, structured slog,
SIGTERM graceful stop; DATABASE_URL by scheme selecting Postgres (pgx) or SQLite;
production accepts only Postgres; readiness depends on database connectivity and does
not query task 3 business tables.
Must NOT: heavy web framework (net/http or chi only), config in package-level globals,
external-hosted-database-specific environment variables.
Acceptance: go build ./... and go vet ./... pass; go test ./cmd/... -run TestHealth
-count=1 asserts /healthz 200, /readyz 200 against a live database, unknown path 404.
QA: happy - start with the task 4 local connection before business migrations, both
probes 200. failure - remove DATABASE_URL, startup exits non-zero and prints the
missing variable name.
Commit: Y | feat(controlplane): scaffold Go service with health and graceful shutdown
Evidence: .omo/evidence/omo-orchestration-platform-v1/task-2-boot.txt

## Command ledger (all exits recorded from this session)

| # | Command (from controlplane/) | Exit | Result |
|---|---|---|---|
| 1 | go build ./... | 0 | no output |
| 2 | go vet ./... | 0 | no output |
| 3 | go test ./cmd/... -run TestHealth -count=1 -v | 0 | selected exactly TestHealth; all 3 subtests PASS |
| 4 | TEST_DATABASE_URL=sqlite:<temp>/test.sqlite go test ./cmd/controld/ -count=1 | 0 | ok ... 0.559s |
| 5 | TEST_DATABASE_URL=sqlite:<temp>/test.sqlite go test ./... -count=1 | 0 | cmd/controld 0.729s, internal/api 0.477s, internal/contract 0.589s, internal/testdb 6.808s; 2 packages no test files |
| 6 | gofmt -l . | 0 | zero output (clean) |
| 7 | go test ./cmd/controld/ -run 'TestGateSchemeProbe|TestOpenDatabaseSelectsDriver|TestReadyzUnreachablePostgres' -count=1 -v (scratch probe added, then deleted) | 0 | all PASS; scheme table below |
| 8 | go test -race ./cmd/controld/ -count=1 | not available | go: -race requires cgo; enable cgo by setting CGO_ENABLED=1 (host has no gcc) |

TestHealth output (exit 0):
  === RUN   TestHealth
  === RUN   TestHealth/healthz_answers_200
  === RUN   TestHealth/readyz_answers_200_against_a_live_database
  === RUN   TestHealth/unknown_path_answers_404
  --- PASS: TestHealth (0.03s)

The readyz subtest opens a real SQLite file through openTempDB and pings it; the
404 subtest hits /nope on the real router. So the acceptance criterion is met by a
live database handle, not a mock.

## Scheme dispatch table (scratch probe, real openDatabase, exit 0)

| Input | driver | Error |
|---|---|---|
| sqlite:<temp>/zz_probe.db | sqlite | none; ping = nil (file created) |
| sqlite: (empty path) | <none> | "DATABASE_URL has an empty sqlite: path" |
| sqlite:// (empty path) | <none> | "DATABASE_URL has an empty sqlite: path" |
| postgres://u:p@127.0.0.1:1/db | postgres | none (no live server needed) |
| postgresql://u:p@127.0.0.1:1/db | postgres | none (no live server needed) |
| mysql://u:p@127.0.0.1:3306/db | <none> | DATABASE_URL scheme "mysql" is not supported by this build (want sqlite:, postgres:// or postgresql://) |
| relative-dir/data.db (no colon) | <none> | DATABASE_URL "relative-dir/data.db" has no scheme; want sqlite:, postgres:// or postgresql:// |
| unset (empty string) | <none> | DATABASE_URL is unset |
| empty/whitespace ("   ") | <none> | DATABASE_URL is unset |

Construction with postgres:// and postgresql:// succeeds while 127.0.0.1:1 refuses
connections. TestReadyzUnreachablePostgres then drives the real router and gets
/readyz 503 with body "not ready". A live container run with the same unreachable DSN
also returned healthz 200 and readyz 503 (below).

## Real surface (cross-built linux/amd64, run in Docker)

Native win32 cannot deliver SIGTERM to a Windows process, so the binary was built
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 and run in a container based on postgres:16
(local image). docker stop delivers a real SIGTERM to PID 1, so the graceful path
and exit code are genuine rather than simulated.

sqlite run (DATABASE_URL=sqlite:/tmp/probe.db, host port 60849):
  healthz: ok HTTP=200
  readyz:  ready HTTP=200
  unknown: HTTP=404
  docker stop -t 10: STOP_EXIT=0, 473 ms
  container State.ExitCode=0, State.Status=exited
  logs: {"level":"INFO","msg":"control plane listening","addr":":8080"}
        {"level":"INFO","msg":"control plane stopped"}
  after stop: curl HTTP=000 (connection refused); no LISTEN socket on 60849
  container removed; NO_LEFTOVER_CONTAINERS

Unreachable Postgres run (DATABASE_URL=postgres://u:p@127.0.0.1:1/db, port 59624):
  healthz: ok HTTP=200
  readyz:  not ready HTTP=503
  unknown: HTTP=404
  docker stop: exit code 0, 550 ms; port refused after stop; container removed

Missing DATABASE_URL run (no DATABASE_URL in the environment, port 60802):
  healthz: ok HTTP=200
  readyz:  not ready HTTP=503
  RUNNING_AFTER_1S=true (the process did not exit)
  logs contain only "control plane listening" then "control plane stopped"; no
  missing-variable message is printed
  SIGTERM stop exit code 0
  => the card's failure QA scenario ("startup exits non-zero and prints the missing
  variable name") is NOT satisfied; readinessPing deliberately turns unset config
  into a 503 pinger (see comment in ready.go) instead of a fatal startup error.

Port-release note: the surface script's first heuristic printed PORT_RELEASED=no
because netstat matched client-side TIME_WAIT sockets left by the curls. A
state-filtered check, netstat -ano | grep LISTENING | grep -E ':(60849|59624)',
printed NO_LISTENER_ON_PROBE_PORTS, and curl was refused; the ports were released.

## Card-level audit

| Requirement | Status | Evidence |
|---|---|---|
| Go module for controlplane | PASS | controlplane/go.mod, module github.com/tomllt/omo-k8s-orchestrator/controlplane |
| cmd/controld/main.go with env config | PASS | PORT, LOG_LEVEL, DATABASE_URL, SHUTDOWN_TIMEOUT read at call sites |
| /healthz 200 | PASS | TestHealth subtest; live 200 "ok" |
| /readyz depends on DB connectivity | PASS | 200 against live SQLite, 503 with unreachable Postgres/closed DB |
| readiness does not query business tables | PASS | driver ping / SELECT 1 only |
| structured slog | PASS | slog.NewJSONHandler(os.Stderr); live JSON log lines |
| SIGTERM graceful stop | PASS | live container SIGTERM: exit 0, 473 ms, port released |
| DATABASE_URL scheme -> pgx or SQLite | PASS | scheme table above |
| production only accepts Postgres | FAIL | no production signal is read and no enforcement exists anywhere in controlplane/; grep for PROD/ENV/environment/production found no code |
| missing DATABASE_URL -> non-zero exit + variable name | FAIL | live run stayed up, /readyz 503, exit 0, no message |
| Must NOT: heavy web framework | PASS | go.mod direct deps are pgx/v5 and modernc.org/sqlite; router is net/http ServeMux; no chi/gin/echo/gorilla |
| Must NOT: config in package-level globals | PASS | no package-level mutable config; every env read is at a call site and passed in (DATABASE_URL to readinessPing, PORT to addr, LOG_LEVEL to newLogger). Minor note: SHUTDOWN_TIMEOUT is read inside shutdownGrace()/run() rather than injected as a parameter, but it is not package-level state |
| Must NOT: hosted-DB-specific env vars | PASS | only DATABASE_URL (and TEST_DATABASE_URL in the test fixture); no SUPABASE_DB_URL etc. |
| No hardcoded DSN/credentials | PASS | non-test sources contain no DSN literal; only error text and comments mention schemes |
| Commit: Y | NOT DONE | controlplane/ is untracked; git log --all -- controlplane is empty |
| Evidence task-2-boot.txt | MISSING | see inventory below |

Acceptance criteria (build/vet/TestHealth) all pass. Two card requirements outside
those commands fail: the missing-config QA scenario and the production-only-Postgres
rule. The production rule has no defined signal in the plan or the repository
(no NODE_ENV/APP_ENV/ENVIRONMENT/PRODUCTION usage in controlplane, k8s, Dockerfile,
or compose), so choosing that signal is a decision the executor cannot infer from
the card; enforcement is still absent either way.

## Evidence inventory

- .omo/evidence/omo-orchestration-platform-v1/task-4-testdb.txt exists (12645 bytes,
  2026-12-06 14:01). It records task 4's SQLite fixture, toolchain, delivered files,
  and explicitly defers Postgres mode to task 4b.
- No file matching *task-2* exists anywhere under the worktree .omo/ or the main
  checkout .omo/. The card's required task-2-boot.txt is absent. The executor wrote
  no task 2 evidence file; that is the card-level evidence gap.
- The worktree HEAD is the baseline commit; controlplane/ is untracked, so the
  card's "Commit: Y" entry was not fulfilled in this worktree.

## Cleanup

- Two scratch test files (cmd/controld/zz_gate_probe_test.go, zz_gate_probe2_test.go)
  were created only to log scheme dispatch, run, and deleted. find cmd internal
  -name 'zz_*' -o -name '*gate_probe*' returns nothing.
- Scratch temp dir C:/Users/Administrator/AppData/Local/Temp/omo-task2-gate (binary,
  scripts, TEST_DATABASE_URL file) was deleted; ls reports no such directory.
- All probe containers were removed (docker ps -a --filter name=gate-controld is
  empty); no controld process remains (tasklist has none).
- No product file was edited, no commit was made, no child task was delegated.

## Reviewer-side hiccups (not product findings)

- First scratch probe failed to compile because it used t.Context(), which requires
  go1.24 while the module declares go1.23: "testing.(*B).Context requires go1.24 or
  later (module is go1.23)". Rerun with context.Background() passed.
- First Docker create failed because Git-Bash rewrote --entrypoint /usr/local/bin/...
  into a Windows path ("C:/Program Files/Git/usr/local/bin/controld"). Rerun with
  //usr/local/bin/controld succeeded. The half-created container was removed.

## Not run

- Race detector: unavailable on this host (no cgo/gcc; go test -race refuses to run).
- Live positive Postgres path: not run. Only unreachable Postgres was probed, since
  task 2 explicitly needs no live Postgres and readiness must not query business
  tables. The local SQLite path was exercised live.
- Native win32 SIGTERM: not deliverable by the OS; the SIGTERM contract was exercised
  in the Linux container instead.
- No review of task 3 business tables, the console, or later-wave code; out of scope.

## What would clear the verdict

1. Make an unset/empty DATABASE_URL a startup error that names the variable (the
   card's failure scenario), instead of serving /healthz with /readyz 503.
2. Enforce "production only accepts Postgres" under a production signal, and name
   that signal in the plan or a signed decision first; today no such signal exists.
3. Write .omo/evidence/omo-orchestration-platform-v1/task-2-boot.txt with the boot,
   probe, and scheme evidence.
4. Land the card's Commit: Y entry.
