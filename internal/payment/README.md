# internal/payment

The payment bounded context: payout status including *unknown*, the 5/30/60 minute retry schedule, and a lab simulator. Live MTN MoMo and Airtel Money are not called from this package.

- **Milestone:** M4 Payments (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 5; spec §11, M4).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** an unknown provider response is settled by a status query by reference. Production `cmd/payments` refuses to start without OpenBao and live credentials. The context never imports `internal/platform` (archcheck R1).

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
