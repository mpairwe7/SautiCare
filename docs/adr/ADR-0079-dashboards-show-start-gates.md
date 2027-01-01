---
status: accepted
date: 2026-12-31
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0039; ADR-0046; ADR-0078
informed: Principal Investigator, Data Protection Officer
---
# ADR-0079: Dashboards and analytics show the laboratory start gates

## Context and Problem Statement

ADR-0078 made production refuse a gated flag that is on, and kept the laboratory fail-closed. The coordinator Reliability tab, the MoH and financing reports, and the public demo analytics still showed only observed counters. A reader of those pages could not see that the protocol is pending, that every gated flag is off, that speech assist is off, or that production is not ready.

## Decision Outcome

- `GET /api/v1/ops/snapshot` includes `environment`, `laboratory`, `production_ready`, `protocol_status`, `gated_flags_on` and `speech_assist`. The values come from `SAUTI_ENV` and the loaded configuration. They hold no secret and no caller number. `readonly_observer` still receives the snapshot without security counters, and does receive these start gates.
- The Reliability tab and the MoH and financing reports show those start gates. The reports stay observed-only, with zero caller fees. MoH MPDSR cells below 5 are suppressed. Caseload totals, financing incident counts and funding-source counts stay raw observed numbers.
- The demo `/api/state` carries the same gates. Reset reloads the configuration directory, so the page discloses the same gates that the restarted services load. The demo pages name development mode and that production refuses to start while the protocol is pending or a gated flag is on. If a reading is missing, the page says unknown rather than off or none. Demo analytics stay observed times only.

This record does not turn any flag on. It does not approve protocol content. It does not make the system production-ready.

## Consequences

A coordinator, an observer and a demo visitor can see why production will not start. The readings do not replace the remaining human, host and protocol gates. The M6 analytic enclave is still unbuilt; this record covers only the dashboards that exist.

## Confirmation

`internal/config/config_test.go::TestStartGatesStayLaboratory`; `internal/platform/consoleapi/consoleapi_test.go::TestConsoleAPISecurityRBACRevealAndStream`; `cmd/demo/main_test.go::TestStateShowsStartGates`, `::TestBootReloadsStartGates`, `::TestBootPassesReloadedUSSDCode`; `web/console/src/components/console.test.tsx`.
