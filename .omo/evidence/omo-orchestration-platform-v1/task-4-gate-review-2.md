# Task 4 - second independent gate review (defect re-verification)

verdict: confirmed
failure_class: none
confidence: high

Reviewer: `st_01a249f2`. Wave worktree:
`C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`,
branch `ulw/platform-v1-wave1`, HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484` (unchanged).
No product file was edited, staged or committed by this review. No scratch file
survives in the module or the repo.

Scope: the D1/D2 fixes reported in the "Defect repair" section of
`.omo/evidence/omo-orchestration-platform-v1/task-4-testdb.txt`, the prior
needs-fix verdict in `task-4-gate-review.md`, and card 4 of
`.omo/plans/omo-orchestration-platform-v1.md`. Read and exercised:
`controlplane/internal/testdb/{testdb.go,testdb_test.go,parity_test.go}`,
`controlplane/internal/testdb/parity/{parity,canonical,checks,load_sqlite}.go`,
`scripts/db-test.sh`, `scripts/db-test.ts`. Plan cards 3, 4 and 4b were read for
the nullability decision. Toolchain: `go version go1.27.1 windows/amd64`, `bun
1.4.2`.

Bottom line: both defects are genuinely fixed at the cause, not papered over.
I reproduced each original failure by reverting the fix in a scratch copy and
watched my independent probes fail with the same symptom, then pass again after
restoring. The full card acceptance chain is green, isolation/WAL teardown and
environment hygiene are clean. The comparator's `INTEGER PRIMARY KEY` nullability
question does not block task 4; it is a task 3 decision (reasoning in section 6).

## 1. What changed since the needs-fix review

Only the four files the repair claims to touch differ; the script and the
untouched comparator helpers keep their prior hashes.

| File | Prior review | Now | Changed |
| --- | --- | --- | --- |
| `scripts/db-test.sh` | `523d9558...` | `523d9558...` | no |
| `scripts/db-test.ts` | `10992ac7...` | `10992ac7...` | no |
| `controlplane/go.mod` | `c1036409...` | `c1036409...` | no |
| `parity/parity.go` | `231abe5a...` | `231abe5a...` | no |
| `parity/canonical.go` | `d1376db9...` | `d1376db9...` | no |
| `parity/checks.go` | `f9f10818...` | `f9f10818...` | no |
| `controlplane/internal/testdb/testdb.go` | `067bb3fa...` | `00abe5c9...` | yes (D2) |
| `controlplane/internal/testdb/testdb_test.go` | `4314e2dd...` | `5cb4a3d7...` | yes (D2 test) |
| `controlplane/internal/testdb/parity_test.go` | `49de864f...` | `e2664f76...` | yes (D1 test) |
| `parity/load_sqlite.go` | `008d2c61...` | `c6d7e9f9...` | yes (D1) |

`git status --porcelain -- controlplane scripts` still shows only the untracked
`controlplane/` and `scripts/` directories from the task itself; HEAD is
unchanged. `gofmt -l` and `go vet` are clean on the result.

## 2. D1 - implicit reference now resolves from the parent primary key

Mechanism read from source, not inferred from the test:

```text
parity/load_sqlite.go:47   // Resolve implicit references ... after every parent PK is known.
parity/load_sqlite.go:56   if len(fk.RefColumns) == 0 {
parity/load_sqlite.go:58       fk.RefColumns = append([]string(nil), pk...)
parity/load_sqlite.go:168  if raw[j].to.Valid {
parity/load_sqlite.go:169      fk.RefColumns = append(fk.RefColumns, raw[j].to.String)
```

`loadSQLiteForeignKeys` now appends a referenced column only when PRAGMA
actually reports one, so an implicit `REFERENCES parent` leaves `RefColumns`
empty and the post-pass fills it from `pks[fk.RefTable]`, the parent's primary
key built from `PRAGMA table_info`. There is no table-name or column-name
literal from the tests in `parity/`: `grep -rn
"parents\|children\|widgets\|pk_id\|TestG2" controlplane/internal/testdb/parity/`
returns no matches, so the fix cannot be special-cased to the delivered case.

All D1 probes ran in a throwaway copy of the module at
`%TEMP%\omo-task4-gate2\controlplane` (copied from the worktree), in four scratch
test files (`zz_g2_scratch_test.go`, `zz_g2_literal_test.go`,
`zz_g2_semantics_test.go`, `zz_g2_order_test.go`). They were deleted with the
scratch tree. The real module was never touched.

### 2.1 Literal case: implicit, explicit(id), genuinely different(code)

Schema: `parents(id INTEGER NOT NULL PRIMARY KEY, code TEXT NOT NULL UNIQUE)`;
`children(parent_id INTEGER NOT NULL REFERENCES parents ... ON DELETE CASCADE)`
with the three reference spellings. Command:

```text
TEST_DATABASE_URL=sqlite:<temp>/lit/omo.db \
  go test ./internal/testdb/ -run '^TestG2LiteralImplicitCase$' -count=1 -v
```

Output, exit 0:

```text
EQUAL implicit vs implicit (same DDL, two loads): 0 differences
EQUAL implicit vs explicit parents(id): 0 differences
DIFFER implicit vs explicit parents(code): 2 differences
  - table "children" foreign key exists only on the right: parent_id->parents(code) ON UPDATE NO ACTION ON DELETE CASCADE
  - table "children" foreign key missing on the right: parent_id->parents(id) ON UPDATE NO ACTION ON DELETE CASCADE
--- PASS: TestG2LiteralImplicitCase (0.57s)
```

That is equal/equal/differ exactly as the card's contract requires, and the
different case carries both sides with the full action clause.

### 2.2 Resolution really comes from the parent's primary key

To rule out a hard-coded `id`, the second case renames the parent PK to `pk_id`:

```text
LOADED parents primary key = [pk_id]
LOADED implicit FK = {Columns:[parent_id] RefTable:parents RefColumns:[pk_id] OnUpdate:NO ACTION OnDelete:CASCADE}
EQUAL implicit vs explicit(pk_id): 0 differences
DIFFER implicit vs explicit(code): 2 differences
  - kind=foreign_key_extra ... right="parent_id->parents(code) ON UPDATE NO ACTION ON DELETE CASCADE"
  - kind=foreign_key_missing ... left="parent_id->parents(pk_id) ON UPDATE NO ACTION ON DELETE CASCADE"
DIFFER explicit(pk_id) vs explicit(code): 2 differences (same two lines)
--- PASS: TestG2ImplicitReferenceFromParentPK
```

Further generality probes, all PASS:

```text
composite implicit (FOREIGN KEY (x,y) REFERENCES pairs): RefColumns=[a b]
  EQUAL composite implicit vs explicit pairs(a,b): 0 differences
forward reference (child table created before parent): RefColumns=[pid]
self reference (REFERENCES self_ref): RefColumns=[sid]
  EQUAL ordering/self-reference implicit vs explicit: 0 differences
arity mismatch (1 FK column, 2-column parent PK): RefColumns=[]   # nothing invented
```

### 2.3 Causality: reverting the fix reproduces the defect

In the scratch copy only, the guard was replaced by an unconditional append
(the pre-fix code). My probe failed with the original symptom:

```text
LOADED implicit FK = {Columns:[parent_id] RefTable:parents RefColumns:[] ...}
    implicit RefColumns = [], want [pk_id] resolved from the parent primary key
--- FAIL: TestG2ImplicitReferenceFromParentPK
D1_REVERT_EXIT=1
```

Restoring the fixed file byte-for-byte and re-running gave
`ok ... 0.626s` / `RESTORED_EXIT=0`. The delivered suite also carries the case
(`parity_test.go:97`, "implicit reference resolves to the parent primary key")
and passes verbosely in the real worktree.

## 3. D2 - only a genuinely missing URL says "unset or empty"

`testdb.go:149` (Open) and `:168` (NewIsolated) call `failConfig`, and
`failConfig` (`:207-211`) routes `errors.Is(err, ErrMissingEnv)` to
`FailMissingEnv`, everything else to `t.Fatalf("testdb: %v", err)`. Probed
through a fake `testing.TB` in the scratch copy, both entry points, exit 0:

| TEST_DATABASE_URL | Open | NewIsolated |
| --- | --- | --- |
| unset | `testdb: TEST_DATABASE_URL is unset or empty; set TEST_DATABASE_URL to a sqlite: path` | same |
| empty `""` | same "unset or empty" | same |
| whitespace-only `" \t \r\n "` | same "unset or empty" | same |
| `postgres://u:p@127.0.0.1:5432/omo?sslmode=disable` | `testdb: TEST_DATABASE_URL must be a sqlite: path (got "postgres:"); Postgres support is deferred to task 4b` | same |
| `sqlite:` | `testdb: TEST_DATABASE_URL has an empty sqlite: path` | same |
| `sqlite://` | `testdb: TEST_DATABASE_URL has an empty sqlite: path` | same |

Only the three truly-missing forms mention "unset or empty"; the rejected scheme
and the malformed sqlite URL name their actual cause. Causality check: with
`failConfig` reverted to an unconditional `FailMissingEnv(t)`, the postgres case
through `Open` reported "unset or empty" and the probe failed
(`D2_REVERT_EXIT=1`); restoring the file made both entry points and all six
cases pass again (`RESTORED_EXIT=0`).

Test-strength note, non-blocking: the delivered
`TestOpenConfigErrorsNameTheActualProblem` covers unset / unsupported scheme /
malformed `sqlite:` only; the empty and whitespace-only cases are correct but
not asserted there. Adding them would be a nice-to-have, not a defect.

## 4. Acceptance chain, re-run in the real worktree

`TEST_DATABASE_URL=sqlite:<temp>/accept/accept.sqlite` unless stated otherwise,
run from the wave root.

| Command | Exit | Result |
| --- | --- | --- |
| `bash scripts/db-test.sh` | 0 | `db-test: sqlite ...accept.sqlite: SELECT 1 -> 1` |
| `env -u TEST_DATABASE_URL bash scripts/db-test.sh` | 2 | `TEST_DATABASE_URL is unset or empty; set it to a sqlite: path` |
| `TEST_DATABASE_URL= bash scripts/db-test.sh` | 2 | same |
| `TEST_DATABASE_URL='   ' bash scripts/db-test.sh` | 2 | same |
| `TEST_DATABASE_URL='postgres://...' bash scripts/db-test.sh` | 1 | `must be a sqlite: path (got postgres:); Postgres support is deferred to task 4b` |
| `bash scripts/db-test.sh && (cd controlplane && go test ./internal/testdb/ -count=1)` | 0 | combined card chain: SELECT 1 then `ok ... 1.952s` |
| `cd controlplane && go test ./internal/testdb/ -count=1` | 0 | `ok ... 2.211s` |
| `cd controlplane && go test ./... -count=1` | 0 | controld, api, contract, testdb `ok`; contractgen/parity no test files |
| `cd controlplane && go vet ./...` | 0 | no output |
| `cd controlplane && gofmt -l .` | 0 | no files listed |
| focused `go test ./internal/testdb/ -run 'TestParitySyntheticSQLite\|TestOpenConfigErrorsNameTheActualProblem' -v` | 0 | all 11 subtests PASS, `ok ... 1.509s` |

No first failure in the acceptance chain. The only failures seen this session
were (a) my own scratch assertion that assumed difference ordering before the
comparator's kind sort, (b) my own scratch barrier that deadlocked on a
`sync.Once`-guarded `WaitGroup`, and (c) the two intentional revert probes;
all were in the temp copy and were corrected/restored, none involved product
code.

## 5. Isolation, WAL teardown and environment hygiene

Independent hygiene probes in the scratch copy (not the delivered test):

```text
journal_mode=wal
during test exists: ..._child_31572_1.sqlite
during test exists: ..._child_31572_1.sqlite-wal
during test exists: ..._child_31572_1.sqlite-shm
after cleanup gone: ..._child_31572_1.sqlite
after cleanup gone: ..._child_31572_1.sqlite-wal
after cleanup gone: ..._child_31572_1.sqlite-shm
--- PASS: TestG2WALCompanionsRemoved
```

Four parallel fixtures, all present simultaneously, each sees only its own
table and row; after the group every file is gone:

```text
fixture present at barrier: ...worker__31572_2.sqlite (own=only_worker_0 foreign absent=only_worker_1)
fixture present at barrier: ...worker__31572_3.sqlite (own=only_worker_2 foreign absent=only_worker_3)
fixture present at barrier: ...worker__31572_4.sqlite (own=only_worker_1 foreign absent=only_worker_2)
fixture present at barrier: ...worker__31572_5.sqlite (own=only_worker_3 foreign absent=only_worker_0)
teardown verified gone: ... (all four)
--- PASS: TestG2SimultaneousFixturesAreIsolated
```

Every fixture directory after the runs contained no files.

Environment receipts:

| Check | Result |
| --- | --- |
| Repo-wide DB file scan (excluding `node_modules`) | only `.omo/tmp-probe.db`, 0 bytes, mtime 2026-12-06 11:55, pre-existing (task-4 files are 13:57); no `*.sqlite`, `-wal`, `-shm`, `*.db-wal`, `*.db-shm` |
| Scratch files in module | no `zz_*` under `controlplane` |
| `git status -- controlplane scripts` | only untracked `controlplane/`, `scripts/`; HEAD unchanged |
| Containers named `omo` | none (`docker ps -a --filter name=omo` empty, exit 0) |
| Port 5432 | held by unrelated `bay1932-postgres` (compose project `bay1932`, up 43 h) |
| Ports 55432 / 55433 | free (no LISTENING) |
| Orphan processes | no `go.exe` or `testdb.test.exe` left after the probe runs |

## 6. The comparator's `INTEGER PRIMARY KEY` nullability question

Facts verified this session:

- `id INTEGER PRIMARY KEY` vs `id INTEGER NOT NULL PRIMARY KEY`: PRAGMA
  `notnull` is 0 vs 1; an explicit `INSERT ... VALUES (NULL, 'x')` is accepted by
  both and both assign rowid `1`. In SQLite they are semantically identical
  (rowid alias), and the comparator emits one `column_nullability` difference:
  `table "t" column "id" nullability: left="NULL" right="NOT NULL"`.
- `k TEXT PRIMARY KEY` vs `k TEXT NOT NULL PRIMARY KEY` are **not** equivalent:
  the short form accepted a NULL insert (1 NULL row); the long form rejected it
  with `NOT NULL constraint failed: long_pk.k`. PRAGMA `notnull` 0 vs 1.

Decision: this does **not** block task 4. It must be settled in task 3.

Reasons:

1. Task 4's acceptance is a synthetic, self-consistent comparison; both sides
   in the delivered tests use the same PK spelling, so the chain is unaffected.
   The delivered test `a primary key column declared nullable is reported`
   (`parity_test.go:68-75`) is correct as a statement about declared nullability.
2. The only semantically false positive is the narrow rowid-alias case: a
   single-column `INTEGER PRIMARY KEY` in a rowid table. A blanket "PK columns
   are NOT NULL" canonicalisation would be wrong, because for non-rowid PKs the
   declared difference is real (the TEXT evidence above). Any fix must be a
   narrow rule plus a test, not a general relaxation.
3. Task 3 owns both sides of the schema and `scripts/schema-parity.sh`
   (`db/` and the script do not exist yet). It is the first place an
   independently written derived SQLite fixture can collide with Postgres's
   implicit PK `NOT NULL`, and the first place a real regression has to stay
   distinguishable from a spelling change. Deciding the rule now, without the
   real 15-table DDL, would be speculative and would pre-empt the owner.
4. Recommended settlement (task 3, not this diff): emit the explicit
   `NOT NULL` in the derived SQLite PKs, faithful to Postgres, or add the narrow
   rowid-alias rule and update that test. Either way, note it for card 4b: the
   Postgres loader will see PK `NOT NULL` while SQLite reports the short form as
   nullable, so cross-dialect comparison needs the same decision.

Because the nullability item neither breaks the card's acceptance nor hides a
reproduced defect, it is a task 3 carry-over, not a task 4 needs-fix.

## 7. Cleanup

All scratch work lived under `%TEMP%\omo-task4-gate2` (module copy, four scratch
test files, probe DBs, accept/verbose DBs). The directory was deleted after the
last run; the evidence file is the only artifact this review leaves behind.
Commits and pushes: none. Product tree: untouched.

One unrelated temp directory predates this review and was left alone:
`%TEMP%\omo-task4-probe` (mtime 13:45, gate-style `probe_test.go` from the prior
review). It is outside the repo and contains no `*.sqlite`/`*.db` file; it was
not created by this session.

## 8. Not run

- Postgres path and cross-dialect parity (card 4b); no container was started.
- Task 3's real 15-table parity: `db/migrations/` and
  `scripts/schema-parity.sh` do not exist yet.
- `go test -race`, the repo-wide Bun tests, console build and k8s manifests:
  outside card 4.
- No commit or push.

## Verdict

confirmed. Both reported defects are fixed at the cause: implicit references
resolve from the parent primary key (proven with a renamed PK, a composite PK,
forward/self references and a revert-to-bug check), and configuration errors name
the real cause through both `Open` and `NewIsolated` (proven for unset, empty,
whitespace-only, `postgres://`, `sqlite:` and `sqlite://`, plus a revert check).
The card's acceptance chain passes end to end, isolation and WAL/SHM teardown
hold under a simultaneous barrier, and no stray files, containers or listeners
from this work remain. The `INTEGER PRIMARY KEY` nullability question is a task 3
decision and does not block task 4.
