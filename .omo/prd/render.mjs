import { marked } from "file:///C:/Users/Administrator/.bun/install/global/node_modules/marked/lib/marked.esm.js";
import { readFileSync, writeFileSync } from "node:fs";

const mdPath = new URL("./omo-orchestration-platform-prd.md", import.meta.url);
const outPath = new URL("./omo-orchestration-platform-prd.html", import.meta.url);
let html = marked.parse(readFileSync(mdPath, "utf8"), { gfm: true });

const toc = [];
for (const m of html.matchAll(/<h2[^>]*>([\s\S]*?)<\/h2>/g)) {
  const text = m[1].replace(/<[^>]+>/g, "").trim().replace(/^\d+\.\s*/, "");
  const id = "s-" + text.replace(/[^a-zA-Z0-9\u4e00-\u9fff]+/g, "-").replace(/^-|-$/g, "");
  toc.push({ text, id });
  html = html.replace(m[0], '<h2 id="' + id + '">' + m[1] + "</h2>");
}
const items = toc.map(function (t) { return '<li><a href="#' + t.id + '">' + t.text + "</a></li>"; }).join("");
const tocHtml = "<nav class='toc' aria-label='目录'><h2>目录</h2><ol>" + items + "</ol></nav>";
const h1Match = html.match(/<h1[^>]*>[\s\S]*?<\/h1>/);
html = h1Match ? html.replace(h1Match[0], h1Match[0] + tocHtml) : tocHtml + html;

const css = 
  ":root{--bg:#f6f7f6;--surface:#fff;--text:#1b2320;--muted:#5c6864;--rule:#d9dfdc;--accent:#0f6b5c;--soft:#e6f1ee}" +
  "*{box-sizing:border-box}" +
  'body{margin:0;background:var(--bg);color:var(--text);font-family:"Noto Sans SC","Microsoft YaHei",system-ui,sans-serif;font-size:15.5px;line-height:1.78}' +
  "main{max-width:1000px;margin:0 auto;padding:44px 32px 80px;background:var(--surface)}" +
  "h1{font-size:30px;line-height:1.35;margin:0 0 10px;font-weight:650}" +
  "h2{font-size:22px;margin:46px 0 12px;padding-bottom:8px;border-bottom:1px solid var(--rule);font-weight:620;scroll-margin-top:16px}" +
  "h3{font-size:17px;margin:26px 0 8px;font-weight:620}" +
  "p{margin:11px 0}ul,ol{margin:11px 0;padding-left:24px}li{margin:5px 0}" +
  'code{font-family:"Cascadia Code",Consolas,monospace;font-size:13.5px;background:var(--soft);padding:1px 5px;border-radius:4px}' +
  "pre{background:#11201c;color:#e6f2ee;padding:16px 18px;border-radius:7px;overflow-x:auto;font-size:13px;line-height:1.62}" +
  "pre code{background:none;padding:0;color:inherit;font-size:13px}" +
  "table{width:100%;border-collapse:collapse;margin:16px 0;font-size:14.2px;table-layout:fixed}" +
  "th,td{border:1px solid var(--rule);padding:8px 10px;text-align:left;vertical-align:top;overflow-wrap:break-word}" + ".matrix td:nth-child(1),.matrix th:nth-child(1){width:9%}" + ".matrix td:nth-child(2),.matrix th:nth-child(2){width:35%}" + ".matrix td:nth-child(3),.matrix th:nth-child(3){width:28%}" +
  "th{background:var(--soft);font-weight:620}" +
  "blockquote{margin:14px 0;padding:8px 16px;border-left:3px solid var(--rule);color:var(--muted)}" +
  "hr{border:0;border-top:1px solid var(--rule);margin:34px 0}" +
  ".toc{background:var(--soft);border:1px solid var(--rule);border-radius:8px;padding:14px 20px;margin:24px 0 8px}" +
  ".toc h2{border:0;margin:0 0 6px;font-size:15px;padding:0;letter-spacing:.02em}" +
  ".toc ol{margin:0;padding-left:22px;font-size:14px;columns:2;column-gap:36px}" +
  ".toc a{color:var(--accent);text-decoration:none}a{color:var(--accent)}" +
  "@media (max-width:760px){main{padding:26px 16px 56px}h1{font-size:23px}h2{font-size:19px}.toc ol{columns:1}table{font-size:12.8px;display:block;overflow-x:auto}}" +
  "@media print{body{background:#fff}main{padding:0}.toc{display:none}}";

const matrixHeading = html.indexOf("20.4 P0 需求落点矩阵");
if (matrixHeading > 0) {
  const tStart = html.indexOf("<table>", matrixHeading);
  if (tStart > 0) html = html.slice(0, tStart) + '<table class="matrix">' + html.slice(tStart + "<table>".length);
}

const head = '<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>基于 OmO 的分布式项目任务自动化编排平台 PRD</title><style>' + css + "</style></head><body><main>";
const out = head + html + "</main></body></html>";
writeFileSync(outPath, out, "utf8");
console.log(JSON.stringify({ bytes: Buffer.byteLength(out, "utf8"), toc: toc.length }));