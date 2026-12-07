#!/usr/bin/env bun
// Assemble the v1.1.2 plan from the done cards + re-cut unit cards.
import { readFileSync, writeFileSync, readdirSync } from "node:fs";

const PLAN = ".omo/plans/omo-orchestration-platform-v1.md";
const DIR = ".omo/drafts";
const DONE = ["1", "2", "4", "32", "41"];

const old = readFileSync(PLAN, "utf8");
const oldLines = old.split(/\r?\n/);

function slice(startMarker, endMarker) {
  const a = old.indexOf(startMarker);
  const b = old.indexOf(endMarker, a + startMarker.length);
  if (a < 0 || b <= a) throw new Error(`slice failed: ${startMarker}`);
  return old.slice(a, b);
}

// 1. done cards, verbatim
const doneCards = new Map();
for (let i = 0; i < oldLines.length; i++) {
  const m = /^- \[x\] (\d+)\. /.exec(oldLines[i]);
  if (!m) continue;
  const id = m[1];
  if (!DONE.includes(id)) continue;
  const buf = [oldLines[i]];
  for (let j = i + 1; j < oldLines.length; j++) {
    if (/^- \[[ xX~]\] /.test(oldLines[j]) || /^## /.test(oldLines[j])) break;
    buf.push(oldLines[j]);
  }
  while (buf.length && buf[buf.length - 1].trim() === "") buf.pop();
  doneCards.set(id, buf);
}

// 2. unit cards
const files = readdirSync(DIR).filter((f) => f.startsWith("units-") && f.endsWith(".md")).sort();
const cards = new Map(doneCards);
for (const f of files) {
  const lines = readFileSync(`${DIR}/${f}`, "utf8").split(/\r?\n/);
  let cur = null;
  for (const line of lines) {
    const m = /^- \[ \] (\d+)\. /.exec(line);
    if (m) {
      if (cur) cards.set(cur.id, cur.body);
      cur = { id: m[1], body: [line] };
    } else if (cur) {
      if (/^- \[[ xX~]\] /.test(line)) { cards.set(cur.id, cur.body); cur = null; continue; }
      cur.body.push(line);
    }
  }
  if (cur) cards.set(cur.id, cur.body);
}
for (const [id, body] of cards) {
  while (body.length && body[body.length - 1].trim() === "") body.pop();
  if (!body[0].startsWith(`- [ ] ${id}. `) && !body[0].startsWith(`- [x] ${id}. `)) throw new Error(`bad first line for ${id}`);
}

// 3. Dep → Blocks
// deps of the five already-done tasks (their cards carry no Dep line)
const oldMatrix = new Map([["1", "41"], ["2", "4"], ["4", "1"], ["32", "1"], ["41", ""]]);
const parseIds = (cell) => (cell ?? "").split(/[,\s]+/).map((s) => s.trim()).filter((s) => /^\d+$/.test(s));
const depOf = new Map();
const blocksOf = new Map([...cards.keys()].map((id) => [id, []]));
const pick = (body, label) => {
  const line = body.find((l) => l.includes(label));
  if (!line) return [];
  return line.split(label)[1].split("|")[0].split(/[,\s]+/).map((s) => s.trim()).filter((s) => s && s !== "\u2014" && s !== "-");
};
for (const [id, body] of cards) {
  const d = doneCards.has(id) ? parseIds(oldMatrix.get(id)) : pick(body, "Dep:");
  depOf.set(id, d);
  for (const ref of d) {
    if (!cards.has(ref)) throw new Error(`${id} Dep references missing ${ref}`);
    blocksOf.get(ref).push(id);
  }
}
// rewrite Blocks lines
for (const [id, body] of cards) {
  if (doneCards.has(id)) continue;
  const list = [...new Set(blocksOf.get(id))].sort((a, b) => Number(a) - Number(b));
  const rendered = list.length ? list.join(",") : "\u2014";
  const idx = body.findIndex((l) => l.includes("Blocks:"));
  body[idx] = body[idx].replace(/Blocks:.*$/, `Blocks: ${rendered}`);
  if (body[idx].endsWith("\u3002")) body[idx] = body[idx].slice(0, -1);
}

// 4. group map (original task -> unit ids)
const groups = [
  ["1", ["1"]], ["2", ["2"]], ["3", ["3", "47", "48", "49", "50", "51"]],
  ["4", ["4"]],
  ["52\u201355\uff08\u539f 4b\uff09", ["52", "53", "54", "55"]],
  ["5", ["5", "56", "57", "58", "59", "60"]], ["6", ["6", "61", "62"]],
  ["7", ["7", "63", "64"]], ["8", ["8", "65", "66", "67"]],
  ["9", ["9", "68", "69", "70", "71", "72"]], ["10", ["10", "73", "74"]],
  ["11", ["11", "75", "76"]], ["12", ["12", "77", "78"]], ["13", ["13", "79"]],
  ["14", ["14", "80", "81", "82"]], ["15", ["15", "83", "84", "85", "86", "87"]],
  ["16", ["16", "88", "89", "90", "91", "92", "93"]], ["17", ["17", "94", "95"]],
  ["18", ["18"]], ["19", ["19"]], ["20", ["20"]], ["21", ["21"]],
  ["22", ["22", "100"]], ["23", ["23", "101", "102", "103"]], ["24", ["24", "104"]],
  ["25", ["25", "105", "106", "107"]], ["26", ["26", "108", "109"]],
  ["27", ["27", "110", "111", "112", "113", "114", "149"]], ["28", ["28", "115", "116"]],
  ["29", ["29", "117"]], ["30", ["30", "118", "119"]], ["31", ["31", "120", "121"]],
  ["32", ["32"]], ["33", ["33", "122", "123"]], ["34", ["34", "124", "125", "126"]],
  ["35", ["35", "127", "128", "129", "130", "150"]], ["36", ["36", "131"]],
  ["37", ["37", "138", "139", "140"]], ["38", ["38", "141", "142"]], ["39", ["39"]],
  ["40", ["40", "143", "144"]], ["41", ["41"]], ["42", ["42", "96", "97", "98", "99"]],
  ["43", ["43", "132", "133", "134", "135", "136"]],
  ["44", ["44", "145", "146", "147"]], ["45", ["45", "137"]], ["46", ["46", "148"]],
];
const owner = new Map();
for (const [g, ids] of groups) for (const id of ids) {
  if (owner.has(id)) throw new Error(`id ${id} in two groups`);
  owner.set(id, g);
}
const MAXID = Math.max(...[...cards.keys()].map(Number));
// split rows inherit the owning task and the wave of their Parent
const parentOf = new Map();
for (const [id, body] of cards) {
  const p = doneCards.has(id) ? null : pick(body, "Parent:")[0];
  if (p) parentOf.set(id, p);
}
for (const [id, par] of parentOf) {
  const g = owner.get(par);
  if (!g) throw new Error(`Parent ${par} of ${id} has no group`);
  if (owner.has(id)) throw new Error(`split ${id} must not be listed in a group`);
  owner.set(id, g);
  const ownerGroup = groups.find(([name]) => name === g);
  ownerGroup[1].push(id);
}
for (let i = 1; i <= MAXID; i++) {
  if (!cards.has(String(i))) throw new Error(`card missing for ${i}`);
  if (!owner.has(String(i))) throw new Error(`group missing for ${i}`);
}

const waveOf = new Map();
const waves = [
  [1, ["41", "1", "4", "2", "3", "47", "48", "49", "50", "51", "52", "53", "54", "55", "5", "56", "57", "58", "59", "60", "6", "61", "62", "7", "63", "64"]],
  [2, ["8", "65", "66", "67", "9", "68", "69", "70", "71", "72", "10", "73", "74", "11", "75", "76", "12", "77", "78", "13", "79", "14", "80", "81", "82", "20"]],
  [3, ["15", "83", "84", "85", "86", "87", "16", "88", "89", "90", "91", "92", "93", "17", "94", "95", "18", "19", "21", "42", "96", "97", "98", "99"]],
  [4, ["22", "100", "23", "101", "102", "103", "24", "104", "25", "105", "106", "107", "26", "108", "109", "27", "110", "111", "112", "113", "114", "149"]],
  [5, ["28", "115", "116", "29", "117", "30", "118", "119", "31", "120", "121", "33", "122", "123", "34", "124", "125", "126", "35", "127", "129", "130", "150", "128", "36", "131", "43", "132", "133", "134", "135", "136", "45", "137"]],
  [6, ["38", "141", "46", "148", "44", "145", "146", "37", "138", "139", "140", "142", "147", "40", "143", "144", "39"]],
];
for (const [w, ids] of waves) for (const id of ids) {
  if (owner.get(id) === "32") throw new Error("32 belongs to wave 5 as a done row");
  waveOf.set(id, w);
}
waveOf.set("32", 5);
for (const [id, par] of parentOf) {
  const w = waveOf.get(par);
  if (w === undefined) throw new Error(`Parent ${par} of ${id} has no wave`);
  waves.find(([n]) => n === w)[1].push(id);
  waveOf.set(id, w);
}
for (let i = 1; i <= MAXID; i++) if (!waveOf.has(String(i))) throw new Error(`no wave for ${i}`);

// normalize the five done cards to the same Parallelization line as the re-cut rows
for (const id of DONE) {
  const body = cards.get(id);
  const idx = body.findIndex((l) => l.includes("Parallelization:"));
  if (idx < 0) continue;
  const deps = parseIds(oldMatrix.get(id));
  const list = [...new Set(blocksOf.get(id))].sort((a, b) => Number(a) - Number(b));
  body[idx] = `  Parallelization: Wave ${waveOf.get(id)} | Dep: ${deps.join(",") || "\u2014"} | Blocks: ${list.join(",") || "\u2014"}`;
  if (id === "1") {
    const c = body.findIndex((l) => l.includes("Recommended task executor category:"));
    if (c >= 0) body[c] = "  Recommended task executor category: deep-high — 契约是全局约束，按协议使用 deep-high 通道。";
  }
}

// matrix rows (cross-wave edges only; intra-wave order lives in each card's Dep)
const gdep = new Map(groups.map(([g]) => [g, new Set()]));
for (const [id, ds] of depOf) {
  const g = owner.get(id);
  for (const d of ds) {
    const dg = owner.get(d);
    if (dg === g) continue;
    if (waveOf.get(d) >= waveOf.get(id)) continue;
    gdep.get(g).add(dg);
  }
}
for (const [g, ids] of groups) {
  if (ids.length === 1 && doneCards.has(ids[0])) {
    for (const d of parseIds(oldMatrix.get(ids[0]))) {
      const dg = owner.get(d);
      if (dg && dg !== g && waveOf.get(d) < waveOf.get(ids[0])) gdep.get(g).add(dg);
    }
  }
}
const gblocks = new Map(groups.map(([g]) => [g, new Set()]));
for (const [g, ds] of gdep) for (const d of ds) gblocks.get(d).add(g);
const order = (set) => [...set].sort((a, b) => {
  const na = Number(a.split("\u2013")[0]);
  const nb = Number(b.split("\u2013")[0]);
  return na - nb;
});
// intra-wave order is derived from Dep, never hand-written
const topoWave = (ids) => {
  const set = new Set(ids), out = [], done = new Set();
  while (out.length < ids.length) {
    const ready = ids.filter((id) => !done.has(id) && (depOf.get(id) ?? []).every((d) => !set.has(d) || done.has(d)));
    if (!ready.length) throw new Error(`intra-wave dependency cycle: ${ids.filter((id) => !done.has(id)).join(",")}`);
    for (const id of ready) { out.push(id); done.add(id); }
  }
  return out;
};
for (let k = 0; k < waves.length; k++) waves[k] = [waves[k][0], topoWave(waves[k][1])];

// wave consistency: a unit may only depend on its own wave or an earlier one
const violations = [];
for (const [id, ds] of depOf) for (const d of ds) {
  if (waveOf.get(d) > waveOf.get(id)) violations.push(`${id}(w${waveOf.get(id)}) depends on ${d}(w${waveOf.get(d)})`);
}
if (violations.length) throw new Error(violations.join("\n"));
const w6 = waves.find(([w]) => w === 6)[1];
for (const [i, id] of w6.entries()) for (const d of depOf.get(id)) {
  if (waveOf.get(d) === 6 && w6.indexOf(d) >= i) throw new Error(`M4 order: ${d} must precede ${id}`);
}
console.log("wave order OK (intra-wave order derived from Dep)");

const matrix = groups.map(([g, ids]) => {
  const dep = order(gdep.get(g)).join(", ") || "\u2014";
  const blk = order(gblocks.get(g)).join(", ") || "\u2014";
  const units = ids.join("、");
  return `| ${g} | ${units} | ${dep} | ${blk} | ${waveOf.get(ids[0])} |`;
}).join("\n");

// 5. assemble
const header = readFileSync(`${DIR}/plan-header.md`, "utf8");
const scope = slice("## Scope", "## Verification strategy");
const verification = slice("## Verification strategy", "## Execution strategy").replace(/^- \*\*实现基线（v1\.1\.2）。\*\*[^\n]*\n?/gm, "");
const baselineNote = [
  "- **实现基线（v1.1.2）。** 任务 41 的签收在主检出；任务 1、2、4、32 的实现与任务 3 的部分迁移在相邻 `omo-k8s-orchestrator-wt/platform-v1-wave1` 工作树，不能仅检出 `1f744b0`。落地基线需要单独授权：清单为 `controlplane/`、`db/migrations/`、`console/` 中的源文件与夹具、`scripts/db-test.sh`、`scripts/db-test.ts` 与这五项的证据；排除依赖缓存、构建输出、临时数据库、密钥和不相关证据，不整树暂存。两个脚本须保持同目录。本轮在 `1f744b0` 的干净导出仅补入这两个文件，用 `TEST_DATABASE_URL=sqlite:./.tmp/base.db bash scripts/db-test.sh` 实测 `SELECT 1 -> 1`；这是预检入口验证，不是已提交实现基线的证明。正式基线落地后记录提交 SHA 并在其全新检出复跑同一命令，未通过不得派发 3/52。",
].join("\n");
const wavesFrag = readFileSync(`${DIR}/plan-waves.md`, "utf8").replace("<!--MATRIX-->", matrix);
const p0 = readFileSync(`${DIR}/plan-p0.md`, "utf8");
const tail = readFileSync(`${DIR}/plan-tail.md`, "utf8");

const ids = [...cards.keys()].sort((a, b) => Number(a) - Number(b));
const todo = ids.map((id) => {
  const body = cards.get(id).join("\n");
  if (doneCards.has(id)) return body;
  const category = body.match(/ \| Category: ([a-z-]+)(.*)$/m);
  if (!category) throw new Error(`unit ${id} missing executor category`);
  return body.replace(category[0], `\n  Recommended task executor category: ${category[1]}${category[2]}`);
}).join("\n\n");

const out = [
  header.trimEnd(),
  "",
  scope.trimEnd(),
  "",
  verification.trimEnd(),
  baselineNote,
  "",
  wavesFrag.trimEnd(),
  "",
  p0.trimEnd(),
  "",
  "## Todos",
  "",
  "> Implementation + Test = ONE todo. Never separate.",
  "",
  todo,
  "",
  tail.trimEnd(),
  "",
].join("\n");

writeFileSync(PLAN, out);
const lines = out.split("\n").length;
console.log(`wrote ${PLAN}: ${lines} lines, ${ids.length} rows, ${out.length} bytes`);
