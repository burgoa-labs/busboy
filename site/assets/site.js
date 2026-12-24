/* busboy.sh: theme, copy, install tabs, the demo loop, and the three "Up close" views. No network calls. */
(function () {
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var esc = function (s) { return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;"); };

  // theme
  var tb = $("#theme");
  if (tb) tb.addEventListener("click", function () {
    var d = document.documentElement, t = d.dataset.theme === "dark" ? "light" : "dark";
    d.dataset.theme = t;
    try { localStorage.setItem("bb-theme", t); } catch (e) {}
  });

  // copy buttons: data-copy="#id" copies that element's text
  $$("[data-copy]").forEach(function (b) {
    b.addEventListener("click", function () {
      var t = $(b.getAttribute("data-copy")).textContent;
      var done = function () { b.classList.add("done"); var o = b.getAttribute("aria-label"); b.setAttribute("aria-label", "Copied"); if (b.dataset.label) b.textContent = "Copied"; setTimeout(function () { b.classList.remove("done"); b.setAttribute("aria-label", o); if (b.dataset.label) b.textContent = b.dataset.label; }, 1400); };
      if (navigator.clipboard) navigator.clipboard.writeText(t).then(done, done); else done();
    });
  });

  // install tabs (hero and footer CTA share one choice)
  var CMDS = {
    brew: "brew install burgoa-labs/tap/busboy",
    curl: "curl -fsSL https://busboy.sh/install | sh",
    go: "go install github.com/burgoa-labs/busboy/cmd/busboy@latest"
  };
  function pickInstall(k) {
    $$("[data-inst]").forEach(function (b) { b.setAttribute("aria-selected", String(b.dataset.inst === k)); });
    $$(".inst-cmd").forEach(function (c) { c.textContent = CMDS[k]; });
  }
  $$("[data-inst]").forEach(function (b) { b.addEventListener("click", function () { pickInstall(b.dataset.inst); }); });

  // docs toc highlight
  var toc = $(".toc");
  if (toc && "IntersectionObserver" in window) {
    var links = {};
    $$("a[href^='#']", toc).forEach(function (a) { links[a.getAttribute("href").slice(1)] = a; });
    var io = new IntersectionObserver(function (es) {
      es.forEach(function (e) { if (e.isIntersecting && links[e.target.id]) { $$("a", toc).forEach(function (a) { a.classList.remove("on"); }); links[e.target.id].classList.add("on"); } });
    }, { rootMargin: "-70px 0px -70% 0px" });
    Object.keys(links).forEach(function (id) { var el = document.getElementById(id); if (el) io.observe(el); });
  }
  // open a command's details when its anchor is linked
  function openHash() { var el = location.hash && document.getElementById(location.hash.slice(1)); if (el && el.tagName === "DETAILS") el.open = true; }
  window.addEventListener("hashchange", openHash); openHash();

  // ---------- the demo loop ----------
  var L = $("#left"), R = $("#right");
  if (L && R && window.BB_OUT) demo();

  function demo() {
    var OUT = window.BB_OUT;
    var badge = $("#badge-t"), ltitle = $("#ltitle");
    var dots = $$("#dots button"), pauseBtn = $("#pause"), prevBtn = $("#prev"), nextBtn = $("#next");
    var run = 0, paused = false, cur = 0, reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
    var STEPS = ["agent", "now", "scan", "rm", "undo", "end"];
    var RM = "bb rm ~/Library/Caches/ms-playwright ~/Library/Caches/Homebrew --yes";

    function Stop() {}
    function wait(ms, my, fast) {
      return new Promise(function (res, rej) {
        if (fast) return res();
        var left = ms;
        (function tick() {
          if (my !== run) return rej(new Stop());
          if (!paused) left -= 50;
          if (left <= 0) return res();
          setTimeout(tick, 50);
        })();
      });
    }
    function line(el, html, cls) { var s = document.createElement("span"); s.className = "row" + (cls ? " " + cls : ""); s.innerHTML = html; el.appendChild(s); el.scrollTop = el.scrollHeight; return s; }
    function prompt(el) { return line(el, '<span class="ok">➜</span> <span class="cy">web-app</span> <span class="t"></span>', "cur"); }
    async function type(el, text, my, fast) {
      var p = prompt(el), t = p.querySelector(".t");
      if (fast) { t.textContent = text; p.classList.remove("cur"); return; }
      await wait(350, my);
      for (var i = 1; i <= text.length; i++) { t.textContent = text.slice(0, i); await wait(text.length > 40 ? 18 : 45, my); }
      await wait(300, my);
      p.classList.remove("cur");
    }
    function out(el, text, cls) { text.split("\n").forEach(function (l) { line(el, esc(l) || " ", cls); }); }

    var AGENT = [
      ["Finding existing billing and checkout code", '$ grep -rln "checkout\\|billing" src --include=*.tsx | head -20'],
      ["Setting up a worktree for this task", "$ git worktree add .worktrees/agent-billing -b agent/billing"],
      ["Installing Stripe", "$ npm install stripe @stripe/stripe-js"],
      ["Write(app/billing/page.tsx)", "Wrote 118 lines to app/billing/page.tsx"],
      ["Checking the build", "$ npm run build"],
      ["Opening a pull request", "$ gh pr create --fill"]
    ];
    function resetPanes() {
      L.innerHTML = '<div class="cc-head"><div class="cc-logo">✻</div><div><span class="b">Claude Code</span> <span class="dim">v2.1.346</span><br><span class="dim">Opus 5.5 · Claude Pro</span><br><span class="dim">~/code/web-app</span></div></div>';
      R.innerHTML = "";
      line(R, '<span class="dim">Last login: Mon Jan  5 10:00 on ttys000</span>');
      ltitle.textContent = "web-app — claude";
      if (badge) badge.textContent = "6.4 GB to review";
    }
    var PH = {
      agent: async function (my, fast) {
        await wait(900, my, fast);
        line(L, '<span class="dim">❯</span> add a billing page with stripe checkout');
        ltitle.textContent = "Billing page with Stripe checkout — claude";
        for (var i = 0; i < AGENT.length; i++) {
          await wait(800, my, fast);
          line(L, '<span class="step-dot">●</span> ' + esc(AGENT[i][0]));
          line(L, '<span class="dim">  ⎿ ' + esc(AGENT[i][1]) + "</span>");
        }
        await wait(800, my, fast);
        line(L, '<span class="step-dot w">●</span> Added /billing with Stripe Checkout. The build passes, and PR #42 is ready for review.');
        await wait(1200, my, fast);
      },
      now: async function (my, fast) { await type(R, "bb now", my, fast); out(R, OUT.now); await wait(3200, my, fast); },
      scan: async function (my, fast) { await type(R, "bb scan", my, fast); out(R, OUT.scan); await wait(3200, my, fast); },
      rm: async function (my, fast) {
        await type(R, RM, my, fast);
        line(R, '<span class="ok">✅ Moved 2 items (3.0 GB) to holding.</span> Run <span class="cy">busboy empty</span> to free the space, or <span class="cy">busboy restore</span> to undo.');
        if (badge) badge.textContent = "3.0 GB in holding";
        await wait(2600, my, fast);
      },
      undo: async function (my, fast) {
        await type(R, "bb undo", my, fast);
        line(R, '<span class="ok">↩️ restored</span> ~/Library/Caches/ms-playwright');
        line(R, '<span class="ok">↩️ restored</span> ~/Library/Caches/Homebrew');
        line(R, '<span class="dim">Undid batch 20260105T100000Z.</span>');
        if (badge) badge.textContent = "6.4 GB to review";
        await wait(2600, my, fast);
      },
      end: async function (my, fast) { prompt(R); await wait(4000, my, fast); }
    };
    function mark(i) {
      cur = i;
      dots.forEach(function (d, k) { d.setAttribute("aria-current", String(k === i)); });
      prevBtn.disabled = i === 0;
      nextBtn.disabled = i === STEPS.length - 1;
    }
    async function go(from) {
      var my = ++run;
      resetPanes();
      try {
        for (var i = 0; i < from; i++) await PH[STEPS[i]](my, true);
        for (var j = from; j < STEPS.length; j++) { mark(j); await PH[STEPS[j]](my, reduce && j < STEPS.length - 1 ? false : false); }
        if (my === run) go(0);
      } catch (e) { if (!(e instanceof Stop)) throw e; }
    }
    function setPaused(p) {
      paused = p;
      pauseBtn.setAttribute("aria-label", p ? "Play" : "Pause");
      pauseBtn.innerHTML = p ? '<svg viewBox="0 0 12 12"><path d="M3 1.5v9l7.5-4.5z" fill="currentColor"/></svg>' : '<svg viewBox="0 0 12 12"><path d="M3 1.5h2v9H3zM7 1.5h2v9H7z" fill="currentColor"/></svg>';
    }
    dots.forEach(function (d, k) { d.addEventListener("click", function () { go(k); }); });
    prevBtn.addEventListener("click", function () { go(Math.max(0, cur - 1)); });
    nextBtn.addEventListener("click", function () { go(Math.min(STEPS.length - 1, cur + 1)); });
    pauseBtn.addEventListener("click", function () { setPaused(!paused); });

    // take over: the right terminal answers a few commands with sample output
    var input = $("#take"), menu = $("#menu");
    var TAKE = {
      "bb now": function () { out(R, OUT.now); },
      "bb scan": function () { out(R, OUT.scan); },
      "bb stats": function () { out(R, OUT.stats); },
      "bb help": function () { out(R, OUT.help); },
      "bb map": function () { out(R, "bb map opens the treemap here; o opens it in the browser. A sample one is just below."); var m = $("#map"); if (m) setTimeout(function () { m.scrollIntoView({ behavior: "smooth" }); }, 600); }
    };
    TAKE["busboy now"] = TAKE["bb now"]; TAKE["busboy scan"] = TAKE["bb scan"]; TAKE["busboy stats"] = TAKE["bb stats"]; TAKE["busboy help"] = TAKE["bb help"]; TAKE["bb review"] = TAKE["bb scan"]; TAKE.help = TAKE["bb help"];
    function takeover(cmd) {
      cmd = cmd.trim().replace(/\s+/g, " ");
      if (!cmd) return;
      run++; setPaused(true);
      var p = prompt(R); p.querySelector(".t").textContent = cmd; p.classList.remove("cur");
      if (cmd === "clear") { R.innerHTML = ""; }
      else if (TAKE[cmd]) TAKE[cmd]();
      else out(R, "This demo knows bb now, bb scan, bb stats, bb map and bb help.", "dim");
      prompt(R);
    }
    input.addEventListener("keydown", function (e) { if (e.key === "Enter") { takeover(input.value); input.value = ""; } });
    input.addEventListener("focus", function () { setPaused(true); run++; });
    $("#send").addEventListener("click", function () { takeover(input.value); input.value = ""; });
    $("#cmds").addEventListener("click", function () { menu.classList.toggle("open"); $("#cmds").setAttribute("aria-expanded", String(menu.classList.contains("open"))); });
    $$("button", menu).forEach(function (b) { b.addEventListener("click", function () { menu.classList.remove("open"); takeover(b.textContent); }); });
    document.addEventListener("click", function (e) { if (!e.target.closest(".take")) menu.classList.remove("open"); });

    if ("IntersectionObserver" in window) {
      var started = false;
      new IntersectionObserver(function (es) { if (es[0].isIntersecting && !started) { started = true; go(0); } }).observe($("#stage"));
    } else go(0);
    if (reduce) setPaused(true);
  }

  // ---------- review card ----------
  var rv = $("#review");
  if (rv) (function () {
    var items = [
      { p: "~/Library/Caches/ms-playwright", s: 1.8e9, d: "App caches · Playwright downloads its browsers again", on: true },
      { p: "~/Library/Caches/Homebrew", s: 1.2e9, d: "App caches · Category caches.user is set to review" },
      { p: "~/code/side-project/node_modules", s: 520.0e6, d: "Stale node_modules · reinstall needed, on purpose only" },
      { p: "~/.codex/sessions/2026/01/05", s: 12.0e6, d: "Codex session transcripts" }
    ];
    var held = [], tab = "review";
    var list = $("ul", rv), foot = $(".ft span", rv), btn = $(".ft button", rv), tabs = $$(".seg button", rv.closest(".win"));
    function gb(b) { return b >= 1e9 ? (b / 1e9).toFixed(1) + " GB" : (b / 1e6).toFixed(1) + " MB"; }
    function draw() {
      tabs.forEach(function (t) { t.setAttribute("aria-selected", String(t.dataset.t === tab)); if (t.dataset.t === "holding") t.textContent = "Holding (" + (24 + held.length) + ")"; });
      if (tab === "review") {
        list.innerHTML = items.map(function (it, i) { return '<li role="checkbox" tabindex="0" aria-checked="' + !!it.on + '" data-i="' + i + '"><span class="ck"></span><span><span class="p">' + esc(it.p) + "</span><small>" + esc(it.d) + '</small></span><span class="s">' + gb(it.s) + "</span></li>"; }).join("") || '<li style="display:block;color:#8d8d8d">Nothing left to review.</li>';
        var on = items.filter(function (x) { return x.on; }), sum = on.reduce(function (a, x) { return a + x.s; }, 0);
        foot.textContent = on.length + " of " + items.length + " picked, " + gb(sum);
        btn.hidden = false; btn.disabled = !on.length; btn.textContent = "Move to holding";
      } else {
        list.innerHTML = held.map(function (it) { return '<li style="grid-template-columns:1fr auto"><span><span class="p">' + esc(it.p) + "</span><small>Moved just now · bb undo puts it back</small></span><span class=\"s\">" + gb(it.s) + "</span></li>"; }).join("") +
          '<li style="grid-template-columns:1fr auto"><span><span class="p">20260105T100500Z</span><small>Batch · from an earlier bb clean</small></span><span class="s"></span></li>' +
          '<li style="grid-template-columns:1fr auto"><span><span class="p">20260105T101000Z</span><small>Batch · expires after 14 days</small></span><span class="s"></span></li>';
        foot.textContent = "Nothing is deleted until bb empty.";
        btn.textContent = "Undo"; btn.disabled = !held.length; btn.hidden = false;
      }
    }
    list.addEventListener("click", function (e) { var li = e.target.closest("li[data-i]"); if (!li) return; var it = items[+li.dataset.i]; it.on = !it.on; draw(); });
    list.addEventListener("keydown", function (e) { if (e.key === " " || e.key === "Enter") { var li = e.target.closest("li[data-i]"); if (li) { e.preventDefault(); items[+li.dataset.i].on = !items[+li.dataset.i].on; draw(); var n = list.querySelector('[data-i="' + li.dataset.i + '"]'); if (n) n.focus(); } } });
    btn.addEventListener("click", function () {
      if (tab === "review") { var on = items.filter(function (x) { return x.on; }); items = items.filter(function (x) { return !x.on; }); on.forEach(function (x) { x.on = false; }); held = on.concat(held); tab = "holding"; }
      else { items = held.concat(items); held = []; tab = "review"; }
      draw();
    });
    tabs.forEach(function (t) { t.addEventListener("click", function () { tab = t.dataset.t; draw(); }); });
    draw();
  })();

  // ---------- agent card ----------
  var chat = $("#chat");
  if (chat) (function () {
    var msgs = $(".msgs", chat);
    var A = {
      q1: ["storage", "Your home folder is 82.0 GB. Library is the biggest at 42.9 GB (Application Support 18.0 GB, Containers 10.5 GB, Caches 5.9 GB), then code at 19.5 GB. 132.5 GB of 494.4 GB is free, and 6.4 GB needs review, mostly <code>~/Library/Caches/ms-playwright</code> (1.8 GB)."],
      q2: ["scan", "Not this one. <code>~/code/myapp-worktrees/feature-x</code> (1.9 GB) is kept: its pull request is still open. busboy only offers a worktree when every commit is on a remote and nothing is uncommitted."],
      q3: ["clean_plan", "I can't. busboy's MCP tools are read-only, so I can only show the plan: <code>bb rm ~/Library/Caches/ms-playwright</code> would move 1.8 GB to holding, and <code>bb undo</code> puts it back. You run it."]
    };
    $$(".chips button", chat).forEach(function (b) {
      b.addEventListener("click", function () {
        var e = $(".empty", msgs); if (e) e.remove();
        var u = document.createElement("div"); u.className = "u"; u.textContent = b.textContent; msgs.appendChild(u);
        var a = document.createElement("div"); a.className = "a"; a.innerHTML = '<div class="tool">⏺ busboy · ' + A[b.dataset.q][0] + " (read-only)</div>…"; msgs.appendChild(a);
        msgs.scrollTop = msgs.scrollHeight;
        setTimeout(function () { a.innerHTML = '<div class="tool">⏺ busboy · ' + A[b.dataset.q][0] + " (read-only)</div>" + A[b.dataset.q][1]; msgs.scrollTop = msgs.scrollHeight; }, 500);
      });
    });
  })();

  // ---------- treemap (sample bb map of a home folder; sizes in GB) ----------
  var tm = $("#tm");
  if (tm) (function () {
    var T = [
      ["Library/Application Support", 18.0, "nt", "App data. busboy shows it, but it isn't a cache, so it is never offered."],
      ["code · other projects", 14.0, "nt", "Your projects. Worktrees, build output and node_modules inside get their own verdicts."],
      ["Library/Containers/com.docker.docker", 8.0, "nt", "Docker Desktop's disk image. bb docker shows what Docker could reclaim; busboy never touches Docker's files."],
      ["Documents", 6.0, "nt", "Your files. Not touched."],
      ["Library · other", 4.3, "nt", "Logs and smaller Library folders."],
      ["Library/Developer/Xcode/DerivedData", 4.2, "nt", "Xcode build data. No busboy rule covers it, so it is never offered."],
      ["Downloads", 3.8, "nt", "Old downloads are report only: busboy never offers to remove them."],
      ["code/web-app", 3.1, "nt", "Main checkout of a repo (never cleaned)."],
      ["Library/Caches · other", 2.88, "rv", "Smaller app caches, set to review."],
      ["Library/Containers · other", 2.5, "nt", "Sandboxed app data. Not touched."],
      ["everything else", 2.4, "nt", "40 smaller items at the top of the home folder."],
      ["code/myapp-worktrees/feature-x", 1.9, "kp", "A git worktree. Kept: its pull request is still open."],
      ["Library/Caches/ms-playwright", 1.8, "rv", "Playwright's browser downloads. Category caches.user is set to review, so you decide."],
      ["go", 1.6, "nt", "Go modules and binaries."],
      [".busboy/holding", 1.5, "ho", "24 items in 2 batches. bb undo puts the newest batch back; only bb empty frees the space."],
      [".cache", 1.4, "nt", "Tool caches without a busboy rule yet."],
      [".local", 1.3, "nt", "Local installs and data. Not touched."],
      ["Library/Caches/Homebrew", 1.2, "rv", "Homebrew's download cache. Category caches.user is set to review."],
      [".codex", 0.6, "nt", "Codex data. Session transcripts inside are review; config and auth are never listed."],
      ["code/side-project/node_modules", 0.52, "rv", "Stale node_modules: the project has been idle for 30 days. A reinstall brings it back, so it goes only on purpose."],
      [".npm", 0.5, "kp", "~/.npm/_cacache (310 MB) is kept: 6 running processes are using it."],
      [".claude", 0.5, "nt", "Claude Code data. Caches inside are safe to clear when the app is closed."]
    ];
    var side = $("#why");
    function squarify(items, x, y, w, h, out) {
      if (!items.length) return;
      var total = items.reduce(function (a, b) { return a + b.v; }, 0);
      var scale = w * h / total, row = [], rest = items.slice();
      var short = Math.min(w, h);
      function worst(r, s) { var sum = 0, mx = 0, mn = Infinity; r.forEach(function (i) { var a = i.v * scale; sum += a; mx = Math.max(mx, a); mn = Math.min(mn, a); }); return Math.max(s * s * mx / (sum * sum), sum * sum / (s * s * mn)); }
      while (rest.length) { var nx = row.concat([rest[0]]); if (!row.length || worst(nx, short) <= worst(row, short)) { row = nx; rest.shift(); } else break; }
      var rs = row.reduce(function (a, b) { return a + b.v; }, 0) * scale;
      if (w >= h) { var cw = rs / h, cy = y; row.forEach(function (i) { var ih = i.v * scale / cw; out.push({ it: i, x: x, y: cy, w: cw, h: ih }); cy += ih; }); squarify(rest, x + cw, y, w - cw, h, out); }
      else { var ch = rs / w, cx = x; row.forEach(function (i) { var iw = i.v * scale / ch; out.push({ it: i, x: cx, y: y, w: iw, h: ch }); cx += iw; }); squarify(rest, x, y + ch, w, h - ch, out); }
    }
    function draw() {
      var W = tm.clientWidth, H = tm.clientHeight, out = [];
      squarify(T.map(function (t, i) { return { v: t[1], i: i }; }), 0, 0, W, H, out);
      tm.innerHTML = out.map(function (r, k) {
        var t = T[r.it.i];
        return '<div class="tile ' + t[2] + (t[2] === "nt" ? " n" + (k % 3 + 1) : "") + '" role="button" tabindex="0" data-i="' + r.it.i + '" style="left:' + r.x + "px;top:" + r.y + "px;width:" + r.w + "px;height:" + r.h + 'px" aria-label="' + esc(t[0]) + ", " + t[1] + ' GB">' +
          (r.w > 46 && r.h > 26 ? "<span>" + esc(t[0]) + "</span><span><em>" + t[1].toFixed(1) + " GB</em></span>" : "") + "</div>";
      }).join("");
    }
    var NAME = { rv: "Needs review", kp: "Protected", ho: "In holding", nt: "Not touched" };
    function pick(el) {
      $$(".tile", tm).forEach(function (t) { t.classList.remove("sel"); });
      el.classList.add("sel");
      var t = T[+el.dataset.i];
      side.innerHTML = "<b>~/" + esc(t[0]) + "</b><p>" + t[1].toFixed(1) + " GB · " + NAME[t[2]] + "</p><p>" + esc(t[3]) + "</p>";
    }
    tm.addEventListener("click", function (e) { var el = e.target.closest(".tile"); if (el) pick(el); });
    tm.addEventListener("keydown", function (e) { if (e.key === "Enter" || e.key === " ") { var el = e.target.closest(".tile"); if (el) { e.preventDefault(); pick(el); } } });
    draw();
    var rt; window.addEventListener("resize", function () { clearTimeout(rt); rt = setTimeout(draw, 120); });
  })();
})();
