# internal/dsr

The data-subject request context: the 14-day clock (R13), request types including DPPA s.27 reconsideration, and the breach register. Breach timers keep R12's 24h/48h/72h/7d ISP clocks and add `due_immediate` for DPPA s.23. PDPO registration itself is out of scope.

- **Milestone:** M5 Console (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 6: "DSR and breach workflows").
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** a request is answered within 14 days (requirement R13); no new kind of record without the DPO (hard constraint 12). Whether Tool 1 triage is "solely" automated remains a DPO decision (D-2). The context never imports `internal/platform` (archcheck R1).

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md).
