---
status: accepted
date: 2026-12-31
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0046; ADR-0048; ADR-0078; ADR-0079
informed: Principal Investigator, Data Protection Officer
---
# ADR-0080: Production analytics carry the laboratory start gates

## Context and Problem Statement

ADR-0079 put the laboratory start gates on the Reliability tab, the MoH and financing dashboards, and the public demo. The production analytics themselves still left those gates off the report: `GetMoHReport`, `GetFinancingSummary`, and `sautictl report` JSON. A downloaded or copied report could be read as a production evaluation.

The DHIS2 CSV stays the six-column import file. Adding columns would break that import.

## Options

No other option is on record.

## Decision Outcome

- `GetMoHReport` and `GetFinancingSummary` append the laboratory analytics note to the existing disclaimer. The note names environment, laboratory, protocol status, production readiness, gated flags that are on, and speech assist.
- `sautictl report moh-sp2 --format json` and `sautictl report financing` carry the same note and the same start-gate fields. The command reads `config` unless `--config` names another directory.
- The DHIS2 CSV is unchanged.
- The MoH and financing dashboards show the report disclaimer.

This record does not turn any flag on. It does not approve protocol content. It does not make the system production-ready.

## Consequences

A coordinator, a PI, and an operator who export JSON analytics can see that the numbers come from a laboratory system while the protocol is pending or a gated flag is on. DHIS2 import stays a six-column CSV.

## Confirmation

`internal/config/config_test.go::TestStartGatesStayLaboratory`; `internal/platform/consoleapi/consoleapi_test.go::TestConsoleAPISecurityRBACRevealAndStream`, `::TestGetFinancingSummaryMarksRBFPending`; `cmd/sautictl/report_test.go::TestLoadReportGatesStayLaboratory`.
