# Task 1 - independent gate review after the harness repair

recommendation: REJECT  
AdversarialVerify: false-positive  
failure_class: harness  
confidence: high. The positive results, requested mutations, and remaining false green were reproduced with direct process exit codes. The active product artifacts were independently matched byte for byte to the first review's source snapshots.

Reviewer child: `st_01a24722`. Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`, branch `ulw/platform-v1-wave1`, HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484`. The toolkit status call returned `ULW_LOOP_PLAN_MISSING`; this is the fallback report for the task 1 repair checkpoint. The first gate report is preserved separately.

originalIntent: Freeze the signed PRD/M0 Go and TypeScript contract before downstream code consumes it. Task 1 requires the exact event and state inventories, the envelope field classes, the exact signed error union and the signed 401/422 samples, and a marked `progress_note` distinguishable from a plain summary. The gate must verify both outputs against the signed documents and fail when an event is removed. Source: `.omo/plans/omo-orchestration-platform-v1.md:198-205` and the original executor brief in `st_01a246e5.json`.

desiredOutcome: Downstream code gets fresh, matching contract definitions, while the freeze gate independently detects drift even if the changed outputs have been regenerated.

userOutcomeReview: The four generated artifacts and all four handwritten product files are byte-identical to the first review's copies, so its independent product conclusion still applies. Both worktree checks pass. The original unsigned TS probe, omitted Go `attemptId`, and removed `step_finished` now all fail for the right reason. However, the repair still accepts an unsigned TS code when the string contains a digit. The artifact is signed and fresh today; the repaired test cannot establish the exact TS error set required by task 1.

## blockers

| violatedCriterion | Observation | evidencePointer |
| --- | --- | --- |
| `T1-ERROR-EXACT` - task 1 requires the TypeScript error set to equal the full signed PRD/M0 union and the gate to verify both outputs; unsigned additions are prohibited (plan lines 199 and 203). | Add `unsanctioned_gate_probe2` to both emitted `ApiErrorCode` and `API_ERROR_HTTP`. Regeneration, freshness, and `TestContractFrozen` all exit **0** even though TypeScript has the 23rd code and Go and the JSON fixtures still have the signed set. | **BX command receipt** below; `controlplane/internal/contract/contract_test.go:182-213,756-775`. Both parsers only collect `[a-z_]+` matches and do not reject unparsed members or entries. |

## Independent command receipt

Exact Go commands run from each indicated tree's `controlplane/`:

```text
GATE  go test ./internal/contract/ -run TestContractFrozen -count=1
WRITE go run ./internal/contract/cmd/contractgen
CHECK go run ./internal/contract/cmd/contractgen -check
```

On the active worktree, `GATE` exited **0** (`ok`, 0.119s). `CHECK` exited **0** and printed `CURRENT` for `console/src/lib/contract.ts` and `controlplane/internal/contract/fixtures/{envelope,errors,events}.json`.

All mutations were performed under the declared, initially absent `C:/tmp/qa-task1-gate-st01a24722`, with a fresh independent copy of `controlplane/`, `console/`, `.omo/plans/`, and `.omo/prd/` per case. The commands below ran as direct subprocesses; merged output was captured separately from `returncode`, with no shell pipeline.

| Copy | Exact mutation and command sequence | True exits and first assertion |
| --- | --- | --- |
| `B1-unsigned-ts-error` | In the two header writes in `generate.go:195,200`, insert `  \| "unsanctioned_gate_probe"` directly after `export type ApiErrorCode =` and `  "unsanctioned_gate_probe": 418,` directly after the `API_ERROR_HTTP` object opener. `WRITE`, `CHECK`, `GATE`. Read back both emitted lines; all three JSON fixtures remained byte-identical to active. | **0 / 0 / 1**. First: `contract_test.go:757: contract.ts ApiErrorCode vs signed union mismatch`; `got` includes `unsanctioned_gate_probe`. |
| `B2-omitted-attemptId` | In `contract.go:318`, replace the one `json:"attemptId"` tag with `json:"attemptId,omitempty"`. `GATE`. | **1**. First: `contract_test.go:377: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]`. This is observed on marshaled JSON, before the reflection check. |
| `B4-removed-step_finished` | In `contract.go:234`, delete only `EventStepFinished,` from `EventTypes`; leave its constant declaration alone. `GATE`, `WRITE`, `CHECK`, `GATE`. Read back the regenerated TS and events fixture; `"step_finished"` is absent in both. | **1 / 0 / 0 / 1**. First before and after regeneration: `contract_test.go:343: Go event vocabulary mismatch`; `got` jumps from `step_failed` to `step_started`. |
| `BX-unsigned-digit-ts-error` | Same two header writes and exact command order as B1, substituting `unsanctioned_gate_probe2` in both injected lines. Read back `\| "unsanctioned_gate_probe2"` and `"unsanctioned_gate_probe2": 418,`; all three JSON fixtures remained byte-identical to active. | **0 / 0 / 0**. `CHECK` reported four `CURRENT`; `GATE` printed `ok` (1.373s). There was no assertion failure. **False green.** |

BX changes the supplied code string by one character compared with B1. Both are valid quoted literals/keys in the same renderer positions. The test compares the 22 *recognized* strings and HTTP entries to the signed 22, so its size and explicit unsigned-entry checks never see the extra literal in BX. An exact check needs to account for all emitted members and entries, including inputs outside its current token pattern.

## Worktree scope and provenance

`git rev-parse HEAD`, `git diff --name-status HEAD`, `git status --porcelain=v1 --untracked-files=all`, and `sha256sum` on all nine task paths were run before/after the scratch reproduction. HEAD stayed at the baseline, no tracked diff appeared, the complete untracked path list stayed the same before the report write, and all nine hashes stayed the same during this review. The checkout has seven pre-existing evidence paths in addition to the nine task paths. Git's tracked diff does not establish the scope of a repair to already untracked files.

To verify the actual repair scope, I joined the relevant `read` text chunks from the first independent review's retained session log (raw UTF-8, no EOL normalization) and compared them directly with the worktree files. All eight product files and the M0 signoff were byte-identical; the test differed. The log is `$HOME/.omo/agent/projects/omo-k8s-orchestrator-8c192fb44513/senpi-task/children/st_01a246fe/sessions/st_01a246fe/2026-12-05T16-16-43-371Z_01a246fe-576b-7e09-8a96-184b3096dc7b.jsonl`. Comparison receipts:

| Artifact | Archive log line(s) | Current SHA-256 |
| --- | --- | --- |
| `controlplane/go.mod` | 48 | `0677fb5a675c77bdb34eb587c99e6f0902b7fe4ccbe6466aeaaf1c37fadc34cc` |
| `controlplane/internal/contract/contract.go` | 34, 43 | `ed775df7d60ae8249fb849c10602d4d7fa4de19c96007f356ed2e9126d77f19f` |
| `controlplane/internal/contract/generate.go` | 35 | `b643f1f032e3a3f3b64b3eef12d4e9c7c23ac512958ff99928ee3f21d5eb06dd` |
| `controlplane/internal/contract/cmd/contractgen/main.go` | 36 | `bd009d908be791f14e6ebeb9aab58967bcd3b2b0ff3ee7eb785c28b4fe27beee` |
| `controlplane/internal/contract/fixtures/events.json` | 45 | `8339b4a35ba79434ffebf3f39ed554b6f18bde2b8a83bf0d172bf4db76d26d8f` |
| `controlplane/internal/contract/fixtures/envelope.json` | 46 | `8af33f953d97aac8637be9ec8a9a6f38a749325a0d8b4e167eb3bf7fd017baee` |
| `controlplane/internal/contract/fixtures/errors.json` | 47 | `13d7d77e140eb7e15643da7e2f0c05bb83ddc5ce768d963057c869db2c87a0a5` |
| `console/src/lib/contract.ts` | 44 | `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5` |
| `.omo/plans/m0-signoff.md` | 25 | `900ae9900da3efc4ef927785bf1521a0a94685a7a27da64356ad3f9055fec23f` |

The prior test is reconstructed from archive lines 26, 27 and 31. I inspected the unified diff against the current `controlplane/internal/contract/contract_test.go`: 736 to 941 lines, `+284/-79`, current SHA-256 `4104adc8c69bc95d93a815371bbaa469864682dc41da54dbe49abca82762e527`. No new top-level test was added and none of the three generator tests were removed. The changes are to the gate's helpers and envelope/generated-output subtests. The first review's independent semantic and runtime checks stand for the byte-identical product artifacts.

## Direct programming and overfit/slop pass

Consulted the installed `remove-ai-slops` and `programming` skills, the Go and TypeScript references, and the shared test authoring and junk-class tables. I inspected the actual before/after test diff and relevant unchanged production seams. The prior `.omo/evidence/task-1-gate-review.md` explicitly covers both skills and overfit/slop classes for its baseline. Executor section 10 gives a mutation matrix but does not explicitly review junk classes or the new parser's coverage; no standalone post-repair code review or notepad was supplied. This direct review covers that gap.

| Declaration or scope | Mark | Finding |
| --- | --- | --- |
| `TestContractFrozen`, generated TS error assertions | F | The oracle comes from the signed documents and B1 proves that this is a real cross-language check. BX proves the match-only parser overfits to the spelling of the current fixtures. The newly added unsigned-entry loops duplicate what exact membership/count would already establish over a complete parse. |
| `TestContractFrozen`, Go envelope assertions | R | Real encoding tests required null, actual presence/absence, and a non-null `attemptId`; B2 first fails at the wire boundary. Reflection at `:392-416` is secondary and mirrors representation in part. The populated optional checks only require some nonempty string, not the input value (`:434-448`); that is a precision note, not a failure of the named omission case. The wire checks do not reject unexpected keys on their own. |
| `TestContractFrozen`, remaining signed coverage | R with notes | PRD/M0 fixtures and event-removal behavior are meaningful; B4 stays red even with fresh regenerated outputs. The unchanged command prose pin (`:322`), TS event/helper presence greps (`:802-808`), and some projections from their own source lists remain weak when read alone. The prior product review independently verified the full current values and runtime behavior. |
| `TestGeneratedCheckDetectsStaleArtifacts`, `TestGeneratedWriteIsByteStable`, `TestGeneratedCheckIgnoresCheckoutLineEndings` | R | These exercise actual freshness, separate writes, and checkout line endings. The deletion in the stale test is stimulus for a public negative check; it is not a deletion-only test or a certificate of a requested removal. The double `GeneratedFiles` call inside the gate overlaps the byte stability test. |

No new mock echo, self-comparison, fabricated receipt, skipped test, or test-only production seam. The existing Go error subtest (`:456-507`) and new helper (`:152-180`) parse the same two signed inputs independently inside one file; that duplication and the second integer conversion path add maintenance cost. The test file is 845 nonblank, non-comment lines (previous review reported 676). These are notes, not acceptance blockers. The existing production `TransitionOf` JSON round trip (`contract.go:387-420`) and single-use file read wrapper (`generate.go:308-310`) still carry the first review's extraction/parsing maintenance notes; the repair changes neither. Checkout EOL normalization (`generate.go:288-305`) has a concrete cross-platform purpose. No style, architecture, or integration requirement is added to the gate.

Checked input/evidence paths beyond those above: `.omo/plans/omo-orchestration-platform-v1.md:198-205`, the parent `.omo/ulw-execute/ledger.jsonl:6,9-10`, `.omo/evidence/task-1-gate-review.md`, `.omo/evidence/omo-orchestration-platform-v1/task-1-contract.txt` (especially section 10's repair QA matrix), and the executor and first reviewer task records in `$HOME/.omo/agent/projects/omo-k8s-orchestrator-8c192fb44513/senpi-task/tasks/`. Executor scratch copies and log payloads were not retained; their hashes in section 10 are not independent receipts. B3 (custom marshaler), B5 (map only), B6 (missing signed code), package-wide/shuffle runs, and the TS build/runtime were not repeated in this focused recheck; no claim of fresh coverage for those runs. Worker, Kubernetes, and downstream integrations are outside task 1.

Cleanup: the negative runner removed the entire declared scratch root in `finally` and printed `CLEANUP_ABSENT=True`; the post-run worktree check independently confirmed the same path absent. An initial harness command had a quoting mismatch before any mutation was applied; it also removed its scratch tree, and the corrected execution above produced all recorded results. No delegation, commit, product edit, or generation in the active worktree. This report is the only persistent write by this review.
