# Task 4 - independent gate review

verdict: needs-fix
failure_class: implementation
confidence: high

Reviewer: `st_01a249ce`. Wave worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`, branch `ulw/platform-v1-wave1`, HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484` (unchanged; nothing committed, no product file edited).

Scope: the task 4 card at `.omo/plans/omo-orchestration-platform-v1.md:233-241`, now scoped to the SQLite path only; the Postgres container and cross-dialect work lives in card 4b (`:243-249`). Files read and exercised: `scripts/db-test.sh`, `scripts/db-test.ts`, `controlplane/internal/testdb/testdb.go`, `testdb_test.go`, `parity_test.go`, and `controlplane/internal/testdb/parity/{parity,canonical,checks,load_sqlite}.go`. Prior evidence `.omo/evidence/omo-orchestration-platform-v1/task-4-testdb.txt` was read and independently re-run, not trusted.

Bottom line: every acceptance command in the card passes, the SQLite fixture isolates and cleans up for real, and the comparator reports every difference with both sides. The task still ships two implementation defects that I reproduced by running: (1) the implicit `REFERENCES parent` resolution in `load_sqlite.go` is unreachable, so a legal equivalent spelling produces two spurious foreign-key differences; (2) `Open`/`NewIsolated` route every config error through `FailMissingEnv`, so a `postgres://` value is reported as "unset or empty" instead of the real cause. Both are small, local fixes.

## 1. Script: happy path and the three failure modes

All runs from the wave root, scratch file under `%TEMP%`.

```text
TEST_DATABASE_URL=sqlite:<scratch>/probe.sqlite bash scripts/db-test.sh
  db-test: sqlite C:\...\probe.sqlite: SELECT 1 -> 1
  exit=0

env -u TEST_DATABASE_URL bash scripts/db-test.sh
  db-test: TEST_DATABASE_URL is unset or empty; set it to a sqlite: path
  exit=2

TEST_DATABASE_URL= bash scripts/db-test.sh
  db-test: TEST_DATABASE_URL is unset or empty; set it to a sqlite: path
  exit=2

TEST_DATABASE_URL='   ' bash scripts/db-test.sh
  db-test: TEST_DATABASE_URL is unset or empty; set it to a sqlite: path
  exit=2

TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:55432/omo_test?sslmode=disable' bash scripts/db-test.sh
  db-test: TEST_DATABASE_URL must be a sqlite: path (got postgres:); Postgres support is deferred to task 4b
  exit=1
```

The third case never fell back to SQLite: exit 1, explicit scheme rejection, and no file was created anywhere. Extra edge probes, all as expected:

```text
TEST_DATABASE_URL='sqlite:   ' bash scripts/db-test.sh   -> exit=1 "has an empty sqlite: path", no file created
TEST_DATABASE_URL='SQLITE:<path>' bash scripts/db-test.sh -> exit=0, SELECT 1 -> 1 (scheme is case-insensitive)
PATH=<go+system only, bun removed>, TEST_DATABASE_URL set -> exit=3 "bun is required to probe TEST_DATABASE_URL (SELECT 1)"
```

The exact acceptance chain from the card also passes end to end:

```text
export TEST_DATABASE_URL=sqlite:<scratch>/accept.sqlite
bash scripts/db-test.sh && cd controlplane && go test ./internal/testdb/ -count=1
  script_exit=0   gotest_exit=0   combined_exit=0
```

## 2. Go suite, vet and formatting

Run from `controlplane/` with `TEST_DATABASE_URL=sqlite:<scratch>/base.sqlite`.

| Command | Exit | Result |
| --- | --- | --- |
| `go test ./internal/testdb/ -count=1 -v` | 0 | all 8 tests/subtests PASS, `ok ... 1.820s` |
| `go test ./... -count=1` | 0 | cmd/controld, internal/api, internal/contract, internal/testdb all `ok`; contractgen and parity have no test files |
| `go vet ./...` | 0 | no output |
| `gofmt -l .` | 0 | no files listed |
| `go build ./...` | 0 | clean |

The suite was re-run once more in a fresh scratch directory after all probing: `ok ... internal/testdb 2.369s`, and the directory was empty afterwards apart from the `Open` base file that the caller's own DSN names.

## 3. Isolation and loud failure

The delivered test asserts distinctness after the fact, so I added a barrier test in a scratch copy of the module (`zz_gate_barrier_test.go`, deleted with the scratch tree): four top-level parallel tests each open a fixture, create a uniquely named table, insert a row, then wait until all four fixtures exist at the same moment. Each then asserts it sees only its own table and its own row.

```text
=== RUN TestGateSimultaneousA/B/C/D  (all CONT, all PASS)
  all 4 fixtures distinct and present simultaneously (this=...\ttestgatesimultaneousb_37940_4.sqlite)
  all 4 fixtures distinct and present simultaneously (this=...\ttestgatesimultaneousc_37940_3.sqlite)
  all 4 fixtures distinct and present simultaneously (this=...\ttestgatesimultaneousd_37940_2.sqlite)
  all 4 fixtures distinct and present simultaneously (this=...\ttestgatesimultaneousa_37940_1.sqlite)
  PASS
  gate: fixture dir clean after suite: C:\...\iso
  ok ... 0.767s  EXIT=0
```

A companion test forced WAL mode, confirmed the `-wal` and `-shm` companions exist while the fixture is open, then confirmed all three paths are gone after the child test finished:

```text
journal_mode=wal
during test: exists ...\ttestgatewalshmteardown_child_36392_5.sqlite
during test: exists ...\ttestgatewalshmteardown_child_36392_5.sqlite-wal
during test: exists ...\ttestgatewalshmteardown_child_36392_5.sqlite-shm
after cleanup: gone ...sqlite / ...sqlite-wal / ...sqlite-shm   PASS
```

Missing variable fails loudly, not by skipping. With `TEST_DATABASE_URL` unset, `go test ./... -count=1` exits 1 and the first failures are:

```text
--- FAIL: TestParitySyntheticSQLite (0.00s)
    parity_test.go:31: testdb: TEST_DATABASE_URL is unset or empty; set TEST_DATABASE_URL to a sqlite: path
--- FAIL: TestSelectOne (0.00s)
    testdb_test.go:16: testdb: TEST_DATABASE_URL is unset or empty; set TEST_DATABASE_URL to a sqlite: path
--- FAIL: TestConcurrentTestsGetDistinctFixtures (0.00s)
    testdb_test.go:117: recorded 0 fixtures, want 4
--- FAIL: TestSQLiteFixtureRemovesFile (0.00s)
```

The only `t.Skip` in the package is the intentional `TestHelperProcess` guard (`testdb_test.go:58`), which is not a database test; the subprocess case actually runs and fails as designed.

The Go fixture needs no external CLI: with `bun` removed from `PATH`, `go test ./internal/testdb/ -run '^TestSelectOne$'` still exits 0. Only the shell probe needs bun, and it says so and exits 3 rather than pretending to pass.

## 4. Parity comparator receipts

Mutated a synthetic schema in a scratch copy with one column type change, one CHECK change and one foreign-key action change in a single comparison. Every difference is reported with both sides, and the comparator does not stop at the first:

```text
triple-mutation differences (5):
  kind=foreign_key_extra  table=children  left=""  right="parent_id->parents(id) ON UPDATE NO ACTION ON DELETE SET NULL"
  kind=foreign_key_missing table=children left="parent_id->parents(id) ON UPDATE NO ACTION ON DELETE CASCADE"  right=""
  kind=check_extra        table=parents   left=""  right="amount>0"
  kind=check_missing      table=parents   left="amount>=0"  right=""
  kind=column_type        table=parents   object=amount  left="integer"  right="text"
PASS
```

Unnamed/column-level versus named/table-level equivalent constraints compare equal:

```text
unnamed vs named equivalent constraints: 0 differences   PASS
```

Table/column presence differences are also reported with the owning table and object (`table_missing`, `table_extra`, `column_missing`, `column_extra` all observed).

## 5. Defects found by running

### D1 - implicit foreign-key reference resolution is dead code (blocking for the comparator's stated contract)

`parity/load_sqlite.go:56-58` resolves `REFERENCES parent` (no column list) only when `len(fk.RefColumns) == 0`. But `loadSQLiteForeignKeys` appends one entry per FK column, using `""` when PRAGMA reports no referenced column (`:166-168`), so the slice is never empty. The resolution branch can never run. Verified:

```text
table=children len(RefColumns)=1 refColumns=[""] columns=["parent_id"]
```

Consequence, reproduced against two schemas that SQLite treats as the same constraint:

```text
implicit children FK = [{Columns:[parent_id] RefTable:parents RefColumns:[] ...}]   # one element, empty string
explicit children FK = [{Columns:[parent_id] RefTable:parents RefColumns:[id] ...}]
  diff: table "children" foreign key exists only on the right: parent_id->parents(id) ... CASCADE
  diff: table "children" foreign key missing on the right: parent_id->parents() ... CASCADE
implicit vs explicit reference reported 2 spurious differences
```

The same happens for a table-level `FOREIGN KEY (parent_id) REFERENCES parents`. The delivered tests only use explicit `REFERENCES widgets(id)`, so they do not catch it. Fix: treat a `RefColumns` entry of `""` as absent (or skip appending it), so the documented post-pass can resolve it.

### D2 - config errors are misdiagnosed by the fixture entry points

`testdb.go:149` and `:168` call `FailMissingEnv(t)` for any `LoadConfig` error, not just `ErrMissingEnv`. With `TEST_DATABASE_URL` set to a Postgres URL, the fixture reports the wrong cause:

```text
LoadConfig(postgres://...) -> TEST_DATABASE_URL must be a sqlite: path (got "postgres:"); Postgres support is deferred to task 4b
testdb.Open under the same env -> testdb: TEST_DATABASE_URL is unset or empty; set TEST_DATABASE_URL to a sqlite: path
```

The variable is still named and the test still fails, so the card's letter is met, but a reader is told the variable is missing when it is set and rejected. Fix: `errors.Is(err, ErrMissingEnv)` -> `FailMissingEnv`, otherwise `t.Fatalf("testdb: %v", err)`.

### D3 - note, not a task-4 blocker: primary-key nullability

`id INTEGER PRIMARY KEY` and `id INTEGER NOT NULL PRIMARY KEY` behave identically in SQLite (both accept a NULL insert and assign a rowid; verified: `notnull=0` vs `notnull=1`, both inserts accepted with `id=1`). The comparator reports a nullability difference, and `parity_test.go:68-75` asserts that as correct. That is a declared-text difference rather than a semantic one, and it can fire on a task 3 fixture that writes the shorter form. Worth deciding before task 3, not necessarily changing here.

## 6. Hygiene checks

| Check | Receipt |
| --- | --- |
| Hardcoded DSN in new code | None. Every `sqlite:` / `postgres` literal in the delivered files is a scheme check, an error message, a comment or a test fixture; `dsn` in `testdb.go:215` is built from the caller's path. `grep` over non-test Go outside `testdb.go` finds no DSN literal. |
| Global CLI requirement | None for the Go fixture (passes with bun absent from `PATH`). The shell probe requires `bun` and fails loudly with exit 3; no docker, psql, sqlite3, pg_isready or createdb use anywhere in `scripts/` or `internal/testdb`. |
| Postgres loader absent | `find controlplane -iname '*postgres*' -o -iname '*pg*'` returns nothing; `parity/` holds only `canonical.go checks.go load_sqlite.go parity.go`. |
| pgx dependency absent | `grep -rn pgx controlplane` -> no matches; `go.sum` has only `modernc.org/sqlite v1.34.5`; `go list -m all` has no pgx/lib/pq/postgres driver; `go.mod` has one direct requirement, `modernc.org/sqlite v1.34.5`. |
| Stray DB files from this work | None. Repo-wide scan (excluding `node_modules`) finds only `.omo/tmp-probe.db`: 0 bytes, mtime 2026-12-06 11:55, i.e. before the task-4 files were written (13:16-13:22) and not referenced by any task-4 code. It is untracked and pre-existing; I left it alone. No `*.sqlite`, `*.sqlite-wal`, `*.sqlite-shm`, `*.db-wal` or `*.db-shm` anywhere, and no `zz_*` scratch file in the module. |
| Containers | `docker ps -a --filter name=omo` returns nothing. The running `bay1932-postgres` is an unrelated compose project (`com.docker.compose.project=bay1932`, created 2026-12-04), not from this work. |
| Ports | 55432 and 55433 free. 5432 is held by the unrelated `bay1932-postgres` container. |

## 7. Cleanup

All scratch work lived under one owned temp root and a copy of the module; both were deleted, and the copy never touched the real checkout (`git status --porcelain -- controlplane scripts` still shows only the untracked `controlplane/` and `scripts/` directories from the task itself; HEAD unchanged). Verification after deletion: no `omo-task4*` directory under `%TEMP%` or `C:/c`, no `zz_` file in `controlplane/internal/testdb/`.

## 8. Not run

- The Postgres path and cross-dialect parity: deferred to card 4b. I did not start a Postgres container, and a `postgres://` URL is only checked for loud rejection.
- Task 3's real 15-table parity: `db/migrations/` does not exist yet, so only synthetic schemas were compared.
- The repo-wide Bun tests, console build and k8s manifests: outside this card.
- `go test -race`: not required by the card and not run.
- No commit or push.

## Verdict

needs-fix. Core acceptance is confirmed: the script's SELECT 1 and its three failure modes, the Go suite, vet and gofmt, per-test file isolation with WAL/SHM teardown, loud missing-env failure, the parity comparator's all-differences behavior and unnamed/named equivalence, and the dependency hygiene all pass as claimed. The two reproduced implementation defects above (dead implicit-FK resolution, misdiagnosed config error) are in the code this card delivers and should be fixed here, not deferred.

Artifact hashes at review time:

```text
523d9558595c38311d68865f5670b502d3e6334c51ca43ae1c221c989fcb7e0f  scripts/db-test.sh
10992ac75fd0eabb0826c23d61503c6fb69b16c171c287ee329ce7261d7f76fa  scripts/db-test.ts
067bb3fa7f9748879a97f7d932bb9f2e1f05d61f6019c0bb8849ae882fd78ed8  controlplane/internal/testdb/testdb.go
4314e2dd91f6e13d079edc324776e44b9fae13dab362da258eb7b3a80bdf7bbf  controlplane/internal/testdb/testdb_test.go
49de864f1145ca7eaf87ecbbe27b71f7622464bd5d039af926880bbd1f3ea10a  controlplane/internal/testdb/parity_test.go
231abe5a7161f99cc01f4c147a5c6ab097e034ea5510853e41f60b164519dfdc  controlplane/internal/testdb/parity/parity.go
d1376db91061f85956072344991058ab03b150e6a96b6a159496c747cca708e7  controlplane/internal/testdb/parity/canonical.go
f9f10818b3968b8ffa1f3825f25ad6d741f1375d61aafa29e033b539f710685b  controlplane/internal/testdb/parity/checks.go
008d2c6150c5d487a6ad2793d254997b30a96954a082bccbd3f0a7540665c437  controlplane/internal/testdb/parity/load_sqlite.go
c1036409f3cbd7594bed12e153ffe46e86b41af04494ad67946db7921fae3e18  controlplane/go.mod
```
