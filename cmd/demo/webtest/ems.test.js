import { test } from "node:test";
import assert from "node:assert/strict";
import { saved, figures, ussdKeys, optionFor, incidentOf, nearestLandmark, mmss, minutes, distance } from "../web/ems/derive.js";
import { SCENARIOS } from "../web/ems/scenarios.js";

const at = (min) => new Date(Date.UTC(2026, 10, 25, 9, 0, 0) + min * 60000).toISOString();
const params = { baselineMin: 50, baselineMax: 60, searchS: 600 };
const inc = (over) => ({ id: "inc-1", ref: "SC-001", state: "assessing", standby: ["amb-4"], times: { reported: at(0) }, ...over });

test("a responder on scene shows the minutes saved against the 50-60 minute ambulance baseline", () => {
  const s = saved(inc({ times: { reported: at(0), on_scene: at(4) } }), params, Date.parse(at(6)));
  assert.equal(s.onScene, 4 * 60000);
  assert.deepEqual(s.earlier, [46 * 60000, 56 * 60000]);
  assert.equal(s.ambulance, "on standby since the report");
  assert.equal(s.elapsed, 6 * 60000);
});

test("an ambulance stood down on the assessment is a trip avoided", () => {
  const s = saved(inc({ assessment: "boda", standby: [], times: { reported: at(0), on_scene: at(3), closed: at(20) } }), params, Date.parse(at(30)));
  assert.equal(s.avoided, true);
  assert.match(s.ambulance, /not needed/);
  assert.equal(s.elapsed, 20 * 60000);
});

test("a dispatched ambulance reports when it reached the victim", () => {
  const s = saved(inc({ assessment: "ambulance", ambulance: "amb-4", times: { reported: at(0), on_scene: at(4), ambulance_on_scene: at(17) } }), params, Date.parse(at(18)));
  assert.equal(s.ambulance, "on scene 17 min after the report");
  assert.equal(s.avoided, false);
});

test("an incident the agent took over says so", () => {
  const s = saved(inc({ assessment: "ambulance", standby: [], escalation: { reason: "x", outcome: "Taken by private car" }, times: { reported: at(0), on_scene: at(3) } }), params, Date.parse(at(9)));
  assert.equal(s.ambulance, "needed, none available: the agent took over (Taken by private car)");
});

test("the figures take medians over the run and count messages by channel", () => {
  const v = {
    incidents: [
      inc({ id: "a", times: { reported: at(0), on_scene: at(2) }, assessment: "none", state: "closed" }),
      inc({ id: "b", times: { reported: at(0), on_scene: at(6), ambulance_on_scene: at(15) }, ambulance: "amb-1" }),
      inc({ id: "c", escalation: { reason: "x" } }),
    ],
    feed: [{ kind: "message", msg: "M1", channel: "sms" }, { kind: "message", msg: "M2", channel: "app" }, { kind: "event", text: "x" }, { kind: "message", msg: "M3", channel: "ussd" }],
  };
  const f = figures(v);
  assert.equal(f.open, 2);
  assert.equal(f.onSceneMedian, 4 * 60000);
  assert.equal(f.ambulanceMedian, 15 * 60000);
  assert.equal(f.avoided, 1);
  assert.equal(f.dispatched, 1);
  assert.equal(f.escalated, 1);
  assert.deepEqual(f.sent, { sms: 1, app: 1, ussd: 1 });
});

const v = {
  types: [{ id: "injury" }, { id: "illness" }],
  wards: [{ id: "w01" }, { id: "w02" }],
  landmarks: [
    { id: "w01_a", ward: "w01", point: { lat: 0.377, lon: 32.557 } }, { id: "w01_b", ward: "w01", point: { lat: 0.378, lon: 32.555 } },
    { id: "w02_a", ward: "w02", point: { lat: 0.385, lon: 32.563 } }, { id: "w02_b", ward: "w02", point: { lat: 0.388, lon: 32.563 } },
  ],
};

test("a feature-phone caller's keys follow the menus' numbering: type, ward, landmark", () => {
  assert.deepEqual(ussdKeys(v, "illness", "w02_b"), ["2", "2", "2"]);
  assert.deepEqual(ussdKeys(v, "injury", "w01_a"), ["1", "1", "1"]);
  assert.equal(ussdKeys(v, "injury", "nowhere"), null);
  assert.equal(nearestLandmark(v, { lat: 0.3881, lon: 32.5629 }).id, "w02_b");
});

test("an actor's option and incident come from their stage-aware menu", () => {
  const a = { id: "vht-1", kind: "vht", menu: { incident: "inc-1", options: [{ key: "1", act: "assess:ambulance:inc-1" }, { key: "9", act: "canthelp" }] }, offers: [], jobs: [] };
  assert.equal(optionFor(a, "assess:ambulance").key, "1");
  assert.equal(optionFor(a, "accept"), null);
  assert.equal(incidentOf({ actors: [a], incidents: [{ id: "inc-1" }] }, "vht-1").id, "inc-1");
});

test("every scenario of the design is playable, each branch with its steps", () => {
  assert.deepEqual(SCENARIOS.map((s) => s.id), ["S1", "S2", "S3", "S4", "S5", "S6", "S7", "S8"]);
  for (const s of SCENARIOS) {
    for (const [k, b] of Object.entries(s.branches)) {
      assert.ok(b.steps.length >= 2, `${s.id} ${k}`);
      for (const st of b.steps) assert.equal(typeof st.run, "function", `${s.id} ${k}: ${st.label}`);
    }
  }
  assert.deepEqual(Object.keys(SCENARIOS[0].branches), ["A", "B", "C"]);
});

test("durations and distances read as the page writes them", () => {
  assert.equal(mmss(63000), "1:03");
  assert.equal(minutes(4.25 * 60000), "4.3 min");
  assert.equal(minutes(17 * 60000), "17 min");
  assert.equal(distance(222), "220 m");
  assert.equal(distance(1468), "1.5 km");
});
