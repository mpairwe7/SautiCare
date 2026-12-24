---
status: accepted
date: 2026-12-23
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0002; ADR-0006
informed: Principal Investigator, Data Protection Officer
---
# ADR-0057: Lab payments, pseudonymiser and retention with fail-closed production

## Context and Problem Statement

M4 and M6 directories were README-only. Live MoMo/Airtel credentials and OpenBao are not in this repository. The processes still needed a tested lab path and a production refuse.

## Decision Outcome

`internal/payment` holds the payout taxonomy and an in-memory simulator. `internal/pseudonymiser` exports consented synthetic records. `internal/retention` evaluates holds and due dates. `cmd/payments`, `cmd/pseudonymiser` and `cmd/retention-agent` run those lab paths in `dev`/`test` and refuse `production`. No production key provider is faked. Live provider reconciliation, linkage-vault writes and OpenBao crypto-shredding remain later work.

## Consequences

Dispatch readiness does not depend on payments. Consent still gates export. A hold still blocks destruction.

## Confirmation

`internal/payment/payment_test.go::TestSimulatorUnknownSettledByReference`, `internal/pseudonymiser/export_test.go::TestExportRequiresConsentAndDropsIdentifiers`, `internal/retention/schedule_test.go::TestHoldBlocksDestruction`, `cmd/payments/main_test.go::TestRunRefusesProduction`, `cmd/pseudonymiser/main_test.go::TestRunRefusesProduction`, and `cmd/retention-agent/main_test.go::TestRunRefusesProduction`.
