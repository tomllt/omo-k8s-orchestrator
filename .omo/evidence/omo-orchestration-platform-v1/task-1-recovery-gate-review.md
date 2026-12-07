# Task 1 recovery - independent gate review

recommendation: REJECT  
AdversarialVerify: false-positive  
failure_class: harness  
confidence: high. Two freshly generated modules passed the freeze gate after the generated module was copied to the golden; each exposed a 23rd, unsigned HTTP error key at runtime. The signed documents and test source were unchanged.

Reviewer: `st_01a248b1`. Wave worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`, branch `ulw/platform-v1-wave1`, HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484`.

originalIntent: Freeze the Go and TypeScript contracts against the signed PRD/M0 vocabulary, including exact error codes, event names, required/optional/nullable fields, and the signed samples. The recovery must make the live TypeScript error exports reject every unsigned code, including when generation, freshness, and the signed vocabulary assertions all agree. Source: main checkout `.omo/plans/omo-orchestration-platform-v1.md:198-205` and the recovery review brief.

desiredOutcome: The unchanged wave contract passes all four positive checks. Every named mutation is regenerated successfully, remains current to the generator, and fails the freeze gate on the intended assertion. Refreshing a snapshot from an incorrect live module cannot make an unsigned export pass.

userOutcomeReview: The current live module and golden are byte-identical, and independent reconstruction from the 13 PRD and nine M0 rows matched the clean error union and HTTP map. All six requested probes go red with the original golden; all four positive checks pass. The acceptance criterion "tests reject every unsigned error code in the live generated output" is not met: copying either of two mutated, freshly generated modules to the golden restores a green gate without changing any signed assertion.

## blockers

| violatedCriterion | Observation | evidencePointer |
| --- | --- | --- |
| `T1-LIVE-UNSIGNED` - reject every unsigned error code in live generated TypeScript; task 1 requires both ends to match the PRD/M0 union exactly. | Refreshing the golden from BOUNDARY lets the old comment decoy pass again: live `ApiErrorCode` and `API_ERROR_HTTP` contain `review_boundary_code7`, and the runtime map has 23 keys. Independently, the TAIL refresh passes with both signed declarations byte-identical to clean while the live map gains `review_live_tail7`. | Golden refresh receipts below; `controlplane/internal/contract/contract_test.go:242-251,730-736,795,825-831`; main plan `:199,203`. |

## Commands and receipts

The one replay (`bash_3`) captured direct subprocess return codes. Every subprocess below ran from its case's or the active wave's `controlplane/`. Each scratch case had its own copy of the twelve required input/artifact paths under the one owned scratch root. WRITE ran before CHECK and GATE; the unmodified golden stayed byte-identical after every WRITE. A successful CHECK printed `CURRENT` for `console/src/lib/contract.ts` and `controlplane/internal/contract/fixtures/{envelope,errors,events}.json`.

```text
WRITE  go run ./internal/contract/cmd/contractgen
CHECK  go run ./internal/contract/cmd/contractgen -check
GATE   go test ./internal/contract/ -run TestContractFrozen -count=1
```

| Case | Mutation and generated readback | WRITE / CHECK / GATE | First failing assertion |
| --- | --- | --- | --- |
| BOUNDARY | In scratch `generate.go`, emit the canonical union, map and next interface marker inside `/* ... */`; emit live headers with a second space after `type`, `const`, and `interface`. Live union member at TS line 245 and live map entry at line 270: `review_boundary_code7`, HTTP 418. Only TS output changed. | **0 / 0 / 1** | `contract_test.go:735: contract.ts vs reviewed golden module drifted at line 192`; got `/*`, wanted `export type ApiErrorCode =`. |
| UNION_DIGIT | Add `review_unsigned_code7` immediately below the live union header; no HTTP entry. Readback: TS line 193. | **0 / 0 / 1** | `contract_test.go:735: contract.ts vs reviewed golden module drifted at line 193`; got the unsigned member, wanted `project_not_allowed`. |
| MAP_ONLY | Add only `"review_unsigned_code7": 418,` immediately below the live map header. Readback: TS line 217, no added union member. | **0 / 0 / 1** | `contract_test.go:735: contract.ts vs reviewed golden module drifted at line 217`; got the unsigned entry, wanted `"project_not_allowed": 403,`. |
| ESCAPE | Replace `forbidden` with literal `"\U00000066orbidden"` in both TS declarations, retaining status 403. Readback: TS lines 195 and 219, no original spelling. | **0 / 0 / 1** | `contract_test.go:735: contract.ts vs reviewed golden module drifted at line 195`; got the alternate spelling, wanted `"forbidden"`. |
| OMIT_NULL | Change only the real `TaskEvent.AttemptID` tag from `json:"attemptId"` to `json:"attemptId,omitempty"`. No generated output changed. | **0 / 0 / 1** | `contract_test.go:431: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]`. |
| REMOVE_EVENT | Remove `EventStepFinished,` only from Go's `EventTypes`. Runner verified that `step_finished` disappeared from generated TS and `events.json`. | **0 / 0 / 1** | `contract_test.go:397: Go event vocabulary mismatch`. This line is reconstructed from the first affected fatal check in the inspected source and corroborated by the executor receipt; the independent PTY scrolled past this stanza. Its exits and both readbacks are proven by the original replay's sequential assertions and `RECEIPTS_COMPLETE`, after this case. |

### Golden refresh direction

The generator writes and checks the four product outputs; it does **not** generate or check `testdata/contract.ts.golden` (`generate.go:35-45,279-329`). I tested the proposed refresh explicitly with a byte-for-byte file copy from the regenerated live TS to the scratch golden. It is not true that every paired mutation passes: `TestContractFrozen` first runs `CheckGenerated`, checks generator determinism, then requires live/golden equality after CRLF normalization. It also checks JSON against signed vocabulary and recomputes the canonical TS error spans from the signed documents. But those spans are taken from the **golden** by raw substring count and slicing. That check neither establishes that the selected span is a live declaration nor checks code outside the spans that changes the live export. The envelope is similarly inspected as text; event and helper checks test substring presence.

| Case | Fresh output with original golden | After refreshing only the golden | Live runtime receipt |
| --- | --- | --- | --- |
| BOUNDARY | WRITE **0**, CHECK **0**, GATE **1** at `contract_test.go:735` (line 192), as above. | Golden copied from regenerated TS, SHA-256 `26854f8460bb9c4c8af23927e138dc4d3bd6940f480d4bb7d8c69ffcb4cd5d87`. CHECK **0**, GATE **0** (`ok`, 2.711s); no failing assertion. The selected spans are the canonical ones inside the comment. | Node **0**: `{"key":"review_boundary_code7","own":true,"status":418,"count":23}`. |
| TAIL | Append only `Object.assign(API_ERROR_HTTP, { review_live_tail7: 418 })` after the generated module. WRITE **0**, CHECK **0**, GATE **1**; whole-module line count mismatch at `contract_test.go:735` (315 split lines vs. 313). | Golden copied from regenerated TS, SHA-256 `bff853a89b78ffdeb09aa3dc3b45731b05e95fe0300d0b1e116ae72a325e261c`. CHECK **0**, GATE **0** (`ok`, 0.149s); no failing assertion. The original declarations are still present, live and unchanged. | Node **0**: `{"key":"review_live_tail7","own":true,"status":418,"count":23}`. |

For both runtime receipts, the exact command form (run with the case as cwd) was:

```sh
node --input-type=module -e 'const {API_ERROR_HTTP:m}=await import(process.argv[1]); const k=process.argv[2]; console.log(JSON.stringify({key:k,own:Object.hasOwn(m,k),status:m[k],count:Object.keys(m).length}));' "$generated_ts_file_url" "$unsigned_key"
```

Those arguments were the scratch module's absolute file URL and the row's unsigned key. The test, Go contract, signed inputs, and all three JSON fixtures were hash-checked unchanged in these two cases. The gate's independent signed assertions therefore really passed: BOUNDARY presents them with comment text; TAIL leaves every signed declaration intact while altering the object exported at runtime.

### Active wave positives

| Command | Direct exit and result |
| --- | --- |
| `go test ./internal/contract/ -run TestContractFrozen -count=1` | **0**, `ok` (0.155s). |
| `go test ./internal/contract/ -count=1` | **0**, `ok` (1.136s). |
| `go run ./internal/contract/cmd/contractgen -check` | **0**, all four artifacts `CURRENT`. |
| `go vet ./internal/contract/` | **0**, no diagnostics. |

## Direct programming and overfit review

I consulted `remove-ai-slops`, `programming`, their shared test authoring/junk-class guides, and Go and TypeScript guidance. I compared the active test against the archived task-47 checkpoint in main `wave1-unlanded-source` (SHA-256 `ffe45ad049da0166800104a55d9445b70b5462f0b730ceacd8d4041daeb76f9c`, matching the prior repair review) with `git diff --no-index`, then inspected its production boundaries and the full new golden. The recovery adds one whole-module fixture and an equality assertion inside an existing test. It introduces no production parsing, extraction, normalization, dependency, or test-only seam. The added test-side CRLF normalization has a checkout purpose. The static full copy increases fixture maintenance and the exact formatting assertions mirror the renderer's spelling/order; that is a maintenance note. The blocker is the demonstrated false green after a snapshot refresh.

| Test declaration | Mark | Assessment |
| --- | --- | --- |
| `TestContractFrozen` | F | The old golden has real protective value: it makes four regenerated TS mutations red, so equality with a separately maintained fixture is neither a change certificate nor inherently a tautology. A mechanical golden refresh collapses that layer to same-origin equality. Signed vocabulary checks are independent of the generator, but their TS selector overfits raw markers and never verifies the effective export. The real Go wire and vocabulary checks retain their value. Existing TS substring pins and the additional same-process determinism loop are weaker than the boundary checks. |
| `TestGeneratedCheckDetectsStaleArtifacts` | R | Deleting an event string is stimulus for a real freshness failure; the assertion is neither deletion-only nor a certificate of requested removal. |
| `TestGeneratedWriteIsByteStable` | R | Checks two separate writes agree; some overlap with the existing same-process render comparison. |
| `TestGeneratedCheckIgnoresCheckoutLineEndings` | R | Tests a distinct checkout compatibility guarantee. |

No new excessive, deletion-only, removal-certificate, mock-echo, near-duplicate, or skipped tests were added. The prior `task-47-gate-review.md` and `task-47-repair-gate-review.md` explicitly document both skill perspectives and overfit/junk classes for their respective diffs. `task-1-recovery.txt` is an executor receipt with a QA matrix; it does not show the same skills and overfit coverage for this recovery. No separate current code-review report or notepad path was supplied. This is an evidence note; the direct review above covers the current diff.

## Checked artifacts and evidence gaps

- Main: `.omo/plans/omo-orchestration-platform-v1.md:198-205`, and `.omo/evidence/omo-orchestration-platform-v1/wave1-unlanded-source/controlplane/internal/contract/contract_test.go` for the checkpoint diff.
- Wave: `.omo/evidence/omo-orchestration-platform-v1/{task-1-contract.txt,task-1-recovery.txt,task-47-gate-review.md,task-47-repair-gate-review.md}`; `.omo/prd/omo-orchestration-platform-prd.md:639-695`; `.omo/plans/m0-signoff.md:157-190`; `console/src/lib/contract.ts`; `controlplane/go.mod`; `controlplane/internal/contract/{contract_test.go,testdata/contract.ts.golden,contract.go,generate.go,cmd/contractgen/main.go,fixtures/envelope.json,fixtures/errors.json,fixtures/events.json}` (the three JSON files were byte-checked through freshness and probe hashes, with event JSON parsed on removal).
- Independent receipts were recovered from the original `bash_3` PTY and read back in the reviewer session `01a248b1-1614-72f4-a001-d1b6f02e5825`. The early PTY capture contains cases through OMIT_NULL and the BOUNDARY refresh; the completion capture contains the TAIL refresh, cleanup, wave commands and scope comparison. Because the PTY scrolled, the REMOVE_EVENT stanza is not independently quotable verbatim; its exits and emitted-artifact checks are established by the original harness's completed assertion chain, and the first line is identified above with its provenance. No second replay or whole-console typecheck/build was run.

Scope and cleanup: `git diff --name-status HEAD` was empty; `git ls-tree -r --name-only 1f744b0 -- console/src/lib/contract.ts controlplane/internal/contract controlplane/go.mod` was empty. Before/after branch, HEAD, porcelain status, all 22 dirty-path hashes, twelve input/artifact hashes, and the main plan hash matched (`SCOPE_SAME True 22 22`), before writing this report. The recovery test SHA-256 was `c6fd685295948cc8a284466d42aedd721b59f0207b89ef6281fe0b9727017c30`; clean live TS and golden both had SHA-256 `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5`. The replay removed the only owned scratch root `C:/Users/ADMINI~1/AppData/Local/Temp/qa-task1-gate-st01a248b1-6dnoda0a` (`SCRATCH_EXISTS_AFTER False`); a separate filesystem read confirmed absence. The executor's `C:/tmp/qa-task1-recovery-st_01a24877` was absent before and after. The first shell submission was truncated before Python could execute and made no writes. No product edits, commit, or delegation. This report is the only persistent reviewer write; earlier final-wave verdicts were outside scope.
