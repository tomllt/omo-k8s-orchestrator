import { API_ERROR_HTTP } from "./contract.ts"

// PRD 11.6 followed by the M0 section 6 supplements, in signed order.
const signedHTTP = {
  project_not_allowed: 403,
  project_suspended: 403,
  forbidden: 403,
  idempotency_conflict: 409,
  command_conflict: 409,
  task_terminal: 409,
  task_not_classified: 409,
  project_limit_reached: 422,
  exceeds_template_limit: 422,
  invalid_security_override: 422,
  missing_impact_list: 422,
  artifact_expired: 410,
  rate_limited: 429,
  missing_idempotency_key: 400,
  unauthenticated: 401,
  invalid_initial_owner: 422,
  invalid_base_commit: 422,
  version_conflict: 409,
  state_conflict: 409,
  invalid_request: 422,
  not_found: 404,
  method_not_allowed: 405,
}
const signedCodes = Object.keys(signedHTTP)

test("API_ERROR_HTTP exposes exactly the signed keys and statuses at runtime", () => {
  expect(Reflect.ownKeys(API_ERROR_HTTP)).toHaveLength(signedCodes.length)
  expect(Object.getOwnPropertyNames(API_ERROR_HTTP).sort()).toEqual([...signedCodes].sort())
  for (const [code, status] of Object.entries(signedHTTP)) {
    expect(API_ERROR_HTTP[code]).toBe(status)
  }
})

test("API_ERROR_HTTP is immune to inherited keys and accessor substitution", () => {
  const map = API_ERROR_HTTP
  // The signed set is the only key set; pin its size so the checks below
  // cannot be satisfied by a shrunken signedHTTP table.
  expect(signedCodes).toHaveLength(22)

  // (a) Every signed key is an own data property with the signed number.
  for (const [code, status] of Object.entries(signedHTTP)) {
    const descriptor = Object.getOwnPropertyDescriptor(map, code)
    expect(descriptor).toBeDefined()
    expect(descriptor?.get).toBeUndefined()
    expect(descriptor?.set).toBeUndefined()
    expect(typeof descriptor?.value).toBe("number")
    expect(descriptor?.value).toBe(status)
  }

  // (b) Own names, enumerable own keys and for-in all agree on 22 keys.
  expect(Object.getOwnPropertyNames(map)).toHaveLength(signedCodes.length)
  expect(Object.keys(map)).toHaveLength(signedCodes.length)
  const forInKeys = []
  for (const code in map) forInKeys.push(code)
  expect(forInKeys.sort()).toEqual([...signedCodes].sort())

  // (c) Nothing was spliced into the prototype chain.
  expect(Object.getPrototypeOf(map)).toBe(Object.prototype)

  // (d) Unsigned keys are unreachable; Object.prototype members may only
  // resolve through the pinned prototype, never as own or overridden keys.
  for (const code of ["review_injected_code", "review_injected_status", "injected_code"]) {
    expect(code in map).toBe(false)
  }
  for (const key of ["constructor", "toString", "hasOwnProperty"]) {
    expect(Object.hasOwn(map, key)).toBe(false)
    expect(map[key]).toBe(Object.prototype[key])
  }
})

test("ApiErrorCode renders exactly the signed members", async () => {
  // The type is erased at runtime. Check its generated declaration; the Go
  // gate separately authenticates the whole module before reading its text.
  const raw = await Bun.file(new URL("./contract.ts", import.meta.url)).text()
  const declarations = raw.replaceAll("\r\n", "\n")
    .match(/^export type +ApiErrorCode *=\n[\s\S]*?(?=^export )/gm)
  const expected = ["export type ApiErrorCode =", ...signedCodes.map(code => `  | ${JSON.stringify(code)}`)].join("\n")
  expect(declarations?.map(declaration => declaration.trimEnd())).toEqual([expected])
})
