// Pure derivations of the ambulance dispatch option's snapshot (GET
// /api/ems/state): words, durations, the figures and the time saved against
// the EMS baseline. No DOM: node --test covers them (webtest/ems.test.js).

export const KIND_NAMES = { caller: "Caller", vht: "VHT", boda: "Boda rider", ambulance: "Ambulance crew", agent: "Agent" };

export const STATUS_NAMES = { available: "Available", notified: "Notified", standby: "Standby", engaged: "Engaged", unavailable: "Unavailable" };

export const STATE_NAMES = {
  reported: "Reported", finding_responder: "Finding responder", responder_accepted: "Responder accepted", assessing: "Assessing",
  ambulance_dispatched: "Ambulance dispatched", boda_transport: "Boda transport", no_transport_needed: "No transport needed",
  escalated: "Escalated to the agent", closed: "Closed",
};

export const MODE_NAMES = { walk: "VHT walks (S1)", boda: "Boda rider first (S2)", pickup: "VHT picked up by a boda rider (S3)", shared: "Shared trip (S8)" };

export const ASSESS_NAMES = { ambulance: "Ambulance needed", boda: "Boda transport", self: "Boda rider transports", none: "No transport needed" };

export const STAGE_NAMES = {
  walking: "walking to the victim", wait_pickup: "waiting for the pick-up", riding: "riding to the victim", going: "riding to the victim",
  queued: "shared trip: next", on_scene: "with the victim, assessing", with_victim: "with the victim", to_vht: "going to the VHT",
  carrying_vht: "bringing the VHT", waiting: "waiting on scene", standby: "on standby", to_victim: "going to the victim",
  mobilising: "getting ready to leave", loading: "helping the victim on", pickup_ready: "on scene: confirm the pick-up",
  transporting: "taking the victim to the facility", at_facility: "at the facility: confirm the delivery",
};

export const ROLE_NAMES = { first: "first responder", pickup: "pick-up", standby: "standby", transport: "transport", ambulance: "ambulance" };

export const ANSWER_NAMES = { waiting: "waiting", accepted: "accepted", declined: "declined", no_answer: "no answer", acknowledged: "acknowledged", withdrawn: "withdrawn", sent: "sent" };

// The design's message catalogue, by ID, for the feed and the legend.
export const MESSAGES = {
  M1: "Emergency received", M2: "Ambulance standby", M3: "Request to the first responder", M4: "Incident details", M5: "Who is coming",
  M6: "Standby update", M7: "Boda standby", M8: "Pick-up request", M9: "Pick-up confirmation", M10: "Assessment result",
  M11: "Ambulance dispatch", M12: "Boda transport alert", M13: "Who is on the way", M14: "Stand-down", M15: "Delivery confirmation",
  M16: "Escalation record", M17: "Agent handling", M18: "Replacement", M19: "Shared trip",
};

export const ended = (inc) => inc.state === "closed";

// mmss formats a duration in ms: 0:07, 1:42, 63:05.
export function mmss(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
}

// minutes formats a duration in ms as whole or tenth minutes: 4 min, 0.5 min.
export function minutes(ms) {
  const m = ms / 60000;
  if (m >= 10) return Math.round(m) + " min";
  return (Math.round(m * 10) / 10) + " min";
}

export const since = (inc, key, now) => (inc.times?.[key] ? Date.parse(inc.times[key]) - Date.parse(inc.times.reported) : null);

export const distance = (m) => (m < 1000 ? Math.round(m / 10) * 10 + " m" : (m / 1000).toFixed(1) + " km");

// saved is what an incident shows against the EMS baseline: when a trained
// responder reached the victim, what happened to the ambulance, and the
// minutes earlier than an ambulance alone (50-60 minutes after it is
// notified) the victim had help.
export function saved(inc, params, now) {
  const onScene = since(inc, "on_scene");
  const ambOnScene = since(inc, "ambulance_on_scene");
  const elapsed = (inc.times?.closed ? Date.parse(inc.times.closed) : now) - Date.parse(inc.times.reported);
  const baseline = [params.baselineMin * 60000, params.baselineMax * 60000];
  let ambulance;
  if (inc.ambulance) ambulance = ambOnScene !== null ? `on scene ${minutes(ambOnScene)} after the report` : "dispatched, on the way";
  else if (inc.assessment && inc.assessment !== "ambulance") ambulance = "not needed: stood down, free for the next call";
  else if (inc.assessment === "ambulance" && inc.escalation) ambulance = "needed, none available: the agent took over" + (inc.escalation.outcome ? ` (${inc.escalation.outcome})` : "");
  else if (inc.assessment === "ambulance") ambulance = "needed: being dispatched";
  else if (inc.escalation && !inc.assessment) ambulance = inc.standby.length ? "on standby for the agent" : "the agent took over" + (inc.escalation.outcome ? ` (${inc.escalation.outcome})` : "");
  else ambulance = inc.standby.length ? "on standby since the report" : "none free to stand by";
  const help = onScene ?? ambOnScene;
  return {
    onScene, ambOnScene, elapsed, ambulance,
    earlier: help === null ? null : [Math.max(0, baseline[0] - help), Math.max(0, baseline[1] - help)],
    avoided: Boolean(inc.assessment && inc.assessment !== "ambulance" && !inc.ambulance),
  };
}

const median = (xs) => {
  if (!xs.length) return null;
  const s = xs.slice().sort((a, b) => a - b);
  const m = Math.floor(s.length / 2);
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2;
};

// figures are the strip's numbers over the run's incidents.
export function figures(v) {
  const incs = v.incidents || [];
  const onScene = incs.map((i) => since(i, "on_scene")).filter((x) => x !== null);
  const ambOn = incs.map((i) => since(i, "ambulance_on_scene")).filter((x) => x !== null);
  const sent = {};
  for (const f of v.feed || []) if (f.kind === "message" && f.msg) sent[f.channel] = (sent[f.channel] || 0) + 1;
  return {
    open: incs.filter((i) => !ended(i)).length,
    total: incs.length,
    onSceneMedian: median(onScene), onSceneCount: onScene.length,
    ambulanceMedian: median(ambOn), ambulanceCount: ambOn.length,
    dispatched: incs.filter((i) => i.ambulance).length,
    avoided: incs.filter((i) => i.assessment && i.assessment !== "ambulance" && !i.ambulance).length,
    escalated: incs.filter((i) => i.escalation).length,
    sent,
  };
}

// incidentOf is the open incident an actor holds a job, an offer or a
// standby for, else their latest one.
export function incidentOf(v, actor) {
  const a = typeof actor === "string" ? v.actors.find((x) => x.id === actor) : actor;
  if (!a) return null;
  const id = a.menu?.incident || a.offers?.[0]?.incident || a.jobs?.[0]?.incident;
  if (id) return v.incidents.find((i) => i.id === id) || null;
  if (a.kind === "caller") return v.incidents.find((i) => i.caller === a.id) || null;
  return null;
}

// optionFor finds the menu option of an actor whose act starts with prefix.
export const optionFor = (a, prefix) => (a?.menu?.options || []).find((o) => o.act.startsWith(prefix)) || null;

// ussdKeys are the keys a feature-phone caller presses to report at a
// landmark: the type, the ward, then the landmark, as the menus number them.
export function ussdKeys(v, typeId, landmarkId) {
  const lm = v.landmarks.find((l) => l.id === landmarkId);
  if (!lm) return null;
  const t = v.types.findIndex((x) => x.id === typeId) + 1;
  const ward = v.wards.findIndex((w) => w.id === lm.ward) + 1;
  const place = v.landmarks.filter((l) => l.ward === lm.ward).findIndex((l) => l.id === landmarkId) + 1;
  return t && ward && place ? [String(t), String(ward), String(place)] : null;
}

// nearestLandmark is the landmark nearest a point (for a caller's place).
export function nearestLandmark(v, p) {
  let best = null;
  let bd = Infinity;
  for (const l of v.landmarks) {
    const d = (l.point.lat - p.lat) ** 2 + (l.point.lon - p.lon) ** 2;
    if (d < bd) { bd = d; best = l; }
  }
  return best;
}

export const deviceName = (a) => (a.kind === "ambulance" ? (a.device === "smart" ? "Crew screen" : "Feature phone") : (a.device === "smart" ? "Smartphone" : "Feature phone"));
