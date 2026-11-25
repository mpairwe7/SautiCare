// The Sauti Care x EMS Uganda page: the composition root. It polls the
// world's snapshot (GET /api/ems/state) and renders every view from it: the
// phones of the callers, VHTs and boda riders, the ambulance crews' screen,
// the agent's screen, the map, the incidents, the activity and the
// parameters. Every value from the server is set as text, never as HTML.
import { h } from "../dom.js";
import { FeaturePhone, sleep, READ_MS } from "./phone.js";
import { SmartApp } from "./smart.js";
import { AgentScreen } from "./agent.js";
import { renderMap } from "./map.js";
import { renderKpis, renderBoard, renderFeed, renderParams } from "./views.js";
import { SCENARIOS, IDLE, runScenario } from "./scenarios.js";
import { STATUS_NAMES, KIND_NAMES, optionFor, ussdKeys, nearestLandmark, deviceName, mmss } from "./derive.js";

const $ = (s) => document.querySelector(s);
const KINDS = ["caller", "vht", "boda", "ambulance"];

async function api(method, path, body) {
  const opt = { method, headers: {} };
  if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
  try {
    const res = await fetch(path, opt);
    let data = {};
    try { data = await res.json(); } catch { /* not JSON */ }
    return { status: res.status, data };
  } catch {
    return { status: 0, data: { error: "The demo cannot be reached." } };
  }
}

const store = {
  get(k, d) { try { return localStorage.getItem("sauti-ems:" + k) || d; } catch { return d; } },
  set(k, v) { try { localStorage.setItem("sauti-ems:" + k, v); } catch { /* not kept */ } },
};

const app = {
  v: null,
  lost: false,
  run: 0,
  skew: 0, // simulated now minus the browser's clock when it was read
  readAt: 0,
  selected: { caller: "caller-1", vht: "vht-1", boda: "boda-1", ambulance: "amb-4" },
  incident: "",
  scenario: IDLE,
  feedSeen: new Set(),
  combo: store.get("combo", "config"),
};

const view = () => app.v;
const live = () => Boolean(app.v) && !app.lost;
// simNow estimates the simulated clock between polls, at the pace it runs
// now: real time while a request waits for an answer.
const simNow = () => (app.v ? Date.parse(app.v.now) + (Date.now() - app.readAt) * (app.v.effective || app.v.pace) : Date.now());
const simClock = (at) => {
  if (!app.v) return "";
  const t0 = app.v.incidents.length ? Math.min(...app.v.incidents.map((i) => Date.parse(i.times.reported))) : Date.parse(at);
  const d = Date.parse(at) - t0;
  return d >= 0 ? "+" + mmss(d) : new Date(at).toISOString().slice(11, 19);
};
const locked = (id) => (app.scenario.phase === "running" ? `A scenario is using this phone: "${app.scenario.title}". Cancel it to use the phone.` : "");
const actor = (id) => app.v?.actors.find((a) => a.id === id);
const label = (id) => actor(id)?.label || "";

const ctx = { api: async (m, p, b) => { const r = await api(m, p, b); poll(); return r; }, view, live, locked, simClock, now: simNow, code: () => app.v?.code || "*384*5#" };

// ---------- Phone panels ----------

const widgets = {};
const kinds = {};

function makeWidget(kind) {
  const a = actor(app.selected[kind]);
  const want = a?.device === "smart" ? (kind === "ambulance" ? "crew" : "smart") : "feature";
  if (kinds[kind] === want && widgets[kind]) return widgets[kind];
  const mount = $(`#${kind}-phone`);
  widgets[kind] = want === "feature" ? new FeaturePhone(mount, ctx) : new SmartApp(mount, ctx, want === "crew");
  kinds[kind] = want;
  widgets[kind].setActor(a || null);
  return widgets[kind];
}

function select(kind, id) {
  app.selected[kind] = id;
  const w = makeWidget(kind);
  w.setActor(actor(id));
  renderTabs();
  renderDevice(kind);
}

function renderTabs() {
  if (!app.v) return;
  for (const kind of KINDS) {
    const mount = $(`#${kind}-tabs`);
    const list = app.v.actors.filter((a) => a.kind === kind);
    if (mount.childElementCount !== list.length) {
      mount.replaceChildren(...list.map((a) => h("button", { type: "button", role: "tab", class: "tab", "data-id": a.id, onclick: () => select(kind, a.id) },
        a.label.replace("Ambulance ", "Amb "), h("span", { class: "tab-state" }))));
      mount.onkeydown = (e) => {
        if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
        const i = list.findIndex((a) => a.id === app.selected[kind]);
        const next = list[(i + (e.key === "ArrowRight" ? 1 : list.length - 1)) % list.length];
        select(kind, next.id);
        mount.querySelector(`[data-id="${next.id}"]`)?.focus();
      };
    }
    for (const tab of mount.children) {
      const a = actor(tab.dataset.id);
      if (!a) continue;
      const sel = app.selected[kind] === a.id;
      tab.setAttribute("aria-selected", String(sel));
      tab.tabIndex = sel ? 0 : -1;
      const st = tab.querySelector(".tab-state");
      let text = "";
      if (a.kind === "caller") {
        const inc = app.v.incidents.find((i) => i.caller === a.id && i.state !== "closed");
        text = inc ? inc.ref.slice(3) : "";
      } else if (a.status !== "available") text = STATUS_NAMES[a.status];
      if (st.textContent !== text) st.textContent = text;
      st.className = "tab-state st-" + a.status + (a.offers.length ? " alert" : "");
      tab.classList.toggle("driven", app.scenario.phase === "running");
    }
  }
}

function renderDevice(kind) {
  const a = actor(app.selected[kind]);
  const group = document.querySelector(`[data-mode-for="${kind}"]`);
  if (!a) { group.replaceChildren(); return; }
  const opts = kind === "ambulance" ? [["smart", "Crew screen"], ["feature", "Feature phone"]] : [["feature", "Feature phone"], ["smart", "Smartphone"]];
  if (group.dataset.key !== a.id + a.device) {
    group.dataset.key = a.id + a.device;
    group.replaceChildren(...opts.map(([d, l]) => h("button", { type: "button", "aria-pressed": String(a.device === d), onclick: () => setDevice(kind, d) }, l)));
  }
  const hint = document.querySelector(`[data-hint="${kind}"]`);
  hint.textContent = HINTS[kind](a);
}

const HINTS = {
  caller: (a) => (a.device === "smart" ? "The Sauti app's emergency button: the type, with the GPS location attached automatically." : `Dial ${ctx.code()}: the type, the ward, then the nearest landmark.`),
  vht: (a) => (a.device === "smart" ? "Alerts pop up with a sound. Sauti uses this phone's live GPS to find the nearest." : `Requests come as a USSD push, then an SMS with reply codes. Dial ${ctx.code()}: the menu opens at your stage (R10).`),
  boda: (a) => (a.device === "smart" ? "Accept, see the route to the VHT or the victim, assess as first responder, transport." : `USSD push and SMS. Dial ${ctx.code()} for the menu of your stage; reply to an SMS with the option's number.`),
  ambulance: (a) => (a.device === "smart" ? "The crew screen: standby alerts and updates, the dispatch with directions, the pick-up and delivery." : "A crew on a feature phone gets the same messages by SMS, and acknowledges by USSD or reply code."),
};

async function setDevice(kind, device) {
  const a = actor(app.selected[kind]);
  if (!a || a.device === device) return;
  if (app.scenario.phase === "running") { window.alert("A scenario is running. Change phones when it has finished."); return; }
  await api("POST", "api/ems/device", { actor: a.id, device });
  await poll();
  select(kind, a.id);
}

// ---------- Rendering ----------

function renderAll() {
  const v = app.v;
  if (!v) return;
  for (const kind of KINDS) {
    const w = makeWidget(kind);
    w.setActor(actor(app.selected[kind]));
    if (w.refresh) w.refresh();
    renderDevice(kind);
  }
  renderTabs();
  renderKpis($("#kpis"), v);
  drawMap();
  renderBoard($("#queue"), $("#queue-detail"), v, { selected: app.incident, onSelect: selectIncident, now: Date.parse(v.now), label, onClose: closeIncident });
  renderFeed($("#feed"), v, simClock, app.feedSeen);
  agent.render();
  if (!$("#params").childElementCount) renderParams($("#params"), v);
  renderClock();
  renderRun();
}

function drawMap() {
  renderMap($("#map"), app.v, { selected: Object.values(app.selected), incident: app.incident, onActor: focusActor, onIncident: selectIncident });
}

function focusActor(id) {
  const a = actor(id);
  if (!a || a.kind === "agent") return;
  select(a.kind, id);
  $(`#${a.kind}-panel`).scrollIntoView({ behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth", block: "nearest" });
}

function selectIncident(id) {
  app.incident = id;
  if (app.v) {
    renderBoard($("#queue"), $("#queue-detail"), app.v, { selected: id, onSelect: selectIncident, now: Date.parse(app.v.now), label, onClose: closeIncident });
    drawMap();
  }
}

async function closeIncident(id) {
  if (!window.confirm("Close this incident as the agent? Everyone still on it is stood down.")) return;
  await api("POST", "api/ems/agent", { incident: id, action: "close" });
  poll();
}

function renderClock() {
  const v = app.v;
  const waiting = v.effective !== v.pace;
  $("#sim-clock").textContent = `Simulated time ${new Date(simNow()).toISOString().slice(11, 19)} · ${waiting ? "real time: waiting for an answer" : "×" + v.pace}`;
  $("#sim-clock").classList.toggle("waiting", waiting);
  const sel = $("#pace");
  if (sel.childElementCount !== v.paces.length) {
    sel.replaceChildren(...v.paces.map((p) => h("option", { value: String(p), text: p === 1 ? "Real time (×1)" : `×${p} faster` })));
  }
  if (document.activeElement !== sel) sel.value = String(v.pace);
}

// ---------- Polling ----------

let polling = null;
async function poll() {
  if (polling) return polling;
  polling = (async () => {
    const r = await api("GET", "api/ems/state");
    polling = null;
    app.lost = r.status !== 200;
    $("#status").textContent = app.lost ? "Connection lost; retrying…" : "Live: the dispatch rules are running";
    $("#status").className = "status " + (app.lost ? "bad" : "ok");
    if (app.lost) return;
    if (r.data.run !== app.run) { app.run = r.data.run; app.feedSeen = new Set(); app.incident = ""; }
    app.v = r.data;
    app.readAt = Date.now();
    if (!app.incident && app.v.incidents.length) app.incident = app.v.incidents[0].id;
    renderAll();
  })();
  return polling;
}

// ---------- Agent ----------

const agent = new AgentScreen($("#agent"), { api: async (m, p, b) => { const r = await api(m, p, b); await poll(); return r; }, view, live, simClock, now: simNow, onIncident: selectIncident });

// ---------- Scenarios ----------

let runCtl = null;

function renderRun() {
  const s = app.scenario;
  const out = $("#run-status");
  out.className = "run-status " + s.phase;
  out.textContent = {
    idle: () => "Pick a scenario and a branch to watch it play on the phones.",
    running: () => `${s.title}. Step ${s.step + 1} of ${s.total}: ${s.label}`,
    done: () => `${s.title}: done. ${s.result}`,
    failed: () => `${s.title} stopped at step ${s.step + 1}: ${s.reason}`,
    cancelled: () => `${s.title} cancelled.`,
  }[s.phase]();
  $("#run-cancel").hidden = s.phase !== "running";
  for (const b of document.querySelectorAll(".branch")) {
    b.disabled = s.phase === "running" || !live();
    b.classList.toggle("running", s.phase === "running" && b.dataset.key === s.id + s.branch);
  }
  $("#reset-btn").disabled = s.phase === "running";
}

// drive shows an actor on their panel before acting for them.
function show(id) {
  const a = actor(id);
  if (a && app.selected[a.kind] !== id) select(a.kind, id);
  return widgets[a.kind];
}

async function waitFor(pred, what, signal, ms = 240000) {
  const end = Date.now() + ms;
  for (;;) {
    await poll();
    if (app.v && pred(app.v)) return;
    if (Date.now() > end) throw new Error("waited too long for " + what);
    await sleep(350, signal);
  }
}

async function play(sc, branch) {
  if (app.scenario.phase === "running" || !live()) return;
  const open = app.v.incidents.filter((i) => i.state !== "closed").length;
  if (open && !window.confirm(`The scenario resets the world: ${open} open incident(s) are erased. Start?`)) return;
  runCtl = new AbortController();
  const signal = runCtl.signal;
  const deps = {
    // Every answer window is 5 real minutes: the world runs in real time while
    // a request waits. The runner answers at once, and goes to x30 while
    // people travel.
    signal, gap: 500, pace: 10, fastPace: 30,
    view,
    sleep: (ms) => sleep(ms, signal),
    reset: async () => {
      const r = await api("POST", "api/ems/reset", { preset: app.combo });
      if (r.status !== 200) throw new Error(r.data.error || "reset failed");
      await poll();
      app.incident = "";
    },
    setPace: async (p) => { deps.base = p; await api("POST", "api/ems/pace", { pace: p }); await poll(); },
    wait: async (pred, what, opt = {}) => {
      if (!opt.fast) return waitFor(pred, what, signal, opt.ms);
      await api("POST", "api/ems/pace", { pace: deps.fastPace });
      try { await waitFor(pred, what, signal, opt.ms); } finally { await api("POST", "api/ems/pace", { pace: deps.base }); }
    },
    report: async (callerId, type) => {
      const w = show(callerId);
      const a = actor(callerId);
      if (a.device === "smart") {
        w.picking = true;
        w.render();
        await sleep(READ_MS, signal);
        const r = await w.report(type);
        if (r.status !== 200) throw new Error(r.data.error);
      } else {
        const keys = ussdKeys(app.v, type, nearestLandmark(app.v, a.pos).id);
        await w.type(ctx.code(), signal);
        await w.dial();
        for (const k of keys) {
          await w.type(k, signal);
          const r = await w.send(k);
          if (r.status !== 200) throw new Error(r.data.error || "USSD failed");
        }
        if (!/received/.test(w.screen)) throw new Error("the report did not go through: " + w.screen);
      }
      await poll();
      const inc = app.v.incidents.find((i) => i.caller === callerId && i.state !== "closed");
      if (inc) selectIncident(inc.id);
    },
    choose: async (id, prefix, opt = {}) => {
      await waitFor((v) => optionFor(v.actors.find((a) => a.id === id), prefix), `${label(id)}'s "${prefix}" choice`, signal, 60000);
      const w = show(id);
      const a = actor(id);
      const o = optionFor(a, prefix);
      if (a.device === "smart") {
        await sleep(READ_MS, signal);
        const r = await w.run(o.act);
        if (r.status !== 200) throw new Error(r.data.error);
      } else if (opt.sms && a.offers.length) {
        w.reply.value = "";
        await sleep(READ_MS, signal);
        w.reply.value = o.key;
        await sleep(READ_MS, signal);
        const r = await w.sendSMS(o.key);
        if (r?.status !== 200) throw new Error(r?.data.error || "SMS failed");
      } else {
        // A request's USSD push if it is still open, else dial the code: the
        // menu opens at the stage (R10) with the same options.
        const push = a.offers.find((x) => x.push);
        let r = null;
        if (push && o.act.endsWith(":" + push.id)) {
          w.showPush(push.id);
          await w.type(o.key, signal);
          r = await w.send(o.key);
          if (r.status === 200 && /session ended/i.test(w.screen)) r = null; // it lapsed meanwhile
        }
        if (!r) {
          w.end();
          await w.type(ctx.code(), signal);
          const r0 = await w.dial();
          if (r0?.status !== 200) throw new Error(r0?.data.error || "dial failed");
          await poll();
          const again = optionFor(actor(id), prefix);
          if (!again) throw new Error(`${label(id)} no longer has "${prefix}"`);
          await w.type(again.key, signal);
          r = await w.send(again.key);
        }
        if (r.status !== 200) throw new Error(r.data.error || "USSD failed");
        if (/^Choose|ended|not /.test(w.screen)) throw new Error(w.screen);
      }
      await poll();
    },
    agent: async (incId, action, target = "", text = "") => {
      agent.sel = incId;
      await sleep(READ_MS, signal);
      const r = await agent.act(incId, action, target, text);
      if (!r || r.status !== 200) throw new Error(r?.data.error || "the agent's action failed");
      $("#agent-panel").scrollIntoView({ behavior: "auto", block: "nearest" });
    },
  };
  for (const kind of KINDS) widgets[kind].render();
  await runScenario(sc, branch, deps, (s) => { app.scenario = s; renderRun(); renderTabs(); });
  runCtl.abort();
  for (const kind of KINDS) widgets[kind].render();
}

function buildScenarios() {
  $("#scenarios").replaceChildren(...SCENARIOS.map((sc) => h("article", { class: "scenario ems-sc" }, h("b", { text: sc.title }), h("span", { text: sc.text }),
    h("div", { class: "branches", role: "group", "aria-label": sc.title }, Object.entries(sc.branches).map(([k, b]) =>
      h("button", { type: "button", class: "branch", "data-key": sc.id + k, onclick: () => play(sc, k) }, b.label))))));
  $("#run-cancel").addEventListener("click", () => runCtl?.abort());
  const combo = $("#combo");
  combo.value = app.combo;
  combo.addEventListener("change", () => { app.combo = combo.value; store.set("combo", combo.value); });
  $("#pace").addEventListener("change", async (e) => { await api("POST", "api/ems/pace", { pace: Number(e.target.value) }); poll(); });
  renderRun();
}

async function reset() {
  if (!window.confirm("Erase every incident and message and start the world again with the chosen phones?")) return;
  await api("POST", "api/ems/reset", { preset: app.combo });
  app.incident = "";
  poll();
}

$("#reset-btn").addEventListener("click", reset);
buildScenarios();
new ResizeObserver(() => { if (app.v) drawMap(); }).observe($("#map"));
const loop = async () => { await poll(); setTimeout(loop, 1000); };
loop();
setInterval(() => { if (app.v) { renderClock(); for (const k of KINDS) if (kinds[k] !== "feature") widgets[k]?.render(); } }, 1000);
export { KIND_NAMES, deviceName };
