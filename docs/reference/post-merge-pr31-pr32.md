# Post-merge record: PR 31 and PR 32

**Type:** Reference (Diátaxis) · **Last updated:** 2026-12-24 · **Status:** laboratory MVP, not production-ready

This page records what landed on `main` when [PR 31](https://github.com/mpairwe7/SautiCare/pull/31) and [PR 32](https://github.com/mpairwe7/SautiCare/pull/32) merged, which tests prove those changes, and which production gates remain open. Accepted ADRs are not rewritten here ([ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md), [ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md)). The requirement-to-test map stays in [`docs/traceability.md`](../traceability.md).

Callers are never charged. Collection runtime stays off (`collection_runtime: false` in `config/payment_rails.yaml`). `speech_assist` stays false. Production stays fail-closed. Production SALT identity remains Sunbird `asr-whisper-large-v3-salt` at `0f597078d4a057f164403aac9e79943703013346`. This record does not mark the system production-ready.

## Merges

| PR | Title | Head | Merge commit | Merged at (UTC) |
|---|---|---|---|---|
| 31 | feat: close laboratory production gaps while keeping live go-live fail-closed | `155b16226248d3d495209f5218c001acbbe619ab` | `58bd77241d93372f80f9b30a95c808f55ab8669b` | 2026-12-24T01:02:00Z |
| 32 | feat: add three payout-first payment rails and planning-only Uganda collection assumptions | `ebbd9dde24e7f81bc540676eb604141b6a4fcac5` | `7405f3f86d3b0d0d3cf46362ad1f5264bf13cc89` | 2026-12-24T01:48:50Z |

`origin/main` after PR 32 is `7405f3f86d3b0d0d3cf46362ad1f5264bf13cc89`. Ruleset 27260742 requires resolved review threads and the eleven CI checks named in `tools/mergegate/required_checks.txt`.

## Main CI

All eleven required checks succeeded on both merge commits. GitHub Actions run `51485775527` on `7405f3f` completed `success`.

| Check | PR 31 merge `58bd772` | PR 32 merge `7405f3f` |
|---|---|---|
| format, vet, boundaries, sqlc | success | success |
| golangci-lint | success | success |
| unit tests (race) | success | success |
| integration + e2e (PostgreSQL 18.6) | success | success |
| fuzz smoke | success | success |
| vulnerabilities and licences | success | success |
| secret scan (full history) | success | success |
| CycloneDX SBOM | success | success |
| governance and living docs | success | success |
| alert rules (promtool) | success | success |
| console WCAG 2.2 AA | success | success |

## What PR 31 landed

Laboratory software closed remaining production-gap paths without inventing clinical wording, DPO table approvals, live credentials, or a Uganda-hosted IdP ([ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md)).

- USSD field status uses existing events through `op.record_field_status`. Tool 2 remains `pending_tool2_*` codes. Implausible arrival is flagged and never moves T5.
- `triage-rules/expected.yaml` is a mechanical PENDING-MD-PI table. Production refuses pending expectations. Clinical and Luganda sign-off remain an external gate.
- Lab pseudonymiser export is consent-gated. Retention writes a coded destruction log. Production still refuses live export and crypto-shredding without OpenBao and DPO approval.
- Production OIDC refuses a lab or loopback issuer and refuses `SAUTI_OIDC_REQUIRE_MFA=false`. Lab fixtures stay on loopback. Ports 8081 and 8082 stay unused.
- Independent landmark scoring is not a clinical WER study. `speech_assist` stays false.

## What PR 32 landed

Three payout-first payment rails and planning-only Uganda collection assumptions ([ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md)).

- Direct MoMo payouts persist before the provider call, query unknown status by reference, and reject a retry that changes party, amount or network.
- Aggregator PIN and mandate/telco rails exist for lab collection tests. Dispatch runtime collection stays off. Callers are never charged.
- Fee, 18% VAT, PIN-fail, mandate-completion and hybrid blend figures live in ungated `config/payment_rails.yaml` as placeholders. They do not enter HTA caller-fee math.
- The payment egress allowlist stays empty until contracts and the DPO sign hosts. No new operational table is added until the DPO signs a payment record kind.
- Review fixes on the PR head reject overflowing quote totals, empty or changed payout networks, and planning bounds that would silently zero VAT or invent auto-debit.

## Evidence

| Claim | Proof |
|---|---|
| Field status order, cannot-find, pending Tool 2 only | `internal/respond/ussd_test.go::TestAssignedMenuRecordsPendingTool2Only`, `internal/platform/pg/opstore/field_integration_test.go::TestUSSDFieldStatusOrderAndCannotFind`, `internal/field/field_test.go::TestPendingTool2CodesArePlaceholders` |
| Pending clinical expectations cover the committed rule | `internal/triage/expectations_test.go::TestRepositoryExpectationsCoverTheCommittedRule` |
| Consent-gated export and coded retention log | `internal/pseudonymiser/export_test.go::TestExportRequiresConsentAndDropsIdentifiers`, `internal/retention/schedule_test.go::TestApplyWritesACodedDestructionLog` |
| Production OIDC refuses a lab host and disabled MFA | `cmd/console-api/prod_test.go::TestCheckProductionOIDC` |
| Direct MoMo persist-before-call and unknown-status query | `internal/payment/workflow_test.go::TestDirectMoMoPayoutPersistsBeforeProvider`, `internal/payment/workflow_test.go::TestPersistFailureNeverCallsProvider`, `internal/payment/workflow_test.go::TestPendingCrashBeforeSubmitQueriesThenSendsOnce`, `internal/payment/payment_test.go::TestUnknownDisburseIsNotResent` |
| A stored reference rejects a retry that changes party and amount together, a changed network, or an empty network | `internal/payment/workflow_test.go::TestExistingReferenceRejectsChangedPayment` |
| Collection runtime stays off; callers are never charged | `internal/payment/workflow_test.go::TestCollectionRuntimeStaysOff`, `cmd/payments/main_test.go::TestRunRefusesCollectionRuntime`, `internal/financing/planning_test.go::TestPaymentPlanningAssumptionsStayOffRuntime` |
| Planning VAT stays 18% until a URA ruling; fake auto-debit is refused | `internal/payment/workflow_test.go::TestFeeVATMathAndHybridPlanning`, `internal/payment/workflow_test.go::TestRailsRejectSilentZeroVATAndFakeAutoDebit`, `internal/payment/workflow_test.go::TestLabDefaultsMatchRepositoryFile` |
| Production payments refuse without OpenBao and live credentials | `cmd/payments/main_test.go::TestRunRefusesProduction` |
| `speech_assist` stays false | `internal/config/config_test.go::TestLoadRepoConfigDefaults`, `internal/assist/assist_test.go::TestFlagOffNeverCallsInner` |

## Local regression after the merges

These commands ran on branch docs/post-merge-traceability from origin/main at `7405f3f86d3b0d0d3cf46362ad1f5264bf13cc89`. They confirm the merged laboratory paths. They do not close the production gates below.

| Command | Result |
|---|---|
| `scripts/ci/fmt.sh` | pass |
| `scripts/ci/arch.sh` | pass (67 packages, 0 violations) |
| `scripts/ci/sqlc-diff.sh` | pass |
| `scripts/ci/unit.sh` (race) | pass |
| `go test -count=1 ./internal/payment/ ./internal/financing/ ./cmd/payments/` | pass |
| `python3 -m tools.freshness --check` | pass |
| `scripts/ci/governance.sh` gates (`freshness`, compliance, record categories, threats, governance tests) | pass |
| `scripts/ci/integration.sh` (embedded PostgreSQL 18.6) | pass; binary smoke built 24 commands |
| `SAUTI_ENV=production go run ./cmd/payments` | refused: OpenBao and live MoMo/Airtel credentials |
| `SAUTI_ENV=production` console-api | refused: pending protocol placeholders, and `SAUTI_CONSOLE_DEV_AUTH` is forbidden |
| `config/gated/flags.yaml` | `speech_assist: false` |
| `config/payment_rails.yaml` | `collection_runtime: false` |

Local UI on ports 7860, 7861 and 8178 was already in use and was left running. Console WCAG 2.2 AA was not re-run locally. `main` CI already passed that check on both merge commits.

## Remaining production gates

These stay external. Software in this repository does not close them.

- Clinical sign-off of Tool 1 wording, Tool 2 codes, Tool 4 scripts, Luganda translations, and the PENDING-MD-PI expectations table
- OpenBao/HSM and the remaining P0 controls (Uganda hosting, TLS 1.3 + mTLS, recorded IVR prompts, live OIDC IdP, independent pentest)
- Live MTN MoMo and Airtel Money credentials and merchant contracts
- A URA private ruling on VAT, and an IRA opinion on classification
- Written telco deduction contracts; SMS+payment-link remains the high-failure assumption until then
- DPO sign-off of PENDING-DPO record categories, including any payment record kind
- Ethics amendment before `speech_assist` can turn on

## How to re-run

```sh
scripts/ci/fmt.sh && scripts/ci/arch.sh && scripts/ci/unit.sh
python3 -m tools.freshness --check
go test -count=1 ./internal/payment/ ./internal/financing/ ./cmd/payments/
scripts/ci/integration.sh
SAUTI_ENV=production go run ./cmd/payments
```

Integration tests need PostgreSQL 18. Do not bind host ports 8081 or 8082. Keep existing local services on 7860, 7861 and 8178.
