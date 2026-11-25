// The figures, the incident board with each incident's record and time
// saved, the activity feed and the parameters in force.
import { h } from "../dom.js";
import { STATE_NAMES, MODE_NAMES, ASSESS_NAMES, ANSWER_NAMES, ROLE_NAMES, MESSAGES, figures, saved, mmss, minutes, distance } from "./derive.js";

const tile = (label, value, note) => h("article", { class: "kpi" }, h("h3", { text: label }), h("p", { class: "kpi-value", text: value }), h("p", { class: "kpi-note", text: note }));

export function renderKpis(mount, v) {
  const f = figures(v);
  const base = `${v.params.baselineMin}–${v.params.baselineMax} min`;
  mount.replaceChildren(
    tile("Open incidents", String(f.open), `${f.total} reported this run`),
    tile("Trained responder on scene", f.onSceneMedian === null ? "—" : minutes(f.onSceneMedian),
      f.onSceneCount ? `Median after the report, over ${f.onSceneCount}. An ambulance alone: ${base}` : `An ambulance alone: ${base} after it is notified`),
    tile("Ambulance trips avoided", String(f.avoided), `Stood down on a responder's assessment; ${f.dispatched} dispatched`),
    tile("Ambulance on scene", f.ambulanceMedian === null ? "—" : minutes(f.ambulanceMedian),
      f.ambulanceCount ? `Median after the report, on standby from the start` : "When a responder confirms the need"),
    tile("Escalated to the agent", String(f.escalated), "R12: no responder in the search time, or no ambulance"),
    tile("Messages", String(Object.values(f.sent).reduce((a, b) => a + b, 0)),
      ["sms", "ussd", "app", "screen"].filter((k) => f.sent[k]).map((k) => `${f.sent[k]} ${{ sms: "SMS", ussd: "USSD push", app: "app", screen: "agent screen" }[k]}`).join(", ") || "None yet"),
  );
}

// renderBoard lists the incidents and shows the selected one's record.
export function renderBoard(listMount, detailMount, v, { selected, onSelect, now, label, onClose }) {
  const active = listMount.contains(document.activeElement) ? document.activeElement.dataset.inc : "";
  listMount.replaceChildren(...(v.incidents.length ? v.incidents.map((i) => {
    const s = saved(i, v.params, now);
    const fr = label(i.fr);
    return h("button", { type: "button", class: "qrow ems-row" + (i.state === "closed" ? " done" : ""), "data-inc": i.id, "aria-pressed": String(i.id === selected),
      onclick: () => onSelect(i.id) },
    h("span", { class: "q-main" }, h("span", { class: "q-ref", text: i.ref }), h("span", { class: "q-sub", text: i.typeLabel + " · " + i.place })),
    h("span", { class: "q-who" }, h("span", { class: "q-state" + (i.escalation && i.state !== "closed" ? " bad-text" : ""), text: STATE_NAMES[i.state] }),
      h("span", { class: "q-role", text: fr ? `${fr}${i.mode ? " · " + (MODE_NAMES[i.mode] || i.mode) : ""}` : "No first responder yet" })),
    h("span", { class: "q-wait" + (i.state !== "closed" && s.elapsed > v.params.searchS * 1000 && !i.fr ? " overdue" : "") }, mmss(s.elapsed), h("small", { text: i.state === "closed" ? "took" : "open" })));
  }) : [h("p", { class: "placeholder", text: "No incidents yet. Report one from a caller's phone, or play a scenario." })]));
  if (active) listMount.querySelector(`[data-inc="${CSS.escape(active)}"]`)?.focus();
  const inc = v.incidents.find((i) => i.id === selected);
  if (!inc) {
    detailMount.replaceChildren(h("p", { class: "placeholder", text: "Select an incident to see its timeline, who was asked and the time saved." }));
    return;
  }
  const keep = detailMount.contains(document.activeElement) ? document.activeElement.closest("details")?.dataset.key : "";
  const openState = Object.fromEntries([...detailMount.querySelectorAll("details[data-key]")].map((d) => [d.dataset.key, d.open]));
  const s = saved(inc, v.params, now);
  const t0 = Date.parse(inc.times.reported);
  const at = (x) => "+" + mmss(Date.parse(x) - t0);
  const stamps = [["reported", "Reported"], ["accepted", "Accepted"], ["vht_picked_up", "VHT picked up"], ["on_scene", "Responder on scene"], ["assessed", "Assessed"],
    ["dispatch_sent", "Dispatch sent"], ["ambulance_acknowledged", "Ambulance acknowledged"], ["ambulance_on_scene", "Ambulance on scene"],
    ["transport_acknowledged", "Transport acknowledged"], ["victim_picked_up", "Victim picked up"], ["delivered", "Delivered"], ["escalated", "Escalated"], ["closed", "Closed"]]
    .filter(([k]) => inc.times[k]);
  const details = (key, title, body, open) => h("details", { "data-key": key, open: openState[key] ?? open }, h("summary", { text: title }), body);
  detailMount.replaceChildren(...[
    h("div", { class: "inc-head" }, h("h3", { text: inc.ref }), h("p", { class: "state" + (inc.escalation && inc.state !== "closed" ? " bad-text" : ""), text: STATE_NAMES[inc.state] }),
      h("p", { class: "clock", text: mmss(s.elapsed) }, h("small", { text: inc.state === "closed" ? "from report to close" : "since the report" }))),
    h("p", { class: "facts" }, h("b", { text: inc.typeLabel }), ` at ${inc.place} · caller ${inc.callerPhone} · ${inc.via === "app" ? "app with GPS" : "USSD, landmark given"}`),
    h("div", { class: "saved" + (s.onScene !== null ? " ok" : "") },
      h("p", {}, h("b", { text: s.onScene !== null ? `Trained responder with the victim ${minutes(s.onScene)} after the report` : (inc.fr ? "Trained responder on the way" : "Finding the nearest trained responder") })),
      s.earlier ? h("p", { text: `About ${minutes(s.earlier[0])}–${minutes(s.earlier[1])} sooner than an ambulance alone (${v.params.baselineMin}–${v.params.baselineMax} min after it is notified).` }) : null,
      h("p", { text: "Ambulance: " + s.ambulance + (inc.assessment ? ` · Assessment: ${ASSESS_NAMES[inc.assessment]}` : "") })),
    stamps.length ? h("ol", { class: "ems-stamps" }, stamps.map(([k, l]) => h("li", { class: "done" }, h("b", { text: l }), h("span", { class: "v", text: at(inc.times[k]) })))) : null,
    inc.state !== "closed" ? h("div", { class: "detail-actions" }, h("button", { type: "button", class: "btn btn-quiet btn-small", onclick: () => onClose(inc.id), text: "Close as the agent" }),
      h("p", { text: "Ends the incident and stands everyone down: for clearing a demo run." })) : null,
    details("people", "Who is on it", h("ul", { class: "ems-people" },
      [["First responder", inc.fr], ["Pick-up rider", inc.pickup], ["Transport rider", inc.transport], ["Ambulance", inc.ambulance]].filter(([, id]) => id)
        .map(([r, id]) => h("li", {}, h("b", { text: r + ": " }), label(id))),
      inc.standby.length ? h("li", {}, h("b", { text: "On standby: " }), inc.standby.map(label).join(", ")) : null,
      inc.offers.map((o) => h("li", {}, h("b", { text: "Waiting for " + label(o.actor) + ": " }), `${o.msg}${o.replaces && o.replaces !== "agent" ? " (replacing " + o.replaces + ")" : ""}, until ${at(o.deadline)}`)),
      inc.linked ? h("li", {}, h("b", { text: "Shared trip with: " }), v.incidents.find((x) => x.id === inc.linked)?.ref || inc.linked) : null), true),
    details("contacts", `Actors contacted (${inc.contacts.length})`, h("table", {}, h("thead", {}, h("tr", {}, ["When", "Who", "Msg", "Role", "Distance", "Answer"].map((x) => h("th", { text: x })))),
      h("tbody", {}, inc.contacts.map((c) => h("tr", {}, h("td", { text: at(c.at) }), h("td", { text: c.label }), h("td", { text: c.msg }), h("td", { text: ROLE_NAMES[c.role] || c.role }),
        h("td", { text: distance(c.distM) }), h("td", { class: "ans-" + c.answer, text: (ANSWER_NAMES[c.answer] || c.answer) + (c.answeredAt ? " " + at(c.answeredAt) : "") }))))), false),
    details("timeline", `Timeline (${inc.timeline.length} events)`, h("ol", { class: "tl-list" }, inc.timeline.map((e) => h("li", {}, h("time", { text: at(e.at) }),
      e.msg ? h("span", { class: "msg-chip", title: MESSAGES[e.msg] || "", text: e.msg }) : null, e.rule ? h("span", { class: "rule-chip", text: e.rule }) : null, " " + e.text))), true),
  ].filter(Boolean)); // replaceChildren would write a null as text
  if (keep) detailMount.querySelector(`details[data-key="${CSS.escape(keep)}"] > summary`)?.focus({ preventScroll: true });
}

const CHANNEL = { sms: "SMS", ussd: "USSD push", app: "App", screen: "Agent screen", "sms-out": "SMS reply" };

export function renderFeed(mount, v, simClock, seen) {
  const first = seen.size === 0;
  const items = (v.feed || []).slice(0, 160);
  mount.replaceChildren(...(items.length ? items.map((f) => {
    const key = f.at + f.kind + f.text;
    const fresh = !first && !seen.has(key);
    seen.add(key);
    return h("li", { class: "item" + (fresh ? " new" : "") }, h("time", { datetime: f.at, text: simClock(f.at) }),
      h("span", { class: "svc " + (f.kind === "message" ? "svc-sms" : "svc-dispatch-worker"), text: f.kind === "message" ? (CHANNEL[f.channel] || f.channel) + (f.to ? " → " + f.to : "") : "Sauti platform" }),
      h("div", { class: "item-body" }, h("p", { class: "item-text" }, f.ref ? h("span", { class: "item-ref", text: f.ref }) : null,
        f.msg ? h("span", { class: "msg-chip", title: MESSAGES[f.msg] || "", text: f.msg }) : null, f.rule ? h("span", { class: "rule-chip", text: f.rule }) : null, " " + f.text)));
  }) : [h("li", { class: "empty", text: "Nothing yet. Report an emergency or play a scenario." })]));
}

export function renderParams(mount, v) {
  const p = v.params;
  const s = (x) => (x >= 60 ? (x % 60 ? (x / 60).toFixed(1) : x / 60) + " min" : x + " s");
  const rows = [
    ["VHT radius", p.vhtRadiusM + " m", "Given", "A VHT this close walks (S1); farther, a boda rider brings them (S3)"],
    ["Response timeout", s(p.responseTimeoutS), "Chosen", "Accept or decline: M3, M8, M18, M19. Real time: the clock slows while a request waits"],
    ["Acknowledgement timeout", s(p.ackTimeoutS), "Chosen", "Dispatch and transport: M11, M12. Real time too"],
    ["Search before escalation", s(p.searchS), "Given", "Then the 24/7 agent takes over (R12)"],
    ["Standby expiry", s(p.standbyExpiryS), "Proposed", "Then the platform re-checks with the first responder"],
    ["Distance measure", p.distance.replace("_", " "), "Proposed", "Road travel time later"],
    ["USSD push lifetime", s(p.pushS), "Network", "Then the SMS fallback with reply codes"],
    ["Ambulance baseline", `${p.baselineMin}–${p.baselineMax} min`, "Given", "EMS today, from notified to arrival"],
    ["Shared trip: link radius", p.linkRadiusM + " m", "Approved", "Two open incidents this close are linked (S8)"],
    ["Shared trip: scarcity radius", p.areaRadiusM + " m", "Approved", "No other Available responder this close (S8)"],
    ["Speeds (simulation)", `walk ${p.walkKmh}, boda ${p.bodaKmh}, ambulance ${p.ambulanceKmh} km/h`, "Demo", "Straight lines"],
    ["Ambulance mobilisation", s(p.mobiliseS), "Demo", "From acknowledging to leaving, on standby"],
  ];
  mount.replaceChildren(h("table", { class: "params" }, h("thead", {}, h("tr", {}, ["Parameter", "Value", "Status", "What it does"].map((x) => h("th", { text: x })))),
    h("tbody", {}, rows.map((r) => h("tr", {}, r.map((x, i) => (i === 0 ? h("th", { scope: "row", text: x }) : h("td", { text: x }))))))),
  h("p", { class: "hint", text: `Read from config/ems.yaml (${v.version}). Every time shown is on one simulated clock: real time while a request waits for an answer, the page's pace otherwise.` }));
}
