// The map of the ambulance dispatch option: the wards, landmarks, health
// facilities and EMS bases, every actor where they are (moving as the
// simulation moves them), each open incident with the VHT walking radius
// around it, and lines for the requests waiting for an answer, the standby
// units and where each moving actor is heading.
import { svg } from "../dom.js";
import { projector, cells } from "../geo.js";
import { STATUS_NAMES, KIND_NAMES, STAGE_NAMES, deviceName } from "./derive.js";

const SHORT = { caller: "C", vht: "V", boda: "B", ambulance: "A" };
const f1 = (n) => n.toFixed(1);

export const short = (a) => SHORT[a.kind] + a.label.replace(/\D+/g, "");

// renderMap draws the snapshot v into mount at its size.
export function renderMap(mount, v, { selected, incident, onActor, onIncident }) {
  const width = Math.max(320, mount.clientWidth);
  const height = Math.max(380, mount.clientHeight);
  const pts = [...v.landmarks.map((l) => l.point), ...v.bases.map((b) => b.point), ...v.facilities.map((f) => f.point)];
  const P = projector(pts, width, height, 30);
  const at = (p) => [P.x(p.lon), P.y(p.lat)];
  const perM = Math.abs(P.y(0.38) - P.y(0.381)) / 111.2; // px per metre
  const centres = v.wards.map((w) => { const [x, y] = at(w.point); return { x, y }; });
  const polys = cells(centres, [0, 0, width, height]);
  const kids = [];

  kids.push(svg("g", {}, polys.map((poly, i) => svg("polygon", { class: `ward t${i % 4}`, points: poly.map(([x, y]) => `${f1(x)},${f1(y)}`).join(" ") }))));
  kids.push(svg("g", {}, v.wards.map((w) => { const [x, y] = at(w.point); return svg("text", { class: "ward-name", x: f1(x), y: f1(y), text: w.name }); })));
  kids.push(svg("g", {}, v.landmarks.map((l) => {
    const [x, y] = at(l.point);
    return svg("g", { class: "landmark" }, svg("title", { text: l.name }), svg("circle", { cx: f1(x), cy: f1(y), r: "3" }));
  })));
  kids.push(svg("g", {}, v.facilities.map((f) => {
    const [x, y] = at(f.point);
    return svg("g", { class: "facility" }, svg("title", { text: f.name + ", health facility" }),
      svg("rect", { x: f1(x - 9), y: f1(y - 9), width: "18", height: "18", rx: "3" }),
      svg("path", { class: "cross", d: `M${f1(x - 4.5)} ${f1(y)}h9M${f1(x)} ${f1(y - 4.5)}v9` }),
      svg("text", { x: f1(x + 13), y: f1(y + 4), text: f.name }));
  })));
  kids.push(svg("g", {}, v.bases.map((b) => {
    const [x, y] = at(b.point);
    return svg("g", { class: "ems-base" }, svg("title", { text: b.name + ", EMS Uganda ambulance station" }),
      svg("path", { d: `M${f1(x - 10)} ${f1(y + 8)}V${f1(y - 2)}L${f1(x)} ${f1(y - 10)}L${f1(x + 10)} ${f1(y - 2)}V${f1(y + 8)}Z` }),
      svg("text", { x: f1(x), y: f1(y + 21), text: b.name.replace("EMS Base ", "EMS ") }));
  })));

  const open = v.incidents.filter((i) => i.state !== "closed");
  // The VHT radius (R2) around each open incident.
  kids.push(svg("g", {}, open.map((i) => {
    const [x, y] = at(i.at);
    return svg("circle", { class: "vht-radius", cx: f1(x), cy: f1(y), r: f1(v.params.vhtRadiusM * perM) });
  })));

  const byId = Object.fromEntries(v.actors.map((a) => [a.id, a]));
  const lines = [];
  for (const i of open) {
    const [ix, iy] = at(i.at);
    for (const id of i.standby) {
      const a = byId[id];
      if (!a) continue;
      const [x, y] = at(a.pos);
      lines.push(svg("line", { class: "ln standby", x1: f1(x), y1: f1(y), x2: f1(ix), y2: f1(iy), "data-inc": i.id }));
    }
    for (const o of i.offers) {
      const a = byId[o.actor];
      if (!a) continue;
      const [x, y] = at(a.pos);
      lines.push(svg("line", { class: "ln offer", x1: f1(x), y1: f1(y), x2: f1(ix), y2: f1(iy), "data-inc": i.id }));
    }
  }
  for (const a of v.actors) {
    if (!a.heading || a.carrier) continue;
    const [x1, y1] = at(a.pos);
    const [x2, y2] = at(a.heading);
    lines.push(svg("line", { class: `ln route k-${a.kind}`, x1: f1(x1), y1: f1(y1), x2: f1(x2), y2: f1(y2) }));
  }
  kids.push(svg("g", {}, lines));

  kids.push(svg("g", {}, v.incidents.slice(0, 12).map((i) => {
    const [x, y] = at(i.at);
    const active = i.state !== "closed";
    const name = `${i.ref}: ${i.typeLabel} at ${i.place}, ${active ? i.state.replaceAll("_", " ") : "closed"}`;
    return svg("g", { class: `inc-pin${active ? " active" : ""}${i.escalation && active ? " esc" : ""}${i.id === incident ? " hl" : ""}`,
      transform: `translate(${f1(x)} ${f1(y)})`, tabindex: "0", role: "button", "aria-label": name,
      onclick: () => onIncident(i.id), onkeydown: (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onIncident(i.id); } } },
    svg("title", { text: name }),
    active ? svg("circle", { class: "pulse", r: "11" }) : null,
    svg("circle", { class: "dot", r: active ? "11" : "7" }),
    active ? svg("text", { class: "letter", y: "4.5", text: "!" }) : null,
    svg("text", { class: "pin-label", x: "14", y: "-10", text: i.ref }));
  })));

  kids.push(svg("g", {}, v.actors.filter((a) => a.kind !== "agent" && !a.carrier).map((a) => {
    const [x, y] = at(a.pos);
    const riders = v.actors.filter((r) => r.carrier === a.id).map((r) => r.label);
    const job = a.jobs.find((j) => j.role !== "standby") || a.jobs[0];
    const tip = `${a.label}, ${KIND_NAMES[a.kind]}: ${STATUS_NAMES[a.status]}${job ? ", " + (STAGE_NAMES[job.stage] || job.stage) : ""}. ${deviceName(a)}${a.device === "feature" && a.kind !== "caller" ? " (Sauti uses the registered base or last check-in)" : " (live GPS)"}${riders.length ? ". Carrying " + riders.join(", ") : ""}`;
    const sel = a.id === selected;
    const shape = a.kind === "ambulance"
      ? svg("rect", { class: "body", x: "-15", y: "-10", width: "30", height: "20", rx: "4" })
      : a.kind === "boda" ? svg("rect", { class: "body", x: "-11", y: "-11", width: "22", height: "22", rx: "11", transform: "rotate(45)" })
        : svg("circle", { class: "body", r: a.kind === "caller" ? "10" : "12" });
    return svg("g", { class: `actor k-${a.kind} st-${a.status}${a.onDuty ? "" : " off"}${sel ? " sel" : ""}`, transform: `translate(${f1(x)} ${f1(y)})`,
      tabindex: "0", role: "button", "aria-label": tip, onclick: () => onActor(a.id),
      onkeydown: (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onActor(a.id); } } },
    svg("title", { text: tip }),
    svg("circle", { class: "halo", r: "17" }),
    shape,
    svg("text", { class: "tag", y: "4", text: short(a) }),
    riders.length ? svg("text", { class: "rider", x: "16", y: "-12", text: "+" + riders.map((r) => "V" + r.replace(/\D+/g, "")).join(",") }) : null,
    a.device === "smart" && a.kind !== "caller" ? svg("circle", { class: "gps", cx: "11", cy: "11", r: "3.5" }) : null);
  })));

  const el = svg("svg", { class: "map-svg ems-map", viewBox: `0 0 ${width} ${height}`, role: "group", "aria-label": "Map of the actors and incidents" }, kids);
  mount.replaceChildren(el);
}
