# Repository layout

**Type:** Reference (Diátaxis) · **Decision:** [ADR-0040](../adr/ADR-0040-repository-layout-follows-the-reference-architecture.md) · **Checked by:** `governance/tests/test_repository_layout.py`

The reference architecture is the Scalable MVP Stack, §Repository structure. That document is confidential, so it is cited by title and section only ([ADR-0008](../adr/ADR-0008-interim-hosting-and-confidentiality.md)). Spec §5 records the same layout.

In short, the reference keeps everything in one repository and one Go module (`sautihealth.com/sauti`), split into separately deployed programs, each with its own directory under `cmd/`. Private domain modules sit under `internal/`, with their adapters in `internal/platform/`. Beside the code sit the console contracts and app, the triage rules, the per-store database files, telephony, analytics, deployment, tests and docs.

**Status values:**
- **present:** the directory exists and holds what the reference puts there.
- **planned (milestone):** the directory holds only a README, and the named milestone builds it. The milestone comes from the phased roadmap (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase *n*) and spec §11.
- **deviation:** the repository differs from the reference. The row gives the reason.

The test fails when a present or planned path is not a directory, or when a top-level directory in Git is not in this table.

## Layout

| Reference location | Repository path | Status | Notes |
|---|---|---|---|
| Console API contracts | `api/proto/sauti/v1/` | present | Connect RPC v2 contracts (`console.proto`, Buf v2 `STANDARD` lint; [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)) |
| Not in the reference | `api/ems/v1/` | deviation | Draft OpenAPI 3.1 contract for the link with 912, not agreed and not live ([ADR-0062](../adr/ADR-0062-ems-link-contract-and-sandbox.md)) |
| `cmd/` intake gateway | `cmd/intake-gw/` | present | Receives the USSD and voice gateways' requests, opens sessions and assigns incident references |
| `cmd/` dispatch worker | `cmd/dispatch-worker/` | present | Alert, re-dispatch and escalation workflows, and the one escalation of a case that is still open 20 minutes after its first acceptance (`follow_up_after`) |
| `cmd/` console API | `cmd/console-api/` | present | Connect RPC v2 server, OIDC/DPoP BFF, audited reveal, DHIS2 CSV export ([ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)) |
| `cmd/` IVR controller | `cmd/ivr-controller/` | present | Asterisk ARI: prompts and bridging. The reference also gives it consent recordings; here it cannot record by design ([ADR-0023](../adr/ADR-0023-ivr-through-in-house-ari-client.md)), and where consented interview audio is captured is not yet scheduled |
| Not in the reference | `cmd/asr-sidecar/` | deviation | Loopback DEV/TEST ASR sidecar ([ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md)); refuses production |
| Not in the reference | `cmd/asr-eval/` | deviation | Synthetic/dev ASR wiring harness ([ADR-0053](../adr/ADR-0053-speech-assist-air004-controls-and-gated-capture.md)); not a clinical WER study; requires `SAUTI_ENV` of `dev` or `test` |
| Not in the reference | `cmd/landmark-eval/` | deviation | Scores synthetic transcripts against the gazetteer's places ([ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md)); no word-error rate; requires `SAUTI_ENV` of `dev` or `test` |
| Not in the reference | `cmd/demo/` | deviation | The whole system behind a web page, with synthetic data only ([ADR-0039](../adr/ADR-0039-public-demo-on-hugging-face.md)); refuses production |
| `cmd/` payments | `cmd/payments/` | present | Lab simulator and three payment rails; production refuses without OpenBao and live MoMo/Airtel credentials ([ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md)) |
| Not in the reference | `cmd/ems-link/` | deviation | Demo, loopback sandbox, practice desk and read-only feed for that contract; refuses production ([ADR-0063](../adr/ADR-0063-three-ways-to-work-with-912.md)) |
| `cmd/` pseudonymiser | `cmd/pseudonymiser/` | present | Lab consented export; production refuses without OpenBao. The only process allowed to link the operational and analytic stores (archcheck R4) |
| `cmd/` retention agent | `cmd/retention-agent/` | present | Lab retention evaluation; production crypto-shredding refuses without OpenBao and the DPO control group |
| `internal/` incident | `internal/incident/` | present | State machine and Damm-checked reference ([ADR-0007](../adr/ADR-0007-incident-reference.md)) |
| `internal/` triage | `internal/triage/` | present | Rule engine and logic versions ([ADR-0019](../adr/ADR-0019-signed-triage-decision-table.md)) |
| `internal/` responder | `internal/responder/` | present | |
| `internal/` dispatch | `internal/dispatch/` | present | |
| `internal/` payment | `internal/payment/` | present | Payout taxonomy, three rails, persist-before-call, unknown-status query and lab simulator ([ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md)) |
| `internal/` consent | `internal/consent/` | present | Consent vocabulary, export/interview gates, terminal withdrawal (M5; M6 gates export on it) |
| `internal/` data-subject requests | `internal/dsr/` | present | DSR 14-day clock (R13), s.27 reconsideration, breach `due_immediate` (DPPA s.23) and R12 24h/48h/72h/7d timers |
| `internal/` audit | `internal/audit/` | present | Hash-chained ledger and signed checkpoints ([ADR-0005](../adr/ADR-0005-audit-ledger-checkpoints.md)) |
| `internal/` crypto | `internal/crypto/` | present | Envelope encryption ([ADR-0013](../adr/ADR-0013-envelope-encryption-and-dev-keys.md)) |
| `internal/` platform adapters | `internal/platform/` | present | Database (`pg`), telemetry (`metrics`, `logging`, `obshttp`), environment, telco, voice, ASR (`asr`), OIDC/DPoP (`oidc`), OpenBao KeyProvider (`openbao`), and Connect v2 console API (`consoleapi`) adapters |
| Triage rules | `triage-rules/` | present | The triage rule tables (signed) with the scenarios that test them. Gated by the amendment gate |
| `db/` operational | `db/operational/` | present | Migrations and sqlc queries |
| `db/` analytic | `db/analytic/` | present | Meant for the Principal Investigator in CODEOWNERS (code-owner review not enforced, by the owner's decision O-1 in the evaluation audit) |
| `db/` linkage | `db/linkage/` | present | Meant for the Principal Investigator in CODEOWNERS (code-owner review not enforced, by the owner's decision O-1 in the evaluation audit) |
| `db/` audit | `db/audit/` | present | |
| Console app | `web/console/` | present | TypeScript 7.1, React 19, Vite 8, Tailwind CSS 4, Connect-ES v2, MapLibre GL + PMTiles ([ADR-0050](../adr/ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md)); design system in `web/console/src/ui/` ([ADR-0061](../adr/ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md)) |
| Telephony | `telephony/asterisk/`, `telephony/prompts/` | present | Asterisk dialplan; English and Luganda prompt catalogue |
| Analytics | `analytics/` | planned (M6) | Roadmap phase 7 |
| Deployment | `deploy/` | present | `deploy/console-api/` container and HTTP/2 Nginx proxy templates ([ADR-0051](../adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md)); `ansible/`, `quadlet/`, `haproxy/` and `patroni/` homes remain planned for P0 (roadmap phase 9) |
| `tests/` end-to-end | `tests/e2e/` | present | |
| `tests/` USSD simulator | `internal/platform/sim/` | deviation | ADR-0040 planned to move it to `tests/`. It has not moved: the demo (`cmd/demo/`) runs on it too, not only the tests |
| `tests/` load | `tests/load/` | present | the load targets, and the run of the load test (`tests/e2e/load_test.go`: 200 callers at once, 50 open emergencies); synthetic, not a production-hardware run |
| `tests/` drills | `tests/drills/` | present | M7 ledger/projection drill scaffolding; real-hardware runs wait for P0 (phase 9) |
| Docs | `docs/adr/`, `docs/runbooks/` | present | Decision records and runbooks; the requirement-to-test map is [`docs/traceability.md`](../traceability.md). Which decision, pull request and migration belong to each change of the design is in [`docs/reference/design-changes.md`](design-changes.md) |
| Not in the reference | `governance/`, `threat-model/` | deviation | Required paths under the owner's engineering rules: the AI risk register and AIBOM, amendment records, the threat model and their gates ([ADR-0016](../adr/ADR-0016-living-documentation-mapping.md)) |
| Not in the reference | `config/` | deviation | Runtime and gated configuration that the services read and the amendment gate watches ([ADR-0014](../adr/ADR-0014-configuration-and-amendment-gate.md)) |
| Not in the reference | `tools/`, `scripts/`, `build/` | deviation | The CI pipeline's tools: archcheck, amendgate and freshness; the CI steps; the pinned tool module |
| Not in the reference | `.github/` | deviation | GitHub hosts the repository and CI instead of Forgejo, by the owner's decision ([ADR-0008](../adr/ADR-0008-interim-hosting-and-confidentiality.md)) |
| Not in the reference | `db/media/` | deviation | The fifth store: consented interview audio ([ADR-0006](../adr/ADR-0006-five-stores-and-roles.md)) |
| Not in the reference | `internal/config/`, `internal/intake/`, `internal/location/`, `internal/pii/`, `internal/respond/`, `internal/field/`, `internal/reporting/`, `internal/financing/`, `internal/followup/`, `internal/assist/`, `internal/pseudonymiser/`, `internal/retention/`, `internal/emslink/` | deviation | Additional domain modules (spec §4.3; [ADR-0046](../adr/ADR-0046-moh-sp2-kpi-mpdsr-hnap-reporting.md), [ADR-0048](../adr/ADR-0048-unit-cost-hta-and-rbf-verification-engine.md), [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md), [ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md), [ADR-0057](../adr/ADR-0057-lab-payments-pseudonymiser-and-retention.md), [ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md)) |
| Not in the reference | `cmd/outbox-relay/`, `cmd/sautictl/` | deviation | Additional processes (spec §4.2, [ADR-0004](../adr/ADR-0004-outbox-and-relay.md)) |

## Rules

| Rule | Where |
|---|---|
| Module boundaries are enforced by a CI import check | `tools/archcheck/`, run by `scripts/ci/arch.sh`. The allowlist of context-to-context imports is [`tools/archcheck/rules.go`](../../tools/archcheck/rules.go); a new context needs an entry there before its first Go file ([ADR-0002](../adr/ADR-0002-hexagonal-modular-monolith.md)) |
| Ports and adapters | Contexts declare ports; `internal/platform/` implements them; `cmd/` wires them (spec §4.1) |
| Code owners | [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Interim: the repository owner holds every path; the comments name the intended owners, among them the emergency-medicine co-investigator for `triage-rules/` and the Principal Investigator for `db/analytic/` (code-owner review not enforced, by the owner's decision O-1 in the evaluation audit) |
| Every requirement maps to a test or drill | [`docs/traceability.md`](../traceability.md), checked by `python3 -m tools.freshness --check` |
