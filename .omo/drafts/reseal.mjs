#!/usr/bin/env bun
// Recompute the plan baseline digest and rewrite it into the v1.1.2 signoff bullet.
import { readFileSync, writeFileSync } from "node:fs";
import { createHash } from "node:crypto";

const PLAN = ".omo/plans/omo-orchestration-platform-v1.md";
const SIGNOFF = ".omo/plans/m0-signoff.md";
const digest = (t) => createHash("sha256").update(t).digest("hex");

const plan = readFileSync(PLAN, "utf8");
const baseline = plan.replace(/^- \[[ xX~]\] /gm, "- [ ] ");
const next = digest(baseline);

const signoff = readFileSync(SIGNOFF, "utf8");
const marker = "按同一归一化口径";
const at = signoff.indexOf(marker);
if (at < 0) throw new Error("v1.1.2 digest bullet not found");
const lineStart = signoff.lastIndexOf("\n", at) + 1;
const lineEnd = signoff.indexOf("\n", at);
const line = signoff.slice(lineStart, lineEnd);
const hexes = [...line.matchAll(/[0-9a-f]{64}/g)];
if (hexes.length < 2) throw new Error(`expected PRD + plan digest on the bullet, got ${hexes.length}`);
const prev = hexes[hexes.length - 1][0];
const updated = line.replace(prev, next);
const out = signoff.slice(0, lineStart) + updated + signoff.slice(lineEnd);
writeFileSync(SIGNOFF, out);
console.log(`plan digest ${prev} -> ${next}`);
console.log(`plan lines ${plan.split("\n").length}`);
