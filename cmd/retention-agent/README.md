# cmd/retention-agent

Lab retention evaluation: holds block destruction, due items can be marked destroyed in memory. Production crypto-shredding refuses to start without OpenBao and the DPO control group.

- **Milestone:** M6 Research data (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 7; spec §6.4).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** destroying a production key needs OpenBao control-group approval from the technical operator and the DPO.

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
