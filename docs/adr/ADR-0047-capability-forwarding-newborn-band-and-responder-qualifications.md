---
status: accepted
date: 2026-12-20
decision-makers: Sauti engineering
consulted: Uganda MoH Strategic Plan II (2025/26-2029/30) §2.1 RMNCAH, Annex I SI 3.11, 4.3-4.5; ADR-0019; ADR-0025; ADR-0034; ADR-0043; ADR-0045
informed: PI, Medical Director, DPO, training lead
---
# ADR-0047: Flagged capability-aware facility forwarding, newborn age band placeholder, and responder qualifications

## Context and Problem Statement

Uganda's MoH Strategic Plan II identifies neonatal conditions as the leading cause of inpatient facility deaths (10.3%, with 73% of newborn deaths in the first week and 36% on the day of birth), estimates that 60% of preventable facility maternal deaths involve late referrals and delays in CEmONC interventions, and notes stark facility readiness gaps (10 of 199 HC IVs fully providing all nine CEmONC signal functions; 0% of general hospitals and HC IVs with Level II newborn units). Meanwhile, MoH M&E requires responder skills, scope of practice (explicitly avoiding "no medication" wording) and refresher certification tracking.

Three changes address these gaps without violating Hard Constraints 3, 11 or 12:
1. Facility forwarding previously sorted strictly by Chebyshev distance with no awareness of CEmONC, NICU or Emergency Unit capabilities.
2. Tool 1's placeholder `age_band` lumped all children under 5 into `under_5`, leaving newborns (`<28 days`) invisible to reporting and destination matching.
3. `op.responders` tracked `certified_at` with no expiry, no skills, no scope of practice and no cadre affiliation.

## Decision Drivers

* Never change live study protocol behaviour without PI and Medical Director sign-off (Hard Constraint 11).
* Never invent clinical severity rules (Hard Constraint 3): engineering adds the `newborn` input option as a placeholder (`protocol_status: pending`) and leaves all four CEL severity rules unchanged until the Medical Director signs off.
* Preserve backward compatibility for every existing USSD option digit, gazetteer and responder row.
* Maintain strict Go–SQL parity on responder eligibility (review focus 4).

## Considered Options

* **Ship capability-aware forwarding behind `capability_aware_forwarding: false` in `config/gated/flags.yaml`, add `newborn` as option 6 of placeholder `age_band` without altering CEL severity rules, and add `0044_responder_qualifications.sql` with Go/SQL expiry parity.**
* Turn capability-aware forwarding on unconditionally: rejected. Forwarding behaviour is gated protocol logic requiring Medical Director and PI sign-off on the routing matrix.
* Auto-elevate every `newborn` incident to `red` inside CEL rules now: rejected. Engineering does not author clinical triage severity rules (Hard Constraint 3).

## Decision Outcome

Chosen: gated flag off by default, placeholder `newborn` age band preserving existing rules, and migration `0044_responder_qualifications.sql`.

* **`capability_aware_forwarding: false` (`config/gated/flags.yaml`):** When `false`, `rankFacilities` orders forwarding-enabled facilities strictly by Chebyshev distance (identical to prior behaviour). When `true`, it prefers `nicu` > `newborn_level2` > `cemonc_9`/`bemonc` for `newborn`, `cemonc_9` > `theatre`+`blood_transfusion` > `bemonc` for `obstetric`, and `emergency_unit` for `trauma`/`acute_medical`, then Chebyshev distance, always falling back to the nearest forwarding-enabled facility if no capable facility is registered.
* **`newborn` placeholder age band (`config/gated/tool1.yaml`, `triage-rules/tool1.yaml`):** Added as option 6 (`child: true`, `"Newborn (<28d)"` / `"XXX <28d"`) alongside non-overlapping `"Child (28d-4y)"` / `"XXX 28d-4y"` for `under_5` so existing option digits 1–5 do not shift; bundle re-signed with the development key, `approved_sha256` updated, `protocol_status: pending` retained, Screen 4 fits well inside 160 GSM-7 characters in both languages, and the domain expands cleanly to `3 × 5 × 6 × 2 = 180` combinations.
* **Responder qualifications (`0044_responder_qualifications.sql`):** Adds nullable `certified_until`, `skills`, `scope_of_practice` (CHECK forbids `no_medication`), and `cadre_affiliation` (`''`, `vht`, `transporter`, `urcs`, `chew`, `emt`). Updates `responder.Responder.Gates(now)` and SQL (`op.responder_eligible_now`, `op.issue_alert`, `op.accept_alert`) so an expired `certified_until` blocks both new alerts and acceptance of existing alerts (while preserving idempotent retries on already-accepted assignments); `NULL` remains backward-compatible.

### Consequences

* Good: capability-aware routing is fully tested and ready for one-flag activation after clinical sign-off, with zero protocol drift today.
* Good: newborns are structurally distinguishable from older under-5 children before Tool 1 locks.
* Good: responder certification expiry and scope-of-practice constraints are enforced uniformly in Go and PostgreSQL.
* Neutral: flipping `capability_aware_forwarding` to `true` or changing `newborn` severity rules during an active study window requires an ethics amendment record (`tools/amendgate`).

### Confirmation

* `internal/dispatch/plan_test.go::TestCapabilityAwareForwardingFlagOffAndOn`
* `internal/triage/triage_test.go::TestRepositoryBundleVerifies`
* `internal/intake/machine_test.go::TestEveryRenderedScreenFitsLimitAndGSM7`
* `internal/responder/responder_test.go::TestCertificationExpiryAndQualifications`
* `internal/platform/pg/opstore/responder_integration_test.go::TestResponderQualificationsAndExpiryEnforcedInSQL`
