# Task 47 - independent gate review after the checkpoint repair

recommendation: REJECT  
AdversarialVerify: false-positive  
failure_class: harness  
confidence: high. Direct subprocess exits reproduce the required reds and a new false green. The false green's regenerated TypeScript compiles under `--strict` and its runtime HTTP map contains an unsigned entry.

Reviewer: `st_01a2475d`. Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`. Scope: task 47 only; task 1 remains `[~]` and its files are unlanded reproduction inputs.

originalIntent: Make the task 1 acceptance gate account for every member of the generated `ApiErrorCode` union and every entry of `API_ERROR_HTTP` against the signed PRD/M0 inventory. Unexpected shapes must fail closed. Preserve the required explicit-null `attemptId` and `step_finished` checks. Sources: main `.omo/plans/omo-orchestration-platform-v1.md:775-778` and the original executor brief in `st_01a24725.json`.

desiredOutcome: The unchanged contract passes the gate and freshness check. Freshly regenerated drift fails the gate for the contract violation, including valid TypeScript syntax outside the current layout. Verification leaves the quarantined inputs and integration baseline untouched and removes scratch.

userOutcomeReview: The clean contract and freshness checks pass. BX1, BX2, and all original named negatives now fail for the intended reasons; stale output is correctly distinguished from freshly regenerated drift. The gate still accepts a valid generated module whose live union and HTTP map both contain an unsigned error code. It compares exact bytes from the wrong place in the module.

## Blockers

| violatedCriterion | Observation | evidencePointer |
| --- | --- | --- |
| `T47-UNION-COMPLETE` - task 47's complete TypeScript check must account for every live union member and fail closed on unexpected shape. | The freeze gate accepts an unsigned member in the live `ApiErrorCode` because its byte comparison reads a canonical copy inside a comment. | BOUNDARY below, generated `console/src/lib/contract.ts:192-245`; `controlplane/internal/contract/contract_test.go:222-231,792-795`; WRITE/CHECK/GATE/strict TSC all **0**. |
| `T47-ERROR-EXACT` - the generated HTTP map must equal the signed code/status inventory. | The same marker bypass hides the live map. The imported module returns a 23rd, unsigned property, `review_boundary_code7: 418`, while the freeze gate exits **0**. | BOUNDARY below, generated `console/src/lib/contract.ts:217,242-243,269-270,295`; `controlplane/internal/contract/contract_test.go:222-231,796-797`; Node runtime receipt. |

## Direct command receipts

The following exact commands ran as direct subprocesses from the wave or each case's `controlplane/`. `CHECK` with exit 0 printed all four `CURRENT` paths; `WRITE` with exit 0 printed the same four `WROTE` paths: `console/src/lib/contract.ts`, `controlplane/internal/contract/fixtures/envelope.json`, `controlplane/internal/contract/fixtures/errors.json`, and `controlplane/internal/contract/fixtures/events.json`.

```text
WRITE  go run ./internal/contract/cmd/contractgen
CHECK  go run ./internal/contract/cmd/contractgen -check
GATE   go test ./internal/contract/ -run TestContractFrozen -count=1
```

Wave positive: **GATE 0**, `ok github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract 0.119s`; **CHECK 0**, four `CURRENT` lines. No WRITE on the wave source.

Each row used a fresh scoped copy of the nine contract paths and two signed source documents. Unless noted, only scratch `generate.go` changed before WRITE.

| Case | Exact mutation and output readback | WRITE / CHECK / GATE and first contract result |
| --- | --- | --- |
| BX1 | After the existing blank line and immediately before the map header, emit `  \| "review_after_blank7"` followed by another blank line. Map unchanged. Generated TS line 216 contains the member. | **0 / 0 / 1**. `contract_test.go:794`: signed union drift at declaration line 25; got the extra member, wanted an empty line. |
| BX2 | For `forbidden` in the two emit loops, use literal TS spelling `"\U00000066orbidden"` and skip the ordinary rendering. Keep 403. Read back in TS at lines 195 and 219. | **0 / 0 / 1**. `contract_test.go:794`: signed union drift at line 4; expected `"forbidden"`. |
| M1 | Emit `review_unsigned_code7` directly after both headers, with status 418 in the map. Read back at TS lines 193 and 218. | **0 / 0 / 1**. `contract_test.go:794`: signed union drift at line 2. |
| M2 | Emit `"review_unsigned_code7": 418,` directly after the map header only. Read back at TS line 217. | **0 / 0 / 1**. `contract_test.go:796`: signed map drift at line 2. |
| M3 | Emit `  \| "review-unsigned-code"` directly after the union header only. Read back at TS line 193. | **0 / 0 / 1**. `contract_test.go:794`: signed union drift at line 2. |
| M4 | On `TaskEvent` in `contract.go`, replace only the tag `json:"attemptId"` with `json:"attemptId,omitempty"`. | **0 / 0 / 1**. `contract_test.go:411`: `wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]`. |
| M5 | In `contract.go`, delete only the `EventStepFinished,` member of `EventTypes`. Readback confirms `step_finished` absent from both `events.json` and `contract.ts`. | **0 / 0 / 1**. `contract_test.go:377`: `Go event vocabulary mismatch`; `:826` also reports the missing TS event. |
| M6 | After the map header, emit `  "malformed_status": 418` with no separating comma. Read back at TS line 217. | **0 / 0 / 1**. `contract_test.go:796`: signed map drift at line 2. This is the freeze assertion after successful Go generation, with no TS compilation needed. |
| STALE | WRITE then CHECK, both 0. Remove exactly `    "step_finished",` and its newline from generated `events.json` without regenerating. | **WRITE 0 / fresh CHECK 0 / stale CHECK 1 / GATE 1**. CLI: `STALE controlplane/internal/contract/fixtures/events.json: stale generated output (rerun contractgen)`. `contract_test.go:688`: `generated artifacts are stale:` and the fixture path. |
| BOUNDARY | Emit the original canonical spans and next-header marker inside a comment. Emit live declarations with a double space after `type`, `const`, and `interface`, and add the unsigned member and map key to the live exports. | **0 / 0 / 0**. Freeze test `ok` in 2.722s; strict TSC **0**; Node **0**, `{"unsigned":true,"status":418,"count":23}`. |

## Boundary proof and oracle review

In the clean wave output, I independently read 13 ordered PRD 11.6 rows and 9 ordered M0 supplemental rows. A separate reconstruction matched both displayed generated spans exactly, including all 22 unique codes, order and HTTP statuses. `signedErrorOrder` takes values from those signed sources, not from `ErrorDefinitions`. Canonical comparison rejects an alternate literal spelling within the selected spans without attempting to unquote it; BX2 confirms that specific repair.

The failure is in selecting the spans. `declarationBlock` searches for and counts raw marker substrings. It does not distinguish a TypeScript export from the same bytes inside a block comment. Neither does its uniqueness check count a valid export with another space between tokens. All three exact markers occur once in the witness, inside one comment. The live exports follow, with the same public names and ordinary valid TypeScript syntax.

To reproduce in a disposable copy: in `renderTypeScript` (`generate.go:194-205`), prefix the original union and map emitters with `b.WriteString("/*\n")`. After the map's existing `}\n\n`, emit the original `export interface ApiError {\n` header and immediately close the comment with `*/\n`. Then emit the union and map again using the existing loops, with two spaces after `export type` and `export const`, respectively. After the live union header emit `  | "review_boundary_code7"\n`; after the live map header emit `  "review_boundary_code7": 418,\n`. Emit the live interface header with two spaces after `export interface`, then its original body and the unmodified remainder. Do not edit the test or signed documents. The generated artifact readback was:

```text
192  /*
193  export type ApiErrorCode =
217  export const API_ERROR_HTTP: Record<ApiErrorCode, number> = {
242  export interface ApiError {
243  */
244  export type  ApiErrorCode =
245    | "review_boundary_code7"
269  export const  API_ERROR_HTTP: Record<ApiErrorCode, number> = {
270    "review_boundary_code7": 418,
295  export interface  ApiError {
```

The fresh TS mutation changed only `contract.ts`; all three JSON fixtures retained their hashes. With the boundary scratch root as cwd, the supplementary exact invocations (shell quoting shown) and direct exits were:

```text
"C:/Users/Administrator/AppData/Local/Author Software/nvm/installs/v24.21.0/node.EXE" "C:/Users/Administrator/AppData/Local/Author Software/nvm/installs/v24.21.0/node_modules/typescript/bin/tsc" --noEmit --strict --target ES2022 --module ESNext console/src/lib/contract.ts
exit 0

"C:/Users/Administrator/AppData/Local/Author Software/nvm/installs/v24.21.0/node.EXE" --input-type=module -e 'const {API_ERROR_HTTP:m}=await import(process.argv[1]); console.log(JSON.stringify({unsigned:Object.hasOwn(m,"review_boundary_code7"),status:m.review_boundary_code7,count:Object.keys(m).length}));' 'file:///C:/Users/ADMINI~1/AppData/Local/Temp/qa-task47-boundary-st01a2475d-jffry9v_/console/src/lib/contract.ts'
exit 0: {"unsigned":true,"status":418,"count":23}
```

The compiler and runtime receipts validate the live declarations, while the Go byte comparison validates the commented text. This is an acceptance failure against complete checking, independent of the previous blank-line and literal-decoding bugs.

## Programming and overfit/slop review

I consulted installed `remove-ai-slops` and `programming`, the Go and TypeScript references, and the shared test authoring and junk-class guides. I reconstructed the pre-repair `contract_test.go` from archived read records 24, 30, 31, and 84 of `st_01a24748`, filling unchanged gaps from the current file and verifying the complete reconstruction against prior SHA-256 `15db52e9712e093dd7f0371e84794b5cd819c4c01e5ef4e24509306dbf8ed4ea`. I inspected the full 982-to-963-line diff and the unchanged generator, CLI, and relevant Go wire and vocabulary code. No new test declaration, mock, skipped test, production export, dependency, extraction, parser, or normalization was introduced. Existing CRLF normalization has an explicit checkout purpose. The checkpoint removes the old parsers and map assertion duplication. Remaining notes: the generated-output subtest parses the signed tables twice through `signedErrorStatuses` and `signedErrorOrder`; the comparator mirrors formatting and order and will require attention for layout-only generator changes. The test file is already large (853 nonblank, noncomment lines after repair); the checkpoint reduces it. These maintenance notes do not determine the verdict.

| Test | Mark | Direct assessment |
| --- | --- | --- |
| `TestContractFrozen` | F | The signed claims are independent and the named mutations prove that this is not a tautology, copied inventory, or change certificate. The TypeScript assertion overfits the textual marker locations rather than establishing that the matched text is the live export; the BOUNDARY row proves false confidence at the actual generated module. The unchanged wire check uses actual JSON, and the vocabulary check fails against the signed inventory. Existing prose/text presence assertions and the overlapping `GeneratedFiles()` determinism assertion remain weaker than the actual boundary checks. |
| `TestGeneratedCheckDetectsStaleArtifacts` | R | Removing a fixture token is stimulus for a real failure, not a deletion-only test or a test of a requested removal; the stale CLI and gate replay both went red. |
| `TestGeneratedWriteIsByteStable` | R | Compares two actual independent writes. The generated-output subtest's same-process render comparison has some overlap, but adds no new test in this repair. |
| `TestGeneratedCheckIgnoresCheckoutLineEndings` | R | Distinct checkout compatibility requirement; neither a duplicate of stale output detection nor a production call mirror. |

Review coverage: preceding `task-47-gate-review.md` explicitly applies both skills and records the overfit/junk classes for its pre-repair candidate. `task-47-harness.txt` contains the current executor QA matrix and scope evidence; it has no explicit skills-based slop review for this diff. No standalone updated code review report or notepad was supplied. This review directly covers the changed artifact; the missing standalone review is a note, not a task-card blocker.

## Scope, checked artifacts, and evidence gaps

- Main `.omo/plans/omo-orchestration-platform-v1.md:775-778` supplies task 47's criterion; `:198` confirms task 1 remains `[~]`. I read executor task record `st_01a24725.json` for the original brief and named negative matrix.
- Wave `.omo/evidence/omo-orchestration-platform-v1/task-47-harness.txt`, `task-47-gate-review.md`, and `.omo/evidence/task-1-repair-gate-review.md` for prior scope/review coverage. The prior reviewer archive is at `$HOME/.omo/agent/projects/omo-k8s-orchestrator-8c192fb44513/senpi-task/children/st_01a24748/sessions/st_01a24748/2026-12-05T17-37-19-252Z_01a24748-2194-795b-9504-1b2543f8e051.jsonl`.
- Wave `.omo/prd/omo-orchestration-platform-prd.md:639-655` and `.omo/plans/m0-signoff.md:174-191`; `controlplane/go.mod`, `controlplane/internal/contract/{contract_test.go,contract.go,generate.go,cmd/contractgen/main.go,fixtures/envelope.json,fixtures/errors.json,fixtures/events.json}`, `console/src/lib/contract.ts`.

Wave and main HEAD were `1f744b07b143e9218ed9418faa36c4e4f001e484` and did not contain the quarantined files. The wave tracked diff against HEAD was empty. Before/after porcelain status and raw SHA-256 for all 19 pre-existing dirty paths matched, as did the signed inputs, wave source hashes and main plan hash. All eight product/generated hashes matched the prior report; the repair's test hash matched the executor. Independent receipts:

| Path | SHA-256 |
| --- | --- |
| `controlplane/go.mod` | `0677fb5a675c77bdb34eb587c99e6f0902b7fe4ccbe6466aeaaf1c37fadc34cc` |
| `controlplane/internal/contract/contract.go` | `ed775df7d60ae8249fb849c10602d4d7fa4de19c96007f356ed2e9126d77f19f` |
| `controlplane/internal/contract/generate.go` | `b643f1f032e3a3f3b64b3eef12d4e9c7c23ac512958ff99928ee3f21d5eb06dd` |
| `controlplane/internal/contract/cmd/contractgen/main.go` | `bd009d908be791f14e6ebeb9aab58967bcd3b2b0ff3ee7eb785c28b4fe27beee` |
| `controlplane/internal/contract/fixtures/envelope.json` | `8af33f953d97aac8637be9ec8a9a6f38a749325a0d8b4e167eb3bf7fd017baee` |
| `controlplane/internal/contract/fixtures/errors.json` | `13d7d77e140eb7e15643da7e2f0c05bb83ddc5ce768d963057c869db2c87a0a5` |
| `controlplane/internal/contract/fixtures/events.json` | `8339b4a35ba79434ffebf3f39ed554b6f18bde2b8a83bf0d172bf4db76d26d8f` |
| `console/src/lib/contract.ts` | `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| `controlplane/internal/contract/contract_test.go` | `ffe45ad049da0166800104a55d9445b70b5462f0b730ceacd8d4041daeb76f9c` |
| `.omo/prd/omo-orchestration-platform-prd.md` | `207b6bbdc0eebbc9433af7e4bc8f007fc49ede5a9aedb989cec1f580d644805d` |
| `.omo/plans/m0-signoff.md` | `900ae9900da3efc4ef927785bf1521a0a94685a7a27da64356ad3f9055fec23f` |

Within scratch, WRITE changed only expected generated bytes and left source files and the unrelated sentinel at SHA-256 `b7e017da246b3dfff197b6773523a5f0a499f42a17db751755537b5d2d74bcbd`. CHECK and GATE did not change these paths. The first replay detached after the required negatives were visible, so I captured the remaining command receipts separately. All owned scratch roots under `C:/Users/ADMINI~1/AppData/Local/Temp/` (`qa-task47-repair-st01a2475d-nab4cpe8`, `qa-task47-boundary-st01a2475d-jffry9v_`, `qa-task47-stale-st01a2475d-5_6z28iy`) were removed and confirmed absent; the executor's `C:/tmp/qa-task47-contract-harness` was absent before and after. The first shell submission was truncated before Python could execute and performed no verification or write. Scratch payloads were removed by design; this report provides the reproduction and receipts. The full repository suite and a new standalone BX2 compiler/runtime check were outside this replay; I ran the standalone compiler/runtime for BOUNDARY. Context7 was unavailable; the supplementary compiler invocation replayed the options in the prior review. No product edits, commits, delegation, or main checkout writes. This report is the only persistent reviewer write.
