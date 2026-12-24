#!/usr/bin/env node
// site.mjs regenerates the generated parts of site/ (no dependencies, no build step for the site itself):
//   - the shared <head>, header and footer of every site/**/*.html page (between <!-- head|header|footer:start/end --> markers)
//   - the command reference in site/docs/index.html, from the real `busboy help` output
//   - site/changelog/index.html, from the release sections of CHANGELOG.md
// usage: node scripts/site.mjs [path/to/busboy]      (make site builds busboy first)
//        node scripts/site.mjs --check-leaks FILE...  (only the personal-details check, for tests)
import { execFileSync } from "node:child_process";
import { readFileSync, writeFileSync, readdirSync, statSync, mkdirSync } from "node:fs";
import { join, dirname, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const site = join(root, "site");
const bin = process.argv[2] || "busboy";
const help = (...a) =>
  execFileSync(bin, ["help", ...a], { encoding: "utf8", env: { ...process.env, NO_COLOR: "1", BUSBOY_NO_UI: "1" } }).replace(/\s+$/, "");
// Same escaping as Go's html.EscapeString, so the sync test in cmd/busboy can compare summaries.
const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&#34;").replace(/'/g, "&#39;");
// No username anywhere on the site: home is ~ (the leak check below fails on any username left).
const redact = (s) => s.replace(/\/Users\/(?!you\b|<name>)[A-Za-z0-9._-]+/g, "~");

function fill(html, name, content) {
  const re = new RegExp("(<!-- " + name + ":start -->)[\\s\\S]*?(<!-- " + name + ":end -->)");
  if (!re.test(html)) return html;
  return html.replace(re, (_, a, b) => a + "\n" + content + "\n" + b);
}

// Personal details that must never show up on the site, checked in every HTML page and JS asset.
// Built in: any /Users/<name> path (/Users/you and /Users/<name> are the docs' placeholders). The
// burgoa-labs org and "Burgoa Labs LLC" (the licensor) are expected and always pass.
const USERS_PATH = /\/Users\/(?!you\b|&lt;name&gt;|<name>)[^\s"'<>&]/;
const ALLOWED = /\bburgoa(?:-labs| labs llc)\b/gi;
// Names, handles and machine names are never kept in the repo. Whoever builds the site lists their own
// in BUSBOY_SITE_EXTRA_LEAKS (comma- or newline-separated) and/or in .leaks.local at the repo root (one
// per line, # starts a comment; the file is gitignored). A plain token is caught as a whole word
// (between hyphens, dots, spaces...); *token* is caught anywhere, even inside a longer word.
function personalTokens() {
  let file = "";
  try { file = readFileSync(join(root, ".leaks.local"), "utf8"); } catch {}
  const raw = (process.env.BUSBOY_SITE_EXTRA_LEAKS || "") + "\n" + file.replace(/#.*/g, "");
  return raw.split(/[,\n]/).map((t) => t.trim().toLowerCase()).filter((t) => t.replace(/\*/g, "")).map((t) => {
    const inWord = t.startsWith("*") || t.endsWith("*");
    const tok = t.replace(/^\*+|\*+$/g, "");
    const re = tok.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    return new RegExp(inWord ? re : "(?<![a-z0-9])" + re + "(?![a-z0-9])");
  });
}
const PERSONAL = personalTokens();
function findPersonal(text) {
  const lower = text.toLowerCase().replace(ALLOWED, (m) => " ".repeat(m.length));
  for (const re of PERSONAL) {
    const m = lower.match(re);
    if (m) return { what: "a personal detail", index: m.index };
  }
  return null;
}
function checkLeaks(name, text) {
  const m = text.match(USERS_PATH);
  const hit = m ? { what: "a /Users/ path", index: m.index } : findPersonal(text);
  if (hit) throw new Error(name + " shows " + hit.what + ": " + JSON.stringify(text.slice(Math.max(0, hit.index - 30), hit.index + 40)));
}
// node scripts/site.mjs --check-leaks FILE...: run only the check above on the given files (used by tests).
if (process.argv[2] === "--check-leaks") {
  let failed = false;
  for (const f of process.argv.slice(3)) {
    try { checkLeaks(f, readFileSync(f, "utf8")); } catch (e) { console.error(e.message); failed = true; }
  }
  process.exit(failed ? 1 : 0);
}

// ---- shared head, header, footer ----
const moon = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path class="i-moon" d="M13.5 9.6A5.6 5.6 0 0 1 6.4 2.5a5.6 5.6 0 1 0 7.1 7.1Z"/></svg>';
const head = [
  '<meta charset="utf-8">',
  '<meta name="viewport" content="width=device-width, initial-scale=1">',
  '<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)">',
  '<meta name="theme-color" content="#0e0e0e" media="(prefers-color-scheme: dark)">',
  '<link rel="icon" href="/favicon.svg" type="image/svg+xml">',
  '<link rel="icon" href="/favicon-32.png" sizes="32x32" type="image/png">',
  '<link rel="apple-touch-icon" href="/apple-touch-icon.png">',
  '<meta property="og:site_name" content="busboy">',
  '<meta property="og:type" content="website">',
  '<meta property="og:image" content="https://busboy.sh/og.png">',
  '<meta property="og:image:width" content="1200">',
  '<meta property="og:image:height" content="630">',
  '<meta name="twitter:card" content="summary_large_image">',
  '<link rel="stylesheet" href="/assets/site.css">',
  "<script>try{document.documentElement.dataset.theme=localStorage.getItem('bb-theme')||(matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light')}catch(e){}</script>",
].join("\n");
const header = (page) => {
  const cur = (p) => (page === p ? ' aria-current="page"' : "");
  return '<a class="skip" href="#main">Skip to content</a>\n<header class="top"><div class="wrap">\n' +
    '<a class="brand" href="/"><img class="mark-l" src="/assets/mark.svg" alt="" width="22" height="22"><img class="mark-d" src="/assets/mark-dark.svg" alt="" width="22" height="22">busboy</a>\n' +
    '<nav class="nav" aria-label="Main"><a href="/docs/"' + cur("docs") + ">Docs</a><a href=\"/changelog/\"" + cur("changelog") + '>Changelog</a><a class="hide-s" href="https://github.com/burgoa-labs/busboy">GitHub</a>\n' +
    '<button class="iconbtn" id="theme" type="button" aria-label="Switch between light and dark">' + moon + "</button>\n" +
    '<a class="btn pri sm" href="/docs/#install">Install</a></nav>\n</div></header>';
};
const footer = '<footer class="bot"><div class="wrap">\n' +
  '<div><a class="brand" href="/"><img class="mark-l" src="/assets/mark.svg" alt="" width="22" height="22"><img class="mark-d" src="/assets/mark-dark.svg" alt="" width="22" height="22">busboy</a>\n<p>A command-line tool for macOS that cleans up after AI coding agents.</p></div>\n' +
  '<div><h4>Product</h4><ul><li><a href="/docs/">Docs</a></li><li><a href="/changelog/">Changelog</a></li><li><a href="https://github.com/burgoa-labs/busboy">GitHub</a></li></ul></div>\n' +
  '<div><h4>Docs</h4><ul><li><a href="/docs/#quickstart">Quickstart</a></li><li><a href="/docs/#commands">Commands</a></li><li><a href="/docs/#agents">Using with agents</a></li><li><a href="/docs/#safety">Safety and undo</a></li></ul></div>\n' +
  "</div></footer>\n<script src=\"/assets/site.js\" defer></script>";

// ---- markdown, just enough for CHANGELOG ----
function inline(s) {
  const parts = esc(s).split(/(`[^`]+`)/);
  return parts.map((p) => {
    if (/^`[^`]+`$/.test(p)) return "<code>" + p.slice(1, -1) + "</code>";
    return p.replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>").replace(/\[([^\]]+)\]\(([^)]+)\)/g, (_, t, u) => (/^https?:/.test(u) ? '<a href="' + u + '">' + t + "</a>" : t));
  }).join("");
}
function md(src, base = 3) {
  const out = [], L = src.split("\n");
  let para = [], list = null;
  const flushP = () => { if (para.length) out.push("<p>" + inline(para.join(" ")) + "</p>"); para = []; };
  const flushL = () => { if (list) out.push("<" + list.tag + ">" + list.items.map((i) => "<li>" + inline(i) + "</li>").join("") + "</" + list.tag + ">"); list = null; };
  for (let i = 0; i < L.length; i++) {
    const l = L[i];
    if (/^\s*```/.test(l)) {
      flushP(); flushL();
      const body = [];
      for (i++; i < L.length && !/^\s*```/.test(L[i]); i++) body.push(L[i]);
      out.push("<pre><code>" + esc(body.join("\n")) + "</code></pre>");
      continue;
    }
    let m;
    if ((m = l.match(/^(#{3,4}) (.*)/))) { flushP(); flushL(); const n = Math.min(6, base + m[1].length - 3); out.push("<h" + n + ">" + inline(m[2]) + "</h" + n + ">"); continue; }
    if (/^\|/.test(l)) {
      flushP(); flushL();
      const rows = [];
      for (; i < L.length && /^\|/.test(L[i]); i++) if (!/^\|[\s|:-]+\|$/.test(L[i])) rows.push(L[i].replace(/^\||\|$/g, "").split("|").map((c) => c.trim()));
      i--;
      out.push("<table>" + rows.map((r, k) => "<tr>" + r.map((c) => (k ? "<td>" : "<th>") + inline(c) + (k ? "</td>" : "</th>")).join("") + "</tr>").join("") + "</table>");
      continue;
    }
    if ((m = l.match(/^\s*([-*]|\d+\.) (.*)/))) {
      flushP();
      const tag = /\d/.test(m[1]) ? "ol" : "ul";
      if (!list || list.tag !== tag) { flushL(); list = { tag, items: [] }; }
      list.items.push(m[2]);
      continue;
    }
    if (!l.trim()) { flushP(); flushL(); continue; }
    if (list && /^\s+/.test(l)) { list.items[list.items.length - 1] += " " + l.trim(); continue; }
    flushL();
    para.push(l.trim());
  }
  flushP(); flushL();
  return out.join("\n");
}
function sections(src) {
  const out = [];
  let cur = null, fence = false;
  for (const l of src.split("\n")) {
    if (/^\s*```/.test(l)) fence = !fence;
    if (!fence && /^## /.test(l)) { cur = { h: l.slice(3).trim(), body: [] }; out.push(cur); continue; }
    if (!fence && /^# /.test(l)) { cur = null; continue; }
    if (cur) cur.body.push(l);
  }
  return out.map((s) => ({ h: s.h, body: s.body.join("\n").trim() }));
}
function verOf(h) {
  let m = h.match(/\((\d+\.\d+\.\d+|v\d+(?:\.\d+)?)\)/);
  if (m) return m[1];
  m = h.match(/^(\d+\.\d+\.\d+|v\d+(?:\.\d+)?)\b/);
  if (m) return m[1];
  if (/busboy mcp$/.test(h)) return "v4"; // the old README's MCP section (now in CHANGELOG.md) shipped as v4
  if (/^Cleaning: /.test(h)) return "Cleaning"; // shipped without a version number, between v3 and v4
  return null;
}
// Order: 0.x.y releases newest first, then the pre-0.5 versions (v3, then cleaning, then v4.x).
function rank(v) {
  let m = v.match(/^(\d+)\.(\d+)\.(\d+)$/);
  if (m) return 100000 + +m[1] * 10000 + +m[2] * 100 + +m[3];
  if ((m = v.match(/^v(\d+)(?:\.(\d+))?$/))) return +m[1] * 10 + +(m[2] || 0);
  if (v === "Cleaning") return 35; // after v3 (30), before v4 (40)
  return 0;
}
const titleOf = (h) => { const t = h.replace(/\s*\([^)]*\)\s*/g, " ").replace(/^(v\d+(?:\.\d+)?|Cleaning|\d+\.\d+\.\d+)\s*:\s*/, "").trim(); return t.charAt(0).toUpperCase() + t.slice(1); };

function changelog() {
  const notes = redact(readFileSync(join(root, "CHANGELOG.md"), "utf8"));
  const rel = new Map();
  for (const s of sections(notes)) { const v = verOf(s.h); if (v) rel.set(v, { v, title: titleOf(s.h), notes: s.body }); }
  // The site shows only the 1.x releases; older versions stay in CHANGELOG.md.
  const list = [...rel.values()].filter((r) => /^1\./.test(r.v)).sort((a, b) => rank(b.v) - rank(a.v));
  if (!list.length) throw new Error("no 1.x release in CHANGELOG.md");
  const anchor = (v) => (/^v?\d/.test(v) ? "v" + v.replace(/^v/, "").replace(/\./g, "-") : v.toLowerCase());
  const toc = list.map((r) => '<a href="#' + anchor(r.v) + '">' + r.v + "</a>").join("\n");
  const body = list.map((r) =>
    '<section class="rel" id="' + anchor(r.v) + '">\n<h2>' + esc(r.v) + "</h2>\n" +
    '<p class="t">' + inline(r.title) + "</p>\n" + md(r.notes) + "\n</section>").join("\n");
  return "<!doctype html>\n<html lang=\"en\">\n<head>\n<!-- head:start -->\n<!-- head:end -->\n<title>Changelog · busboy</title>\n" +
    '<meta name="description" content="What changed in each busboy release.">\n<meta property="og:title" content="busboy changelog">\n<meta property="og:description" content="What changed in each busboy release.">\n<meta property="og:url" content="https://busboy.sh/changelog/">\n</head>\n<body>\n' +
    "<!-- header:start -->\n<!-- header:end -->\n" +
    '<main id="main" class="doc"><nav class="toc" aria-label="Releases">\n' + toc + '\n</nav>\n<article class="prose">\n<h1>Changelog</h1>\n<p class="lead">Generated from the release notes in CHANGELOG.md. 1.0.0 is the first public release.</p>\n' +
    body + "\n</article></main>\n<!-- footer:start -->\n<!-- footer:end -->\n</body>\n</html>\n";
}

function commands() {
  const top = help();
  const groups = [];
  let g = null, flags = null;
  for (const l of top.split("\n")) {
    let m;
    if ((m = l.match(/^([A-Z][A-Za-z ]+):$/))) { if (m[1] === "Flags") { flags = []; g = null; } else { g = { name: m[1], cmds: [] }; groups.push(g); } continue; }
    if (flags && l.trim()) { flags.push(l); continue; }
    if (flags) { if (flags.length) g = null; continue; }
    if (g && (m = l.match(/^  ([a-z]+)\s+(.+)$/))) g.cmds.push({ name: m[1], short: m[2] });
  }
  if (!groups.length) throw new Error("could not parse busboy help");
  let html = "";
  for (const gr of groups) {
    html += '<div class="cmdgrp"><h3 id="g-' + gr.name.toLowerCase().replace(/\W+/g, "-") + '">' + esc(gr.name) + "</h3>\n";
    for (const c of gr.cmds) {
      const long = redact(help(c.name));
      html += '<details class="cmdref" id="cmd-' + c.name + '"><summary><code>bb ' + c.name + "</code><span>" + esc(c.short) + "</span></summary><pre><code>" + esc(long) + "</code></pre></details>\n";
    }
    html += "</div>\n";
  }
  if (flags) html += "<h3>Global flags</h3>\n<pre><code>" + esc(flags.join("\n")) + "</code></pre>\n";
  return html;
}

const pages = [], scripts = [];
(function walk(d) {
  for (const f of readdirSync(d)) {
    const p = join(d, f);
    if (statSync(p).isDirectory()) walk(p);
    else if (f.endsWith(".html")) pages.push(p);
    else if (f.endsWith(".js")) scripts.push(p);
  }
})(site);
mkdirSync(join(site, "changelog"), { recursive: true });
writeFileSync(join(site, "changelog", "index.html"), changelog());
if (!pages.includes(join(site, "changelog", "index.html"))) pages.push(join(site, "changelog", "index.html"));
const cmdHTML = commands();
for (const p of scripts) checkLeaks("site/" + relative(site, p), readFileSync(p, "utf8"));
for (const p of pages) {
  const rel = relative(site, p);
  const page = rel.startsWith("docs") ? "docs" : rel.startsWith("changelog") ? "changelog" : "home";
  let h = readFileSync(p, "utf8");
  h = fill(h, "head", head);
  h = fill(h, "header", header(page));
  h = fill(h, "footer", footer);
  if (page === "docs") h = fill(h, "commands", cmdHTML);
  checkLeaks("site/" + rel, h);
  writeFileSync(p, h);
  console.log("wrote site/" + rel);
}
