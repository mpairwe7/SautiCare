---
status: accepted
date: 2026-12-24
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0041; ADR-0042; ADR-0055; ADR-0056; ADR-0057
informed: Principal Investigator, Medical Director, Data Protection Officer
---
# ADR-0058: Field verification, pending expectations, and remaining software gates

## Context and Problem Statement

Assignment release and coordinator close landed in ADR-0055. Remaining production-readiness gaps still needed software paths that do not invent clinical wording, DPO table approvals, live credentials, or a Uganda-hosted IdP. Production must stay fail-closed.

## Decision Outcome

USSD field status uses existing events through `op.record_field_status` (order, VHT arrival only, idempotent retry). Cannot-find and unsafe withdrawal flag and escalate `assigned_follow_up` without releasing the assignment. Tool 2 remains `pending_tool2_*` codes. Implausible arrival is flagged and never moves T5. No new operational table is added until the DPO signs a record kind.

`triage-rules/expected.yaml` is a mechanical PENDING-MD-PI table covering the committed rule domain. Production refuses pending expectations. Clinical and Luganda sign-off remain an external gate. `protocol_status` stays pending.

Lab pseudonymiser export is consent-gated and drops identifiers. Retention applies the schedule and writes a coded destruction log. Production still refuses live export and crypto-shredding without OpenBao and DPO approval.

Production OIDC refuses a lab or loopback issuer and refuses `SAUTI_OIDC_REQUIRE_MFA=false`. A Podman Keycloak fixture may run on loopback 7862. This is not a Uganda-hosted IdP.

The IVR catalogue stays placeholder until recordings exist. Production still requires a backup coordinator dial and never presents the caller number. No carrier DID is invented.

M7 drills run locally against synthetic or lab stores. Alertmanager routing as code sends Watchdog to a dead-man receiver. Local drills are recorded as local/dev only.

An independent landmark-accuracy harness scores synthetic transcripts. It is not a WER study. `speech_assist` stays false. Production SALT identity remains Sunbird `asr-whisper-large-v3-salt` at `0f597078d4a057f164403aac9e79943703013346`.

Binary smoke builds every `cmd/` package in the integration job. Mergegate warns on high-stakes paths. Owner decisions O-1 and O-2 still bind: human review is not required.

## Consequences

Software paths exist for later clinical, DPO, hosting, carrier and ethics verification. Production still refuses pending protocol, OpenBao-less keys, placeholder prompts, and a lab OIDC issuer. This record does not mark the system production-ready.

## Confirmation

`internal/respond/ussd_test.go::TestAssignedMenuRecordsPendingTool2Only`, `internal/platform/pg/opstore/field_integration_test.go::TestUSSDFieldStatusOrderAndCannotFind`, `internal/triage/expectations_test.go::TestRepositoryExpectationsCoverTheCommittedRule`, `internal/pseudonymiser/export_test.go::TestExportRequiresConsentAndDropsIdentifiers`, `internal/retention/schedule_test.go::TestApplyWritesACodedDestructionLog`, `cmd/console-api/prod_test.go::TestCheckProductionOIDC`, `internal/assist/landmark_eval_test.go::TestScoreLandmarksCountsHitsMissesAndKeypad`, `scripts/ci/binary-smoke.sh`, `tests/drills/run-local.sh`.
