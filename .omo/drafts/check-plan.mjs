#!/usr/bin/env bun
// Validate the assembled plan file itself.
import { readFileSync } from "node:fs";

const text = readFileSync(".omo/plans/omo-orchestration-platform-v1.md", "utf8");
const lines = text.split("\n");
const problems = [];
const rows = [];
let cur = null;
for (const line of lines) {
  const m = /^- \[([ xX~])\] (\d+)\. /.exec(line);
  if (m) {
    if (cur) rows.push(cur);
    cur = { state: m[1], id: m[2], body: [line] };
  } else if (cur) {
    if (/^- \[[ xX~]\] /.test(line) || /^## /.test(line)) { rows.push(cur); cur = null; continue; }
    cur.body.push(line);
  }
}
if (cur) rows.push(cur);

const ids = rows.map((r) => r.id);
if (ids.length !== 192) problems.push(`expected 192 rows, got ${ids.length}`);
if (new Set(ids).size !== ids.length) problems.push("duplicate ids");
for (let i = 1; i <= 192; i++) if (!ids.includes(String(i))) problems.push(`missing ${i}`);
for (let i = 1; i < ids.length; i++) if (Number(ids[i]) < Number(ids[i - 1])) problems.push(`order break at ${ids[i - 1]} -> ${ids[i]}`);

const dep = new Map();
const blocks = new Map();
for (const r of rows) {
  const seg = (label) => {
    const l = r.body.find((x) => x.includes(label));
    if (!l) return [];
    return l.split(label)[1].split("|")[0].split(/[,\s]+/).map((s) => s.trim()).filter((s) => s && s !== "\u2014" && s !== "-");
  };
  dep.set(r.id, seg("Dep:"));
  blocks.set(r.id, seg("Blocks:"));
  if (!r.body.some((l) => l.includes("Blocks:"))) problems.push(`${r.id} has no Blocks line`);
  if (!r.body.some(l => /^  Recommended task executor category: (quick|deep-low|deep-high|unspecified-low|unspecified-high|visual-engineering|writing|ultrabrain)\b/.test(l))) problems.push(`${r.id} missing executor category`);
  if (r.state !== " ") continue;
  const body = r.body.join("\n");
  for (const label of ["Do:", "Red:", "Min:", "Closes:", "Dep:", "Ref:", "QA:", "Commit:"]) {
    if (!body.includes(label)) problems.push(`${r.id} missing ${label}`);
  }
}
for (const [id, ds] of dep) for (const d of ds) {
  if (!dep.has(d) && !["1", "2", "4", "32", "41"].includes(d)) problems.push(`${id} Dep unknown ${d}`);
}
// Blocks must be exact inverse of Dep
const inverse = new Map([...ids].map((i) => [i, []]));
for (const [id, ds] of dep) for (const d of ds) if (inverse.has(d)) inverse.get(d).push(id);
for (const id of ids) {
  const want = [...new Set(inverse.get(id))].sort((a, b) => Number(a) - Number(b)).join(",");
  const got = (blocks.get(id) ?? []).join(",");
  if ((want || "\u2014") !== (got || "\u2014")) problems.push(`${id} Blocks mismatch: got [${got}] want [${want}]`);
}
const finalSection = text.split("## Final verification wave\n")[1]?.split("\n## ")[0] ?? "";
const fRows = [...finalSection.matchAll(/^- \[ \] (F[1-9]\d*)\. /gm)].map(m => m[1]);
if (fRows.join(",") !== "F1,F2,F3,F4") problems.push(`invalid final verifier rows: ${fRows.join(",")}`);
const visiting = new Set(), visited = new Set();
function visit(id) {
  if (visited.has(id)) return;
  if (visiting.has(id)) { problems.push(`dependency cycle through ${id}`); return; }
  visiting.add(id);
  for (const parent of dep.get(id) ?? []) visit(parent);
  visiting.delete(id);
  visited.add(id);
}
for (const id of ids) visit(id);
console.log(`rows=${rows.length} open=${rows.filter((r) => r.state === " ").length} done=${rows.filter((r) => r.state === "x").length} verifiers=${fRows.length}`);
console.log(`chars=${text.length} lines=${lines.length} tables=${(text.match(/15 张表/g) || []).length} banned14=${text.includes("14 张表")}`);
console.log(problems.length ? `PROBLEMS (${problems.length}):\n- ${problems.slice(0, 40).join("\n- ")}` : "OK plan body is consistent");
if (problems.length) process.exitCode = 1;
