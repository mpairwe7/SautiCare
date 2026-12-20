# MoH Strategic Plan II (2025/26–2029/30) Alignment: Tiered Additions Design

| | |
|---|---|
| Date | 2026-12-20 |
| Status | Approved for phased implementation |
| Scope | Tier 1 (pre-go-live foundations), Tier 2 (flagged & accounting capabilities), Tier 3 (gitignored executive/clinical/negotiation briefs), Tier 4 (explicit exclusions) |
| Branch | `feat/moh-sp2-tiered-additions` |

## 1. Context and Intent

Uganda's Ministry of Health Strategic Plan II (2025/26–2029/30) sets national baselines and five-year targets across Emergency Medical Services (EMS), Reproductive, Maternal, Newborn, Child and Adolescent Health (RMNCAH, including ETAT, CEmONC, Level II newborn care, and NICUs), health financing (UGX 16,938.99 Bn required; UGX 5,809.87 Bn gap; PHC/Hospital RBF; Health Technology Assessment), and digital health (DHIS2, geospatial facility attributes, e-CHIS, EMRs, H-NAP climate resilience).

Sauti Dispatch already delivers basic-phone USSD/IVR intake, signed deterministic CEL triage, community responder dispatch, facility forwarding, and a hash-chained ML-DSA-signed audit ledger (M0–M2). This design adds the high-leverage alignment capabilities in phases without violating any of the 14 hard constraints (Build Prompt §3), the protocol amendment gate (Rule 11), the DPO record-category gate (Rule 12), or the clinical non-invention rule.

## 2. Hard-Constraint & Governance Boundaries

1. **Zero new personal-data record categories (Hard Constraint 12):** Only non-PII institutional reference tables (`op.dispatch_hubs`, capability metadata on `op.facilities`, org-unit metadata on `op.wards`), responder qualification metadata (`op.responders`), aggregate non-PII reporting (`internal/reporting`), and unit-cost/RBF accounting (`internal/financing`) are added. Patient vitals/SBAR clinical tables wait for field-map and DPO sign-off.
2. **Zero external hosts or foreign services (Hard Constraints 1, 13):** No changes to `internal/platform/egress`.
3. **Basic phone first (Hard Constraint 2):** Tool 1 stays 8 screens, GSM 03.38 basic alphabet, ≤160 characters per screen.
4. **Deterministic triage; clinical content never invented (Hard Constraint 3):** Existing CEL severity rules remain unchanged; adding `newborn` to `age_band` keeps `protocol_status: pending` and placeholder markers until the Medical Director and PI sign off.
5. **Protocol safety by default (Hard Constraint 11):** Capability-aware facility forwarding ships behind `capability_aware_forwarding: false` in `config/gated/flags.yaml`, preserving exact distance-only forwarding until approved.
6. **Store isolation (Hard Constraint 9, archcheck R4):** `internal/reporting` and `internal/financing` are pure domain contexts with zero I/O imports; `sautictl report` reads `op_readonly` only and never joins operational and analytic stores.
7. **Observed metrics only (Model Card §6):** Reporting and HTA unit-cost exports emit observed counts, intervals, and costs only—never modelled mortality or DALYs—and enforce small-cell disclosure control (`k >= 5`) for rare counts such as maternal/perinatal deaths.
8. **Confidentiality (ADR-0008):** Public architecture, code, migrations, ADRs, and traceability live on the branch. Confidential executive financing, clinical sign-off, and MoH negotiation briefs live in gitignored `sa/`.

## 3. Phased Architecture

### Phase 1 — MoH Reference Data & Regional Dispatch Hubs (Tier 1, ADR-0045)
* **Operational migration `0043_moh_sp2_reference_data.sql`:**
  * Adds `op.dispatch_hubs` (versioned & frozen with gazetteer): `version`, `id`, `list_order`, `hub_code`, `name_en`, `name_lg`, `phone`, `active`. Models Uganda's regional 912 Call & Dispatch Centers so multi-district scaling is pure configuration.
  * Extends `op.wards` with `dhis2_orgunit_id text NOT NULL DEFAULT ''` and `dispatch_hub_id text NOT NULL DEFAULT ''` (FK to `op.dispatch_hubs` when non-empty).
  * Extends `op.facilities` with `mfl_code text NOT NULL DEFAULT ''`, `dhis2_orgunit_id text NOT NULL DEFAULT ''`, `facility_level text NOT NULL DEFAULT 'unknown'` (`hc2`, `hc3`, `hc4`, `community_hospital`, `gh`, `rrh`, `nrh`, `pnfp`, `pfp`, `unknown`), `capabilities text[] NOT NULL DEFAULT '{}'`, and `operating_hours text NOT NULL DEFAULT 'unknown'` (`24_7`, `daytime`, `unknown`).
* **Domain (`internal/location`):** Parses, validates closed capability codes (`bemonc`, `cemonc_9`, `theatre`, `blood_transfusion`, `nicu`, `newborn_level2`, `etat`, `emergency_unit`, `icu`, `oxygen`, `sickle_cell`), validates hub references, and exposes `DispatchHub` lookups.
* **Store (`opstore` + `sqlc`):** Updates `LoadGazetteer`, `Snapshot`, and `db/operational/queries/gazetteer.sql`. Updates placeholder `config/gated/gazetteer.yaml` with synthetic hub and facility capabilities.

### Phase 2 — MoH SP II KPI, MPDSR & H-NAP Reporting Engine (Tier 1, ADR-0046)
* **Pure context `internal/reporting` (archcheck allowlist: `{"incident", "location"}`):**
  * **Uganda Fiscal Year (`FY`):** July 1 – June 30 calendar (`FY2025/26`–`FY2029/30`), Q1–Q4 boundaries, and August Annual Performance Report / JRM window helper.
  * **SP II Annex I KPI Aggregator:** Computes aggregate non-PII metrics from typed incident/dispatch facts:
    * Pre-hospital intervals (`T1→T2`, `T2→T3`, `T2→T4`, `T2→T5`, `T5→T6`, `T6→T7`, `T1→T7`) as count, median, and p90 seconds.
    * Transport mode split (`ambulance`, `community_transporter`, `other`, `unknown`) against MoH's ambulance arrival indicator (baseline 7.4%, target 27%).
    * Category and age-band caseload breakdown (including `newborn` and `obstetric`).
    * Aggregate **MPDSR** maternal and perinatal/neonatal death counts per ward/facility with configurable small-cell suppression (`MinCellSize`, default `5`; counts in `1..k-1` suppressed as `<5`).
    * **H-NAP** disaster / mass-casualty / surge rollup (merged duplicate call count, surge incidents, outbreak flags, suspension events).
  * **Exporters:** Deterministic JSON and DHIS2-compatible CSV (`dataElement,period,orgUnit,value`) keyed by `dhis2_orgunit_id` / `mfl_code`.
* **Operational read query & CLI:** Read-only query in `db/operational/queries/reporting.sql` (`op_readonly`), exposed via `sautictl report moh-sp2 --dsn <op_readonly DSN> --fy FY2026/27 [--quarter Q1..Q4] [--format json|csv] [--min-cell 5]`.

### Phase 3 — Flagged Capability-Aware Forwarding, Newborn Age Band & Responder Qualifications (Tier 2, ADR-0047)
* **Capability-aware facility forwarding (`config/gated/flags.yaml`):**
  * Adds `capability_aware_forwarding: false` to `config.Flags` and `dispatch.Params`.
  * Extends `dispatch.Snapshot` and `dispatch.State` with `Category` and `AgeBand` (read in `DispatchIncident`).
  * When `false` (default): `nearest()` preserves exact Chebyshev-distance ordering.
  * When `true`: `nearest()` ranks forwarding-enabled facilities by capability match tier for `(Category, AgeBand)` first (`obstetric` → `cemonc_9` > `theatre`+`blood_transfusion` > `bemonc`; `newborn` → `nicu` > `newborn_level2`; `trauma`/`acute_medical` → `emergency_unit`), then Chebyshev distance, always falling back to the nearest forwarding-enabled facility so forwarding never strands a caller.
* **Newborn (`<28 days`) age band in Tool 1 placeholder bundle:**
  * Adds `newborn` (`child: true`, label `"Newborn (<28d)"` / `"XXX <28d"`) alongside non-overlapping `"Child (28d-4y)"` / `"XXX 28d-4y"` for `under_5` in `config/gated/tool1.yaml` and `triage-rules/tool1.yaml`, adds newborn scenario coverage in `triage-rules/scenarios.yaml`, re-signs with the development key, and updates `config/gated/triage.yaml` `approved_sha256`. Preserves `protocol_status: pending` and all 4 existing CEL rules verbatim (clinical decision on elevation belongs to Medical Director/PI).
* **Responder qualifications & certification expiry (`0044_responder_qualifications.sql`):**
  * Extends `op.responders` with `certified_until timestamptz`, `skills text[] NOT NULL DEFAULT '{}'`, `scope_of_practice text NOT NULL DEFAULT ''` (CHECK rejects `"no_medication"` per MoH alignment), and `cadre_affiliation text NOT NULL DEFAULT ''` (`''`, `vht`, `transporter`, `urcs`, `chew`, `emt`).
  * Updates `op.set_responder_qualifications` (SECURITY DEFINER, `op_console`), `internal/responder.Responder.Gates(now)` (refuses expired `CertifiedUntil` when set; `nil` retains backward compatibility), and `opstore` + `sqlc`.

### Phase 4 — Financing, Unit-Cost/HTA & RBF Verification Engine (Tier 2, ADR-0048)
* **Pure context `internal/financing` (archcheck allowlist: `{"incident", "location", "reporting"}`):**
  * **Unit-Cost & HTA Evaluator:** Reads ungated operational rates (`config/cost_rates.yaml`: responder payout, MoMo transfer fee, USSD session, SMS, voice minute, monthly hosting, amortized training) and observed incident counts to compute total cost, cost per dispatched incident, cost per corroborated arrival, cost per RMNCAH referral, and estimated ambulance dispatches saved (observed only; zero modelled mortality).
  * **RBF Verified Referral Claim Pack:** Filters incidents to `corroborated` arrival grade with verified non-empty audit provenance and groups verified referrals by facility (`mfl_code` / `dhis2_orgunit_id`), category (`obstetric`, `newborn`, `trauma`, `other`), and Uganda FY quarter.
  * **Blended `FundingSource` Taxonomy:** Closed enum (`pilot_grant`, `gou_phc_rbf`, `gou_hospital_rbf`, `third_party_motor_pool`, `hdp_rmncah`, `ppph_corporate`) with deterministic default pool attribution by category (e.g., RTI/trauma → `third_party_motor_pool`, obstetric/newborn → `hdp_rmncah` / `gou_phc_rbf`) purely on the server-side accounting layer—zero caller fees or insurance screening.
* **CLI:** `sautictl report financing --dsn <op_readonly DSN> --rates config/cost_rates.yaml --fy FY2026/27 [--quarter Q1..Q4] [--format json]`.

### Phase 5 — Confidential Briefs (Tier 3, gitignored `sa/`)
* `sa/2026-12-20-moh-sp2-executive-financing-and-mou-brief.md`
* `sa/2026-12-20-clinical-proposal-rmn1-newborn-etat-cemonc.md`
* `sa/2026-12-20-moh-integration-field-map-sp2-addendum.md`

### Phase 6 — Explicit Exclusions (Tier 4)
Out of scope by design: ambulance fleet management/O&M, EMR/LIMS/e-CHIS duplication, caller-facing insurance/OOP billing, lay-responder MCCD death certification, WhatsApp/social-media referral channels, and capital/waste asset tracking.
