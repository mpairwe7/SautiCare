---
status: accepted
date: 2026-12-23
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0025; ADR-0049; F-75
informed: Principal Investigator, Medical Director
---
# ADR-0055: Assignment release on final field status and coordinator close

## Context and Problem Statement

`op.assignments.released_at` was declared in migration 0015 and never written. A responder who finished a case, or whose incident closed, stayed busy and the pool shrank (F-75). The demo stood in a close path. Production needed a console RPC that stands down pending alerts, appends `incident.closed`, and frees responders, without inventing Tool 2 clinical codes.

## Decision Outcome

Migration `0047` writes `released_at` from an `AFTER INSERT` trigger: VHT on `responder.departed` (T6), transporter on `responder.at_facility` (T7), and every remaining assignment on `incident.closed`. `BusyResponders` keeps `released_at IS NULL`. `DispatchAssignments` lists released rows so a finished role stays Assigned and is not re-alerted. `op.close_incident_console` is granted to `op_console` only. The console RPC `CloseIncident` is limited to coordinator and medical director. Reasons are the closed codes `coordinator_closed` and `completed`.

## Consequences

A released responder can be alerted for another open incident while the original incident continues. Close is idempotent. A merged call is closed on its survivor. Clinical Tool 2 wording stays pending.

## Confirmation

`internal/platform/pg/opstore/close_integration_test.go::TestAssignmentReleaseAndCoordinatorClose`, `internal/platform/pg/opstore/close_integration_test.go::TestCoordinatorCloseStandsDownPendingAlerts`, and `internal/platform/consoleapi/consoleapi_test.go::TestConsoleAPISecurityRBACRevealAndStream`.
