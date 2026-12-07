
import {readFileSync} from "node:fs";
const t = readFileSync(".omo/plans/omo-orchestration-platform-v1.md","utf8");
const rows = [...t.matchAll(/^- \[ \] (\d+)\. ([^\n]*)\n((?:  [^\n]*\n)*)/gm)].map(m=>({id:+m[1],title:m[2],body:m[3]}));
const red = new Map(); const issues=[];
for (const r of rows) {
  const get=(l)=>{const x=r.body.split("\n").find(s=>s.includes(l)); return x?x.slice(x.indexOf(l)+l.length).trim():"";};
  const gA=[...r.body.matchAll(/Closes: ([^|]*)/g)].map(m=>m[1].trim());
  if(!gA.length || !/^GAP-\d+/.test(gA[0])) issues.push(r.id+" Closes bad: "+gA[0]);
  const qa=get("QA:");
  if(!qa.includes("+")) issues.push(r.id+" QA missing happy");
  if(!qa.includes("-")) issues.push(r.id+" QA missing failure");
  const min=get("Min:");
  if(min.length<8) issues.push(r.id+" Min too short: "+min);
  const ref=get("Ref:");
  if(!ref) issues.push(r.id+" Ref empty");
  const redLine=get("Red:");
  const key=redLine.replace(/'[^']*'/g,"X");
  if(red.has(key)) issues.push(r.id+" duplicate Red with "+red.get(key)); else red.set(key,r.id);
  const runCount=(redLine.match(/-run /g)||[]).length;
  if(runCount>1) issues.push(r.id+" Red must contain at most one -run, found "+runCount);
  const q=(redLine.match(/-run '([^']*)'/)||[])[1];
  const bare=(redLine.match(/-run ([^ ']+)/)||[])[1];
  const pat=q!==undefined?q:bare;
  if(pat!==undefined&&pat.includes("|")) issues.push(r.id+" Red quotes more than one test: "+pat);
  const ticks=(redLine.match(/`/g)||[]).length;
  if(ticks%2!==0) issues.push(r.id+" Red has an unbalanced backtick");
  const cat=get("Commit:").split("|")[0];
  if(!cat.includes("\u0060")) issues.push(r.id+" Commit missing message");
}
console.log("rows",rows.length,"issues",issues.length);
console.log(issues.slice(0,25).join("\n"));

