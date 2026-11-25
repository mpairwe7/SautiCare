// The 24/7 human agent's screen (R12): every escalated incident with its
// full record (M16): type, location, caller, the timeline, every actor
// contacted and their answer, the standby units. From it the agent records
// the calls they make, dispatches or releases a unit, records the outcome and
// closes the incident.
import { h } from "../dom.js";
import { STATUS_NAMES, ANSWER_NAMES, ROLE_NAMES, STATE_NAMES, distance, mmss } from "./derive.js";

const CALLS = [["caller", "Call the caller"], ["responder", "Call the first responder"], ["ems", "Call EMS control (912)"],
  ["facility", "Call the health facility"], ["police", "Call the police (999)"]];

const OUTCOMES = ["Ambulance dispatched by the agent", "Taken to the facility by private car", "Taken by a taxi arranged by the agent",
  "Treated on scene, no transport needed", "Caller could not be reached"];

export class AgentScreen {
  // ctx: api, view(), live(), simClock(at), onIncident(id)
  constructor(mount, ctx) {
    this.ctx = ctx;
    this.mount = mount;
    this.sel = "";
    this.note = "";
    this.busy = false;
    this.outcome = OUTCOMES[0];
  }

  async act(incident, action, target = "", text = "") {
    if (this.busy) return null;
    this.busy = true;
    this.render();
    const r = await this.ctx.api("POST", "api/ems/agent", { incident, action, target, text });
    this.busy = false;
    this.note = r.status === 200 ? r.data.text : (r.data.error || "Not done.");
    this.render();
    return r;
  }

  render() {
    const v = this.ctx.view();
    if (!v) return;
    const esc = v.incidents.filter((i) => i.escalation);
    const open = esc.filter((i) => i.state !== "closed");
    if (!esc.some((i) => i.id === this.sel)) this.sel = (open[0] || esc[0])?.id || "";
    const active = this.mount.contains(document.activeElement) ? document.activeElement.dataset.key : "";
    const list = h("ul", { class: "agent-list" }, esc.length ? esc.map((i) => h("li", {},
      h("button", { type: "button", class: "agent-row" + (i.id === this.sel ? " sel" : "") + (i.state === "closed" ? " done" : ""), "data-key": "row-" + i.id,
        "aria-pressed": String(i.id === this.sel), onclick: () => { this.sel = i.id; this.note = ""; this.render(); this.ctx.onIncident(i.id); } },
      h("b", { text: i.ref }), h("span", { text: i.state === "closed" ? "closed" : "needs you" }),
      h("small", { text: i.escalation.reason }))))
      : h("li", { class: "empty", text: "No escalated incident. The platform hands one over when it cannot find a responder within the search time, or an ambulance for a confirmed need." }));
    const inc = v.incidents.find((i) => i.id === this.sel);
    this.mount.replaceChildren(h("div", { class: "agent-wrap" }, h("div", { class: "agent-side" }, h("h3", { text: "Escalated incidents" }), list),
      inc ? this.record(v, inc) : h("p", { class: "placeholder", text: "The full record of an escalated incident shows here." })));
    if (active) this.mount.querySelector(`[data-key="${CSS.escape(active)}"]`)?.focus();
  }

  record(v, inc) {
    const byId = Object.fromEntries(v.actors.map((a) => [a.id, a]));
    const t0 = Date.parse(inc.times.reported);
    const at = (s) => "+" + mmss(Date.parse(s) - t0);
    const off = this.busy || inc.state === "closed" || !this.ctx.live();
    const standby = inc.standby.map((id) => byId[id]).filter(Boolean);
    const free = v.actors.filter((a) => a.kind === "ambulance" && (a.status === "available" || a.status === "standby"));
    return h("div", { class: "agent-record" },
      h("div", { class: "inc-head" }, h("h3", { text: inc.ref }), h("p", { class: "state", text: STATE_NAMES[inc.state] }),
        h("p", { class: "clock", text: mmss((inc.times.closed ? Date.parse(inc.times.closed) : this.ctx.now()) - t0) }, h("small", { text: "since the report" }))),
      h("p", { class: "facts" }, h("b", { text: inc.typeLabel }), " at " + inc.place + " · caller " + inc.callerPhone + " · reported " + (inc.via === "app" ? "in the app (GPS)" : "on USSD")),
      h("p", { class: "warn agent-why", text: "Escalated " + at(inc.escalation.at) + ": " + inc.escalation.reason }),
      h("div", { class: "agent-grid" },
        h("section", {}, h("h4", { text: "1. Call" }), h("div", { class: "agent-btns" }, CALLS.map(([k, label]) =>
          h("button", { type: "button", class: "btn btn-quiet btn-small", disabled: off, "data-key": "call-" + k, onclick: () => this.act(inc.id, "call", k), text: label }))),
        inc.escalation.calls.length ? h("ul", { class: "agent-calls" }, inc.escalation.calls.map((c) => h("li", { text: at(c.slice(0, 20)) + " " + c.slice(21) }))) : null),
        h("section", {}, h("h4", { text: "2. Ambulances" }),
          standby.length ? h("ul", { class: "agent-units" }, standby.map((a) => h("li", {}, h("span", {}, h("b", { text: a.label }), ` standby · ${distance(dst(a.pos, inc.at))} · ${a.base}`),
            h("button", { type: "button", class: "btn btn-small", disabled: off || Boolean(inc.ambulance), "data-key": "disp-" + a.id, onclick: () => this.act(inc.id, "dispatch", a.id), text: "Dispatch" }),
            h("button", { type: "button", class: "btn btn-quiet btn-small", disabled: off, "data-key": "rel-" + a.id, onclick: () => this.act(inc.id, "release", a.id), text: "Release" })))) : h("p", { class: "hint", text: "No ambulance stands by for this incident." }),
          h("ul", { class: "agent-units" }, free.filter((a) => !inc.standby.includes(a.id)).map((a) => h("li", {}, h("span", {}, h("b", { text: a.label }), ` ${STATUS_NAMES[a.status]} · ${distance(dst(a.pos, inc.at))}`),
            h("button", { type: "button", class: "btn btn-quiet btn-small", disabled: off || Boolean(inc.ambulance), "data-key": "disp-" + a.id, onclick: () => this.act(inc.id, "dispatch", a.id), text: "Dispatch" })))),
          inc.ambulance ? h("p", { class: "ok-text", text: byId[inc.ambulance]?.label + " is dispatched." }) : null),
        h("section", {}, h("h4", { text: "3. Outcome" }),
          h("label", { class: "agent-outcome" }, "Outcome", h("select", { disabled: off, "data-key": "outcome-sel", onchange: (e) => { this.outcome = e.target.value; } },
            OUTCOMES.map((o) => h("option", { value: o, selected: o === this.outcome, text: o })))),
          h("div", { class: "agent-btns" }, h("button", { type: "button", class: "btn btn-quiet btn-small", disabled: off, "data-key": "rec", onclick: () => this.act(inc.id, "outcome", "", this.outcome), text: "Record outcome" }),
            h("button", { type: "button", class: "btn btn-small", disabled: off, "data-key": "close", onclick: () => this.act(inc.id, "close"), text: "Close incident" })),
          inc.escalation.outcome ? h("p", { class: "ok-text", text: "Outcome: " + inc.escalation.outcome }) : null)),
      this.note ? h("p", { class: "agent-note", role: "status", text: this.note }) : null,
      h("details", { open: true }, h("summary", { text: `Every actor contacted (${inc.contacts.length})` }),
        h("table", {}, h("thead", {}, h("tr", {}, ["When", "Who", "Message", "Role", "Distance", "Answer"].map((x) => h("th", { text: x })))),
          h("tbody", {}, inc.contacts.map((c) => h("tr", {}, h("td", { text: at(c.at) }), h("td", { text: c.label }), h("td", { text: c.msg }),
            h("td", { text: ROLE_NAMES[c.role] || c.role }), h("td", { text: distance(c.distM) }),
            h("td", { text: (ANSWER_NAMES[c.answer] || c.answer) + (c.answeredAt ? " " + at(c.answeredAt) : "") })))))),
      h("details", {}, h("summary", { text: `Timeline (${inc.timeline.length})` }),
        h("ol", { class: "tl-list" }, inc.timeline.map((e) => h("li", {}, h("time", { text: at(e.at) }), e.msg ? h("span", { class: "msg-chip", text: e.msg }) : null,
          e.rule ? h("span", { class: "rule-chip", text: e.rule }) : null, " " + e.text)))));
  }
}

const dst = (a, b) => {
  const r = 6371000;
  const rad = (d) => (d * Math.PI) / 180;
  const s = Math.sin(rad(b.lat - a.lat) / 2) ** 2 + Math.cos(rad(a.lat)) * Math.cos(rad(b.lat)) * Math.sin(rad(b.lon - a.lon) / 2) ** 2;
  return 2 * r * Math.asin(Math.min(1, Math.sqrt(s)));
};
