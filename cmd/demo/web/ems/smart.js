// The smartphone side of the ambulance dispatch option, and the ambulance
// crew screen.
//   - The Sauti app: a caller's emergency button with GPS, then who is
//     coming and where they are; a responder's alert with a sound and Accept
//     and Decline, the incident with the caller's location, directions and a
//     call button, the standby banner and the buttons of their stage (R10).
//   - The crew screen (EMS Uganda crews, in the ambulance): standby alerts
//     and updates, the dispatch with directions and Acknowledge, then the
//     pick-up and delivery confirmations.
// Every button is an act code of the actor's menu (POST /api/ems/act), the
// same menu a feature phone dials into.
import { h, svg } from "../dom.js";
import { projector, cells } from "../geo.js";
import { STATUS_NAMES, STAGE_NAMES, distance, incidentOf, mmss } from "./derive.js";

const f1 = (n) => n.toFixed(1);

// miniMap draws the wards, me, the destination and the others given.
export function miniMap(v, { me, dest, others = [], route }, width = 264, height = 160) {
  const pts = [...v.landmarks.map((l) => l.point), ...v.bases.map((b) => b.point)];
  const P = projector(pts, width, height, 12);
  const at = (p) => [P.x(p.lon), P.y(p.lat)];
  const centres = v.wards.map((w) => { const [x, y] = at(w.point); return { x, y }; });
  const kids = [svg("g", {}, cells(centres, [0, 0, width, height]).map((poly, i) =>
    svg("polygon", { class: `ward t${i % 4}`, points: poly.map(([x, y]) => `${f1(x)},${f1(y)}`).join(" ") })))];
  kids.push(svg("g", {}, v.landmarks.map((l) => { const [x, y] = at(l.point); return svg("circle", { class: "lm", cx: f1(x), cy: f1(y), r: "2" }); })));
  for (const f of v.facilities) { const [x, y] = at(f.point); kids.push(svg("rect", { class: "fac", x: f1(x - 5), y: f1(y - 5), width: "10", height: "10", rx: "2" })); }
  if (route && me) {
    const [a, b] = [at(me), at(route)];
    kids.push(svg("line", { class: "route", x1: f1(a[0]), y1: f1(a[1]), x2: f1(b[0]), y2: f1(b[1]) }));
  }
  for (const o of others) {
    const [x, y] = at(o.p);
    kids.push(svg("circle", { class: "other k-" + o.kind, cx: f1(x), cy: f1(y), r: "6" }),
      svg("text", { class: "lbl", x: f1(x + 8), y: f1(y - 6), text: o.label }));
  }
  if (dest) { const [x, y] = at(dest); kids.push(svg("circle", { class: "dest", cx: f1(x), cy: f1(y), r: "7" })); }
  if (me) { const [x, y] = at(me); kids.push(svg("circle", { class: "me-halo", cx: f1(x), cy: f1(y), r: "13" }), svg("circle", { class: "me", cx: f1(x), cy: f1(y), r: "6" })); }
  return h("div", { class: "sp-map" }, svg("svg", { viewBox: `0 0 ${width} ${height}`, role: "img", "aria-label": "Map: your location (blue), the destination (red) and the others on the way" }, kids));
}

let audio = null;
// beep is the alert's sound: a short tone, where the browser allows it.
export function beep() {
  try {
    audio = audio || new (window.AudioContext || window.webkitAudioContext)();
    const o = audio.createOscillator();
    const g = audio.createGain();
    o.frequency.value = 880;
    g.gain.setValueAtTime(0.08, audio.currentTime);
    g.gain.exponentialRampToValueAtTime(0.0001, audio.currentTime + 0.35);
    o.connect(g).connect(audio.destination);
    o.start();
    o.stop(audio.currentTime + 0.36);
  } catch { /* no sound */ }
}

const statusBar = () => h("div", { class: "sp-status", "aria-hidden": "true" }, h("span", { class: "num", text: "Sauti" }), h("span", { class: "sp-notch" }), h("span", { text: "GPS ●" }));

// SmartApp is the Sauti app on a caller's or responder's smartphone.
export class SmartApp {
  // ctx: api, view(), live(), locked(id), now() (simulated ms), act(actor, code), report(caller, type), toast(text)
  constructor(mount, ctx, crew = false) {
    this.ctx = ctx;
    this.crew = crew;
    this.a = null;
    this.busy = false;
    this.picking = false; // a caller choosing the type
    this.toast = null;
    this.alerted = new Set();
    this.tapped = "";
    this.lock = h("p", { class: "phone-lock", hidden: true });
    this.body = h("div", { class: crew ? "crew-body" : "sp-body" });
    this.live = h("p", { class: "visually-hidden", "aria-live": "polite" });
    if (crew) {
      this.head = h("div", { class: "crew-head" });
      this.root = h("article", { class: "crew" }, this.head, this.body, this.live);
    } else {
      this.root = h("article", { class: "smart" }, h("div", { class: "sp-screen" }, statusBar(), this.body, this.live, h("div", { class: "sp-homebar", "aria-hidden": "true" })));
    }
    mount.replaceChildren(this.lock, this.root);
  }

  setActor(a) {
    if (!this.a || !a || this.a.id !== a.id) { this.picking = false; this.toast = null; }
    this.a = a;
    this.render();
  }

  locked() { return this.a ? this.ctx.locked(this.a.id) : ""; }

  async act(code, label) {
    if (this.busy || !this.a || this.locked()) return;
    await this.run(code, label);
  }

  // run sends an act code, showing the button pressed (also for scenarios).
  async run(code, label) {
    this.busy = true;
    this.tapped = code;
    this.render();
    const r = await this.ctx.api("POST", "api/ems/act", { actor: this.a.id, act: code });
    this.busy = false;
    this.tapped = "";
    this.toast = { text: r.status === 200 ? r.data.text : (r.data.error || "Not done."), bad: r.status !== 200, until: Date.now() + 6000 };
    this.live.textContent = this.toast.text;
    this.render();
    return r;
  }

  async report(type) {
    if (this.busy || !this.a) return null;
    this.busy = true;
    this.tapped = "type:" + type;
    this.render();
    const r = await this.ctx.api("POST", "api/ems/report", { caller: this.a.id, type });
    this.busy = false;
    this.tapped = "";
    this.picking = false;
    this.toast = { text: r.status === 200 ? `Emergency ${r.data.ref} sent with your GPS location.` : (r.data.error || "Not sent."), bad: r.status !== 200, until: Date.now() + 6000 };
    this.render();
    return r;
  }

  btn(label, code, cls = "") {
    const off = this.busy || !this.ctx.live() || Boolean(this.locked());
    return h("button", { type: "button", class: `sp-btn ${cls}${this.tapped === code ? " tapped" : ""}`, disabled: off, "data-act": code, onclick: () => this.act(code, label), text: label });
  }

  notes(kinds = ["app", "screen"]) {
    const list = (this.a.inbox || []).filter((m) => kinds.includes(m.channel)).slice(-6).reverse();
    if (!list.length) return null;
    return h("section", { class: "sp-card" }, h("h3", { text: "Notifications" }),
      h("ul", { class: "sp-recent notes" }, list.map((m) => h("li", {}, h("span", {}, h("b", { text: (m.id ? m.id + " · " : "") + (m.title || "") }), h("br"), m.text),
        h("small", { text: this.ctx.simClock(m.at) })))));
  }

  render() {
    const a = this.a;
    const lock = this.locked();
    this.lock.textContent = lock || "";
    this.lock.hidden = !lock;
    this.root.classList.toggle("driven", Boolean(lock));
    if (!a) { this.body.replaceChildren(h("p", { class: "sp-sub", text: "…" })); return; }
    const v = this.ctx.view();
    // A new request: the alert pops up with a sound.
    for (const o of a.offers) {
      if (!this.alerted.has(o.id)) { this.alerted.add(o.id); if (!lock) beep(); }
    }
    const kids = [];
    if (this.crew) {
      this.head.replaceChildren(h("div", {}, h("p", { class: "crew-brand", text: "EMS Uganda · Sauti crew screen" }), h("h3", { text: a.label })),
        h("p", { class: "crew-meta" }, h("span", { class: "chip st-" + a.status, text: STATUS_NAMES[a.status] }), " ", a.base || ""));
    } else {
      kids.push(h("div", { class: "sp-app" }, h("div", { class: "sp-app-name" }, h("span", { class: "sp-icon", text: "S" }), "Sauti Care"),
        h("div", { class: "sp-who" }, h("b", { text: a.label }), h("br"), a.kind === "caller" ? "" : h("span", { class: "chip st-" + a.status, text: STATUS_NAMES[a.status] }))));
    }
    if (this.toast && this.toast.until > Date.now()) kids.push(h("p", { class: "sp-toast" + (this.toast.bad ? " bad" : ""), text: this.toast.text }));
    if (a.kind === "caller") kids.push(...this.caller(v, a));
    else kids.push(...this.responder(v, a));
    const n = this.notes();
    if (n) kids.push(n);
    // A redraw keeps keyboard focus on the same button.
    const focused = this.body.contains(document.activeElement) ? document.activeElement.dataset.act || document.activeElement.textContent : null;
    this.body.replaceChildren(...kids.filter(Boolean)); // replaceChildren would write a null as text
    if (focused) {
      const again = [...this.body.querySelectorAll("button")].find((b) => (b.dataset.act || b.textContent) === focused);
      again?.focus({ preventScroll: true });
    }
  }

  caller(v, a) {
    const inc = incidentOf(v, a);
    const open = inc && inc.state !== "closed";
    if (!open) {
      if (!this.picking) {
        return [h("p", { class: "sp-title", text: "Emergency?" }), h("p", { class: "sp-sub", text: "Press the button: your GPS location is attached automatically." }),
          miniMap(v, { me: a.pos }),
          h("p", { class: "sp-small", text: "You are " + placeNear(v, a.pos) + " (GPS)." }),
          h("div", { class: "sp-actions" }, h("button", { type: "button", class: "sp-btn sos" + (this.tapped === "sos" ? " tapped" : ""), disabled: this.busy || !this.ctx.live() || Boolean(this.locked()),
            onclick: () => { this.picking = true; this.render(); }, text: "EMERGENCY" }))];
      }
      return [h("p", { class: "sp-title", text: "What happened?" }),
        h("div", { class: "sp-opts" }, v.types.map((t) => h("button", { type: "button", class: "sp-opt" + (this.tapped === "type:" + t.id ? " tapped" : ""),
          disabled: this.busy || Boolean(this.locked()), onclick: () => this.report(t.id), text: t.label }))),
        h("button", { type: "button", class: "sp-link", onclick: () => { this.picking = false; this.render(); }, text: "Cancel" })];
    }
    const fr = v.actors.find((x) => x.id === inc.fr);
    const amb = v.actors.find((x) => x.id === inc.ambulance);
    const tr = v.actors.find((x) => x.id === inc.transport);
    const coming = [fr, tr, amb].filter(Boolean).filter((x, i, s) => s.indexOf(x) === i);
    return [h("p", { class: "sp-title", text: inc.escalation ? "A Sauti agent is handling it" : "Help is on the way" }),
      h("p", { class: "sp-sub", text: `${inc.ref} · ${inc.typeLabel} · ${inc.place}` }),
      h("section", { class: "sp-card ok" }, h("h3", { text: "Latest from Sauti" }), h("p", { class: "sp-text", text: a.menu.text })),
      coming.length ? h("section", { class: "sp-card" }, h("h3", { text: "Coming to you" }), coming.map((c) => h("div", { class: "sp-row" },
        h("span", {}, h("b", { text: c.label }), " · " + c.phone, h("br"), h("small", { text: distance(dist(c.pos, a.pos)) + " away" + (c.etaS ? ", about " + Math.max(1, Math.round(c.etaS / 60)) + " min" : "") })),
        h("button", { type: "button", class: "sp-call", onclick: () => this.call(c), text: "Call" })))) : null,
      miniMap(v, { me: a.pos, others: coming.map((c) => ({ p: c.pos, label: c.label, kind: c.kind })) })];
  }

  call(c) {
    this.toast = { text: `Calling ${c.label} on ${c.phone} (simulated: the demo makes no calls).`, bad: false, until: Date.now() + 5000 };
    this.render();
  }

  responder(v, a) {
    const kids = [];
    const o = a.offers[0];
    const inc = incidentOf(v, a);
    if (o) {
      const left = Date.parse(o.deadline) - this.ctx.now();
      kids.push(h("section", { class: "sp-card alert" }, h("h3", { text: `${o.msg} · ${o.title}` }), h("p", { class: "sp-text", text: o.text }),
        h("p", { class: "sp-small", text: `Answer within ${mmss(left)} (simulated time), or Sauti asks the next nearest.` })));
      const oi = v.incidents.find((x) => x.id === o.incident);
      if (oi) kids.push(miniMap(v, { me: a.pos, dest: oi.at, route: oi.at }));
      kids.push(h("div", { class: "sp-actions two" }, o.options.map((op) => this.btn(op.label, op.act, op.act.startsWith("decline") ? "alt" : ""))));
      const extra = a.menu.options.filter((x) => x.act === "canthelp");
      if (extra.length) kids.push(h("div", { class: "sp-actions" }, extra.map((x) => this.btn(x.label, x.act, "alt"))));
      return kids;
    }
    const m = a.menu;
    const standby = a.jobs.some((j) => j.role === "standby") && !a.jobs.some((j) => j.role !== "standby");
    kids.push(h("section", { class: "sp-card" + (standby ? " standby" : "") }, h("h3", { text: standby ? "STANDBY" : m.title }), h("p", { class: "sp-text", text: m.text })));
    if (inc && inc.state !== "closed") {
      const job = a.jobs.find((j) => j.incident === inc.id && j.role !== "standby");
      let dest = inc.victim;
      if (job && (job.stage === "transporting" || job.stage === "at_facility")) dest = v.facilities.find((f) => f.id === inc.facility)?.point || dest;
      const others = [];
      for (const id of [inc.fr, inc.pickup, inc.ambulance, inc.transport]) {
        const x = v.actors.find((y) => y.id === id);
        if (x && x.id !== a.id && !x.carrier) others.push({ p: x.pos, label: x.label, kind: x.kind });
      }
      if (a.jobs.some((j) => j.stage === "to_vht")) {
        const vj = a.jobs.find((j) => j.stage === "to_vht");
        const vi = v.incidents.find((x) => x.id === vj.incident);
        const vht = v.actors.find((x) => x.id === vi?.fr);
        if (vht) dest = vht.pos;
      }
      kids.push(miniMap(v, { me: a.pos, dest, others, route: standby ? null : dest }));
      const caller = v.actors.find((x) => x.id === inc.caller);
      kids.push(h("section", { class: "sp-card" }, h("h3", { text: "Incident " + inc.ref }),
        h("div", { class: "sp-row" }, h("span", { text: inc.typeLabel }), h("b", { text: distance(dist(a.pos, inc.victim)) })),
        h("div", { class: "sp-row" }, h("span", { text: inc.place }), null),
        caller ? h("div", { class: "sp-row" }, h("span", { text: "Caller " + caller.phone + (inc.via === "app" ? " · live location" : " · landmark given") }),
          h("button", { type: "button", class: "sp-call", onclick: () => this.call(caller), text: "Call" })) : null));
    }
    const opts = m.options.filter((x) => x.act !== "checkin");
    if (opts.length) kids.push(h("div", { class: "sp-actions" }, opts.map((x) => this.btn(x.label, x.act, x.act === "canthelp" || x.act === "off" ? "alt" : ""))));
    if (!a.jobs.length && !this.crew) kids.push(h("p", { class: "sp-small", text: a.onDuty ? "Live GPS on: Sauti finds the nearest by where this phone is." : "Off duty: you will not be alerted." }));
    if (this.crew && !a.jobs.length) kids.push(h("p", { class: "sp-small", text: `At ${a.base}. Sauti puts the nearest crew on standby the moment an incident is reported.` }));
    if (a.jobs.length) kids.push(h("p", { class: "sp-small", text: a.jobs.map((j) => (STAGE_NAMES[j.stage] || j.stage)).join(" · ") }));
    return kids;
  }
}

const dist = (a, b) => {
  const r = 6371000;
  const rad = (d) => (d * Math.PI) / 180;
  const dLat = rad(b.lat - a.lat);
  const dLon = rad(b.lon - a.lon);
  const s = Math.sin(dLat / 2) ** 2 + Math.cos(rad(a.lat)) * Math.cos(rad(b.lat)) * Math.sin(dLon / 2) ** 2;
  return 2 * r * Math.asin(Math.min(1, Math.sqrt(s)));
};

function placeNear(v, p) {
  let best = null;
  let bd = Infinity;
  for (const l of v.landmarks) {
    const d = dist(p, l.point);
    if (d < bd) { bd = d; best = l; }
  }
  const ward = v.wards.find((w) => w.id === best?.ward);
  return best ? `near ${best.name}${ward ? ", " + ward.name : ""}` : "in the area";
}
