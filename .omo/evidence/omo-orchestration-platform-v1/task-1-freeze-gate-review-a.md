# Task 1 freeze gate - independent review A (mechanical)

Review task: st_01a248fb
Worktree: C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1
Branch: ulw/platform-v1-wave1
HEAD before and after: 1f744b07b143e9218ed9418faa36c4e4f001e484
Toolchain: go1.27.1 windows/amd64; Bun 1.4.2
Scratch root: C:/Users/Administrator/.scratch/omo-freeze-review-a-st_01a248fb-6fdhkt6p
Scope: read-only over product files; no edits to them, no commit, no delegation.

## Claim under test

`TestContractFrozen` authenticates the CRLF-normalized reviewed golden module
with a hard-coded SHA-256 before comparing it with the live module; the live
module must then equal it byte-for-byte after CRLF normalization. The Go wire
and vocabulary checks remain active. A standalone Bun test reflects the
`API_ERROR_HTTP` map and rendered `ApiErrorCode` declaration at runtime.

Evidence read: task 1 card in `.omo/plans/omo-orchestration-platform-v1.md`,
`.omo/evidence/omo-orchestration-platform-v1/task-1-freeze-gate.txt`,
`controlplane/internal/contract/contract.go`,
`controlplane/internal/contract/contract_test.go`,
`controlplane/internal/contract/generate.go`,
`controlplane/internal/contract/cmd/contractgen/main.go`,
`controlplane/internal/contract/testdata/contract.ts.golden`,
`console/src/lib/contract.ts`, `console/src/lib/contract.test.js`.

The pin in `contract_test.go` is
`1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5`, and
`sha256sum` of the reviewed golden and of the live module both equal it.
`readGoldenModule` normalizes `\r\n` to `\n` before hashing and returns the
normalized text; `assertDeclaration` then reports the first differing line.

## 1. Baseline in the worktree

Go commands ran in `controlplane/` with
`GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOWORK=off`. Bun ran at the
worktree root. No file was modified.

| step | command | exit | first failing line |
| --- | --- | --- | --- |
| Go test | `go test ./internal/contract/ -count=1` | 0 | none |
| Generator freshness | `go run ./internal/contract/cmd/contractgen -check` | 0 | none |
| Vet | `go vet ./internal/contract/` | 0 | none |
| Format | `gofmt -l internal/contract/` | 0 | none (no output) |
| Bun runtime test | `bun test ./console/src/lib/contract.test.js` | 0 | none (2 passed, 0 failed, 25 expect() calls) |

Positive control in scratch (no mutation): copied the same inputs and ran the
real generator first. Generator 0, `-check` 0, gate 0, Bun 0. The regenerated
live module and the copied golden both hashed to the pin and to the worktree
files.

## 2. Mutation matrix

Method: each case was a fresh copy of the pristine inputs. The mutation was
applied to the scratch generator (TypeScript cases) or to the scratch
`contract.go` (Go cases); the real generator was then rerun, and
`contractgen -check` exited 0 in all nine cases, so stale artifacts cannot
explain a gate failure. "Original" means the reviewed golden was untouched.
"Refreshed" means the mutated live TypeScript was byte-copied over
`testdata/contract.ts.golden` before the second gate run. In every case where
the TypeScript changed, the refreshed golden SHA-256 equaled the mutated live
SHA-256. For `omitted-attempt-id` the TypeScript bytes did not change, so the
refreshed golden stayed byte-identical to the reviewed golden and the wire
assertion was decisive.

| # | case | golden state | exit | first failing line |
| --- | --- | --- | --- | --- |
| 1 | unsigned digit code added to the union only | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 215` |
| 1 | unsigned digit code added to the union only | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 6aa518cf0bcca115884883c68622cb14111e8e5378650ac4a2e416343c0ebfb7, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| 2 | map-only entry (`"review_unsigned_code7": 418`) | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 239` |
| 2 | map-only entry (`"review_unsigned_code7": 418`) | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 a60962c32acf7a53e542881a3d7286efd377a280a13c1bafab19eebb9a9d4b1b, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| 3 | alternate escape spelling `"\u0066orbidden"` in union and map, HTTP 403 retained | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 195` |
| 3 | alternate escape spelling `"\u0066orbidden"` in union and map, HTTP 403 retained | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 c56b1aabacb1a0834e35f6ecaa8800159ed67cfdfda85ddf94abd8fc7891e338, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| 4 | omitted required `attemptId` (`json:"attemptId,omitempty"`; explicit null expected) | original | 1 | `contract_test.go:419: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]` |
| 4 | omitted required `attemptId` (`json:"attemptId,omitempty"`; explicit null expected) | refreshed | 1 | `contract_test.go:419: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]` |
| 5 | removed `step_finished` from `EventTypes` | original | 1 | `contract_test.go:385: Go event vocabulary mismatch` |
| 5 | removed `step_finished` from `EventTypes` | refreshed | 1 | `contract_test.go:385: Go event vocabulary mismatch` |
| 6 | comment decoy with canonical union/map, double-spaced live header, unsigned `review_decoy_code7` in union and map | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 192` |
| 6 | comment decoy with canonical union/map, double-spaced live header, unsigned `review_decoy_code7` in union and map | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 94a3f8e6c525f4a73c5b0e1eb0c36147a16760df92d972a30792a979c913f120, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| 7 | `Object.assign(API_ERROR_HTTP, { "review_tail_key7": 418 })` tail | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 313` |
| 7 | `Object.assign(API_ERROR_HTTP, { "review_tail_key7": 418 })` tail | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 52236a6d3992af461bb9642fae38e9ed1ef311062df695160612448df8a8a0bd, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| 8 | escaped-identifier tail `Object.assign(API_ERR\u004fR_HTTP, { "review_escape_key7": 418 })` | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 313` |
| 8 | escaped-identifier tail `Object.assign(API_ERR\u004fR_HTTP, { "review_escape_key7": 418 })` | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 be218e6d73298150540c9d4df870014ad0192610ec8df0945dea3f2037325d12, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| 9 | `eval` tail adding `"review_eval_key7": 418` | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 313` |
| 9 | `eval` tail adding `"review_eval_key7": 418` | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 c9efdfc3949c37f65bf9015d72cec2392a1fbb2adcc218879d722470a944157a, want pinned 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |

All 18 gate runs exited 1. The nine generator reruns and their `-check` runs
exited 0. Case 5 additionally shows the ordering the evidence claims: the
vocabulary assertion at line 385 fires before the TypeScript assertion at
line 694/692.

Mutated live module SHA-256 (the refreshed golden matched it after the byte
copy in every case):

| case | live module SHA-256 |
| --- | --- |
| 1 | `6aa518cf0bcca115884883c68622cb14111e8e5378650ac4a2e416343c0ebfb7` |
| 2 | `a60962c32acf7a53e542881a3d7286efd377a280a13c1bafab19eebb9a9d4b1b` |
| 3 | `c56b1aabacb1a0834e35f6ecaa8800159ed67cfdfda85ddf94abd8fc7891e338` |
| 4 | `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` (unchanged) |
| 5 | `62d6ef28ad62682b6668c042302a77184599912f6b60252792946a7105d2319c` |
| 6 | `94a3f8e6c525f4a73c5b0e1eb0c36147a16760df92d972a30792a979c913f120` |
| 7 | `52236a6d3992af461bb9642fae38e9ed1ef311062df695160612448df8a8a0bd` |
| 8 | `be218e6d73298150540c9d4df870014ad0192610ec8df0945dea3f2037325d12` |
| 9 | `c9efdfc3949c37f65bf9015d72cec2392a1fbb2adcc218879d722470a944157a` |

## 3. Standalone Bun test

Bun ran against the exact same live module in each case. The two Go-only
mutations leave it green because it exercises the error map, not the Go wire
or event vocabulary.

| case | exit | first failing line |
| --- | --- | --- |
| 1 | 1 | `error: expect(received).toEqual(expected)` at `contract.test.js:45:67` |
| 2 | 1 | `error: expect(received).toHaveLength(expected)` at `contract.test.js:31:43` |
| 3 | 1 | `error: expect(received).toEqual(expected)` at `contract.test.js:45:67` |
| 4 | 0 | none (Go-only mutation) |
| 5 | 0 | none (Go-only mutation) |
| 6 | 1 | `error: expect(received).toHaveLength(expected)` at `contract.test.js:31:43` (also `toEqual` at `45:67`) |
| 7 | 1 | `error: expect(received).toHaveLength(expected)` at `contract.test.js:31:43` |
| 8 | 1 | `error: expect(received).toHaveLength(expected)` at `contract.test.js:31:43` |
| 9 | 1 | `error: expect(received).toHaveLength(expected)` at `contract.test.js:31:43` |

Case 3 keeps the effective runtime key `forbidden` (TS resolves the escape)
and fails only the rendered-declaration comparison, which demonstrates that
the Bun check covers both the runtime map and the rendered declaration while
the Go byte pin catches the text drift.

## 4. CRLF normalization

A fresh pristine scratch copy was regenerated, then both the live module and
the golden were rewritten with CRLF line endings (`file` reported "CRLF line
terminators"). `go test ./internal/contract/ -count=1` exited 0. This confirms
the pin is computed over normalized bytes and the live/golden comparison is
line-ending independent.

## 5. Worktree check and cleanup

At the end of the review, `git rev-parse HEAD` was still
`1f744b07b143e9218ed9418faa36c4e4f001e484`. `git diff --stat` showed only the
two pre-existing tracked plan modifications (`.omo/plans/check-m0.mjs`,
`.omo/plans/omo-orchestration-platform-v1.md`). The untracked `console/`,
`controlplane/`, and evidence files were already present at the start.

This review changed no product file. The two test files still hash to
`ff2f5d147fed7acbfbe07c9ae2baeaa1fdee24ef41e4dafe1e6f02a00a649ec0`
(`contract_test.go`) and
`68bdf53a4d57cf1dc105057e282052b0e613ce955c2089739da2fd619bfd49bf`
(`contract.test.js`); the golden and the live module still hash to the pin.

One untracked path, `.task-1-evasion-st_01a248fc-b757a115/`, appeared inside
the worktree during the run. Its name carries a sibling task id
(st_01a248fc); it is that concurrent task's scratch root, not this review's,
and was left untouched. This review's scratch root lived outside the worktree.

Cleanup receipt: scratch root
`C:/Users/Administrator/.scratch/omo-freeze-review-a-st_01a248fb-6fdhkt6p`
held `base`, `positive`, `positive-crlf`, the nine mutant copies, and `logs`.
It was removed with `rm -rf`; `test -e` reported `GONE`, and the now-empty
parent `C:/Users/Administrator/.scratch` was removed as well (`PARENT_GONE`).

Verdict: no mutation passed.
