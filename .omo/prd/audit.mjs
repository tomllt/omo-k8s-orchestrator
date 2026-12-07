import { readFileSync } from "node:fs";

const md = readFileSync(new URL("./omo-orchestration-platform-prd.md", import.meta.url), "utf8");
const B = String.fromCharCode(96);
const TICKED = new RegExp(B + "([a-z_]+)" + B, "g");
const ERR_ROW = new RegExp("^\\| " + B + "([a-z_]+)" + B + " \\|", "gm");
const EP_ROW = new RegExp("^\\| (GET|POST|PATCH|PUT|DELETE) \\| " + B + "([^" + B + "]+)" + B, "gm");
const CODE_MENTION = new RegExp(B + "([a-z]+(?:_[a-z]+)+)" + B, "g");
const sect = (a, b) => {
  const i = md.indexOf(a);
  if (i < 0) return "";
  if (!b) return md.slice(i);
  const j = md.indexOf(b, i + a.length);
  return j < 0 ? md.slice(i) : md.slice(i, j);
};

const required = [
  "## 文档信息", "## 1. 摘要", "## 2. 背景与问题", "## 3. 目标与非目标", "## 4. 用户与角色",
  "## 5. 核心场景", "## 6. 范围与版本策略", "## 7. 产品架构", "## 8. 功能需求", "## 9. 状态机",
  "## 10. 信息架构与关键界面", "## 11. API 契约", "## 12. 事件模型", "## 13. 数据模型",
  "## 14. 非功能需求", "## 15. 度量与上线门槛", "## 16. 里程碑", "## 17. 风险与缓解",
  "## 18. 开放问题与决策记录", "## 19. 术语表", "## 20. 附录",
];
const pos = required.map((h) => md.indexOf(h));
const missingSections = required.filter((h, i) => pos[i] < 0);
const ordered = pos.every((p, i) => p >= 0 && (i === 0 || p > pos[i - 1]));
const emptySections = required.filter((h, i) => {
  if (pos[i] < 0) return true;
  const end = i + 1 < required.length ? pos[i + 1] : md.length;
  return md.slice(pos[i] + h.length, end).replace(/[\s#*->|`:\\-]/g, "").length < 80;
});

const starts = [...md.matchAll(/^\*\*FR-(\d+)（(P[012])）/gm)].map((m) => ({ n: +m[1], p: m[2], i: m.index }));
const frs = starts.map((s, k) => ({
  ...s,
  block: md.slice(s.i, k + 1 < starts.length ? starts[k + 1].i : md.indexOf("## 9. 状态机")),
}));
const p0 = frs.filter((f) => f.p === "P0");
const p1 = frs.filter((f) => f.p === "P1");
const p2 = frs.filter((f) => f.p === "P2");
const noAcceptance = p0.filter((f) => !/验收：/.test(f.block)).map((f) => f.n);
const sequential = frs.every((f, i) => f.n === i + 1);

const mvp = new Set([...sect("| MVP（v1.0）", "| v1.1 |").matchAll(/FR-(\d+)/g)].map((m) => +m[1]));
const v11 = new Set([...sect("| v1.1 |", "| v1.2 |").matchAll(/FR-(\d+)/g)].map((m) => +m[1]));
const v12 = new Set([...sect("| v1.2 |", "| v2.0 |").matchAll(/FR-(\d+)/g)].map((m) => +m[1]));
const versionsAligned =
  p0.every((f) => mvp.has(f.n)) && mvp.size === p0.length &&
  p1.every((f) => v11.has(f.n)) && v11.size === p1.length &&
  p2.every((f) => v12.has(f.n)) && v12.size === p2.length;

const codes = new Set([...sect("### 11.6 错误码", "## 12. 事件模型").matchAll(ERR_ROW)].map((m) => m[1]));
const events = new Set([...sect("### 12.2 事件类型", "### 12.3").matchAll(TICKED)].map((m) => m[1]));
const codeMentions = [
  ...new Set(
    [...md.matchAll(CODE_MENTION)].map((m) => m[1]).filter((t) =>
      /(_not_allowed|_conflict|_limit|_list|_required|_exhausted|_suspended|_classified|_expired|_limited|_override|_reached)$/.test(t),
    ),
  ),
];
const badCodes = codeMentions.filter((t) => !codes.has(t) && !events.has(t));
const terminals = ["succeeded", "failed", "failed_verification", "failed_start", "cancelled", "rejected", "expired"];
const missingTerminalEvents = terminals.filter((s) => !events.has("task_" + s));

const endpoints = new Set([...sect("### 11.2 端点", "### 11.3").matchAll(EP_ROW)].map((m) => m[2]));
const matrix = sect("### 20.4", "");
const rows = [...matrix.matchAll(/^\| (FR-\d+) \| (.+?) \| (.+?) \| (.+?) \|$/gm)].map((m) => ({
  fr: m[1],
  ep: m[2].split(B).join(""),
}));
const missingFromMatrix = p0.filter((f) => !rows.some((r) => r.fr === "FR-" + f.n)).map((f) => f.n);
const extraInMatrix = rows.filter((r) => !p0.some((f) => "FR-" + f.n === r.fr)).map((r) => r.fr);
const badEndpointRefs = [];
for (const r of rows) {
  if (/无对外端点/.test(r.ep)) continue;
  for (const part of r.ep.split(/,\s*/)) {
    const base = part.replace(/（.*?）/g, "").trim().split(/\s+/).pop();
    if (base && !endpoints.has(base)) badEndpointRefs.push(r.fr + ":" + base);
  }
}

const milestones = sect("## 16. 里程碑", "## 17. 风险");
const assigned = [...milestones.matchAll(/FR-(\d+)/g)].map((m) => +m[1]);
const milestonesMissing = p0.filter((f) => !assigned.includes(f.n)).map((f) => f.n);
const milestoneDuplicates = assigned.filter((n, i) => assigned.indexOf(n) !== i);
const gates = (sect("### 15.2 上线门槛", "### 15.3").match(/^\d\./gm) || []).length;

const chapters = Object.fromEntries([...md.matchAll(/^## (\d+)\. (.+)$/gm)].map((m) => [+m[1], m[2]]));
const brokenChapterRefs = [...md.matchAll(/第\s*(\d+)\s*章/g)].map((m) => +m[1]).filter((n) => !chapters[n]);
const anchors = [...new Set([...md.matchAll(/((?:src|k8s|test)[\w./-]*\.(?:ts|yaml|ya?ml)):(\d+)/g)].map((m) => m[1] + ":" + m[2]))];

const report = {
  sections: { count: required.length, missing: missingSections, ordered, empty: emptySections },
  requirements: {
    total: frs.length, sequential, p0: p0.length, p1: p1.length, p2: p2.length,
    p0WithoutAcceptance: noAcceptance,
  },
  versions: { aligned: versionsAligned },
  vocabulary: { codes: codes.size, badCodes, events: events.size, missingTerminalEvents },
  traceability: { matrixRows: rows.length, missingFromMatrix, extraInMatrix, badEndpointRefs },
  milestones: { assigned: new Set(assigned).size, missing: milestonesMissing, duplicates: milestoneDuplicates, gates },
  crossRefs: { brokenChapterRefs },
  anchors: { count: anchors.length },
  placeholders: (md.match(/TODO|TBD|待补|占位/g) || []).length,
  bytes: Buffer.byteLength(md, "utf8"),
  lines: md.split("\n").length,
};

const pass =
  missingSections.length === 0 && ordered && emptySections.length === 0 && sequential &&
  noAcceptance.length === 0 && versionsAligned && badCodes.length === 0 &&
  missingTerminalEvents.length === 0 && missingFromMatrix.length === 0 &&
  extraInMatrix.length === 0 && badEndpointRefs.length === 0 &&
  milestonesMissing.length === 0 && milestoneDuplicates.length === 0 &&
  brokenChapterRefs.length === 0 && report.placeholders === 0;

console.log(JSON.stringify(report, null, 2));
console.log(pass ? "GATE PASS" : "GATE FAIL");
