// The design's scenarios S1-S8, played on the phones of the page: each
// resets the world with the chosen phone combination, then presses the keys
// (feature phones) or taps the buttons (smartphones and the crew screen) of
// the actors, through the same API a person uses. Waits are on the world's
// state, never on fixed times, so every pace works.
import { optionFor, saved, minutes } from "./derive.js";

const offerTo = (actor, msg) => (v) => v.actors.find((a) => a.id === actor)?.offers.some((o) => !msg || o.msg === msg);
const stageOf = (actor, stage) => (v) => v.actors.find((a) => a.id === actor)?.jobs.some((j) => j.stage === stage);
const statusOf = (actor, status) => (v) => v.actors.find((a) => a.id === actor)?.status === status;
const incOf = (caller) => (v) => v.incidents.find((i) => i.caller === caller);
const stateOf = (caller, state) => (v) => incOf(caller)(v)?.state === state;

const step = (label, run) => ({ label, run });

function deliver(unit) {
  return [
    step(`${unit} reaches the victim`, (d) => d.wait(stageOf(d.id(unit), "pickup_ready", { fast: true }), "the ambulance on scene")),
    step(`The crew confirms the pick-up: the responder is released`, (d) => d.choose(d.id(unit), "picked")),
    step(`${unit} drives to the facility`, (d) => d.wait(stageOf(d.id(unit), "at_facility", { fast: true }), "the ambulance at the facility")),
    step(`The crew confirms the delivery (M15): closed`, (d) => d.choose(d.id(unit), "delivered")),
  ];
}

function bodaDelivers(rider) {
  return [
    step(`${rider} takes the victim to the facility`, (d) => d.wait(stageOf(d.id(rider), "at_facility", { fast: true }), "the rider at the facility")),
    step(`${rider} confirms the delivery (M15): closed`, (d) => d.choose(d.id(rider), "delivered")),
  ];
}

const id = (label) => label.toLowerCase().replace("ambulance ", "amb-").replace(" ", "-");

const S1_START = [
  step("Caller 1 reports an injury at Test Market 1 (M1); Ambulance 4 is put on standby at once (M2)", (d) => d.report("caller-1", "injury")),
  step("VHT 1 is within 300 m and nearer than any boda rider: asked first (M3)", (d) => d.wait(offerTo("vht-1"), "VHT 1's request")),
  step("VHT 1 accepts: details (M4), the caller told (M5), the ambulance updated (M6), Boda 1 on standby (M7)", (d) => d.choose("vht-1", "accept")),
  step("VHT 1 walks to the victim", (d) => d.wait(stageOf("vht-1", "on_scene"), "VHT 1 on scene", { fast: true })),
];

const S2_START = [
  step("Caller 2 reports at Test School 2 (M1); Ambulance 1 on standby (M2)", (d) => d.report("caller-2", "injury")),
  step("Boda 2 is nearer than any VHT: he is the first responder (M3)", (d) => d.wait(offerTo("boda-2"), "Boda 2's request")),
  step("Boda 2 accepts (M4, M5, M6); no VHT is involved", (d) => d.choose("boda-2", "accept")),
  step("Boda 2 rides to the victim and gives first aid", (d) => d.wait(stageOf("boda-2", "on_scene"), "Boda 2 on scene", { fast: true })),
];

const S3_START = [
  step("Caller 3 reports at Test Market 3 (M1); Ambulance 5 on standby (M2)", (d) => d.report("caller-3", "injury")),
  step("VHT 3 is nearest but 490 m away, past 300 m: asked (M3)", (d) => d.wait(offerTo("vht-3"), "VHT 3's request")),
  step("VHT 3 accepts (M5, M6); Boda 4, the rider nearest VHT 3, is asked to pick them up (M8)", (d) => d.choose("vht-3", "accept")),
  step("Boda 4 accepts the pick-up; VHT 3 gets his details (M9)", async (d) => { await d.wait(offerTo("boda-4", "M8"), "Boda 4's pick-up"); await d.choose("boda-4", "accept"); }),
  step("Boda 4 collects VHT 3 and drops them at the victim, then waits on scene", (d) => d.wait(stageOf("vht-3", "on_scene"), "VHT 3 on scene", { fast: true })),
];

export const SCENARIOS = [
  {
    id: "S1", title: "S1 · The VHT walks", text: "A VHT within 300 m is first; the nearest boda rider stands by; the ambulance stands by from the report.",
    branches: {
      A: { label: "7A Ambulance", steps: [...S1_START,
        step("VHT 1: badly injured, cannot go on a boda (M10). Ambulance 4 dispatched (M11), Boda 1 stood down (M14)", (d) => d.choose("vht-1", "assess:ambulance")),
        step("Ambulance 4 acknowledges; VHT 1 and the caller are told (M13)", async (d) => { await d.wait(offerTo("amb-4"), "the dispatch"); await d.choose("amb-4", "ack"); }),
        ...deliver("Ambulance 4")] },
      B: { label: "7B Boda", steps: [...S1_START,
        step("VHT 1: minor injury, boda transport (M10). Boda 1 alerted (M12), Ambulance 4 stood down (M14)", (d) => d.choose("vht-1", "assess:boda")),
        step("Boda 1 acknowledges; VHT 1 and the caller are told (M13)", async (d) => { await d.wait(offerTo("boda-1", "M12"), "the transport alert"); await d.choose("boda-1", "ack"); }),
        ...bodaDelivers("Boda 1")] },
      C: { label: "7C None", steps: [...S1_START,
        step("VHT 1: no transport needed (M10). Boda 1 and Ambulance 4 stood down (M14): closed", (d) => d.choose("vht-1", "assess:none"))] },
    },
  },
  {
    id: "S2", title: "S2 · The boda rider is first", text: "A trained boda rider nearer than any VHT gives first aid and decides on the ambulance alone.",
    branches: {
      A: { label: "6A Ambulance", steps: [...S2_START,
        step("Boda 2: ambulance needed (M10); Ambulance 1 dispatched (M11)", (d) => d.choose("boda-2", "assess:ambulance")),
        step("Ambulance 1 acknowledges; Boda 2 and the caller are told (M13)", async (d) => { await d.wait(offerTo("amb-1"), "the dispatch"); await d.choose("amb-1", "ack"); }),
        ...deliver("Ambulance 1")] },
      B: { label: "6B He transports", steps: [...S2_START,
        step("Boda 2 will transport the victim himself (M10): Ambulance 1 stood down (M14), the caller told (M13)", (d) => d.choose("boda-2", "assess:self")),
        ...bodaDelivers("Boda 2")] },
      C: { label: "6C None", steps: [...S2_START,
        step("Boda 2: no transport needed (M10); Ambulance 1 stood down (M14): closed", (d) => d.choose("boda-2", "assess:none"))] },
    },
  },
  {
    id: "S3", title: "S3 · The VHT is picked up", text: "The nearest VHT is past 300 m: the boda rider nearest them brings them, then waits on scene.",
    branches: {
      A: { label: "8A Ambulance", steps: [...S3_START,
        step("VHT 3: ambulance needed (M10); Ambulance 5 dispatched (M11), Boda 4 stood down (M14)", (d) => d.choose("vht-3", "assess:ambulance")),
        step("Ambulance 5 acknowledges (M13)", async (d) => { await d.wait(offerTo("amb-5"), "the dispatch"); await d.choose("amb-5", "ack"); }),
        ...deliver("Ambulance 5")] },
      B: { label: "8B Boda", steps: [...S3_START,
        step("VHT 3: boda transport (M10). Boda 4, already on scene, is alerted (M12); Ambulance 5 stood down (M14)", (d) => d.choose("vht-3", "assess:boda")),
        step("Boda 4 acknowledges (M13)", async (d) => { await d.wait(offerTo("boda-4", "M12"), "the transport alert"); await d.choose("boda-4", "ack"); }),
        ...bodaDelivers("Boda 4")] },
      C: { label: "8C None", steps: [...S3_START,
        step("VHT 3: no transport needed (M10); Boda 4 and Ambulance 5 stood down (M14): closed", (d) => d.choose("vht-3", "assess:none"))] },
    },
  },
  {
    id: "S4", title: "S4 · Decline and timeout cascade", text: "Each no moves the call to the next nearest, and R2 picks the scenario again from their position.",
    branches: {
      run: { label: "Play", steps: [
        step("Caller 1 reports at Test Market 1; VHT 1 is asked (M3)", async (d) => { await d.report("caller-1", "injury"); await d.wait(offerTo("vht-1"), "VHT 1's request"); }),
        step("VHT 1 declines (by SMS reply code on a feature phone)", (d) => d.choose("vht-1", "decline", { sms: true })),
        step("Without VHT 1, Boda 1 is nearer than any VHT: asked as S2", (d) => d.wait(offerTo("boda-1"), "Boda 1's request")),
        step("Boda 1 does not answer: the response timeout runs out", (d) => d.wait(offerTo("boda-3"), "the timeout, then Boda 3")),
        step("Boda 3 declines", (d) => d.choose("boda-3", "decline")),
        step("VHT 5 is next: past 300 m, so S3 follows", (d) => d.wait(offerTo("vht-5"), "VHT 5's request")),
        step("VHT 5 accepts; the caller is told (M5); a pick-up is asked (M8)", (d) => d.choose("vht-5", "accept")),
        step("Boda 3 accepts the pick-up: declining the first request did not exclude him from another role", async (d) => {
          await d.wait(offerTo("boda-3", "M8"), "the pick-up request"); await d.choose("boda-3", "accept");
        }),
        step("VHT 5 is brought to the victim", (d) => d.wait(stageOf("vht-5", "on_scene"), "VHT 5 on scene", { fast: true })),
        step("VHT 5: no transport needed: closed", (d) => d.choose("vht-5", "assess:none"))] },
    },
  },
  {
    id: "S5", title: "S5 · The ambulance cannot go", text: "The standby ambulance does not acknowledge: the next nearest goes; with none, the agent at once.",
    branches: {
      A: { label: "No acknowledgement", steps: [...S1_START,
        step("VHT 1: ambulance needed (M10); Ambulance 4 dispatched (M11)", (d) => d.choose("vht-1", "assess:ambulance")),
        step("Ambulance 4 does not acknowledge in time: Ambulance 2, the next nearest, gets M11", (d) => d.wait(offerTo("amb-2"), "the timeout, then Ambulance 2")),
        step("Ambulance 2 acknowledges (M13)", (d) => d.choose("amb-2", "ack")),
        ...deliver("Ambulance 2")] },
      B: { label: "None available", steps: [
        step("Ambulances 1, 2, 3 and 5 are off duty: only Ambulance 4 is free", async (d) => { for (const a of ["amb-1", "amb-2", "amb-3", "amb-5"]) await d.choose(a, "off"); }),
        ...S1_START,
        step("VHT 1: ambulance needed (M10); Ambulance 4 dispatched (M11)", (d) => d.choose("vht-1", "assess:ambulance")),
        step("Ambulance 4 cannot go: no ambulance left, so the agent gets it at once (M16, M17)", async (d) => {
          await d.wait(offerTo("amb-4"), "the dispatch"); await d.choose("amb-4", "decline"); await d.wait(stateOf("caller-1", "escalated"), "the escalation");
        }),
        step("The agent calls EMS control and the facility", async (d) => { const inc = incOf("caller-1")(d.view()); await d.agent(inc.id, "call", "ems"); await d.agent(inc.id, "call", "facility"); }),
        step("The agent records the outcome and closes the incident; VHT 1 is stood down", async (d) => {
          const inc = incOf("caller-1")(d.view()); await d.agent(inc.id, "outcome", "", "Taken to the facility by private car"); await d.agent(inc.id, "close");
        })] },
    },
  },
  {
    id: "S6", title: "S6 · Nobody accepts", text: "Every responder asked declines or lets it lapse: after the 10-minute search the agent takes over.",
    pace: 20,
    branches: {
      run: { label: "Play", steps: [
        step("Caller 6 reports at Test Well 2; Ambulance 1 on standby (M2)", (d) => d.report("caller-6", "illness")),
        step("Each responder asked declines, or lets the request lapse (every third), nearest first, until the search time ends", async (d) => {
          const escalated = (v) => Boolean(incOf("caller-6")(v)?.escalation);
          for (let n = 0; !escalated(d.view()); n++) {
            await d.wait((v) => escalated(v) || v.actors.some((a) => a.offers.some((o) => o.kind === "first")), "the next request", { ms: 120000 });
            const o = d.view().actors.flatMap((a) => a.offers).find((x) => x.kind === "first");
            if (!o) continue;
            if (n % 3 === 2) await d.wait((v) => escalated(v) || !v.actors.some((a) => a.offers.some((x) => x.id === o.id)), "the request to lapse", { ms: 120000 });
            else await d.choose(o.actor, "decline").catch(() => {}); // it may lapse first: the answer is no either way
          }
        }),
        step("Escalated (M16 to the agent, M17 to the caller): the agent dispatches the standby ambulance", async (d) => {
          const inc = incOf("caller-6")(d.view()); await d.agent(inc.id, "call", "caller"); await d.agent(inc.id, "dispatch", "amb-1");
        }),
        step("Ambulance 1 acknowledges", async (d) => { await d.wait(offerTo("amb-1"), "the dispatch"); await d.choose("amb-1", "ack"); }),
        ...deliver("Ambulance 1")] },
    },
  },
  {
    id: "S7", title: "S7 · The standby rider drops out", text: "The replacement takes over at the same stage, with the same messages and menus.",
    branches: {
      run: { label: "Play", steps: [...S1_START.slice(0, 3),
        step("Boda 1 can no longer help (R10 menu): released (M14)", async (d) => { await d.wait(statusOf("boda-1", "standby"), "Boda 1 on standby"); await d.choose("boda-1", "canthelp"); }),
        step("Boda 3, the next nearest, is asked to replace him (M18 = M7)", (d) => d.wait(offerTo("boda-3", "M18"), "the replacement request")),
        step("Boda 3 accepts and stands by in Boda 1's place", (d) => d.choose("boda-3", "accept")),
        S1_START[3],
        step("VHT 1: boda transport (M10): the replacement gets the alert (M12)", (d) => d.choose("vht-1", "assess:boda")),
        step("Boda 3 acknowledges (M13)", async (d) => { await d.wait(offerTo("boda-3", "M12"), "the transport alert"); await d.choose("boda-3", "ack"); }),
        ...bodaDelivers("Boda 3")] },
    },
  },
  {
    id: "S8", title: "S8 · Two incidents, one trip", text: "Responders are scarce: one rider brings the VHT to incident 1, then rides on to incident 2. Two standby ambulances.",
    branches: {
      run: { label: "Play", steps: [
        step("Caller 4 reports at Test Market 4 (incident 1); Ambulance 3 on standby", (d) => d.report("caller-4", "injury")),
        step("VHT 4 (470 m, past 300 m) accepts; Boda 5 is asked to pick them up (M8)", async (d) => { await d.wait(offerTo("vht-4"), "VHT 4's request"); await d.choose("vht-4", "accept"); await d.wait(offerTo("boda-5", "M8"), "the pick-up"); }),
        step("Caller 5 reports 570 m away (incident 2): Ambulance 3 is nearest but on standby, so Ambulance 4 stands by too (R9)", (d) => d.report("caller-5", "illness")),
        step("No other responder within 1 km: the pick-up becomes a shared trip (M19, R13)", (d) => d.wait(offerTo("boda-5", "M19"), "the shared trip")),
        step("Boda 5 accepts: VHT 4 gets his details (M9), caller 5 is told (M5), both ambulances updated (M6)", (d) => d.choose("boda-5", "accept")),
        step("Boda 5 collects VHT 4, drops them at incident 1, rides on to incident 2", async (d) => {
          await d.wait(stageOf("vht-4", "on_scene"), "VHT 4 at incident 1", { fast: true }); await d.wait(stageOf("boda-5", "on_scene"), "Boda 5 at incident 2", { fast: true });
        }),
        step("Incident 2 confirms first: it gets the standby ambulance nearest it (Ambulance 3)", async (d) => {
          await d.choose("boda-5", "assess:ambulance"); await d.wait(offerTo("amb-3"), "the dispatch"); await d.choose("amb-3", "ack");
        }),
        step("Ambulance 4 stays on standby for incident 1; VHT 4: no transport needed, so it is stood down", (d) => d.choose("vht-4", "assess:none")),
        ...deliver("Ambulance 3")] },
    },
  },
];

export const IDLE = { phase: "idle" };

// runScenario plays one branch; progress(state) is called at every step.
export async function runScenario(sc, branch, deps, progress) {
  const steps = sc.branches[branch].steps;
  const base = { id: sc.id, branch, title: `${sc.title} · ${sc.branches[branch].label}`, total: steps.length + 1 };
  const d = { ...deps, id };
  let i = 0;
  try {
    progress({ ...base, phase: "running", step: 0, label: "Resetting the world with the chosen phones" });
    await deps.reset();
    await deps.setPace(sc.pace || deps.pace);
    for (const s of steps) {
      i++;
      progress({ ...base, phase: "running", step: i, label: s.label });
      await s.run(d);
      await deps.sleep(deps.gap);
    }
    const v = deps.view();
    const lines = v.incidents.slice().reverse().map((inc) => {
      const s = saved(inc, v.params, Date.parse(v.now));
      return `${inc.ref}: ${s.onScene !== null ? "responder with the victim after " + minutes(s.onScene) : "no responder on scene"}; ambulance ${s.ambulance}`;
    });
    progress({ ...base, phase: "done", step: i, result: lines.join(". ") + "." });
  } catch (err) {
    if (deps.signal.aborted) progress({ ...base, phase: "cancelled", step: i });
    else progress({ ...base, phase: "failed", step: i, reason: err.message || String(err) });
  }
}

export { optionFor };
