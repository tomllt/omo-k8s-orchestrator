// Run from any directory: bun .omo/plans/check-m0.mjs
// Supply "-" to check a candidate signoff from stdin without editing the signed file.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import Ajv from "ajv";

const load = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const digest = (text) => createHash("sha256").update(text).digest("hex");
const prd = load("../prd/omo-orchestration-platform-prd.md");
const plan = load("omo-orchestration-platform-v1.md");
const signoff = process.argv[2] === "-" ? readFileSync(0, "utf8") : load("m0-signoff.md");
const schema = JSON.parse(load("../../testdata/contracts/template-v3.schema.json"));
const rows = (text) => text.split(/\r?\n/).filter((line) => line.startsWith("| "))
  .map((line) => line.split("|").slice(1, -1).map((cell) => cell.trim()));

function section(text, start, end) {
  const first = text.indexOf(start);
  const last = text.indexOf(end, first + start.length);
  assert(first >= 0 && last > first, `missing section: ${start}`);
  return text.slice(first, last);
}

function equalInventory(actual, expected, label) {
  assert.equal(actual.length, new Set(actual).size, `duplicate ${label}`);
  assert.deepEqual(actual.toSorted(), expected.toSorted(), label);
}

const sections = signoff.split(/^## /m).slice(1);
assert.equal(sections.length, 7, "seven signed sections required (six v1.0 + v1.1 addendum)");
for (const [i, s] of sections.entries()) {
  assert(s.startsWith(`${i + 1}. `), `section ${i + 1} out of order`);
  assert.match(s, /PRD:\d+-\d+/, `section ${i + 1} has no PRD anchor`);
}
const cited = [...signoff.matchAll(/(PRD|计划):(\d+)-(\d+)/g)];
for (const [, source, first, last] of cited) {
  const lines = (source === "PRD" ? prd : plan).split(/\r?\n/);
  assert(+first > 0 && +last >= +first && +last <= lines.length, `invalid ${source}:${first}-${last}`);
}
// Completion may change the task 41 checkbox, not the signed plan's contents.
const baseline = plan.replace(/^- \[[ xX~]\] /gm, "- [ ] ");
assert(signoff.includes(digest(prd)) && signoff.includes(digest(baseline)), "signed baseline changed");
const v11Section = sections[6];
assert(v11Section.includes(digest(prd)) && v11Section.includes(digest(baseline)),
  "v1.1 section missing current PRD or plan digest");
assert(sections[0].includes("兼任产品负责人、工程负责人") && sections[0].includes("按推荐补齐并签收"),
  "scope or signatory missing");
console.log(`PASS signoff: ${sections.length} sections, ${cited.length} source ranges, 2 baseline digests`);

const methods = /^(GET|POST|PATCH|PUT|DELETE)$/;
const prdRoutes = rows(section(prd, "### 11.2 ", "### 11.3 ")).filter(([m]) => methods.test(m));
const publicRoutes = rows(sections[1]).filter(([m]) => methods.test(m));
const routeKey = ([m, path]) => `${m} ${path}`;
const authRoutes = ["POST `/auth/login`", "POST `/auth/refresh`", "POST `/auth/logout`", "GET `/auth/me`"];
const prdRouteKeys = prdRoutes.map(routeKey);
equalInventory(prdRouteKeys.filter((r) => authRoutes.includes(r)), authRoutes, "PRD auth routes");
const expectedRoutes = prdRouteKeys.filter((r) => !authRoutes.includes(r) && r !== "GET `/tasks/{taskId}/stages`");
expectedRoutes.push("GET `/platform/settings`", "GET `/metrics/north-star`");
equalInventory(publicRoutes.map(routeKey), expectedRoutes, "public routes");
const taskIds = new Set([...plan.matchAll(/^- \[[ xX~]\] (\d+)\./gm)].map((m) => m[1]));
for (const route of publicRoutes) {
  assert.equal(route.length, 6, `missing route acceptance: ${routeKey(route)}`);
  assert(route.slice(2).every(Boolean), `empty route contract: ${routeKey(route)}`);
  assert(route[2].split("、").every((id) => taskIds.has(id)), `unknown owner: ${routeKey(route)}`);
}
const signedAuthRoutes = rows(sections[6]).filter(([m]) => methods.test(m));
equalInventory(signedAuthRoutes.map(routeKey), authRoutes, "v1.1 auth routes");
for (const route of signedAuthRoutes) {
  assert.equal(route.length, 6, `missing auth-route acceptance: ${routeKey(route)}`);
  assert(route.slice(2).every(Boolean), `empty auth-route contract: ${routeKey(route)}`);
  assert(route[2].split("、").every((id) => taskIds.has(id)), `unknown owner: ${routeKey(route)}`);
}
const task23 = section(plan, "] 23.", "] 24.");
const task25 = section(plan, "] 25.", "] 26.");
const download = publicRoutes.filter(([, path]) => path.includes("/download"));
assert.equal(download.length, 1, "exactly one public download route");
assert.equal(download[0][2], "25", "artifact download has wrong owner");
assert(task25.includes("GET /api/v1/artifacts/{artifactId}/download"), "task 25 download disagrees");
const transitions = rows(sections[2]).map(([from, to]) => `${from} ${to}`);
for (const [edge, rule] of [
  ["`queued` `cancelled`", "`queued` 原子转为 `cancelled`"],
  ["`running` `cancel_requested`", "`running` 先转为 `cancel_requested`"],
  ["`cancel_requested` `cancelled`", "只有确认停止后才转为 `cancelled`"],
]) {
  assert(transitions.includes(edge) && task23.includes(rule), `cancel contract mismatch: ${edge}`);
}
assert(!transitions.includes("`running` `cancelled`"), "running cancel cannot skip stop evidence");
console.log(`PASS API: ${publicRoutes.length} public routes + ${signedAuthRoutes.length} v1.1 auth routes; tasks 23/25 agree on cancellation and download`);

const names = (cells) => cells.flatMap((s) => [...s.matchAll(/`([a-z_]+)`/g)].map((m) => m[1]));
const prdEvents = names(rows(section(prd, "### 12.2 ", "### 12.3 ")).map((row) => row[1]));
const signedEvents = names(rows(section(sections[4], "| 事件类别 |", "信封必填")).map((row) => row[1]));
equalInventory(signedEvents, prdEvents, "event vocabulary");
const boundaryExamples = JSON.parse(sections[4].match(/```json\s*([\s\S]*?)```/)?.[1] ?? "null");
assert.equal(boundaryExamples?.length, 2, "two task transitions required");
const [starting, running] = boundaryExamples;
for (const event of boundaryExamples) {
  assert.equal(event.v, 1);
  assert(signedEvents.includes(event.type) && Number.isInteger(event.cursor));
  assert(event.taskId && event.attemptId && Number.isFinite(Date.parse(event.at)));
}
assert.deepEqual([starting.type, starting.payload.transition.from, starting.payload.transition.to],
  ["progress_note", "queued", "starting"]);
assert.deepEqual([running.type, running.payload.transition.from, running.payload.transition.to],
  ["task_started", "starting", "running"]);
assert(starting.taskId === running.taskId && starting.attemptId === running.attemptId);
assert(starting.cursor < running.cursor && starting.payload.transition.taskVersion + 1 === running.payload.transition.taskVersion);

const codeRows = (text) => rows(text).filter(([name, status]) => /^`[a-z_]+`$/.test(name) && /^\d{3}$/.test(status));
const baseCodes = codeRows(section(prd, "### 11.6 ", "## 12. "));
const signedBase = codeRows(section(sections[5], "| 基集代码 |", "**M0 补充集合"));
equalInventory(signedBase.map(routeKey), baseCodes.map(routeKey), "PRD error codes and status");
const extras = codeRows(sections[5].slice(sections[5].indexOf("| 补充代码 |")));
const codes = [...signedBase, ...extras].map(([quoted]) => quoted.slice(1, -1));
assert.equal(codes.length, new Set(codes).size, "duplicate error code");
for (const [name, status] of [["missing_idempotency_key", "400"], ["unauthenticated", "401"],
  ["invalid_initial_owner", "422"], ["invalid_base_commit", "422"]]) {
  assert(extras.some(([quoted, http]) => quoted === `\`${name}\`` && http === status), `missing ${status} ${name}`);
}
for (const [quoted, , body] of extras) {
  const { error } = JSON.parse(body.slice(1, -1));
  equalInventory(Object.keys(error), ["code", "message", "details", "requestId"], "error fields");
  assert.equal(error.code, quoted.slice(1, -1));
  assert(error.requestId && error.message && error.details && typeof error.details === "object");
}
console.log(`PASS vocabulary: ${signedEvents.length} events; ordered transition samples; ${signedBase.length} base + ${extras.length} supplemental codes`);

const coreTables = [...section(prd, "### 13.1 ", "### 13.2 ").matchAll(/^CREATE TABLE ([a-z_]+) \(/gm)]
  .map((m) => m[1]);
assert.equal(coreTables.length, 15, "15 core tables required");
assert(coreTables.includes("users"), "users table missing");
assert(prd.includes("核心表共 15 张"), "PRD table inventory must state 15 tables");
assert(plan.includes("15 张表") && !plan.includes("14 张表"), "plan table count must be 15");
const validate = new Ajv({ strict: true }).compile(schema);
const step = { id: "verify", toolAllowlist: ["read"], resources: { cpuMillicores: 250, memoryMiB: 512 },
  timeoutSec: 60, checks: [{ command: ["bun", "test"], expectedExitCode: 0 }], failurePolicy: "stop" };
const valid = { schemaVersion: 3, modelProfile: "qa", steps: [step] };
assert(validate(valid), JSON.stringify(validate.errors));
const invalid = [
  [{ ...valid, schemaVersion: 4 }, "/schemaVersion"],
  [{ ...valid, modelProfile: "" }, "/modelProfile"],
  [{ ...valid, steps: [] }, "/steps"],
  [{ ...valid, steps: [{ ...step, approval: true }] }, "/steps/0"],
  [{ ...valid, steps: [{ ...step, failurePolicy: "retry" }] }, "/steps/0/failurePolicy"],
  [{ ...valid, steps: [{ ...step, resources: { ...step.resources, cpuMillicores: 0 } }] }, "/steps/0/resources/cpuMillicores"],
  [{ ...valid, steps: [{ ...step, timeoutSec: 0 }] }, "/steps/0/timeoutSec"],
  [{ ...valid, steps: [{ ...step, checks: [] }] }, "/steps/0/checks"],
  [{ ...valid, steps: [{ ...step, toolAllowlist: ["read", "read"] }] }, "/steps/0/toolAllowlist"],
  [{ ...valid, steps: [{ ...step, checks: [{ command: [], expectedExitCode: 0 }] }] }, "/steps/0/checks/0/command"],
  [{ ...valid, steps: [{ ...step, checks: [{ command: ["check"], expectedExitCode: 256 }] }] }, "/steps/0/checks/0/expectedExitCode"],
];
for (const [input, path] of invalid) {
  assert(!validate(input) && validate.errors?.some((e) => e.instancePath === path), `schema failed to reject ${path}`);
}
console.log(`PASS schema: ${coreTables.length} core tables; compiled; 1 accepted and ${invalid.length} rejected structural examples`);
