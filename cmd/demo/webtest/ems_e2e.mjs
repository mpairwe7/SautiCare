// Plays every scenario of the ambulance dispatch option (S1-S8, each
// branch) against a running demo, over its HTTP API, on each phone
// combination: what the page's scenario buttons do, without a browser.
// A feature phone answers a request on its USSD push, else by dialling the
// code or replying by SMS (in turn); a smartphone, the app and the crew
// screen act through their buttons; the agent through the agent screen.
//
//   node cmd/demo/webtest/ems_e2e.mjs [base URL] [preset ...]
//   node cmd/demo/webtest/ems_e2e.mjs http://127.0.0.1:7860 config feature smart mixed
//   E2E_ONLY=S1-7A,S8 node cmd/demo/webtest/ems_e2e.mjs <url>   # some scenarios only
//
// Every answer window is 5 real minutes, so "Window", S4 and S5-noack each
// wait that long; a full run takes about 20 minutes per phone combination.
//
// It resets the demo's ambulance world: do not run it against a demo in use.

const BASE = (process.argv[2] || "http://127.0.0.1:7860").replace(/\/$/, "");
const PRESETS = process.argv.slice(3).length ? process.argv.slice(3) : ["config", "feature", "smart", "mixed"];
const BASE_PACE = 10;
const FAST = 30;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function call(method, path, body) {
  for (let attempt = 0; ; attempt++) {
    try {
      const res = await fetch(BASE + "/" + path, {
        method, headers: { "Content-Type": "application/json", "ngrok-skip-browser-warning": "1" },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      const data = await res.json().catch(() => ({}));
      return { status: res.status, data };
    } catch (err) {
      if (attempt >= 4) throw err;
      await sleep(500 * (attempt + 1));
    }
  }
}

let v = null;
async function state() { const r = await call("GET", "api/ems/state"); if (r.status !== 200) throw new Error("state " + r.status); v = r.data; return v; }
const actor = (id) => v.actors.find((a) => a.id === id);
const incOf = (caller) => v.incidents.find((i) => i.caller === caller);
const got = (id, msg) => actor(id).inbox.some((m) => m.id === msg);

async function waitFor(pred, what, { ms = 120000, fast = false } = {}) {
  if (fast) await call("POST", "api/ems/pace", { pace: FAST });
  try {
    const end = Date.now() + ms;
    for (;;) {
      await state();
      if (pred()) return;
      if (Date.now() > end) throw new Error("waited too long for " + what);
      await sleep(300);
    }
  } finally {
    if (fast) await call("POST", "api/ems/pace", { pace: BASE_PACE });
  }
}

let turn = 0;

// report: the app's emergency button, or USSD (type, ward, landmark).
async function report(caller, type = "injury") {
  await state();
  const a = actor(caller);
  if (a.device === "smart") {
    const r = await call("POST", "api/ems/report", { caller, type });
    if (r.status !== 200) throw new Error(`${caller} report: ${r.data.error}`);
  } else {
    const lm = v.landmarks.reduce((b, l) => ((l.point.lat - a.pos.lat) ** 2 + (l.point.lon - a.pos.lon) ** 2 < (b.point.lat - a.pos.lat) ** 2 + (b.point.lon - a.pos.lon) ** 2 ? l : b));
    const keys = [String(v.types.findIndex((t) => t.id === type) + 1), String(v.wards.findIndex((w) => w.id === lm.ward) + 1),
      String(v.landmarks.filter((l) => l.ward === lm.ward).findIndex((l) => l.id === lm.id) + 1)];
    let r = await call("POST", "api/ems/ussd", { actor: caller, session: "", input: "" });
    for (const k of keys) r = await call("POST", "api/ems/ussd", { actor: caller, session: r.data.session, input: k });
    if (!/received/.test(r.data.text || "")) throw new Error(`${caller} USSD report: ${r.data.text || r.data.error}`);
  }
  await state();
}

// choose takes an option of an actor's menu whose act starts with prefix.
async function choose(id, prefix, { sms = false } = {}) {
  await waitFor(() => actor(id).menu.options.some((o) => o.act.startsWith(prefix)), `${id} ${prefix}`, { ms: 60000 });
  const a = actor(id);
  const o = a.menu.options.find((x) => x.act.startsWith(prefix));
  let text = "";
  if (a.device === "smart") {
    const r = await call("POST", "api/ems/act", { actor: id, act: o.act });
    if (r.status !== 200) throw new Error(`${id} ${o.act}: ${r.data.error}`);
    text = r.data.text;
  } else {
    const push = a.offers.find((x) => x.push && o.act.endsWith(":" + x.id));
    const isPrompt = /^(accept|decline|ack):/.test(o.act);
    if (push) {
      const r = await call("POST", "api/ems/ussd", { actor: id, session: "push:" + push.id, input: o.key });
      text = r.data.text || "";
    }
    if (!text || /session ended/i.test(text)) {
      if (sms || (isPrompt && turn++ % 2 === 1)) {
        const r = await call("POST", "api/ems/sms", { actor: id, text: o.key });
        text = r.data.reply || r.data.error || "";
      } else {
        const r0 = await call("POST", "api/ems/ussd", { actor: id, session: "", input: "" });
        const r = await call("POST", "api/ems/ussd", { actor: id, session: r0.data.session, input: o.key });
        text = r.data.text || r.data.error || "";
      }
    }
    if (/^Choose|ended|not |matches nothing/.test(text)) throw new Error(`${id} ${o.act}: ${text}`);
  }
  await state();
  return text;
}

async function agent(incident, action, target = "", text = "") {
  const r = await call("POST", "api/ems/agent", { incident, action, target, text });
  if (r.status !== 200) throw new Error(`agent ${action}: ${r.data.error}`);
}

const offerTo = (id, msg) => () => actor(id).offers.some((o) => !msg || o.msg === msg);
const stage = (id, s) => () => actor(id).jobs.some((j) => j.stage === s);

function expect(cond, what) { if (!cond) throw new Error("expected " + what); }

function expectMsgs(list) {
  for (const [id, msgs] of Object.entries(list)) for (const m of msgs) expect(got(id, m), `${id} to get ${m}`);
}

function expectAllFree() {
  const busy = v.actors.filter((a) => a.status !== "available" && a.onDuty);
  expect(!busy.length, "everyone Available, not " + busy.map((a) => `${a.id}=${a.status}`).join(", "));
}

async function deliver(unit) {
  await waitFor(stage(unit, "pickup_ready"), unit + " on scene", { fast: true });
  await choose(unit, "picked");
  await waitFor(stage(unit, "at_facility"), unit + " at the facility", { fast: true });
  expectMsgs({ [unit]: ["M15"] });
  await choose(unit, "delivered");
}

async function bodaDelivers(rider) {
  await waitFor(stage(rider, "at_facility"), rider + " at the facility", { fast: true });
  await choose(rider, "delivered");
}

async function s1Start() {
  await report("caller-1");
  expectMsgs({ "caller-1": ["M1"], "amb-4": ["M2"] });
  await waitFor(offerTo("vht-1", "M3"), "VHT 1's M3");
  await choose("vht-1", "accept");
  expectMsgs({ "vht-1": ["M4"], "caller-1": ["M5"], "amb-4": ["M6"], "boda-1": ["M7"] });
  await waitFor(stage("vht-1", "on_scene"), "VHT 1 on scene", { fast: true });
}

async function s2Start() {
  await report("caller-2");
  await waitFor(offerTo("boda-2", "M3"), "Boda 2's M3");
  await choose("boda-2", "accept");
  expectMsgs({ "boda-2": ["M4"], "caller-2": ["M5"], "amb-1": ["M2", "M6"] });
  expect(!v.actors.some((a) => a.kind === "vht" && (got(a.id, "M3") || got(a.id, "M7"))), "no VHT involved in S2");
  await waitFor(stage("boda-2", "on_scene"), "Boda 2 on scene", { fast: true });
}

async function s3Start() {
  await report("caller-3");
  await waitFor(offerTo("vht-3", "M3"), "VHT 3's M3");
  await choose("vht-3", "accept");
  await waitFor(offerTo("boda-4", "M8"), "Boda 4's M8");
  await choose("boda-4", "accept");
  expectMsgs({ "vht-3": ["M9"], "caller-3": ["M5"], "amb-5": ["M2", "M6"] });
  expect(!got("vht-3", "M4"), "no M4 in S3: M9 carries the details");
  await waitFor(stage("vht-3", "on_scene"), "VHT 3 on scene", { fast: true });
  expect(stage("boda-4", "waiting")(), "Boda 4 waiting on scene");
}

const SCENARIOS = {
  "Window": async () => {
    // Nobody answers VHT 1: the next nearest is asked only after 5 real minutes.
    await report("caller-1");
    expect(v.effective === 1, `the clock runs in real time while VHT 1 is asked, not x${v.effective}`);
    const t0 = Date.now();
    await waitFor(offerTo("boda-1", "M3"), "VHT 1's 5 minutes, then Boda 1", { ms: 420000 });
    const s = (Date.now() - t0) / 1000;
    expect(s >= 290 && s <= 320, `VHT 1 had about 5 real minutes, not ${s.toFixed(0)} s`);
    await choose("boda-1", "decline");
    await choose("boda-3", "accept");
    await waitFor(stage("boda-3", "on_scene"), "Boda 3 on scene", { fast: true });
    await choose("boda-3", "assess:none");
  },
  "S1-7A": async () => { await s1Start(); await choose("vht-1", "assess:ambulance"); expectMsgs({ "boda-1": ["M14"] }); await waitFor(offerTo("amb-4", "M11"), "M11"); await choose("amb-4", "ack"); expectMsgs({ "vht-1": ["M13"], "caller-1": ["M13"] }); await deliver("amb-4"); },
  "S1-7B": async () => { await s1Start(); await choose("vht-1", "assess:boda"); expectMsgs({ "amb-4": ["M14"] }); await waitFor(offerTo("boda-1", "M12"), "M12"); await choose("boda-1", "ack"); expectMsgs({ "vht-1": ["M13"], "caller-1": ["M13"] }); await bodaDelivers("boda-1"); },
  "S1-7C": async () => { await s1Start(); await choose("vht-1", "assess:none"); expectMsgs({ "boda-1": ["M14"], "amb-4": ["M14"] }); },
  "S2-6A": async () => { await s2Start(); await choose("boda-2", "assess:ambulance"); await waitFor(offerTo("amb-1", "M11"), "M11"); await choose("amb-1", "ack"); expectMsgs({ "boda-2": ["M13"], "caller-2": ["M13"] }); await deliver("amb-1"); },
  "S2-6B": async () => { await s2Start(); await choose("boda-2", "assess:self"); expectMsgs({ "amb-1": ["M14"], "caller-2": ["M13"] }); await bodaDelivers("boda-2"); },
  "S2-6C": async () => { await s2Start(); await choose("boda-2", "assess:none"); expectMsgs({ "amb-1": ["M14"] }); },
  "S3-8A": async () => { await s3Start(); await choose("vht-3", "assess:ambulance"); expectMsgs({ "boda-4": ["M14"] }); await waitFor(offerTo("amb-5", "M11"), "M11"); await choose("amb-5", "ack"); await deliver("amb-5"); },
  "S3-8B": async () => { await s3Start(); await choose("vht-3", "assess:boda"); expectMsgs({ "amb-5": ["M14"] }); await waitFor(offerTo("boda-4", "M12"), "M12"); await choose("boda-4", "ack"); await bodaDelivers("boda-4"); },
  "S3-8C": async () => { await s3Start(); await choose("vht-3", "assess:none"); expectMsgs({ "boda-4": ["M14"], "amb-5": ["M14"] }); },
  "S4": async () => {
    await report("caller-1");
    await waitFor(offerTo("vht-1", "M3"), "VHT 1's M3");
    await choose("vht-1", "decline", { sms: true });
    await waitFor(offerTo("boda-1", "M3"), "Boda 1 next (S2)");
    await waitFor(offerTo("boda-3", "M3"), "Boda 1's 5-minute timeout, then Boda 3", { ms: 420000 });
    await choose("boda-3", "decline");
    await waitFor(offerTo("vht-5", "M3"), "VHT 5 next (S3)");
    await choose("vht-5", "accept");
    await waitFor(offerTo("boda-3", "M8"), "the pick-up");
    await choose("boda-3", "accept");
    await waitFor(stage("vht-5", "on_scene"), "VHT 5 on scene", { fast: true });
    const answers = Object.fromEntries(incOf("caller-1").contacts.map((c) => [c.actor + " " + c.msg, c.answer]));
    expect(answers["vht-1 M3"] === "declined" && answers["boda-1 M3"] === "no_answer" && answers["boda-3 M3"] === "declined", "the cascade's answers " + JSON.stringify(answers));
    await choose("vht-5", "assess:none");
  },
  "S5-noack": async () => {
    await s1Start();
    await choose("vht-1", "assess:ambulance");
    await waitFor(offerTo("amb-2", "M11"), "Ambulance 4's 5-minute timeout, then Ambulance 2", { ms: 420000 });
    await choose("amb-2", "ack");
    await deliver("amb-2");
  },
  "S5-none": async () => {
    for (const a of ["amb-1", "amb-2", "amb-3", "amb-5"]) await choose(a, "off");
    await s1Start();
    await choose("vht-1", "assess:ambulance");
    await waitFor(offerTo("amb-4", "M11"), "M11");
    await choose("amb-4", "decline");
    await waitFor(() => incOf("caller-1").state === "escalated", "the escalation");
    expectMsgs({ agent: ["M16"], "caller-1": ["M17"], "vht-1": ["M17"] });
    const inc = incOf("caller-1");
    await agent(inc.id, "call", "ems");
    await agent(inc.id, "outcome", "", "Taken to the facility by private car");
    await agent(inc.id, "close");
    await state();
    expectMsgs({ "vht-1": ["M14"] });
  },
  "S6": async () => {
    await call("POST", "api/ems/pace", { pace: 20 });
    await report("caller-6", "illness");
    const asked = new Set();
    while (!incOf("caller-6").escalation) {
      await waitFor(() => incOf("caller-6").escalation || v.actors.some((a) => a.offers.some((o) => o.kind === "first")), "the next request");
      const o = v.actors.flatMap((a) => a.offers).find((x) => x.kind === "first");
      if (!o) continue;
      asked.add(o.actor);
      await choose(o.actor, "decline");
    }
    await call("POST", "api/ems/pace", { pace: BASE_PACE });
    expect(asked.size === 12, `every community responder asked in turn: ${asked.size}`);
    const inc = incOf("caller-6");
    const after = (Date.parse(inc.times.escalated) - Date.parse(inc.times.reported)) / 60000;
    expect(after >= 10, `escalated after the 10-minute search, not ${after.toFixed(1)} min`);
    expectMsgs({ agent: ["M16"], "caller-6": ["M17"] });
    await agent(inc.id, "dispatch", "amb-1");
    await waitFor(offerTo("amb-1", "M11"), "M11");
    await choose("amb-1", "ack");
    await deliver("amb-1");
  },
  "S7": async () => {
    await report("caller-1");
    await waitFor(offerTo("vht-1", "M3"), "VHT 1's M3");
    await choose("vht-1", "accept");
    await waitFor(() => actor("boda-1").status === "standby", "Boda 1 on standby");
    await choose("boda-1", "canthelp");
    expectMsgs({ "boda-1": ["M14"] });
    await waitFor(offerTo("boda-3", "M18"), "Boda 3's M18");
    expect(actor("boda-3").offers[0].text.includes("Replacing Boda 1"), "M18 marked Replacing Boda 1");
    await choose("boda-3", "accept");
    await waitFor(stage("vht-1", "on_scene"), "VHT 1 on scene", { fast: true });
    await choose("vht-1", "assess:boda");
    await waitFor(offerTo("boda-3", "M12"), "the replacement gets M12");
    await choose("boda-3", "ack");
    await bodaDelivers("boda-3");
  },
  "S8": async () => {
    await report("caller-4");
    await waitFor(offerTo("vht-4", "M3"), "VHT 4's M3");
    await choose("vht-4", "accept");
    await waitFor(offerTo("boda-5", "M8"), "Boda 5's M8");
    await report("caller-5", "illness");
    expectMsgs({ "amb-3": ["M2"], "amb-4": ["M2"] });
    const i2 = incOf("caller-5");
    expect(i2.standby.includes("amb-3") && i2.standby.includes("amb-4"), "two standby ambulances for incident 2 (R9): " + i2.standby);
    await waitFor(offerTo("boda-5", "M19"), "the shared trip M19");
    await choose("boda-5", "accept");
    expectMsgs({ "vht-4": ["M9"], "caller-5": ["M5"] });
    await waitFor(stage("vht-4", "on_scene"), "VHT 4 at incident 1", { fast: true });
    await waitFor(stage("boda-5", "on_scene"), "Boda 5 at incident 2", { fast: true });
    await choose("boda-5", "assess:ambulance");
    await waitFor(() => actor("amb-3").offers.some((o) => o.incident === incOf("caller-5").id), "Ambulance 3 to incident 2");
    await choose("amb-3", "ack");
    expect(incOf("caller-4").standby.includes("amb-4"), "Ambulance 4 now stands by for incident 1");
    await choose("vht-4", "assess:none");
    expectMsgs({ "amb-4": ["M14"] });
    await deliver("amb-3");
  },
};

const ONLY = (process.env.E2E_ONLY || "").split(",").filter(Boolean);
const results = [];
for (const preset of PRESETS) {
  for (const [name, run] of Object.entries(SCENARIOS)) {
    if (ONLY.length && !ONLY.includes(name)) continue;
    const t0 = Date.now();
    let outcome = "PASS";
    try {
      const r = await call("POST", "api/ems/reset", { preset });
      if (r.status !== 200) throw new Error("reset: " + r.data.error);
      await call("POST", "api/ems/pace", { pace: BASE_PACE });
      await run();
      await state();
      for (const inc of v.incidents) expect(inc.state === "closed", `${inc.ref} closed, not ${inc.state}`);
      expectAllFree();
    } catch (err) {
      outcome = "FAIL " + err.message;
    }
    const line = `${preset.padEnd(8)} ${name.padEnd(9)} ${((Date.now() - t0) / 1000).toFixed(0).padStart(4)} s  ${outcome}`;
    results.push(line);
    console.log(line);
  }
}
await call("POST", "api/ems/reset", { preset: "config" });
await call("POST", "api/ems/pace", { pace: BASE_PACE });
const failed = results.filter((l) => l.includes("FAIL")).length;
console.log(`\n${results.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
