---
status: accepted
date: 2026-12-23
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0049; ADR-0051; T-012; UX-7
informed: Data Protection Officer, Principal Investigator
---
# ADR-0056: DPO record-category register, DPPA clocks, and production start-up refusals

## Context and Problem Statement

Hard constraint 12 had no CI gate against a new table or column (T-012). DPPA s.23 requires immediate breach notification while the runbook still named 72 hours as the PDPO clock. DPPA s.27 needed a software reconsideration path without inventing a DPO ruling on whether triage is solely automated. Production start-up refused OpenBao before checking coordinator backup dial, caller ID, trunk dial, recorded prompts, or a real OIDC issuer.

## Decision Outcome

`governance/record-categories.yaml` lists every migrated table and column. Integration fails when a live column is absent. The baseline may only grow with `dpo_status: approved`. Breach rows store `due_immediate = detected_at`. DSR type `reconsideration` records a human-review request. Production ivr-controller refuses placeholder or missing dial, caller ID, backup dial and non-recorded prompts. Production console-api refuses a missing https OIDC issuer, client ID and redirect before the OpenBao refuse.

## Consequences

PENDING-DPO remains until the DPO signs categories. PDPO registration is not invented. Lab and development may still warn on missing dial settings. Production still refuses without OpenBao.

## Confirmation

`internal/platform/pg/record_categories_integration_test.go::TestRecordCategoriesMatchMigratedSchema`, `cmd/ivr-controller/prod_test.go::TestCheckProductionVoice`, `cmd/console-api/prod_test.go::TestCheckProductionOIDC`, and `internal/dsr/dsr_test.go::TestBreachTimersAndProgression`.
