# cmd/payments

Lab/dev payout process. It runs the in-memory simulator in `internal/payment`. Production refuses to start without OpenBao and live MoMo/Airtel credentials.

- **Milestone:** M4 Payments (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 5; spec §11, M4).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** payment references are stored before a provider call in the full M4 path; this skeleton does not contact a provider. Payments being down never fails dispatch readiness.

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
