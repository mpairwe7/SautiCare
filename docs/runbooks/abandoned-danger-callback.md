# Runbook: Abandoned session after a danger "yes" or a red classification

| Field | Value |
|---|---|
| Owner | Coordinator on duty (clinical call-back) with the Medical Director |
| Severity | SEV-1 (a person may be in danger with no location) |
| Alert / trigger | `incident.escalated` with reason `abandoned_after_danger_yes` or `abandoned_red_before_dispatch` |
| Last reviewed: | 2026-12-30 |
| Last drilled | not yet drilled |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary
A caller answered yes at screen 2 (heavy bleeding, unconscious or not breathing normally), or was classified red by the category's danger question at screen 5 whatever they said at screen 2, then the session went silent for `abandon_after` before dispatch began (no T2). The Guide (§4) calls this the most dangerous partial record. The coordinator calls the caller back at once.

## Triggers and detection
intake-gw's abandonment sweeper (one leader across instances) flags the incident `abandoned` and escalates it, in one transaction. A caller who resumed an incident flagged `abandoned` earlier, then gave a danger `yes` (or was classified red) and dropped again before T2, is swept again and escalated, unless the incident is already escalated. The escalation rings the coordinator line until a coordinator presses 1. A call located to its ward whose dispatch never started is escalated `dispatch_not_started` the same way ([ADR-0034](../adr/ADR-0034-every-failure-path-ends-with-a-person.md)). If the line does not ring (ivr-controller down), list the open escalations with `sautictl escalations`.

## Impact
No dispatch has started: no location was given, or (rarely) the request that would have recorded T2 failed and the caller did not redial. Every minute counts.

## Diagnosis
1. Find the incident (read-only role): `SELECT id, reference, t1 FROM op.incidents WHERE escalated AND 'abandoned' = ANY (flags) AND t2 IS NULL ORDER BY t1 DESC;`
2. If the caller redialled within the resume window, the same incident normally continues and reaches dispatch on its own (a redial first records any T2 a failed request missed). A redial can also go on with another report from the same number. Only a `last_screen` that has advanced, or a `t2`, shows that this incident went on.
3. `last_screen = 8` with `t2` empty means Tool 1 finished but T2 was not recorded: the ward and landmark are on the incident. The console cannot start dispatch, so find help by phone for that place now, as in step 5 below. A redial within the resume window can still record T2, but do not wait for it.

## Mitigation
Calling back needs the caller's number, and only the console's audited reveal may show it. No other tool may open a sealed identifier: that would bypass the identifier access controls. Sauti takes no live calls yet. Production refuses to start while clinical copy is PENDING and the key provider (P0) is absent.

1. On the console, open the case and use the audited reveal, with the reason **Caller callback**. A coordinator or the DPO can do this, after a recent sign-in. If the caller gave another number to be called back on (screen 8), the dialog offers both and has that one selected. Otherwise it shows the newest number that this case was reported from. Then ring them. Never copy a number into chat or a messaging app (rule 3.6). If you cannot open the case, nobody can ring the caller: go on with step 6.
2. Get the location by voice. **The console cannot add a location to a case yet**, so this alone starts no dispatch. Ask the caller to dial again from the same phone. Within `resume_window` (10 minutes after their last answer), the report normally goes on where it stopped. Later, the call opens a new case.
3. Ring them again and ask for the incident number that Sauti gave them at the end. A caller who chose a place outside the listed wards is given none. Look up, as `op_readonly`, which case has their report now: `SELECT c.reference, c.state, c.t4 FROM op.incidents i JOIN op.incidents c ON c.id = coalesce(i.merged_into, i.id) WHERE i.reference = '<incident number>';`. Work on the case in the answer.
   - **`reference` is another number than the caller's.** Their call was merged into that case. If it is another emergency, [split the call off](split-wrong-merge.md) and look the same incident number up again, because the other case's responder is not coming to them.
   - **`t4` has a time and `state` is not `closed`.** A responder has accepted the case.
4. Open that case if you need to act on it. If the board does not show it, type the whole incident number into the search box above the queue: it then looks among all cases, open and closed. If it is not the case from step 1, leave the case from step 1 open. A closed case cannot be opened again, and the two can be different emergencies.
5. If the caller cannot dial again or was given no number, or if no responder has accepted the case and you cannot open it, find help by phone, as in steps 2 and 3 of [no eligible responders](no-eligible-responders.md#mitigation). An escalation that you have acknowledged does not ring again, so if you find no help, escalate as below.
6. If you cannot reach the caller, escalate as below. The incident stays flagged. The console records each reveal, but not the attempts to call. Write down the incident number and the time of each attempt, without the phone number, for whoever takes over.

## Escalation
Medical Director by voice if the caller is unreachable within 5 minutes, or if a caller in danger still has no help after 10 minutes, as for any red incident [without a responder](no-eligible-responders.md#escalation).

## Verification
The case that you worked on is open and a responder has accepted it (T4), or somebody has arranged other help. If not, the Medical Director has the case. T2 alone does not show that help is coming: it is also set while dispatch is suspended. An entry in the reveal log does not show it either: it is written before the number is opened, and it does not say that anybody was called.

## References
ADR-0018; `docs/reference/tool1-flow.md`; `internal/intake/sweeper.go`; Build Prompt §10.3; Engineering Guide §4.
