# Task 1 recovery - independent gate review 2

recommendation: REJECT
AdversarialVerify: false-positive
failure_class: harness
confidence: high

Reviewer: `st_01a248c2`. Wave worktree:
`C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`,
branch `ulw/platform-v1-wave1`, HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484`.

## Verdict

The repair closes the two previously demonstrated bypasses: a comment decoy with an
unsigned boundary code and an `Object.assign` tail both exit 1 at the signed
declaration assertion after the golden is refreshed from the mutated module. The
signed oracle itself is independent: it is built from PRD 11.6 and the M0
supplement table only (`contract_test.go:178,225`), and the whole-module golden
equality is only the secondary guard at `contract_test.go:932`.

The gate is still bypassable. Two evasions of my own produced a fully green gate
(`TestContractFrozen` exit 0, full package exit 0, `go vet` exit 0) while the
imported live module exposed a 23rd unsigned HTTP key at runtime:

1. an identifier written with a Unicode escape, `API_ERR\u004fR_HTTP`, so the
   token scanner never sees an `API_ERROR_HTTP` identifier token while JavaScript
   resolves it to the same binding;
2. a direct `eval('Object.assign(API_ERROR_HTTP, { ... })')` tail, whose reference
   is inside a string literal the scanner skips, while direct eval in an ES module
   can still read the module binding.

Both mutations are hidden by the same golden refresh the prior verifier used, so
the finding is a false-positive in the gate's own threat model, not a new
requirement.

## Commands and receipts

Every Go command below ran from a `controlplane/` directory (the active wave's, or
a case's own copy). `WRITE` is `go run ./internal/contract/cmd/contractgen`,
`CHECK` is the same with `-check`, `GATE` is
`go test ./internal/contract/ -run TestContractFrozen -count=1`.
Each case was a fresh copy of `controlplane/`, `console/`, `.omo/prd/` and
`.omo/plans/m0-signoff.md`; the base copy was regenerated first (WRITE 0,
CHECK 0, GATE 0, live and golden both
`1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5`).
`REFRESH_GOLDEN` is a byte copy of the regenerated `console/src/lib/contract.ts`
over the case's `testdata/contract.ts.golden`.

### Active worktree positives (before and after the cases)

| Command | Exit | Result |
| --- | --- | --- |
| `go test ./internal/contract/ -run TestContractFrozen -count=1` | 0 | `ok ... 0.117s` (after: 0.138s) |
| `go test ./internal/contract/ -count=1` | 0 | `ok ... 0.314s` |
| `go run ./internal/contract/cmd/contractgen -check` | 0 | four `CURRENT` lines |
| `go vet ./internal/contract/` | 0 | no diagnostics |

### Case matrix

| Case | Mutation | WRITE / REFRESH / CHECK / GATE | First failing line |
| --- | --- | --- | --- |
| Bypass A | Generator emits a `/* ... */` block holding the canonical union and map, then live `ApiErrorCode` / `API_ERROR_HTTP` with `review_boundary_code7` (HTTP 418) first. Live/golden `1b34dcbc7f3eb0b270c3eb79cd486d670e0160a1f3c76a31ccb839733ffe9369`. | 0 / 0 / 0 / **1** | `contract_test.go:925: contract.ts live ApiErrorCode declaration vs signed union drifted at line 2`; got `  | "review_boundary_code7"`, want `  | "project_not_allowed"` |
| Bypass B | `Object.assign(API_ERROR_HTTP, { "review_tail_code7": 418 })` appended after the module. Live/golden `3e59754b74f90aa99215dadb91c08524687752abc510b8e69627e830b8e821cd`. | 0 / 0 / 0 / **1** | `contract_test.go:924: contract.ts API_ERROR_HTTP has 2 live references outside comments and strings; the signed map must be declared exactly once` |
| Union digit | `review_unsigned_code7` added as the first union member. | 0 / 0 / 0 / **1** | `contract_test.go:925 ... drifted at line 2`; got `  | "review_unsigned_code7"`, want `  | "project_not_allowed"` |
| Map only | `"review_unsigned_code7": 418,` added as the first map entry, no union member. | 0 / 0 / 0 / **1** | `contract_test.go:926: contract.ts live API_ERROR_HTTP declaration vs signed map drifted at line 2`; got `  "review_unsigned_code7": 418,`, want `  "project_not_allowed": 403,` |
| Escape spelling | `forbidden` emitted as `"\U00000066orbidden"` in both declarations, status 403. | 0 / 0 / 0 / **1** | `contract_test.go:925 ... drifted at line 4`; got `  | "\U00000066orbidden"`, want `  | "forbidden"` |
| Omitted attemptId | `TaskEvent.AttemptID` tag changed to `json:"attemptId,omitempty"`. | 0 / 0 / 0 / **1** | `contract_test.go:618: wire envelope omits required field "attemptId"; got keys [at cursor payload taskId type v]` |
| Removed step_finished | `EventStepFinished,` removed from Go `EventTypes` only. | 0 / 0 / 0 / **1** | `contract_test.go:584: Go event vocabulary mismatch` (got lacks `step_finished`) |
| Evasion 1 | Generator appends `Object.assign(API_ERR\u004fR_HTTP, { "review_escape_key7": 418 })`. Live/golden `b23b043d81adf802c19cebbdea3d305dacb3b5fa391e12413718d37f22ff2563`. | 0 / 0 / 0 / **0** | none - gate green |
| Evasion 2 | Generator appends `eval('Object.assign(API_ERROR_HTTP, { "review_eval_key7": 418 })')`. Live/golden `6e233c361c4654ba8c787ca2d5a9b24a86fd485605c2530ace60405abd782cae`. | 0 / 0 / 0 / **0** | none - gate green |

Runtime readback for the two evasions, from the case's `controlplane/` with
`node --input-type=module -e 'const m=await import(process.argv[1]); ...'` on the
absolute `file:///` URL of the mutated live module:

```text
evasion-unicode  {"key":"review_escape_key7","own":true,"status":418,"count":23}
evasion-eval     {"key":"review_eval_key7","own":true,"status":418,"count":23}
```

The full package also passed in both evasion cases:
`go test ./internal/contract/ -count=1` exit 0, `go vet ./internal/contract/`
exit 0. Nothing else in the test package inspects the live module's effective
export.

Bypass A runtime readback for completeness (it fails the gate, but the mutated
module is real): `{"key":"review_boundary_code7","own":true,"status":418,"count":23}`.

## Mechanism of the evasion

`scanTypeScript` (`contract_test.go:257`) tokenizes identifiers with
`isTSIdentPart`, so a backslash is punctuation and `API_ERR\u004fR_HTTP` becomes
`API_ERR`, `\`, `u004fR_HTTP`. `liveErrorDeclarations`
(`contract_test.go:317`) counts `API_ERROR_HTTP` identifier tokens at
`contract_test.go:428,434`; the escape produces none, so `refs == 1` from the
single declaration and the tail is invisible. JavaScript resolves the escape in
an identifier, so the call targets the real map.

`eval('...')` is skipped as a string literal by the same scanner, and a direct
eval in an ES module can still read the enclosing module binding (verified with a
standalone probe before the case: `{"own":true,"count":2}`). Both evasions are
invisible to the token scan and to the signed declaration comparison, which
compares only the union and map text.

This is the same threat shape the prior verifier used: mutate the generator,
regenerate, copy the result over the golden. The scanner catches the listed
obvious shapes (duplicate declaration, second reference, extra member, extra map
key, alternate string spelling, comment decoy) but not identifier-level aliasing
or dynamic access to the binding.

## Scope, scratch, and limits

- Active worktree product files unchanged, before and after:
  `contract_test.go` `4ddb434e...`, `testdata/contract.ts.golden` `1e213cd0...`,
  `contract.go` `ed775df7...`, `generate.go` `b643f1f0...`,
  `console/src/lib/contract.ts` `1e213cd0...`.
  `git diff --name-status HEAD` empty before and after; branch and HEAD unchanged;
  the untracked set is the same pre-existing `console/`, `controlplane/` and
  evidence files. No product edit, commit, push, or delegation.
- One scratch root: `C:\Users\ADMINI~1\AppData\Local\Temp\qa-task1-gate-review2-st_01a248c2-5MN3yE`
  (POSIX `/tmp/qa-task1-gate-review2-st_01a248c2-5MN3yE`). It was removed after the
  cases and confirmed absent (`SCRATCH_EXISTS_AFTER=False`, no matching directory
  under `/tmp`).
- Not run: a TypeScript typecheck of the evasion modules. No local `typescript`
  package is installed in this worktree and the only global compiler is the
  unpinned TS 7.0.2; the runtime `node` import is the decisive readback that the
  extra key reaches `API_ERROR_HTTP`. This does not affect the verdict: the gate
  is green and the runtime map has 23 keys.
- Signed-document inputs were read only, not modified:
  PRD `207b6bbd...`, main plan `56852229...`, M0 signoff `900ae990...`.

## Checked artifacts

Main plan `.omo/plans/omo-orchestration-platform-v1.md:198-205`; executor receipt
`.omo/evidence/omo-orchestration-platform-v1/task-1-recovery.txt`; prior review
`.omo/evidence/omo-orchestration-platform-v1/task-1-recovery-gate-review.md`;
`controlplane/internal/contract/{contract_test.go,testdata/contract.ts.golden,contract.go,generate.go}`;
`console/src/lib/contract.ts`; PRD `### 11.6 错误码`; M0 `| 补充代码 |` table.

This report is the only persistent reviewer write.
