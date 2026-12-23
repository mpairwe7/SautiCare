# cmd/payments

Lab/dev payout process. It runs the in-memory simulator and the three rails in `internal/payment`. Production refuses to start without OpenBao and live MoMo/Airtel credentials.

- **Milestone:** M4 Payments (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 5; spec §11, M4).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** payment references are stored before a provider call. Provider hosts go only through the egress allowlist; lab contacts none. Payments being down never fails dispatch readiness. Payment payloads stay minimal (R15). Collection runtime stays off: callers are never charged.

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
