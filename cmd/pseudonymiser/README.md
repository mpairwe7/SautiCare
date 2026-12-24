# cmd/pseudonymiser

Lab export of consented synthetic records through `internal/pseudonymiser`. Production refuses to start without OpenBao. The live join of operational and analytic adapters remains the M6 path; archcheck R4 still allows only this process to link those adapters once they exist.

- **Milestone:** M6 Research data (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 7).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** consent flags gate the export (hard constraint 10).

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
