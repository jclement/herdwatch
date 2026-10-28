// herdwatch-gui page. It only reads: frames come from /api/state, and the
// one thing it writes is its own preferences to /api/prefs.
"use strict";

const THEMES = [
  { id: "lcars", name: "LCARS" },
  { id: "dusk", name: "Dusk" },
  { id: "paper", name: "Paper" },
  { id: "phosphor", name: "Phosphor" },
];
const GROUPS = [
  { id: "attn", label: "needs you" },
  { id: "working", label: "working" },
  { id: "idle", label: "idle" },
];
const STATE_LABEL = { blocked: "blocked", working: "working", done: "done", idle: "idle" };

const $ = (id) => document.getElementById(id);
const prefs = { theme: document.documentElement.dataset.theme || "lcars", sort: "", hideIdle: false };
let last = null;
// ?theme= picks a theme for this page only (screenshots); it is not saved.
const params = new URLSearchParams(location.search);
const urlTheme = params.get("theme");
// ?once=1 draws one frame and stops: a headless browser waits for the network
// to go quiet before it takes a screenshot, and a long-poll never does.
const once = params.get("once") === "1";

// ---------- preferences ----------

function savePrefs() {
  if (urlTheme) return;
  try { localStorage.setItem("herdwatch.theme", prefs.theme); } catch (e) {}
  fetch("/api/prefs", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(prefs),
  }).catch(() => {});
}

async function loadPrefs() {
  try {
    const r = await fetch("/api/prefs");
    const p = await r.json();
    if (p.theme && THEMES.some((t) => t.id === p.theme)) prefs.theme = p.theme;
    if (urlTheme && THEMES.some((t) => t.id === urlTheme)) prefs.theme = urlTheme;
    prefs.sort = p.sort || "";
    prefs.hideIdle = !!p.hideIdle;
  } catch (e) {}
  applyPrefs();
}

function applyPrefs() {
  document.documentElement.dataset.theme = prefs.theme;
  try { localStorage.setItem("herdwatch.theme", prefs.theme); } catch (e) {}
  for (const b of document.querySelectorAll("[data-sort]")) b.classList.toggle("on", b.dataset.sort === prefs.sort);
  for (const b of document.querySelectorAll("[data-theme-id]")) b.classList.toggle("on", b.dataset.themeId === prefs.theme);
  $("idle-toggle").classList.toggle("on", !prefs.hideIdle);
  if (last) render(last);
}

function setTheme(id) { prefs.theme = id; applyPrefs(); savePrefs(); }
function cycleSort() {
  const order = ["", "cpu", "mem"];
  prefs.sort = order[(order.indexOf(prefs.sort) + 1) % order.length];
  applyPrefs(); savePrefs();
}
function toggleIdle() { prefs.hideIdle = !prefs.hideIdle; applyPrefs(); savePrefs(); }

function buildControls() {
  const box = $("themes");
  for (const t of THEMES) {
    const b = document.createElement("button");
    b.dataset.themeId = t.id;
    b.title = t.name + " theme (t)";
    b.innerHTML = `<i class="swatch swatch-${t.id}"></i><span>${t.name}</span>`;
    b.onclick = () => setTheme(t.id);
    box.appendChild(b);
  }
  for (const b of document.querySelectorAll("[data-sort]")) {
    b.onclick = () => { prefs.sort = b.dataset.sort; applyPrefs(); savePrefs(); };
  }
  $("idle-toggle").onclick = toggleIdle;
  document.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "t") {
      const i = THEMES.findIndex((t) => t.id === prefs.theme);
      setTheme(THEMES[(i + 1) % THEMES.length].id);
    } else if (e.key === "s") cycleSort();
    else if (e.key === "i") toggleIdle();
  });
}

// ---------- helpers ----------

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

// set changes text only when it differs, so unchanged cells are left alone.
function set(node, text) {
  text = text == null ? "" : String(text);
  if (node.textContent !== text) node.textContent = text;
}

function level(pct) {
  if (pct >= 85) return "hot";
  if (pct >= 60) return "warm";
  return "ok";
}

function pct(x) { return Math.max(0, Math.min(100, x)); }

function fmtCPU(c) {
  if (c <= 0) return "·";
  return c < 10 ? c.toFixed(1) : Math.round(c).toString();
}

function spark(svg, hist) {
  const line = svg.querySelector(".line"), area = svg.querySelector(".area");
  if (!hist || hist.length < 2) { line.setAttribute("d", ""); area.setAttribute("d", ""); return; }
  const n = Math.min(hist.length, 120), h = hist.slice(-n);
  const step = 120 / (n - 1);
  let d = "";
  h.forEach((v, i) => { d += (i ? "L" : "M") + (i * step).toFixed(2) + "," + (31 - pct(v) * 0.3).toFixed(2); });
  line.setAttribute("d", d);
  area.setAttribute("d", d + `L120,32L0,32Z`);
}

function stacked(bar, parts) {
  const segs = bar.children;
  let used = 0;
  parts.forEach((p, i) => {
    const w = Math.min(pct(p), 100 - used);
    used += w;
    segs[i].style.width = w + "%";
  });
}

// ---------- header ----------

function header(v) {
  set($("host"), v.host + (v.herdr ? " · herdr " + v.herdr : ""));
  $("demo").hidden = !v.demo;
  set($("clock"), v.at);
  document.title = attnCount(v) ? `(${attnCount(v)}) herdwatch · ${v.host}` : `herdwatch · ${v.host}`;

  const c = v.counts || {};
  const chips = [
    ["blocked", c.blocked], ["stalled", c.stalled], ["working", c.working], ["done", c.done], ["idle", c.idle],
  ].filter(([, n]) => n);
  const box = $("counts");
  box.replaceChildren(...chips.map(([k, n]) => {
    const s = el("span", "chip st-" + k);
    s.append(el("b", "", n), el("span", "", k));
    return s;
  }));

  const cpu = $("cpu");
  stacked(cpu.querySelector(".bar"), [v.cpu.agents, v.cpu.services, v.cpu.other]);
  const cv = cpu.querySelector(".m-value");
  set(cv, Math.round(v.cpu.total) + "%");
  cv.dataset.level = level(v.cpu.total);
  spark(cpu.querySelector(".spark"), v.cpu.history);
  set(cpu.querySelector(".m-extra"), `load ${v.cpu.load1.toFixed(2)} / ${v.cpu.cpus}`);

  const mem = $("mem");
  stacked(mem.querySelector(".bar"), [v.mem.agents, v.mem.services, v.mem.other]);
  const mv = mem.querySelector(".m-value");
  set(mv, `${v.mem.used} / ${v.mem.total}`);
  mv.dataset.level = level(v.mem.usedPct);
  spark(mem.querySelector(".spark"), v.mem.history);
  set(mem.querySelector(".m-extra"), Math.round(v.mem.usedPct) + "% used");

  const lg = $("legend");
  set(lg.querySelector('[data-k="agents"]'), v.mem.agentsSize);
  set(lg.querySelector('[data-k="services"]'), v.mem.servicesSize);
  set(lg.querySelector('[data-k="other"]'), v.mem.otherSize);
  const sw = lg.querySelector('[data-k="swap"]');
  if (v.mem.swapTotal) {
    sw.hidden = false;
    sw.innerHTML = `swap <span class="mini" data-level="${level(v.mem.swapPct)}"><i style="width:${pct(v.mem.swapPct)}%"></i></span> ${v.mem.swapUsed} / ${v.mem.swapTotal}`;
  } else sw.hidden = true;

  const err = $("error");
  err.hidden = !v.err;
  set(err, v.err ? "herdr could not be read: " + v.err : "");

  set($("foot-info"), `${v.host} · every ${v.interval} · stalled after ${v.stallAfter}`);
  rail(v);
}

// The LCARS rail: a column of coloured blocks, each carrying a live figure.
function rail(v) {
  const c = v.counts || {};
  const blocks = [
    ["agents", v.agents.length],
    ["needs you", attnCount(v)],
    ["working", c.working || 0],
    ["cpu", Math.round(v.cpu.total) + "%"],
    ["mem", Math.round(v.mem.usedPct) + "%"],
    ["load", v.cpu.load1.toFixed(1)],
    ["services", v.services.length],
  ];
  const r = $("rail");
  if (r.children.length !== blocks.length) {
    r.replaceChildren(...blocks.map((_, i) => {
      const b = el("div", "rail-block rb" + i);
      b.append(el("span", "rb-label"), el("b", "rb-value"));
      return b;
    }));
    r.append(el("div", "rail-fill"));
  }
  blocks.forEach(([label, value], i) => {
    set(r.children[i].firstChild, label);
    set(r.children[i].lastChild, value);
  });
}

// ---------- needs you ----------

function attnItems(v) {
  const done = v.attention.filter((a) => a.kind === "done");
  if (done.length < 3) return v.attention;
  const rest = v.attention.filter((a) => a.kind !== "done");
  rest.push({ kind: "done", who: `${done.length} agents`, where: "", text: done.map((a) => a.who).join(", "), age: done[0].age });
  return rest;
}

function attnCount(v) { return v.attention.length; }

function attention(v) {
  const items = attnItems(v);
  set($("attn-n"), v.attention.length || "");
  const ul = $("attn");
  if (!items.length) {
    ul.replaceChildren(el("li", "empty", "nothing waiting"));
    return;
  }
  ul.replaceChildren(...items.map((a) => {
    const li = el("li", "attn-item k-" + a.kind);
    li.append(el("span", "badge", a.kind), el("span", "who", a.who), el("span", "where", a.where),
      el("span", "text", a.text), el("span", "age", a.age));
    return li;
  }));
}

// ---------- agents ----------

const rowNodes = new Map();

function ordered(agents) {
  const by = prefs.sort;
  const out = [];
  for (const g of GROUPS) {
    let rows = agents.filter((a) => a.group === g.id);
    if (by === "cpu") rows.sort((a, b) => b.cpu - a.cpu || a.order - b.order);
    else if (by === "mem") rows.sort((a, b) => b.rss - a.rss || a.order - b.order);
    else rows.sort((a, b) => a.order - b.order);
    out.push({ group: g, rows });
  }
  return out;
}

function stateOf(a) {
  if (a.stalled) return "stalled";
  if (a.offer && a.status !== "working") return "asks";
  return a.status;
}

function makeRow() {
  const r = el("div", "row");
  for (const c of ["state", "kind", "ws", "name", "repo", "age", "cpu", "mem", "task", "doing"]) {
    const cell = el("span", "c-" + c);
    if (c === "cpu") cell.innerHTML = `<span class="mini"><i></i></span><b></b>`;
    if (c === "state") cell.innerHTML = `<span class="pill"></span>`;
    r.appendChild(cell);
  }
  return r;
}

function fillRow(r, a, prev) {
  const st = stateOf(a);
  r.className = "row st-" + st + (a.focused ? " focused" : "");
  const [cState, cKind, cWs, cName, cRepo, cAge, cCPU, cMem, cTask, cDoing] = r.children;
  set(cState.firstChild, STATE_LABEL[st] || st);
  set(cKind, a.kind);
  cKind.title = a.agent;
  // A repeated workspace reads as a ditto, as in the TUI.
  set(cWs, prev && prev.workspace === a.workspace ? "″" : a.workspace);
  cWs.title = a.workspace;
  set(cName, a.name);
  cName.title = a.name;
  const repo = a.repo ? a.repo + (a.branch ? "@" + a.branch : "") : "";
  set(cRepo, repo);
  cRepo.title = repo;
  set(cAge, a.age);
  const bar = cCPU.firstChild.firstChild;
  bar.style.width = pct(a.cpu) + "%";
  cCPU.firstChild.dataset.level = a.cpu >= 100 ? "hot" : a.cpu >= 50 ? "warm" : "ok";
  set(cCPU.lastChild, fmtCPU(a.cpu));
  set(cMem, a.mem);
  cMem.classList.toggle("big", a.rss >= 1 << 30);
  set(cTask, a.title);
  cTask.title = a.title;
  set(cDoing, a.doing);
  cDoing.title = a.doing;
}

function agents(v) {
  const box = $("agents");
  set($("agents-n"), v.agents.length || "");
  set($("agents-sort"), prefs.sort ? "by " + prefs.sort : "");

  // FLIP: remember where every row was, rearrange, then animate from there.
  const before = new Map();
  for (const [id, node] of rowNodes) before.set(id, node.getBoundingClientRect().top);

  const want = [];
  const seen = new Set();
  let hidden = 0;
  for (const { group, rows } of ordered(v.agents)) {
    if (!rows.length) continue;
    let head = box.querySelector(`[data-group="${group.id}"]`);
    if (!head) {
      head = el("div", "group-head");
      head.dataset.group = group.id;
      head.append(el("span", "g-label"), el("span", "g-n"));
    }
    set(head.firstChild, group.label);
    set(head.lastChild, rows.length);
    want.push(head);
    if (group.id === "idle" && prefs.hideIdle) { hidden = rows.length; continue; }
    let prev = null;
    for (const a of rows) {
      let r = rowNodes.get(a.id);
      const fresh = !r;
      if (fresh) { r = makeRow(); rowNodes.set(a.id, r); r.classList.add("enter"); }
      fillRow(r, a, prev);
      if (fresh) r.classList.add("enter");
      seen.add(a.id);
      want.push(r);
      prev = a;
    }
  }
  if (hidden) {
    let note = box.querySelector(".hidden-note");
    if (!note) note = el("div", "hidden-note");
    set(note, `${hidden} idle agents hidden · press i to show`);
    want.push(note);
  }
  if (!v.agents.length) want.push(box.querySelector(".empty") || el("div", "empty", v.err ? "" : "no agents in herdr"));

  for (const [id, node] of rowNodes) if (!seen.has(id)) { node.remove(); rowNodes.delete(id); }
  // Put nodes in order, moving only those out of place.
  want.forEach((node, i) => { if (box.children[i] !== node) box.insertBefore(node, box.children[i] || null); });
  while (box.children.length > want.length) box.lastChild.remove();

  for (const [id, node] of rowNodes) {
    if (node.classList.contains("enter")) {
      requestAnimationFrame(() => node.classList.remove("enter"));
      continue;
    }
    const was = before.get(id);
    if (was === undefined) continue;
    const dy = was - node.getBoundingClientRect().top;
    if (Math.abs(dy) < 1) continue;
    node.style.transition = "none";
    node.style.transform = `translateY(${dy}px)`;
    requestAnimationFrame(() => {
      node.style.transition = "";
      node.style.transform = "";
    });
  }
}

// ---------- services and processes ----------

function hotRows(box, items, cols, empty) {
  if (!items.length) { box.replaceChildren(el("div", "empty", empty)); return; }
  box.replaceChildren(...items.map((h) => {
    const r = el("div", "tbl" + (h.runaway ? " runaway" : ""));
    for (const c of cols) {
      if (c === "cpu") {
        const cell = el("span", "c-cpu");
        cell.innerHTML = `<span class="mini" data-level="${h.cpu >= 100 ? "hot" : h.cpu >= 50 ? "warm" : "ok"}"><i style="width:${pct(h.cpu)}%"></i></span><b>${fmtCPU(h.cpu)}</b>`;
        r.appendChild(cell);
      } else if (c === "label") {
        const cell = el("span", "c-label", (h.runaway ? "▲ " : "") + h.label);
        cell.title = h.label + (h.for ? ` · runaway for ${h.for}` : "");
        r.appendChild(cell);
      } else if (c === "count") {
        r.appendChild(el("span", "c-count", h.count > 1 ? "×" + h.count : ""));
      } else {
        const cell = el("span", "c-" + c, h[c]);
        cell.title = h[c] || "";
        r.appendChild(cell);
      }
    }
    return r;
  }));
}

// ---------- frame ----------

function render(v) {
  last = v;
  header(v);
  attention(v);
  agents(v);
  set($("svc-n"), v.services.length || "");
  hotRows($("services"), v.services, ["label", "where", "ports", "cpu", "mem"], "no dev servers or containers");
  hotRows($("processes"), v.processes, ["label", "count", "cpu", "mem"], "nothing heavy");
}

function setConn(ok) {
  const c = $("conn");
  c.classList.toggle("down", !ok);
  c.title = ok ? "live" : "reconnecting…";
}

async function poll() {
  let seq = 0;
  for (;;) {
    try {
      const r = await fetch(`/api/state?after=${seq}`);
      if (r.status === 200) {
        const v = await r.json();
        seq = v.seq;
        render(v);
        setConn(true);
        if (once) return;
      } else if (r.status !== 204) throw new Error("status " + r.status);
    } catch (e) {
      // The program may have restarted: start the sequence again.
      setConn(false);
      seq = 0;
      await new Promise((ok) => setTimeout(ok, 2000));
    }
  }
}

buildControls();
loadPrefs();
poll();
