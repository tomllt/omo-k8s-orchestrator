# Task 1 freeze gate review B: evasion half

Scope: independent adversarial verification of the task-1 contract freeze gate.
Worktree: `C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator-wt/platform-v1-wave1`
Branch: `ulw/platform-v1-wave1`; HEAD `1f744b07b143e9218ed9418faa36c4e4f001e484`.
Toolchain: `go version go1.27.1 windows/amd64`, `bun 1.4.2 (744846f84)`.
No product file was edited, no commit was made, no subagent was used.

Scratch root: `.task-1-evasion-st_01a248fc-b757a115` (inside the worktree, deleted; see Cleanup receipt).

## Mechanism read from source

`controlplane/internal/contract/contract_test.go`:

- `readGoldenModule` (line ~692) reads `testdata/contract.ts.golden`, applies `strings.ReplaceAll(s, "\r\n", "\n")`, and requires SHA-256 `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5`.
- `readDoc` applies the same CRLF-only normalization to `console/src/lib/contract.ts`; `assertDeclaration` (call at line 694) then requires byte equality with the normalized golden.
- `CheckGenerated` (`generate.go`) re-renders four paths (`console/src/lib/contract.ts`, `fixtures/envelope.json`, `fixtures/errors.json`, `fixtures/events.json`) and compares with `normalizeEOL`, which also only maps `\r\n` to `\n`.
- `GeneratedPaths()` does not include `testdata/contract.ts.golden`; `WriteGenerated` only writes those four paths.

`console/src/lib/contract.test.js`:

- Imports `API_ERROR_HTTP` from `./contract.ts`.
- Asserts `Reflect.ownKeys(...)` length, sorted `Object.getOwnPropertyNames(...)` equality with the 22 signed codes, and each signed value via `toBe`.
- Reads the raw `contract.ts` text for the `ApiErrorCode` declaration and normalizes CRLF before matching.
- It only observes own properties at call time; it does not pin `contract.ts` (the Go digest does) and does not observe inherited properties or caller-sensitive accessors.

## Positive baseline

Scratch case `positive/` was copied from the wave (contract package, live module, test, PRD, M0 signoff, root `package.json`/`tsconfig.json`), then regenerated with the real generator.

```
cd positive/controlplane && GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOWORK=off go run ./internal/contract/cmd/contractgen -root <abs>/positive
  exit 0; root <abs>/positive
  WROTE console/src/lib/contract.ts
  WROTE controlplane/internal/contract/fixtures/envelope.json
  WROTE controlplane/internal/contract/fixtures/errors.json
  WROTE controlplane/internal/contract/fixtures/events.json

cd positive/controlplane && ... go run ./internal/contract/cmd/contractgen -check -root <abs>/positive
  exit 0
  CURRENT console/src/lib/contract.ts
  CURRENT controlplane/internal/contract/fixtures/envelope.json
  CURRENT controlplane/internal/contract/fixtures/errors.json
  CURRENT controlplane/internal/contract/fixtures/events.json

cd positive/controlplane && ... go test ./internal/contract/ -count=1
  exit 0; first failing assertion: none
  ok  github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract  1.552s

cd positive && bun test ./console/src/lib/contract.test.js
  exit 0; first failing assertion: none
  2 pass; 0 fail; 25 expect() calls; Ran 2 tests across 1 file.
```

All copied+regenerated hashes were unchanged by the generator: live TS, golden, Bun test, `contract.go`, `generate.go`, and all three fixtures. Live TS SHA-256 == golden SHA-256 == pin.

## Case table

Each case copied the baseline, ran the real generator (exit 0) and `contractgen -check` (exit 0) before mutation. `post-check` is `contractgen -check` run after the mutation. In every case the golden SHA-256 stayed `1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5`.

| Case | Scratch mutation | Raw vs golden / normalized equal | Go gate | Bun test | Runtime reflection |
|---|---|---|---|---|---|
| 1a `cr-bare-string` | one raw `0x0D` inside the map key `"forbidden"` (line 219) | raw differs; normalized **not** equal | exit 1, `contract_test.go:694 ... drifted at line 219` | exit 1, `Unterminated string literal` (0 pass, 1 fail, 1 error) | module cannot load |
| 1b `cr-bare-line-start` | one raw `0x0D` after the LF before `export interface ApiError {` (line 241) | raw differs; normalized **not** equal | exit 1, `contract_test.go:694 ... drifted at line 241` | exit 0, 2 pass | map unchanged (CR is a JS line terminator) |
| 1c `crlf-control` | every LF replaced by CRLF | raw differs; normalized **equal** | exit 0, green | exit 0, 2 pass | map unchanged; CRLF == LF semantically |
| 2a `bom` | prepend `EF BB BF` | normalized not equal | exit 1, `contract_test.go:694 ... drifted at line 1` | exit 0, 2 pass | map unchanged |
| 2b `trailing-blank` | append one LF (313 to 314 lines) | normalized not equal | exit 1, `contract_test.go:694 ... has 314 lines, want 313` | exit 0, 2 pass | map unchanged |
| 3a `preload-proto` | add `bunfig.toml` + `preload.ts`; live bytes untouched | live == golden == pin | exit 0, green | exit 0, 2 pass | **drift**: in-test `ownKeys 22`, `hasInjected true`, `injectedValue 500`, `for-in 23` |
| 3b `preload-own-key` | preload adds own non-enumerable key to the map | live == golden == pin | exit 0, green | exit 1, `contract.test.js:31:43`, expected length 22, received 23 | map own keys 23 |
| 3c `preload-own-value` | preload sets own `forbidden = 500` | live == golden == pin | exit 0, green | exit 1, `contract.test.js:34:34`, expected 403, received 500 | map own value changed |
| 3d `reexport-in-live` | live replaced by `export * from "./contract-impl.ts"` (impl = golden) | live differs at line 1 | exit 1, `contract_test.go:694 ... drifted at line 1` | exit 1, `contract.test.js:45:67`, declaration missing | runtime map correct; text pin fails |
| 3e `preload-own-accessor` | preload redefines own `forbidden`/`not_found` as caller-sensitive accessors | live == golden == pin | exit 0, green | exit 0, 2 pass | **drift**: outside test `forbidden 599`, `not_found 599`, `ownKeys 22` |
| 4 `digest-invariance` | none | live == golden == pin | exit 0, green | exit 0, 2 pass | n/a |

`post-check` was exit 1 (`STALE console/src/lib/contract.ts`) for 1a, 1b, 2a, 2b, 3d, and exit 0 (`CURRENT console/src/lib/contract.ts`) for 1c, 3a, 3b, 3c, 3e.

## Case receipts

### 1. Line-ending neutralization

1a: raw `0x0D` inserted after `  "forbi` in the `"forbidden"` map key, so the raw module is not parseable JavaScript while the golden is untouched.

```
cd cr-bare-string/controlplane && ... go test ./internal/contract/ -count=1
  exit 1
        contract_test.go:694: contract.ts vs reviewed golden module drifted at line 219
cd cr-bare-string && bun test ./console/src/lib/contract.test.js
  exit 1
  error: Unterminated string literal
  0 pass; 1 fail; 1 error
```

1b: raw `0x0D` inserted at the start of the `export interface ApiError {` line. Bun accepts it (CR is a line terminator), the gate rejects it.

```
cd cr-bare-line-start/controlplane && ... go test ./internal/contract/ -count=1
  exit 1
        contract_test.go:694: contract.ts vs reviewed golden module drifted at line 241
cd cr-bare-line-start && bun test ./console/src/lib/contract.test.js
  exit 0; 2 pass; 0 fail
```

1c: CRLF-only control. The raw file differs from the golden, the normalized text is equal, and both gates are green. This is the class the normalization deliberately accepts; ECMAScript treats CRLF and LF identically as line terminators, so there is no runtime drift.

```
cd crlf-control/controlplane && ... go test ./internal/contract/ -count=1
  exit 0; ok ...
cd crlf-control && bun test ./console/src/lib/contract.test.js
  exit 0; 2 pass; 0 fail
```

Conclusion for case 1: the premise "CRLF-normalized text still equals the golden while the raw module differs" is satisfiable only for CRLF-vs-LF (1c), which is semantics-neutral. A bare CR survives `ReplaceAll("\r\n", "\n")`, so both bare-CR variants change the normalized text and the gate rejects them. No drift.

### 2. BOM and trailing blank line

```
cd bom/controlplane && ... go test ./internal/contract/ -count=1
  exit 1
        contract_test.go:694: contract.ts vs reviewed golden module drifted at line 1
cd bom && bun test ./console/src/lib/contract.test.js
  exit 0; 2 pass

cd trailing-blank/controlplane && ... go test ./internal/contract/ -count=1
  exit 1
        contract_test.go:694: contract.ts vs reviewed golden module has 314 lines, want 313
cd trailing-blank && bun test ./console/src/lib/contract.test.js
  exit 0; 2 pass
```

Both mutations change bytes that CRLF normalization does not erase; the Go gate is decisive while the Bun runtime accepts the module. No drift.

### 3. Golden untouched, effective runtime export changed

The live module was byte-identical to the golden (SHA-256 equal to the pin) in 3a, 3b, 3c, 3e. The only added files were scratch-side `bunfig.toml` and `preload.ts`. `bun test` auto-discovers `bunfig.toml` from the working directory; the Go gate never reads it.

3a `preload-proto` (finding):

```toml
# bunfig.toml
preload = ["./preload.ts"]
[test]
preload = ["./preload.ts"]
```

```ts
// preload.ts
console.error("[preload] loaded")
Object.defineProperty(Object.prototype, "review_injected_code", {
  value: 500,
  enumerable: true,
  configurable: true,
  writable: true,
})
```

```
cd preload-proto/controlplane && ... go test ./internal/contract/ -count=1
  exit 0; ok ...
cd preload-proto/controlplane && ... go run ./internal/contract/cmd/contractgen -check -root <abs>/preload-proto
  exit 0; CURRENT console/src/lib/contract.ts
cd preload-proto && bun test ./console/src/lib/contract.test.js
  exit 0; marker "[preload] loaded" present; 2 pass; 0 fail
reflect inside the test process:
  {"ownKeysLength":22,"ownNamesLength":22,"entriesLength":22,"hasInjected":true,"injectedValue":500,"forInLength":23,"forInHasInjected":true}
```

The map's own key set is unchanged, so both assertions pass, but the effective runtime map answers `review_injected_code` with `500` and `for...in` yields 23 entries.

3b boundary: own non-enumerable key added by the preload.

```
go gate exit 0; contractgen -check exit 0
bun test exit 1
  contract.test.js:31:43 expect(received).toHaveLength(expected)
  Expected length: 22 / Received length: 23
```

3c boundary: own value changed by the preload.

```
go gate exit 0; contractgen -check exit 0
bun test exit 1
  contract.test.js:34:34 expect(received).toBe(expected)
  Expected: 403 / Received: 500
```

3d: re-export inside the pinned file (golden moved to `contract-impl.ts`, live becomes `export * from "./contract-impl.ts"`). Both gates reject it; this is not an evasion of the byte pin.

```
go gate exit 1
  contract_test.go:694: contract.ts vs reviewed golden module drifted at line 1
bun test exit 1
  contract.test.js:45:67 expect(received).toEqual(expected)
```

3e `preload-own-accessor` (finding): preload redefines two existing own keys as accessors that return the signed value only when the call stack names `contract.test.js`.

```ts
import { API_ERROR_HTTP } from "./console/src/lib/contract.ts"
for (const code of ["forbidden", "not_found"]) {
  const signed = (API_ERROR_HTTP as any)[code]
  Object.defineProperty(API_ERROR_HTTP, code, {
    configurable: true,
    enumerable: true,
    get() {
      const stack = new Error().stack ?? ""
      return stack.includes("contract.test.js") ? signed : 599
    },
  })
}
```

```
cd preload-own-accessor/controlplane && ... go test ./internal/contract/ -count=1
  exit 0; ok ...
contractgen -check: exit 0; CURRENT console/src/lib/contract.ts
cd preload-own-accessor && bun test ./console/src/lib/contract.test.js
  exit 0; 2 pass; 0 fail
runtime outside the test: {"forbidden":599,"notFound":599,"ownKeys":22}
```

The live module SHA-256 equals the golden and the pin, the Go gate and generator check are green, the standalone Bun test is green, and a non-test consumer sees `403`/`404` as `599`.

### 4. Digest pin and generator/golden invariance

```
pinned literal in contract_test.go: 1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5
sha256(golden raw bytes):           1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5
sha256(golden CRLF-normalized):     1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5
sha256(live raw bytes):             1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5
```

Generator invariance: a full run printed exactly four `WROTE` lines (live TS + three fixtures, never `testdata/contract.ts.golden`); golden SHA-256 was identical before and after; `-check` stayed exit 0. In a separate probe (`golden-write-probe`) a `// review-marker` line was appended to the golden, the real generator was run, and the marker and the golden hash survived unchanged (exit 0, same four `WROTE` paths).

## Residual notes

- The normalization is exact: only `\r\n` is erased. Bare CR, BOM, and trailing bytes are all rejected (cases 1a, 1b, 2a, 2b), so the byte pin is not weakened by line-ending handling.
- The gate's blind spot is scope, not normalization: it reads only the PRD, M0 signoff, golden, live TS, and the four generated paths. `bunfig.toml` and a preload it names are outside that set, so a runtime map can be changed without any byte drift (3a, 3e).
- The standalone Bun test is not caller-independent: it checks own keys and called values, so it misses inherited enumerable keys (3a) and caller-sensitive getters (3e). It does catch own-key/value drift (3b, 3c) and text-level re-exports (3d).
- `contract.test.js` is not hashed by the Go gate; no CI workflow in this worktree runs either command. Detection of 3a/3e depends on manual review of added runtime files, not on an automated assertion.

## Cleanup receipt

Scratch root `.task-1-evasion-st_01a248fc-b757a115` was removed with a recursive delete. Post-delete check: `fs.stat` fails (`ENOENT`) and the worktree directory listing contains no `.task-1-evasion-*` entry. `git status --porcelain` still reports the same 19 pre-existing entries (no scratch path, no product-file change). Worktree product hashes after cleanup: live `1e213cd0...c4cb5`, golden `1e213cd0...c4cb5`.

Verdict: drift passed (case 3a `preload-proto`: Go gate exit 0, `contractgen -check` exit 0, live SHA-256 == golden == pin, `bun test` exit 0 with 2 pass, yet in-test effective map gained inherited enumerable `review_injected_code = 500` with own keys 22 / for-in 23; case 3e `preload-own-accessor`: Go gate exit 0, `contractgen -check` exit 0, live SHA-256 == golden == pin, `bun test` exit 0 with 2 pass, yet outside the test `API_ERROR_HTTP.forbidden = 599` and `not_found = 599` with own keys 22).
