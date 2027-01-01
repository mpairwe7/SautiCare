# Design changes since 24 December 2026

**Type:** Reference (Diátaxis) · **Last updated:** 2026-12-31 · **Checked by:** `governance/tests/test_documents_follow_the_code.py` (that each decision and migration is named here, and that only the newest pull request has no time)

This page says which decision, pull request and migration belong to each change of the design, from PR 34 on. The [decision records](../adr/README.md) say why. [Traceability](../traceability.md) names the test that proves each rule. PR 31 and PR 32 have a [record of their own](post-merge-pr31-pr32.md).

Sauti is still a laboratory system. Nothing on this page has run on a real telephone line, and production refuses to start.

## What is different now

Use this table when an older document, plan or review disagrees with the code.

| Subject | Before | Now | Decision |
|---|---|---|---|
| The pilot site | Six wards of Kawempe Division, Kampala | Mukono. No real place of either site is loaded: [`gazetteer.yaml`](../../config/gated/gazetteer.yaml) holds four invented test wards, at points in Kawempe, and production refuses it. The pilot needs Mukono's own list, of [at most eight wards](../runbooks/gazetteer-update.md) | the owner's, confirmed on 30 December 2026 |
| What people dial | Responders had a USSD code of their own, and the masked bridge a number of its own | Callers and responders share one code and one free number. Sauti recognises a responder by the keyed hash of their number. Everyone else gets the emergency questions | [ADR-0067](../adr/ADR-0067-one-code-and-one-number.md) |
| Where the code and the number are written | In each text | In `config/front-door.yaml` only. A text with a typed code or number is refused | [ADR-0070](../adr/ADR-0070-tools-and-tests-reach-nobody-by-mistake.md) |
| A second report near an open case | It joined any open case of the same category, one zone away at most and begun within 15 minutes | The same, but only a case whose patient still waits | [ADR-0068](../adr/ADR-0068-nothing-is-lost-unseen.md) |
| Which case a coordinator hears first | A case with no severity counted as red | Red, or a danger sign with no severity yet. Then no severity yet, then yellow, then green | [ADR-0068](../adr/ADR-0068-nothing-is-lost-unseen.md) |
| A bridge call when its process stops | Nobody looked for it | The next leader finds it, and gives a caller whom nobody serves to a coordinator | [ADR-0068](../adr/ADR-0068-nothing-is-lost-unseen.md) |
| A coordinator or health centre who presses no key | The message once, then silence | The message again, at most twice, then the call ends and the line is free | [ADR-0069](../adr/ADR-0069-voice-calls-never-go-silent.md) |
| A responder who declines and then accepts | The acceptance replaced the decline | The decline stands | [ADR-0069](../adr/ADR-0069-voice-calls-never-go-silent.md) |
| Reasons to decline, by voice | One recording for the whole list | One recording for each reason, said with the key that records it. Sauti asks for a reason only with `mode: amended`, which is off, and nobody has made the recordings yet | [finding F-27](../explanation/ux-audit-2026-11.md) |
| A leader whose host lost power | PostgreSQL kept its lock for about two hours | A standby takes over after at most about 16 seconds | [ADR-0035](../adr/ADR-0035-leader-liveness-and-shutdown.md) |
| A dispatch loop that hangs | It kept the lead | It loses the lead after 2 minutes without progress, and a page tells a person | [ADR-0035](../adr/ADR-0035-leader-liveness-and-shutdown.md) |
| A test system that sends SMS | It could text a real number | It reaches only the provider's sandbox or a fake on the same machine | [ADR-0070](../adr/ADR-0070-tools-and-tests-reach-nobody-by-mistake.md) |
| `sautictl` commands that stop dispatch, start it or split a case | They acted at once | They ask first, or need `--yes` | [ADR-0070](../adr/ADR-0070-tools-and-tests-reach-nobody-by-mistake.md) |
| The event log and the outbox | A mistake at a terminal could change them unseen | They refuse the change, and `sautictl verify-coverage` compares them with the ledger | [ADR-0071](../adr/ADR-0071-no-record-goes-missing-unseen.md) |
| A responder's row or duty time, a gazetteer, a bridge call, a coordinator's ring | A change outside the console had no entry in the ledger | The table writes the entry itself. A bridge call has one for its start and one for its end, but none for the answer | [ADR-0072](../adr/ADR-0072-who-did-what-is-in-the-ledger.md) |
| Sauti's own calls on a full trunk | They could take every line | Alert calls and 912 desk calls wait once `SAUTI_OUTBOUND_LINES` calls are open. Without that setting there is no limit | [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md) |
| A key press on the responder menu that the network sends twice | It could count as the next step: "Arrived" three times released the responder | It is recorded once and gets the same answer | [ADR-0075](../adr/ADR-0075-a-repeated-callback-means-the-same-thing.md) |
| A second report of an unsafe scene, or of a patient who cannot be found | It said "Saved" and told nobody | It reaches a coordinator, like the first | [ADR-0075](../adr/ADR-0075-a-repeated-callback-means-the-same-thing.md) |
| An acknowledgement on the console while a newer escalation rings | It stopped the count of the newer rings too, so the backup line was rung later | It ends only the rings that it answers | none: it makes [ADR-0069](../adr/ADR-0069-voice-calls-never-go-silent.md) true on the console |
| Suspending or resuming dispatch on the console after somebody else decided | The later press undid the decision unseen | Nothing changes, and the console says what stands | [ADR-0076](../adr/ADR-0076-a-decision-counts-for-what-was-on-the-screen.md) |
| An action on the console while the computer is offline | It was sent when the network came back | It is refused at once, and never sent later | [ADR-0076](../adr/ADR-0076-a-decision-counts-for-what-was-on-the-screen.md) |
| A console session | It ended with the identity provider's token | It ends 12 hours after the sign-in, or after 30 minutes without use | [ADR-0076](../adr/ADR-0076-a-decision-counts-for-what-was-on-the-screen.md) |
| A coordinator's search, a health centre that answers by phone, the call-back number | The console could not find a case beyond the board, record the answer or show that number | It does all three | none |
| Checkpoints of the ledger, or event partitions, that stop | Nobody was told | An alert tells a person ([alert rules](../../build/prometheus/sauti-rules.yml)) | none |
| The reference to a person who makes a data-subject request | It could be their telephone number | A telephone number is refused. What a reference looks like is [decision D-8](open-decisions.md#d-8-what-a-reference-to-a-person-looks-like) | open |
| A change that CodeRabbit has not reviewed | It could merge 30 minutes after the push | It can merge 30 minutes after somebody asked for the review, and not at all if nobody asked | [ADR-0074](../adr/ADR-0074-no-unreviewed-merge-without-a-request.md) |
| 912, the ambulance service | No link | A draft contract, a sandbox and three ways to work together. All are off, and 912 has not agreed to them | [ADR-0062](../adr/ADR-0062-ems-link-contract-and-sandbox.md) to [ADR-0066](../adr/ADR-0066-only-a-clear-no-shows-that-912-has-nothing.md), [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md) |
| Console cookies and browser headers | Laboratory cookies had no prefix. CSP allowed a `<base>` tag and plugins from this host. Production HSTS on console-api was one year | Laboratory cookies use `__Secure-`. Production cookies keep `__Host-`. CSP names `object-src 'none'` and `base-uri 'none'`. Production HSTS is two years | [ADR-0077](../adr/ADR-0077-console-browser-security-asvs-5.md) |
| Production start and gated flags | Production readiness ignored the gated flags. Eval tools refused only the word `production`. The voice controller skipped the speech-assist checks on the production path. The dispatch worker opened the store before it refused missing OpenBao keys. CI built the binaries and did not start them | Production refuses every gated flag that is on. Eval tools require `SAUTI_ENV` of `dev` or `test`. The voice controller and the dispatch worker refuse on the production path before they open keys or the store. CI starts each production-facing binary and requires a refuse | [ADR-0078](../adr/ADR-0078-production-start-gated-flags.md) |
| Dashboard start gates | Reliability, the study reports and the demo analytics showed observed counters only | Those pages show environment, pending protocol, production readiness, gated flags that are on, and speech assist | [ADR-0079](../adr/ADR-0079-dashboards-show-start-gates.md) |
| Production analytics start gates | The MoH and financing report payloads and `sautictl report` JSON did not name the laboratory start gates | Those analytics carry the same gates in the disclaimer and, for JSON, as fields. The DHIS2 CSV stays six columns | [ADR-0080](../adr/ADR-0080-production-analytics-carry-start-gates.md) |
| Production store TLS and runtime bounds | A later production host could open a store with `sslmode=disable`. Some admin listeners bounded only the header. console-api hid pool use. The board field `capability_aware_forwarding` was a constant. CI accepted any non-zero production exit | intake-gw, ivr-controller, dispatch-worker, outbox-relay, console-api and `sautictl` refuse a production DSN that is not `sslmode=verify-full` on every address it may try. Store pools, one-shot store connections and `sautictl dev-bootstrap` wait at most 5 seconds on each address. The laboratory demo's admin connections do not set that timeout. Admin listeners bound header, read, write and idle time. console-api exports its operational pool gauges. The board reads this console's gated flag, which stays off. CI requires the expected production-refusal text. The console proxy template speaks TLS 1.3 only. Unit and integration CI fail when the race detector cannot run | [ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md) |

Two things have not changed. Triage is a signed table of rules, and no model takes part in it ([ADR-0019](../adr/ADR-0019-signed-triage-decision-table.md)). Callers are never charged ([ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md)).

## Pull requests

The newest is first. The times are UTC. A pull request's page shows its merge commit, and `git log --first-parent main` lists them all. The first row is the pull request that last changed this table. It says "newest", because it cannot know the time of its own merge, and the next one writes that time. "New PR" is a pull request of the repository that the project [moved to](#the-repository-moved-on-28-december-2026), where the numbers start again at 1.

| Merged | Pull request | What it changed | Decision | Migration |
|---|---|---|---|---|
| newest | [New PR 26](https://github.com/landwind22/SautiCare/pull/26) | Laboratory start stays fail-closed. Dashboards and production analytics name those gates. Production stores would need verified TLS, and runtime listeners stay bounded | [ADR-0077](../adr/ADR-0077-console-browser-security-asvs-5.md) to [ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md) | none |
| 2026-12-30 20:55 | [New PR 25](https://github.com/landwind22/SautiCare/pull/25) | The pilot site in the README, on the demo page and on the card of the Space: Mukono, no longer Kawempe | none | none |
| 2026-12-30 19:59 | [New PR 24](https://github.com/landwind22/SautiCare/pull/24) | A page with every metric and its alerts, proofs that the traceability matrix lacked, and tests that keep both this table and that page true | none | none |
| 2026-12-30 13:42 | [New PR 22](https://github.com/landwind22/SautiCare/pull/22) | The console: actions during a fault, a fresh view of the board, sign-in and sign-out, and three things that the runbooks ask of a coordinator | [ADR-0076](../adr/ADR-0076-a-decision-counts-for-what-was-on-the-screen.md) | `0059_console_gaps` |
| 2026-12-30 07:00 | [New PR 21](https://github.com/landwind22/SautiCare/pull/21) | An audit of the changes since the move: a repeated USSD callback, the ledger, voice calls, alerts, CI and the merge gate | [ADR-0075](../adr/ADR-0075-a-repeated-callback-means-the-same-thing.md) | `0057_a_repeated_callback`, `0058_ledger_and_line_fixes` |
| 2026-12-29 02:56 | [New PR 20](https://github.com/landwind22/SautiCare/pull/20) | The merge gate refuses an unreviewed change that nobody asked CodeRabbit to review | [ADR-0074](../adr/ADR-0074-no-unreviewed-merge-without-a-request.md) | none |
| 2026-12-29 00:21 | [New PR 19](https://github.com/landwind22/SautiCare/pull/19) | The merge guide says that each CodeRabbit review must be asked for | none | none |
| 2026-12-28 23:07 | [New PR 18](https://github.com/landwind22/SautiCare/pull/18) | Protocol Buffers 1.36.12 and MapLibre 6.23.1 | none | none |
| 2026-12-28 21:58 | [New PR 15](https://github.com/landwind22/SautiCare/pull/15) | CI builds the console image, starts it, and compares the files it serves with the ones it has tested | none | none |
| 2026-12-28 21:40 | [New PR 14](https://github.com/landwind22/SautiCare/pull/14) | Six dependency updates. Node 26 builds and tests the console | none | none |
| 2026-12-28 20:30 | [New PR 8](https://github.com/landwind22/SautiCare/pull/8) | The documents point to the new repository | none | none |
| 2026-12-28 18:51 | [New PR 1](https://github.com/landwind22/SautiCare/pull/1) | This page, corrected documents, and tests that they follow the code | none | none |
| 2026-12-28 11:34 | [PR 64](https://github.com/mpairwe7/SautiCare/pull/64) | The ledger says who did what, also when it is no incident event | [ADR-0072](../adr/ADR-0072-who-did-what-is-in-the-ledger.md) | `0055_control_changes` |
| 2026-12-28 10:14 | [PR 65](https://github.com/mpairwe7/SautiCare/pull/65) | A coordinator is the link with 912 until messages are agreed. Alert calls leave lines for callers | [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md) | `0056_cases_that_912_phones_in` |
| 2026-12-28 08:07 | [PR 62](https://github.com/mpairwe7/SautiCare/pull/62) | The logs refuse to be changed, and a command compares them with the ledger | [ADR-0071](../adr/ADR-0071-no-record-goes-missing-unseen.md) | `0054_tamper_evident_logs` |
| 2026-12-28 04:21 | [PR 63](https://github.com/mpairwe7/SautiCare/pull/63) | A responder who is asked for a reason to decline hears each one with its key | none: it closes [finding F-27](../explanation/ux-audit-2026-11.md) | none |
| 2026-12-28 00:37 | [PR 55](https://github.com/mpairwe7/SautiCare/pull/55) | Three faults at the front door of the free number | none: it makes [ADR-0067](../adr/ADR-0067-one-code-and-one-number.md) true | none |
| 2026-12-27 23:49 | [PR 56](https://github.com/mpairwe7/SautiCare/pull/56) | A leader that is gone frees its place, a dispatch loop that hangs loses it, and every stop is orderly | [ADR-0035](../adr/ADR-0035-leader-liveness-and-shutdown.md) | none |
| 2026-12-27 22:00 | [PR 54](https://github.com/mpairwe7/SautiCare/pull/54) | A voice call never goes silent, and says the colour, the category and the place | [ADR-0069](../adr/ADR-0069-voice-calls-never-go-silent.md) | `0053_answered_calls_and_bridge_language` |
| 2026-12-27 20:30 | [PR 51](https://github.com/mpairwe7/SautiCare/pull/51) | Tools and tests reach nobody by mistake, and the code and the number have one source | [ADR-0070](../adr/ADR-0070-tools-and-tests-reach-nobody-by-mistake.md) | `0052_safer_operations` |
| 2026-12-27 19:10 | [PR 50](https://github.com/mpairwe7/SautiCare/pull/50) | No emergency, message or fault is lost unseen. CI runs 200 callers at once | [ADR-0068](../adr/ADR-0068-nothing-is-lost-unseen.md) | `0051_close_review_gaps` |
| 2026-12-27 14:03 | [PR 49](https://github.com/mpairwe7/SautiCare/pull/49) | One USSD code and one free number | [ADR-0067](../adr/ADR-0067-one-code-and-one-number.md) | `0050_an_alert_is_waiting` |
| 2026-12-27 13:21 | [PR 48](https://github.com/mpairwe7/SautiCare/pull/48) | The demo image and CI use PostgreSQL 18.7, for its security fixes. Local tests still start 18.6 | none | none |
| 2026-12-27 12:22 | [PR 47](https://github.com/mpairwe7/SautiCare/pull/47) | The simulator of Asterisk no longer says that a prompt plays before it has sent the event | none | none |
| 2026-12-27 11:06 | [PR 46](https://github.com/mpairwe7/SautiCare/pull/46) | Only a clear "no" shows that 912 has nothing | [ADR-0066](../adr/ADR-0066-only-a-clear-no-shows-that-912-has-nothing.md) | none |
| 2026-12-27 09:36 | [PR 45](https://github.com/mpairwe7/SautiCare/pull/45) | What shows that 912 has a request | [ADR-0065](../adr/ADR-0065-what-shows-that-912-has-a-request.md) | none |
| 2026-12-27 08:07 | [PR 44](https://github.com/mpairwe7/SautiCare/pull/44) | Coordinators see what 912 has answered, and the calls that nobody confirmed | [ADR-0064](../adr/ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md) | none |
| 2026-12-27 05:05 | [PR 43](https://github.com/mpairwe7/SautiCare/pull/43) | Three ways to work with 912 | [ADR-0063](../adr/ADR-0063-three-ways-to-work-with-912.md) | `0049_register_responder_once` |
| 2026-12-26 23:54 | [PR 42](https://github.com/mpairwe7/SautiCare/pull/42) | Corrections to the draft contract with 912 | [ADR-0062](../adr/ADR-0062-ems-link-contract-and-sandbox.md) | none |
| 2026-12-26 22:19 | [PR 41](https://github.com/mpairwe7/SautiCare/pull/41) | The draft contract with 912, a sandbox and a practice desk | [ADR-0062](../adr/ADR-0062-ems-link-contract-and-sandbox.md) | none |
| 2026-12-26 18:56 | [PR 40](https://github.com/mpairwe7/SautiCare/pull/40) | The [open decisions](open-decisions.md) of the console, its [words to approve](console-wording.md) and a [test guide](../how-to/test-the-console-with-people.md) | [ADR-0061](../adr/ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md) | none |
| 2026-12-26 17:07 | [PR 38](https://github.com/mpairwe7/SautiCare/pull/38) | Git ignores every PDF, so that a private paper is not published by mistake | none | none |
| 2026-12-26 15:58 | [PR 37](https://github.com/mpairwe7/SautiCare/pull/37) | When the console signs out during a fault | [ADR-0061](../adr/ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md) | none |
| 2026-12-26 15:11 | [PR 36](https://github.com/mpairwe7/SautiCare/pull/36) | One design system for the console, held to WCAG 2.2 AA by tests | [ADR-0061](../adr/ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md) | none |
| 2026-12-24 20:57 | [PR 35](https://github.com/mpairwe7/SautiCare/pull/35) | A planning brief on paying for the service. It changes no code | none | none |
| 2026-12-24 19:19 | [PR 34](https://github.com/mpairwe7/SautiCare/pull/34) | The production sign-in of the console, and its keys from OpenBao. Production still refuses to start | [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md) | none |

Migration 0056 reached `main` before 0055. The migrator accepts both orders, and `internal/platform/pg/schemas_integration_test.go::TestTheControlLogAfterMainsHistory` compares the two on empty stores: functions, triggers, constraints, indexes, columns, and privileges.

## The repository moved on 28 December 2026

The project now lives at [landwind22/SautiCare](https://github.com/landwind22/SautiCare). Before that it was at [mpairwe7/SautiCare](https://github.com/mpairwe7/SautiCare). The commits are the same in both, up to the merge of PR 64 (`1795341`).

- **The first repository still gets every change.** Since 30 December 2026 a change is reviewed and tested in the new one, and then [merged in both](../how-to/merge-a-pull-request.md#bring-the-first-repository-level). The files on `main` are the same. The merge commits are not: new PR 21 is `c9d1310` here and `08db842` there, as [PR 68](https://github.com/mpairwe7/SautiCare/pull/68).
- **The numbers of pull requests and issues start again at 1.** A number without a link, in a page, a decision record or a commit up to PR 67, belongs to the first repository. Link every number of the new one.
- **Pull requests and reviews did not move.** They stay in the first repository.
- **The four open issues were copied, with their comments, and have new numbers.** Each one links to its original. Use the new ones: an answer in the first repository is easy to miss.

  | Issue | First repository | Now |
  |---|---|---|
  | The audit drill and its accepted risks | [16](https://github.com/mpairwe7/SautiCare/issues/16) | [9](https://github.com/landwind22/SautiCare/issues/9) |
  | Five decisions about the console | [39](https://github.com/mpairwe7/SautiCare/issues/39) | [10](https://github.com/landwind22/SautiCare/issues/10) |
  | The warning about many reports from one number | [52](https://github.com/mpairwe7/SautiCare/issues/52) | [11](https://github.com/landwind22/SautiCare/issues/11) |
  | The closing message that can play twice | [66](https://github.com/mpairwe7/SautiCare/issues/66) | [13](https://github.com/landwind22/SautiCare/issues/13) |

- **`main` has the same protection rules.** They were copied on the day of the move.
- **The first merge did not use the [merge gate](../how-to/merge-a-pull-request.md), by the owner's decision for that one time.** It was [pull request 1 of the new repository](https://github.com/landwind22/SautiCare/pull/1), which has the same commit as [PR 67](https://github.com/mpairwe7/SautiCare/pull/67). The push that put the project on `main` replaced a starter commit. The amendment gate then had no common commit to compare with, so CI on `main` could not pass, and the merge gate refused. All 11 checks had passed on the pull request, and CI passed on the merge commit (`8761122`).
- **`mpairwe7` is still the code owner of every path.** That account can write to the new repository, so GitHub asks it to look at each change. Its review is not enforced, by the owner's decision O-1 in the [evaluation audit](../explanation/evaluation-audit-2026-11.md), so a merge does not wait for it.
- **CodeRabbit has not reviewed new PR 1, 8, 14, 15 or 18.** It was not installed in the new repository when they merged. It is now, but somebody must [ask for each review](../how-to/merge-a-pull-request.md#before-you-start). When these five merged, the merge gate allowed a merge without its review after 30 minutes ([ADR-0042](../adr/ADR-0042-fail-closed-merge-gate.md)). It now refuses if nobody has asked ([ADR-0074](../adr/ADR-0074-no-unreviewed-merge-without-a-request.md)). New PR 1 has the commit that it approved as PR 67.

## Built and switched off

Each switch is in `config/gated/`, and the committed value keeps it off. The [configuration reference](configuration.md) says what each one does.

| Switch | Who must agree first | Decision |
|---|---|---|
| `mode: amended` in `dispatch.yaml` | the Principal Investigator (PI), through the amendment gate | [ADR-0024](../adr/ADR-0024-dispatch-planners-and-postgresql-scheduler.md) |
| `out_of_area_escalate_after_danger` | the PI, through the amendment gate | [ADR-0034](../adr/ADR-0034-every-failure-path-ends-with-a-person.md) |
| `capability_aware_forwarding` | the Medical Director and the PI | [ADR-0047](../adr/ADR-0047-capability-forwarding-newborn-band-and-responder-qualifications.md) |
| `red_to_coordinator`, `silent_to_coordinator` | the PI, through the amendment gate. A coordinator must be on duty day and night ([P-13](open-decisions.md#p-13-callers-who-are-put-through-to-a-coordinator)) | [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md) |
| `ems_phoned_cases` | the Data Protection Officer ([D-7](open-decisions.md#d-7-records-of-a-case-that-912-phones-in)) | [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md) |
| `ems_desk_notify`, `ems_ambulance_request` | the Ministry of Health, 912 and the Medical Director | [ADR-0063](../adr/ADR-0063-three-ways-to-work-with-912.md) |
| `speech_assist` | the ethics committee, with an update of the data protection impact assessment | [ADR-0053](../adr/ADR-0053-speech-assist-air004-controls-and-gated-capture.md) |

## What is still open

- Decisions that need a person are in [open decisions](open-decisions.md) and in the [evaluation audit](../explanation/evaluation-audit-2026-11.md#recommendations-to-the-owners).
- What production still lacks is in the [record of PR 31 and PR 32](post-merge-pr31-pr32.md#remaining-production-gates). Nothing in this repository closes those gates.
- Nothing deletes old records yet. The retention agent of milestone M6 must keep `op.control_changes` for longer than the rest of its store ([stores](stores.md#retention)).
- Two gates before go-live have an issue each: [the audit drill and its accepted risks](https://github.com/landwind22/SautiCare/issues/9), and [five decisions about the console](https://github.com/landwind22/SautiCare/issues/10).
- **The console lacks two things that the runbooks need.** It cannot add a location to a case, so a caller who is called back must dial again before dispatch starts. It does not show a responder's number, which waits for decision [P-12](open-decisions.md#p-12-dispatch-by-hand-when-the-operational-store-is-down).
- Two [findings of the edge cases](edge-case-verification.md#findings) are open: a call that is dropped before the ward may ring nobody (G-1), and a data request can go on without the identity check (G-2).
- Three known faults are not fixed. If the network repeats an old "on duty" after the responder has switched off, [they are on duty again](https://github.com/landwind22/SautiCare/issues/23). With `red_to_coordinator` on, [a red caller whom nobody answers can hear the closing message twice](https://github.com/landwind22/SautiCare/issues/13). After a change of the lookup key, [the warning about many reports from one number counts too few](https://github.com/landwind22/SautiCare/issues/11).

## How to keep this page true

A pull request that adds a decision record or a migration adds its row here, as the first one and with "newest" as the time. It also replaces "newest" in the row below with the time of that merge. If the change makes an older document wrong, add a row to the first table, and correct that document. An accepted decision record keeps its text: a new one replaces it.
