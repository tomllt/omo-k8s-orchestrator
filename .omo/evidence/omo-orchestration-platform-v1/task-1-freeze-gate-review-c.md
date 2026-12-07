# Task 1 freeze gate review C: final independent verification

Review task: st_01a2490e
Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`
Branch: `ulw/platform-v1-wave1`; HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484` (unchanged before and after)
Toolchain: `go version go1.27.1 windows/amd64`; `bun 1.4.2`
Scratch root: `C:/Users/Administrator/.scratch/omo-freeze-review-c-st_01a2490e-b3a4bf52` (outside the worktree; deleted, receipt below)
Scope: read-only over product files. No product edit, no commit, no delegation, no package install.

## Claim under test

Task 1 acceptance criteria require the Go and TypeScript error-code sets to
equal the PRD 11.6 union plus the M0 signed supplements, with no extra or
missing code, and the checks to reject drift in the live generated output.

Evidence read: task 1 card in `.omo/plans/omo-orchestration-platform-v1.md`
(line 199 ff.), `.omo/evidence/omo-orchestration-platform-v1/task-1-freeze-gate.txt`
including `Runtime injection hardening` and `Residual`,
`task-1-freeze-gate-review-a.md`, `task-1-freeze-gate-review-b.md`,
`controlplane/internal/contract/contract_test.go`,
`console/src/lib/contract.test.js`,
`controlplane/internal/contract/testdata/contract.ts.golden`,
`console/src/lib/contract.ts`.

Mechanism read: `readGoldenModule` (contract_test.go:36) normalizes CRLF and
requires SHA-256 `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5`
before `assertDeclaration` (line 694) compares the live module byte-for-byte;
`CheckGenerated` re-renders four paths only (`generate.go:41`), and
`testdata/contract.ts.golden` is not among them.

## 1. Positive checks

Scratch case `positive/` copied from the worktree and regenerated with the real
generator; worktree runs are the same five commands unmutated. Go commands used
`GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOWORK=off` from `controlplane/`;
Bun ran from the repository root.

| # | command | scratch exit | worktree exit | first failing line |
| --- | --- | --- | --- | --- |
| 1 | `go test ./internal/contract/ -count=1` | 0 | 0 | none (`ok ... 1.556s` / `0.313s`) |
| 2 | `go run ./internal/contract/cmd/contractgen -check` | 0 | 0 | none (4x `CURRENT`) |
| 3 | `go vet ./internal/contract/` | 0 | 0 | none (no output) |
| 4 | `gofmt -l internal/contract/` | 0 | 0 | none (no output) |
| 5 | `bun test ./console/src/lib/contract.test.js` | 0 | 0 | none (3 pass, 0 fail, 149 expect() calls) |

Scratch generator run exited 0 and wrote exactly four paths (`WROTE
console/src/lib/contract.ts` plus `fixtures/{envelope,errors,events}.json`);
`testdata/contract.ts.golden` was not written. Live module SHA-256 and golden
SHA-256 both equal the pin in scratch and in the worktree.

Independent vocabulary diff (parsed from the files, not from test output):
22 Go `ErrorCode` constants, 22 `ErrorDefinitions` entries, 22 TS union
members, 22 TS map entries, 22 PRD 11.6 + M0 oracle rows. Set equality holds in
all four pairings (Go defs vs TS union, Go defs vs TS map, TS union vs oracle,
TS union vs golden union); zero duplicates; zero constants outside
`ErrorDefinitions`; zero definitions without a constant; zero status
mismatches; Go order equals TS order. `fixtures/errors.json` carries both
required samples: `unauthenticated` 401 and `invalid_initial_owner` 422, each
with its `sample.error.code` matching.

## 2. Nine mutations

Method: each case is a fresh copy of the pristine inputs. The mutation was
applied to the scratch generator (TypeScript cases) or the scratch
`contract.go` (Go cases); the real generator was then rerun and
`contractgen -check` exited 0 in all nine cases, so staleness cannot explain a
gate failure. `original` leaves the reviewed golden untouched; `refreshed`
copies the mutated live module over `testdata/contract.ts.golden` before the
second gate run. In every TypeScript case the refreshed golden hash equals the
mutated live hash.

| # | case | golden | Go exit | first failing line |
| --- | --- | --- | --- | --- |
| 1 | unsigned digit code `review_unsigned_code7` in the union only | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module drifted at line 215` |
| 1 | same | refreshed | 1 | `contract_test.go:692: reviewed golden module testdata/contract.ts.golden has normalized SHA-256 6aa518cf0bcca115884883c68622cb14111e8e5378650ac4a2e416343c0ebfb7, want pinned 1e213cd0...c4cb5` |
| 2 | map-only entry `"review_unsigned_code7": 418` | original | 1 | `contract_test.go:694: ... drifted at line 239` |
| 2 | same | refreshed | 1 | `contract_test.go:692: ... normalized SHA-256 a60962c32acf7a53e542881a3d7286efd377a280a13c1bafab19eebb9a9d4b1b ...` |
| 3 | alternate escape `"\u0066orbidden"` in union and map, HTTP 403 kept | original | 1 | `contract_test.go:694: ... drifted at line 195` |
| 3 | same | refreshed | 1 | `contract_test.go:692: ... normalized SHA-256 c56b1aabacb1a0834e35f6ecaa8800159ed67cfdfda85ddf94abd8fc7891e338 ...` |
| 4 | required `attemptId` tagged `json:"attemptId,omitempty"` | original | 1 | `contract_test.go:419: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]` |
| 4 | same | refreshed | 1 | same line 419 (TypeScript bytes unchanged) |
| 5 | `step_finished` removed from `EventTypes` | original | 1 | `contract_test.go:385: Go event vocabulary mismatch` |
| 5 | same | refreshed | 1 | same line 385 |
| 6 | comment decoy with canonical union, double-spaced live header, unsigned `review_decoy_code7` in union and map | original | 1 | `contract_test.go:694: ... drifted at line 192` |
| 6 | same | refreshed | 1 | `contract_test.go:692: ... normalized SHA-256 136b1ebe9bc1f001e555b39f9d95df3a341b5415b71ca9795ab927cab1debd5b ...` |
| 7 | `Object.assign(API_ERROR_HTTP, { "review_tail_key7": 418 })` tail | original | 1 | `contract_test.go:694: contract.ts vs reviewed golden module has 315 lines, want 313` |
| 7 | same | refreshed | 1 | `contract_test.go:692: ... normalized SHA-256 351f81376ad6b06160b3bb5a09b104d313fefff17f6d45e50ad502ce34b7bac3 ...` |
| 8 | escaped-identifier tail `Object.assign(API_ERR\u004fR_HTTP, ...)` | original | 1 | `contract_test.go:694: ... has 315 lines, want 313` |
| 8 | same | refreshed | 1 | `contract_test.go:692: ... normalized SHA-256 b23b043d81adf802c19cebbdea3d305dacb3b5fa391e12413718d37f22ff2563 ...` |
| 9 | `eval` tail adding `"review_eval_key7": 418` | original | 1 | `contract_test.go:694: ... has 315 lines, want 313` |
| 9 | same | refreshed | 1 | `contract_test.go:692: ... normalized SHA-256 b6370b3cb94e574b223d05d6f80c548463a723b95059f3086eb136a6d52144de ...` |

All 18 Go gate runs exited 1. The nine generator reruns and their `-check` runs
exited 0.

Standalone Bun test on the same mutated modules:

| # | case | Bun exit | first failing line |
| --- | --- | --- | --- |
| 1 | union-only unsigned code | 1 | `contract.test.js:82:67` `expect(received).toEqual(expected)` (rendered declaration) |
| 2 | map-only entry | 1 | `contract.test.js:31:43` `toHaveLength` (own keys 23) |
| 3 | alternate escape | 1 | `contract.test.js:82:67` `toEqual` (runtime key resolves to `forbidden`, rendered text differs) |
| 4 | omitted attemptId | 0 | none (Go-only mutation) |
| 5 | removed step_finished | 0 | none (Go-only mutation) |
| 6 | comment decoy | 1 | `contract.test.js:31:43` `toHaveLength` (also `toEqual` at 45:67) |
| 7 | Object.assign tail | 1 | `contract.test.js:31:43` `toHaveLength` |
| 8 | escaped-identifier tail | 1 | `contract.test.js:31:43` `toHaveLength` |
| 9 | eval tail | 1 | `contract.test.js:31:43` `toHaveLength` |

## 3. Review B preload cases, re-run against the hardened test

Both cases keep the live module and golden byte-identical to the pin and add
only scratch-side `bunfig.toml` (`[test] preload = ["./preload.ts"]`) and
`preload.ts`.

| case | injection | Go gate | `contractgen -check` | live/golden | Bun test | first failing line |
| --- | --- | --- | --- | --- | --- | --- |
| 3a | inherited enumerable `review_injected_code = 500` on `Object.prototype` | 0 | 0 | pin | **1** | `contract.test.js:59:28` `expect(received).toEqual(expected)` (for-in set); 2 pass, 1 fail, 139 expect() |
| 3e | own `forbidden`/`not_found` redefined as caller-sensitive accessors returning 599 outside the test | 0 | 0 | pin | **1** | `contract.test.js:48:29` `expect(received).toBeUndefined()` (received `[Function: get]`); 2 pass, 1 fail, 38 expect() |

Both previously-green evasions are now red. The hardening closed the two
reviewed shapes.

## 4. Residual limits disclosed by the executor

Probes ran in separate scratch copies with the same `[test]`-scoped preload.

| probe | observed | suite exit |
| --- | --- | --- |
| 4a inherited non-enumerable `silent_injected = 599` outside the probe list | `value 599`, `inMap true`, `ownKeys 22`, `ownNames 22`, `objectKeys 22`, `forIn 22`, prototype is `Object.prototype`, `enumerableOnPrototype false` | 0 (3 pass) |
| 4b preload patches `Object.getOwnPropertyDescriptor` | `outsideValue 599`, `ownKeys 22`, patched primitive reports `{value:403,...}`, real descriptor is an accessor whose getter returns 599 | 0 (3 pass) |

Both are outside task 1's acceptance criterion. 4a: an inherited non-enumerable
key changes no generated byte, no own key, no enumerable key and no rendered
declaration, so the shipped module is unchanged and the finding is a
test-harness blind spot, not drift in live generated output. 4b: the injection
lives only in a preload that rewrites the test's own observation primitive, and
a plain `bun run` consumer in the same tree still reads `forbidden = 403` with
22 own keys, so no generated artifact drifts either.

Supporting consumer evidence: `bun run ./consumer-probe.ts` in both scratch
copies printed `forbidden 403`, `ownKeys 22`, and `{value:403, writable:true,
enumerable:true, configurable:true}`; the `[test]` preload is not loaded by a
non-test run. Even a top-level `preload` would add a runtime file rather than
alter the pinned generated module, which is the same class as editing the
module by hand and is caught by review of added files, not by a contract
assertion.

## 5. Artifact, generator and worktree checks

| check | result |
| --- | --- |
| `bunfig.toml` / `preload.ts` / `preload.js` in worktree | none (`find` returned nothing) |
| live `console/src/lib/contract.ts` SHA-256 | `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` = pin |
| `testdata/contract.ts.golden` SHA-256 | `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` = pin |
| generator writes the golden | no: run printed four `WROTE` paths excluding it; an appended `// review-marker-c` survived a full generator run and the golden hash was unchanged (`a86a7bc2...f703b` before and after) |
| `contractgen -check` after that golden edit | exit 0 (expected: the CLI covers the four generated paths only; the golden edit is caught by `TestContractFrozen` at `contract_test.go:692`, as mutation rows 1,2,3,6,7,8,9 show) |
| `contract_test.go` SHA-256 | `ff2f5d147fed7acbfbe07c9ae2baeaa1fdee24ef41e4dafe1e6f02a00a649ec0` (matches review A and freeze-gate) |
| `contract.test.js` SHA-256 | `48013b4049d5c56269d4bb1d0281bbdcaee52a1629a8b83ed2b708badb3843e9` (matches the hardening receipt) |
| `contract.go` / `generate.go` / `contractgen/main.go` | `ed775df7...f19f` / `b643f1f0...06dd` / `bd009d90...beee` (match freeze-gate) |
| `fixtures/{events,envelope,errors}.json` | `8339b4a3...6d8f` / `8af33f95...baee` / `13d7d77e...a0a5` (match freeze-gate) |
| `controlplane/go.mod`, PRD, M0 signoff, plan | `0677fb5a...34cc` / `207b6bbd...805d` / `900ae990...c23f` / `980b700e...d98e` (match freeze-gate) |
| worktree diff | HEAD unchanged; `git status --porcelain -b --untracked-files=all` at the end lists the same 2 modified plan files and the same 28 untracked entries as at the start (15 evidence files + 2 older review files + 11 `console/`/`controlplane/` files). No scratch path, no `bunfig.toml`, no `preload.ts`, no `contractgen.exe` |

## What was not run

- No TypeScript compiler check, `bun build`, or whole-console build; the TS
  union is verified as rendered text plus runtime reflection, not type-checked.
- No tests outside `./internal/contract/`; no Docker, Kubernetes, database, or
  CI workflow.
- No `bun install`; no `node_modules` was created in any scratch case.
- No commit, no push, no delegation.

## Cleanup receipt

Scratch root `C:/Users/Administrator/.scratch/omo-freeze-review-c-st_01a2490e-b3a4bf52`
held `base`, `positive`, nine `mut-*` cases, `preload-3a`, `preload-3e`,
`residual-4a`, `residual-4b`, and `golden-write-probe`. It was deleted with
`fs.rmSync(..., { recursive: true, force: true })`; `fs.existsSync` afterwards
returned false, and the now-empty parent `C:/Users/Administrator/.scratch` was
removed (`parentGone: true`). No worktree path was used as scratch.

Verdict: confirmed
failure_class: none
confidence: high
