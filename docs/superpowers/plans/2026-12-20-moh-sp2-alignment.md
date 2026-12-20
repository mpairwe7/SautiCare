# MoH Strategic Plan II Alignment: Phased Implementation Plan

> **For agentic workers:** Execute phase-by-phase with strict TDD (failing test → minimal implementation → passing test → full verification). Commit cleanly per phase on branch `feat/moh-sp2-tiered-additions`.

**Goal:** Deliver Tier 1 (MoH reference data & SP II KPI reporting), Tier 2 (flagged capability-aware forwarding, placeholder `newborn` age band, responder qualifications, and unit-cost/HTA/RBF financing engine), and Tier 3 (gitignored executive/clinical/negotiation briefs) with complete verification, ADRs, traceability, and governance compliance.

**Architecture:** Modular Go 1.27 packages adhering to hexagonal boundaries (`tools/archcheck`), forward-only PostgreSQL 18 migrations (`0043`, `0044`), sqlc-generated queries, gated protocol flags off by default, and read-only `sautictl report` subcommands.

**Tech Stack:** Go 1.27.5, PostgreSQL 18.7, sqlc v1.31.1, CEL v0.33.2, ML-DSA-65 (`crypto/mldsa`), Python 3 governance gates.

**Spec:** `docs/superpowers/specs/2026-12-20-moh-sp2-alignment-design.md`

## Global Constraints

- Hard Constraints 1–14 (Build Prompt §3) verified by CI and `docs/traceability.md`.
- Zero new Go dependencies (`go.mod` unchanged).
- Clinical content stays `status: placeholder` / `protocol_status: pending`; production refuses start until signed off.
- `capability_aware_forwarding` defaults `false` in `config/gated/flags.yaml`.
- Every new context under `internal/` is registered in `tools/archcheck/rules.go` and `docs/reference/repository-layout.md`.
- Every phase updates ADRs (`docs/adr/ADR-0045`–`0048`), `docs/adr/README.md`, `docs/traceability.md`, `governance/ai_risk_manifest.yaml`, and `threat-model/threats.yaml`.

## Review Focus

1. **Backward compatibility when optional MoH fields are empty:** existing gazetteers without `dispatch_hubs` or facility `capabilities`, existing responders with `certified_until = NULL`, and incidents with `capability_aware_forwarding = false` must behave identically to `origin/main`.
2. **Small-cell disclosure control & observed-only guard:** maternal/perinatal death counts of `1..4` must be suppressed (`<5`) when `MinCellSize = 5`, while `0` and `>=5` render accurately; zero PII (names, phone numbers, free text) may appear in any report or financing export.
3. **Capability forwarding fallback:** when `capability_aware_forwarding = true` and no forwarding-enabled facility has the required capability (e.g., `cemonc_9` or `nicu`), `Plan` must still forward to the nearest forwarding-enabled facility rather than leaving the caller unserved.
4. **Tool 1 GSM-7 & length & totality invariants:** adding `newborn` to `age_band` must pass GSM-7 validation, ≤160-char USSD screen rendering in `en` and `lg`, ML-DSA-65 signature verification, `approved_sha256` digest check, and `3 × 5 × 6 × 2 = 180` domain totality.
5. **Responder qualification constraints:** `scope_of_practice` must reject `"no_medication"` in both Go and SQL; an expired `certified_until` must fail `Gates(now)` and be refused by `op.issue_alert` in SQL.

---

### Phase 1: MoH Reference Data & Regional Dispatch Hubs (`0043`, `internal/location`, `opstore`, `ADR-0045`)
- **Files:**
  - Create: `db/operational/migrations/0043_moh_sp2_reference_data.sql`, `docs/adr/ADR-0045-moh-reference-data-and-dispatch-hubs.md`
  - Modify: `internal/location/gazetteer.go`, `internal/location/gazetteer_test.go`, `db/operational/queries/gazetteer.sql`, `internal/platform/pg/opstore/gazetteer.go`, `internal/platform/pg/opstore/gazetteer_integration_test.go`, `config/gated/gazetteer.yaml`
  - Regenerate: `internal/platform/pg/opstore/opdb/*` via `bin/sqlc generate`
- **Verify:** `go test -race ./internal/location/...`, `bin/sqlc diff`, PG18 integration tests on `opstore`.

### Phase 2: MoH SP II KPI, MPDSR & H-NAP Reporting Engine (`internal/reporting`, `sautictl report moh-sp2`, `ADR-0046`)
- **Files:**
  - Create: `internal/reporting/{fy,report,dhis2}.go`, `internal/reporting/report_test.go`, `db/operational/queries/reporting.sql`, `internal/platform/pg/opstore/reporting.go`, `internal/platform/pg/opstore/reporting_integration_test.go`, `cmd/sautictl/report.go`, `cmd/sautictl/report_test.go`, `docs/adr/ADR-0046-moh-sp2-kpi-mpdsr-hnap-reporting.md`
  - Modify: `tools/archcheck/rules.go`, `cmd/sautictl/main.go`, `docs/reference/repository-layout.md`
  - Regenerate: `internal/platform/pg/opstore/opdb/*`
- **Verify:** `scripts/ci/arch.sh`, `go test -race ./internal/reporting/... ./cmd/sautictl/...`, PG18 integration test on `reporting`.

### Phase 3: Flagged Capability-Aware Forwarding, Newborn Age Band & Responder Qualifications (`0044`, `dispatch`, `triage`, `responder`, `ADR-0047`)
- **Files:**
  - Create: `db/operational/migrations/0044_responder_qualifications.sql`, `docs/adr/ADR-0047-capability-forwarding-newborn-band-and-responder-qualifications.md`
  - Modify: `config/gated/flags.yaml`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/dispatch/{plan,plan_test,store,engine}.go`, `internal/platform/wiring/dispatch.go`, `internal/platform/pg/opstore/dispatch.go`, `db/operational/queries/dispatch.sql`, `config/gated/tool1.yaml`, `triage-rules/tool1.yaml`, `triage-rules/tool1.yaml.sig`, `triage-rules/scenarios.yaml`, `config/gated/triage.yaml`, `internal/triage/triage_test.go`, `internal/responder/{responder,responder_test,service}.go`, `internal/platform/pg/opstore/responders.go`, `internal/platform/pg/opstore/responder_integration_test.go`, `db/operational/queries/incidents.sql` (or `responders.sql`)
  - Regenerate: `internal/platform/pg/opstore/opdb/*`
- **Verify:** `go test -race ./internal/config/... ./internal/triage/... ./internal/intake/... ./internal/dispatch/... ./internal/responder/...`, PG18 integration tests across `opstore` and `wiring`.

### Phase 4: Financing, Unit-Cost/HTA & RBF Verification Engine (`internal/financing`, `config/cost_rates.yaml`, `sautictl report financing`, `ADR-0048`)
- **Files:**
  - Create: `internal/financing/{rates,cost,rbf}.go`, `internal/financing/financing_test.go`, `config/cost_rates.yaml`, `docs/adr/ADR-0048-unit-cost-hta-and-rbf-verification-engine.md`
  - Modify: `tools/archcheck/rules.go`, `cmd/sautictl/report.go`, `cmd/sautictl/report_test.go`, `docs/reference/repository-layout.md`
- **Verify:** `scripts/ci/arch.sh`, `go test -race ./internal/financing/... ./cmd/sautictl/...`.

### Phase 5: Confidential Executive, Clinical & Negotiation Briefs (Tier 3, gitignored `sa/`)
- **Files (gitignored, verified untracked by git):**
  - Create: `sa/2026-12-20-moh-sp2-executive-financing-and-mou-brief.md`, `sa/2026-12-20-clinical-proposal-rmn1-newborn-etat-cemonc.md`, `sa/2026-12-20-moh-integration-field-map-sp2-addendum.md`.

### Phase 6: Documentation, Governance, pstack Refactor & Independent `poteto-agent` Audit
- **Files:**
  - Update: `docs/adr/README.md`, `docs/traceability.md`, `docs/MODEL_CARD.md`, `docs/reference/repository-layout.md`, `governance/ai_risk_manifest.yaml`, `threat-model/threats.yaml`.
- **Verify:** Full CI suite (`fmt.sh`, `arch.sh`, `sqlc-diff.sh`, `unit.sh`, PG18 `integration.sh`, `fuzz-smoke.sh`, `governance.sh`, `golangci-lint`), `comment-sicko` pass, refactoring pass, independent `poteto-agent` audit, and re-verification.
