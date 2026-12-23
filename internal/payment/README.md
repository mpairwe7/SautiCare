# internal/payment

The payment bounded context: payout status including *unknown*, the 5/30/60 minute retry schedule, three payment rails, persist-before-call, callable reconciliation, and a lab simulator. Reconciliation is not scheduled; a nightly run remains to be implemented. Live MTN MoMo and Airtel Money are not called from this package.

- **Milestone:** M4 Payments (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 5; spec §11, M4).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** an unknown provider response is settled by a status query by reference. The reference is stored before the first provider call. Payment payloads stay minimal and never hold a phone number (R15). Production `cmd/payments` refuses to start without OpenBao and live credentials. The context never imports `internal/platform` (archcheck R1). Callers are never charged; collection is not a dispatch runtime feature ([ADR-0048](../../docs/adr/ADR-0048-unit-cost-hta-and-rbf-verification-engine.md), [ADR-0059](../../docs/adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md)).

## Rails

| Rail | Fit for SautiCare |
|---|---|
| `direct_momo` | Product promise: MTN MoMo / Airtel Money disbursement to VHTs and transporters. Lab simulates it. Live merchant access is not assumed without a contract. |
| `aggregator_pin` | Flutterwave/Pesapal-class PIN rail. Higher fee, PIN failure 30–40%, reminder then PIN. No fake auto-debit. Used when direct merchant access is uncontracted, and as a lab collection rail. |
| `mandate_telco` | Mandate completion ~65%. Lower fee only if a real mandate exists. Without a written airtime/MoMo deduction, SMS+payment-link fail is at least 40%. |

Planning fees, VAT and failure bands live in [`config/payment_rails.yaml`](../../config/payment_rails.yaml). They stay placeholders until contracts, a URA ruling and an IRA opinion.

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
