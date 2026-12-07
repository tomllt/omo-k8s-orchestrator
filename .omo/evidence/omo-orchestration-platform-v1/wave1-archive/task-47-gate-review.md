# Task 47 - independent gate review

recommendation: REJECT  
AdversarialVerify: false-positive  
failure_class: harness  
confidence: high. Five required mutations went red after regeneration, as did a malformed map entry and a separately stale fixture. Two independent mutations of freshly generated TypeScript still pass the freeze gate. One of them also passes a standalone strict TypeScript check and changes the real runtime HTTP map.

Reviewer: `st_01a24748`. Scope: task 47 only, in `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`. The report goes to the wave evidence path specified in the review brief. Task 1 remains `[~]` in the authoritative main plan and its wave inputs remain quarantined and untracked.

originalIntent: Repair the acceptance harness so it checks the complete generated TypeScript `ApiErrorCode` union and `API_ERROR_HTTP` map against the signed PRD/M0 contract. Every emitted member and entry must be accounted for, and unexpected shapes must fail closed. Preserve the explicit-null `attemptId` and `step_finished` checks and use task 1 only as an unlanded reproduction fixture. Sources: main plan `.omo/plans/omo-orchestration-platform-v1.md:775-778`, task 47 executor brief in `st_01a24725.json`, and the independent review brief.

desiredOutcome: With unchanged inputs, the gate and freshness commands exit zero. With freshly regenerated drift, the gate exits nonzero for the contract violation, regardless of an extra member's spelling or placement. The verifier can prove the true exit status, unchanged source scope, and cleanup without landing task 1.

userOutcomeReview: The repair catches the reported `[a-z_]+` filtering bug for all three named spelling/location variations, and preserves both Go regressions. It still cannot certify exact TypeScript membership. The union scanner truncates the declaration at the first empty line, and the shared literal parser can interpret a TypeScript value as a different string. Freshness alone cannot catch either false green because generation emits the mutated bytes on every run.

## blockers

| violatedCriterion | Observation | evidencePointer |
| --- | --- | --- |
| `T47-UNION-COMPLETE` - account for every generated union member; reject every unsigned member without filtering syntax. | An unsigned member after an empty line in the same union disappears from the checked slice; generation, freshness, and the freeze gate all exit **0**. The TypeScript compiler identifies the extra member as requiring a missing map property. | **BX1** below; `controlplane/internal/contract/contract_test.go:27-36,199-215,797-798`. |
| `T47-ERROR-EXACT` - compare the actual TypeScript union and HTTP map keys to the exact signed contract; reject unexpected literal forms that cannot be interpreted correctly. | Replacing `forbidden` in both declarations with `"\U00000066orbidden"` passes generation, freshness, the freeze gate, and strict TypeScript compilation. The runtime map has no `forbidden` key and instead has unsigned `U00000066orbidden: 403`. | **BX2** below; `controlplane/internal/contract/contract_test.go:182-193,212,236,797-810`. |

## Independent command receipts

Exact direct subprocess commands, all run from the indicated tree's `controlplane/`. Exit codes were read from subprocess status; no pipeline was used.

```text
WRITE  go run ./internal/contract/cmd/contractgen
CHECK  go run ./internal/contract/cmd/contractgen -check
GATE   go test ./internal/contract/ -run TestContractFrozen -count=1
```

On the wave source, GATE exited **0**, `ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract  0.121s`. CHECK exited **0** and printed `CURRENT` for `console/src/lib/contract.ts` and `controlplane/internal/contract/fixtures/{envelope,errors,events}.json`. No WRITE was run against the wave source.

Each negative case used its own copy of the nine contract files plus the PRD and M0 under the one owned scratch root. WRITE preceded validation. CHECK reported all four files `CURRENT` for every regenerated mutation, including both false greens. The stale case was regenerated and checked clean, then deliberately made stale. I read back the emitted mutations independently and confirmed that the three JSON fixture hashes did not change during any TypeScript-only mutation. Each generation left a separate scratch sentinel byte-identical.

| Case | Scratch change | WRITE / CHECK / GATE, with first relevant result |
| --- | --- | --- |
| Historical BX | Restore the archived pre-task-47 `contract_test.go`; emit `review_unsigned_code7` in both union and map (418). | **0 / 0 / 0**. `ok` (1.417s), no assertion. Both generated insertions read back at TS lines 193 and 218. |
| M1 digit in both outputs | Repeat historical BX against the current test. | **0 / 0 / 1**. `contract_test.go:798: contract.ts ApiErrorCode vs signed union mismatch`; actual includes `review_unsigned_code7`. |
| M2 digit in map only | Emit `"review_unsigned_code7": 418,` after the map header; no union change. | **0 / 0 / 1**. `contract_test.go:801: contract.ts API_ERROR_HTTP has 23 entries, signed set has 22`; actual includes `review_unsigned_code7:418`. |
| M3 alternate union spelling only | Emit `\| "review-unsigned-code"` directly after the union header; no map change. | **0 / 0 / 1**. `contract_test.go:798: contract.ts ApiErrorCode vs signed union mismatch`; actual includes `review-unsigned-code`. |
| M4 missing explicit null | Replace only `json:"attemptId"` with `json:"attemptId,omitempty"` on `TaskEvent`. | **0 / 0 / 1**. `contract_test.go:418: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]`. This is the actual marshaled initial queued event, before tag reflection. |
| M5 missing `step_finished` | Remove only `EventStepFinished,` from `EventTypes`. | **0 / 0 / 1**. `contract_test.go:384: Go event vocabulary mismatch`; actual goes from `step_failed` to `step_started`. Readback confirms `step_finished` is absent from generated TS and `events.json`. |
| M6 malformed map | Emit `"malformed_status": 418` directly before the normal comma-separated entries, without a separating comma. | **0 / 0 / 1**. `contract_test.go:799: unterminated generated API_ERROR_HTTP entry "\"malformed_status\": 418"`. |
| **BX1** union after empty line | In `generate.go:195-200`, emit `\| "review_after_blank7"` immediately after the existing standalone newline write, and add another empty line before the map header. Do not change the map. | **0 / 0 / 0**. `ok` (0.170s), no assertion. TS line 216 contains the unsigned member; strict `tsc` exits **1** with TS2741 at `218:14`: map property `review_after_blank7` is missing but required by `Record<ApiErrorCode, number>`. This is a type error from the new member, proving it was parsed as part of the union. |
| **BX2** both declarations use a Go escape | In both `for _, def := range ErrorDefinitions` loops under the TS union/map headers (`generate.go:195-203`), render only the `forbidden` entries with a raw TS spelling of `"\U00000066orbidden"` and skip their normal formatting. Retain HTTP 403. | **0 / 0 / 0**. `ok` (0.126s), no assertion. The generated lines at 195 and 219 hold the escape. Strict `tsc` exits **0**. Node imports that TS module and exits **0**, printing `{"signedKey":false,"unsignedKey":true,"status":403}`. |
| Stale artifact | WRITE, CHECK (0), then delete just the `step_finished` vocabulary line from generated `controlplane/internal/contract/fixtures/events.json` without regenerating. | **0 / 1 / 1** after perturbation. CHECK: `STALE controlplane/internal/contract/fixtures/events.json: stale generated output (rerun contractgen)`. GATE: `contract_test.go:695: generated artifacts are stale:` with the same path. |

For BX1, the exact union suffix read back was `  | "method_not_allowed"\n\n  | "review_after_blank7"\n\nexport const API_ERROR_HTTP` (escaped newlines shown). `docSection` uses the first `\n\n` as the end, so the line-by-line loop never sees the empty line or the added member. Checking malformed lines inside the slice does not make the slice exhaustive.

For BX2, the actual TS spelling contains one backslash before the uppercase `U`. The parser applies `strconv.Unquote` and compares `forbidden` to the signed oracle; TypeScript compiles the spelling as `U00000066orbidden`. The escaped TS lines replaced both signed occurrences. In each BX scratch root, the supplementary command was `tsc --noEmit --strict --target ES2022 --module ESNext <scratch>/console/src/lib/contract.ts`. The BX2 runtime witness used `node --input-type=module -e` with `await import(process.argv[1])`, the generated file URL, and `Object.hasOwn` for `forbidden` and `U00000066orbidden`, then read the latter status. This second false green is independent of BX1's section boundary and requires no type errors or casts in the generated module.

## Direct programming and overfit/slop review

I consulted the installed `remove-ai-slops` and `programming` skills, the Go and TypeScript guidance, and the shared test authoring and junk-class tables. I reconstructed the pre-task-47 test from the executor session's retained read results (JSONL records 26, 30, 32, 34; matched the prior review SHA-256 `4104adc8c69bc95d93a815371bbaa469864682dc41da54dbe49abca82762e527`) and inspected the complete unified diff. The sole hunk replaces the two regex collectors with three test-local functions. The signed oracle, set/map assertions, Go wire checks, and test declarations are unchanged. I inspected the generator's TypeScript emitters and generated-file check/normalization as the real production boundaries. The change adds no production parsing, normalization, extraction, dependencies, flags, exports, or mock seams. Existing checkout EOL normalization has a concrete cross-platform purpose.

| Declaration or scope | Mark | Finding |
| --- | --- | --- |
| `TestContractFrozen` (changed TS assertions via parser helpers) | F | This is an independent cross-language contract test, with signed PRD/M0 input rather than an expected value copied out of the generator. M1-M3 prove useful checks; BX1 and BX2 prove the changed parser overfits the current renderer's layout and quoting. The HTTP map's final unsigned-key loop is redundant given exact count and signed-key coverage over a correctly parsed map; existing duplication, not a separate blocker. |
| `TestContractFrozen` (unchanged checks) | R with notes | M4 exercises the actual wire boundary, and M5 catches signed event drift after consistent regeneration. Reflection and existing source-presence/prose checks in portions of the broader gate have weaker precision than the real wire and signed vocabulary checks. The repeated `GeneratedFiles` determinism check overlaps the dedicated byte stability declaration. None was introduced by task 47. |
| `TestGeneratedCheckDetectsStaleArtifacts` | R | The deletion is a stimulus to the real freshness check. It is not a deletion-only test, a requested-removal certificate, or a self-comparison. The independent stale CLI probe reproduced its contract. |
| `TestGeneratedWriteIsByteStable` and `TestGeneratedCheckIgnoresCheckoutLineEndings` | R | Distinct observable output guarantees: independent writes agree and semantically identical checkout line endings are accepted. Neither is new or changed. |

No new low-value/near-duplicate declarations, invented postconditions, implementation call-count mirrors, mocks, skipped tests, or test-only product seam. `tsUnionMembers` has only one caller and takes a generic header when task 47 checks one union; the test was already large and grows from 845 to 879 nonblank, non-comment lines. These are maintenance notes. The two demonstrated false greens are the acceptance blockers; no architectural refactor is part of this gate review.

Code review coverage: `.omo/evidence/task-1-repair-gate-review.md:65-77` explicitly documents the same skills and junk/overfit review for the prior implementation. `task-47-harness.txt` supplies a QA matrix, scope hashes, and an explanation of the parser; it does not explicitly cover both skill perspectives and the junk-test criteria. There was no standalone task-47 code review report or notepad path in the task inputs, wave evidence directory, or executor task record. The direct review above covers the current implementation. This is an evidence gap, not a task-card blocker. Neither the full repository suite nor the console application build was needed or rerun; the TypeScript checks above cover only the two scratch artifacts. The retained command receipts cover the scoped runs; scratch payloads were not retained because owned cleanup is an explicit criterion.

## Checked artifact paths, provenance, and cleanup

- Main checkout `.omo/plans/omo-orchestration-platform-v1.md:775-778` (task 47), `:198-205` (read only to confirm quarantine and the inherited independent contract); `.omo/ulw-execute/ledger.jsonl` (task 47 checkpoint and pending executor claim).
- Wave `.omo/evidence/omo-orchestration-platform-v1/task-47-harness.txt`, `.omo/evidence/task-1-repair-gate-review.md`, `.omo/prd/omo-orchestration-platform-prd.md:639-682`, `.omo/plans/m0-signoff.md:176-179`; `controlplane/internal/contract/{contract.go,generate.go,contract_test.go,cmd/contractgen/main.go,fixtures/envelope.json,fixtures/errors.json,fixtures/events.json}`, `controlplane/go.mod`, `console/src/lib/contract.ts`.
- Executor task record `$HOME/.omo/agent/projects/omo-k8s-orchestrator-8c192fb44513/senpi-task/tasks/st_01a24725.json` and its retained read archive `children/st_01a24725/sessions/st_01a24725/2026-12-05T16-59-24-057Z_01a24725-6a19-76fc-8371-b4a1a29a831d.jsonl` under the same `senpi-task` directory.

The wave HEAD remained `1f744b07b143e9218ed9418faa36c4e4f001e484`; `git diff --name-status HEAD` was empty, and `git ls-tree ... HEAD` did not contain the nine quarantined paths. `git status --porcelain=v1 --untracked-files=all` plus raw SHA-256 of all 18 pre-existing dirty paths matched after the probes, before this report was written (`POST_HASH_AND_DIRTY_SCOPE_MATCH True 18 18`). Independently computed hashes for all eight product/generated files matched both executor and prior gate evidence:

| Product artifact | SHA-256 |
| --- | --- |
| `controlplane/go.mod` | `0677fb5a675c77bdb34eb587c99e6f0902b7fe4ccbe6466aeaaf1c37fadc34cc` |
| `controlplane/internal/contract/contract.go` | `ed775df7d60ae8249fb849c10602d4d7fa4de19c96007f356ed2e9126d77f19f` |
| `controlplane/internal/contract/generate.go` | `b643f1f032e3a3f3b64b3eef12d4e9c7c23ac512958ff99928ee3f21d5eb06dd` |
| `controlplane/internal/contract/cmd/contractgen/main.go` | `bd009d908be791f14e6ebeb9aab58967bcd3b2b0ff3ee7eb785c28b4fe27beee` |
| `controlplane/internal/contract/fixtures/envelope.json` | `8af33f953d97aac8637be9ec8a9a6f38a749325a0d8b4e167eb3bf7fd017baee` |
| `controlplane/internal/contract/fixtures/errors.json` | `13d7d77e140eb7e15643da7e2f0c05bb83ddc5ce768d963057c869db2c87a0a5` |
| `controlplane/internal/contract/fixtures/events.json` | `8339b4a35ba79434ffebf3f39ed554b6f18bde2b8a83bf0d172bf4db76d26d8f` |
| `console/src/lib/contract.ts` | `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |

Current `contract_test.go` SHA-256 is `15db52e9712e093dd7f0371e84794b5cd819c4c01e5ef4e24509306dbf8ed4ea`, matching the executor receipt. M0 signoff SHA-256 `900ae9900da3efc4ef927785bf1521a0a94685a7a27da64356ad3f9055fec23f` matches the prior review. The executor scratch root `C:/tmp/qa-task47-contract-harness` was absent both before and after. The owned reviewer root `C:/tmp/qa-task47-gate-st01a24748-2q7c69_4` was removed and confirmed absent. The first runner detached after the named mutation receipts were visible, so I captured the two remaining bypasses and stale receipt using the same owned path after its initial removal, then confirmed final removal and repeated the source-scope hash comparison. No commit, delegation, production edit, or integration write; this report is the only persistent write by the reviewer.
