---
status: accepted
date: 2026-12-24
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0048; ADR-0057; ADR-0006
informed: Principal Investigator, Data Protection Officer, executive team
---
# ADR-0059: Three payment rails, payout-first runtime, and planning assumptions kept off dispatch

## Context and Problem Statement

Sauti pays responders by MTN MoMo and Airtel Money. An investor audit of a membership/collection model treated 2% fees and 6% PIN failure as if they applied in Uganda. Those figures are wrong for PIN-every-month collection, but SautiCare is not a membership SaaS: callers are never charged ([ADR-0048](ADR-0048-unit-cost-hta-and-rbf-verification-engine.md)). Direct merchant MoMo is not assumed open without a contract. VAT on a Sauti service is 18% until a URA private ruling. IRA/micro-insurance classification is a legal gate.

## Decision Outcome

`internal/payment` selects one of three rails from money direction and provider capability:

1. **Direct MoMo** for responder payouts on MTN and Airtel, with persist-before-call, retries, status-by-reference and reconciliation.
2. **Aggregator PIN** (Flutterwave/Pesapal-class) when direct merchant access is uncontracted, with reminder then PIN and no fake auto-debit.
3. **Mandate/telco** only when a real mandate exists; otherwise SMS+payment-link is high-failure and airtime deduction is not assumed.

Collection rails can run in lab tests. Dispatch runtime collection stays off. Fee, VAT, PIN-fail, mandate-completion and hybrid blend figures live in ungated `config/payment_rails.yaml` as planning placeholders. They do not enter HTA caller-fee math and they are not Month-24 revenue constants. Production still refuses without OpenBao and live credentials. No new operational table is added until the DPO signs a payment record kind.

## Consequences

Payouts stay operationally idempotent. Financing can quote planning blends without charging callers. Live contracts, OpenBao, a URA ruling, an IRA opinion and a written telco deduction method remain external gates.

## Confirmation

`internal/payment/workflow_test.go::TestDirectMoMoPayoutPersistsBeforeProvider`, `internal/payment/workflow_test.go::TestPendingCrashBeforeSubmitQueriesThenSendsOnce`, `internal/payment/workflow_test.go::TestPINAndMandatePersistFailureNeverCallsProvider`, `internal/payment/workflow_test.go::TestAggregatorPINFailureReminderNoAutoDebit`, `internal/payment/workflow_test.go::TestMandateDropOffAndSMSLinkNoFakeDebit`, `internal/payment/workflow_test.go::TestFeeVATMathAndHybridPlanning`, `internal/payment/workflow_test.go::TestCollectionRuntimeStaysOff`, `internal/payment/workflow_test.go::TestRailsRejectSilentZeroVATAndFakeAutoDebit`, `internal/payment/payment_test.go::TestUnknownDisburseIsNotResent`, `internal/financing/planning_test.go::TestPaymentPlanningAssumptionsStayOffRuntime`, `cmd/payments/main_test.go::TestRunRefusesProduction`.
