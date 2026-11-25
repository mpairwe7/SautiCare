# How to run the EMS ambulance dispatch demo

**Type:** How-to (Diátaxis) · **Code:** `cmd/demo/ems/` (rules, world, menus), `cmd/demo/ems_web.go` (`/api/ems/*`), `cmd/demo/web/ems.html` and `cmd/demo/web/ems/` (the page) · **Configuration:** `config/ems.yaml` · **Design:** "Sauti Care x EMS Ambulance Dispatch" (cited by title, not committed)

The demo has a second page, **EMS ambulance dispatch** (`/ems.html`, linked from the top of the main page). It shows Sauti Care working with the EMS Uganda ambulance service. A trained community responder (a VHT or a boda boda rider) reaches the victim within minutes. The nearest ambulance is put on standby the moment the call comes in, and it is dispatched only when the responder on scene confirms that it is needed. A 24/7 human agent takes over when the platform cannot find help.

It is a preview inside the demo process. The design's dispatch rules R1–R13, the actor and incident statuses, the stages, the timers and messages M1–M19 run once, whatever phone each actor carries; the phone only changes the channel. No Sauti service runs these rules yet, and nothing reaches the operational store or the audit ledger. Its world needs no database: it works while the Sauti services start or reset, and has its own **Reset the world**.

## Open it
Run the demo as usual (`docker compose up --build`, or [the local tutorial](../tutorials/run-the-prototype-locally.md)), then open `http://127.0.0.1:7860/ems.html`.

## What is on the page

| Part | What it shows |
|---|---|
| Phones | A panel each for callers, VHTs, boda riders and **ambulance crews**, with a tab per actor and a switch for the actor's phone. A feature phone has a USSD screen on `*384*5#`, the network's USSD push for a request, and an SMS inbox with a reply box for the SMS fallback's reply codes. A smartphone runs the Sauti app: the caller's emergency button with GPS; a responder's alert with a sound, Accept and Decline, the incident with the caller's location, directions and a call button. The **crew screen** gives an ambulance its standby alerts and updates, the dispatch with directions and Acknowledge, then the pick-up and delivery confirmations. A crew can carry a feature phone instead. |
| Map | Every actor where they are, moving as the simulation moves them. Each open incident has the 300 m VHT radius, with lines for requests waiting for an answer, standby units and where each actor is heading. Select an actor to open their phone. |
| Human agent screen | Escalated incidents with the full record (M16): the timeline, every actor contacted and their answer, and the standby units. The agent records calls, dispatches or releases an ambulance, records the outcome and closes the incident. |
| Incidents | Each incident's timestamps in simulated time from the report, the time saved against the EMS baseline (50–60 minutes), who is on it and the timeline with each rule and message. |
| Activity | Every platform decision with its rule, and every message with its catalogue ID and channel. |
| Parameters | `config/ems.yaml` as loaded. |

**Answer windows and pace.** Whoever is asked (M3, M8, M11, M12, M18, M19) has 5 minutes to answer before Sauti asks the next nearest. While any request waits for an answer the clock runs in real time, so those 5 minutes are real. The rest of the time, mostly while people travel, it runs at the chosen **Pace**, because the ambulance's 50–60 minutes cannot be shown live. One clock keeps every timestamp consistent: a 5-minute wait shows as 5 minutes on the timeline. The clock badge reads "real time: waiting for an answer" while a request is open. Scenarios answer at once, and S4 and S5 wait out a full 5-minute window.

## Play the scenarios
Choose the phones (as configured, everyone on a feature phone, everyone on a smartphone, or the design's mixed set), then a scenario and branch. Each one resets the world, then presses keys and taps buttons on the actors' phones.

| Button | What it shows |
|---|---|
| S1 7A / 7B / 7C | VHT 1 is 220 m away and walks; Boda 1 stands by; then an ambulance, boda transport, or no transport |
| S2 6A / 6B / 6C | Boda 2 is nearer than any VHT; he dispatches the ambulance, transports the victim himself, or needs no transport |
| S3 8A / 8B / 8C | VHT 3 is 490 m away; Boda 4 brings them and waits; then an ambulance, Boda 4 transports, or no transport |
| S4 | VHT 1 declines by SMS; Boda 1 is next (S2) and lets it lapse; Boda 3 declines; VHT 5 is next (S3) and is picked up |
| S5 No acknowledgement / None available | Ambulance 4 does not acknowledge and Ambulance 2 goes; or no ambulance is free and the agent gets the case at once |
| S6 | Every responder asked declines; after the 10-minute search the agent dispatches the standby ambulance |
| S7 | Standby Boda 1 can no longer help; Boda 3 replaces him (M18) and later gets the transport alert |
| S8 | Two calls 570 m apart; R9 puts a second ambulance on standby; Boda 5's pick-up of VHT 4 becomes a shared trip (M19) |

## Actors, and why there are this many
The layout in `config/ems.yaml` gives every scenario its own corner of the map, so the rules decide each scenario from real distances. `cmd/demo/ems/ems_test.go::TestLayoutGivesEachScenarioItsGeometry` keeps it that way.

| Actor | Count | Placed so that |
|---|---|---|
| Callers | 6 | Each stands at a gazetteer landmark, so a feature phone's ward and landmark and a smartphone's GPS give the same place. Callers 1, 2 and 3 are the S1, S2 and S3 sites; Callers 4 and 5 are S8's two incidents; Caller 6 is spare (S6). |
| VHTs | 6 | VHT 1 is within 300 m of S1; VHT 3 is nearest S3 but past 300 m; VHT 4 is S8's VHT; VHT 5 is next in the S4 cascade (past 300 m, so S3 follows); VHTs 2 and 6 cover wards 2 and 3. |
| Boda riders | 6 | Boda 1 is the S1 standby rider and next in S4 (S2 follows); Boda 3 replaces him in S7; Boda 2 is nearer than any VHT at S2; Boda 4 is the rider nearest VHT 3 (S3); Boda 5 is the only rider near S8; Boda 6 replaces Boda 2. |
| Ambulances | 5 | One at each EMS base around the wards. Each site has a nearest and a next nearest ambulance (S5). Ambulance 3 is nearest both S8 sites, so the second call puts Ambulance 4 on standby (R9). Five allow up to five calls with a standby unit each. |
| Agent | 1 | On duty 24/7 (R12). |

With 5-minute windows, the 10-minute search lets two responders run out their time before the agent takes over; declines move faster, so S6 asks all 12.

## Check it end to end
- Rules and layout: `go test ./cmd/demo/ems/` plays S1–S8 and every branch on the real configuration and gazetteer.
- The page's derivations: `node --test cmd/demo/webtest/*.test.js`.
- A running demo, over HTTP: `node cmd/demo/webtest/ems_e2e.mjs http://127.0.0.1:7860` plays all 15 branches on each of the four phone combinations, the way the page's buttons do, plus a check that an unanswered request lasts 5 real minutes. Each run checks the messages and the final states. About 20 minutes per phone combination; `E2E_ONLY=S1-7A,S8` plays only some. It resets the ambulance world, so never run it while someone is using the demo.

## Decisions beyond the design
- **Answer windows: 5 minutes** for every request (the design proposed 60 seconds for the response and acknowledgement timeouts), chosen on 2026-11-25.
- **Shared trips (S8, R13), approved on 2026-11-25.** Two open incidents are linked within `shared_trip_link_radius_m` (1.5 km). Responders are scarce for the second when no Available, not-yet-asked VHT or boda rider is within `shared_trip_area_radius_m` (1 km). Then the boda rider bringing the first incident's VHT (asked with M8, or on the way to them) is offered M19: collect the VHT, drop them at incident 1, then ride on to incident 2 as its first responder. If he declines, the trips stay apart.
- **Shared standby (R9).** A spare standby unit stays on standby for the remaining incident before a free unit is alerted. A unit that leaves standby is replaced with M18 (as in S7).
- **M11 and M12** also offer "I cannot go", which counts as a decline (R3).
- **A feature phone's USSD push** lasts `ussd_push_lifetime`; the SMS with reply codes follows when it lapses, and the stage menu on `*384*5#` answers too.
- **Assessment needs arrival.** The assessment menu opens once the simulation has the responder with the victim.
- **The ambulance crew confirms the pick-up.** The design lists "confirm pick-up" for crews: the first responder is released at that confirmation. A boda rider takes the victim on board without one.
- Numbers show their last three digits, so the page can tell actors apart. All of them are synthetic.
