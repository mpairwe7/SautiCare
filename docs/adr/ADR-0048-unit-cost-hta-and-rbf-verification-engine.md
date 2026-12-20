---
status: accepted
date: 2026-12-20
decision-makers: Sauti engineering
consulted: Uganda MoH Strategic Plan II (2025/26-2029/30) §2.1.10 Health Financing Strategy Review, §4 Financing Framework & Resource Mobilization, Annex I SI 5.4-5.5 HTA; Model Card §6; ADR-0005; ADR-0046
informed: CEO, PI, DPO, MoH Planning, Financing and Policy
---
# ADR-0048: Observed-only unit-cost/HTA evaluator and RBF referral verification engine

## Context and Problem Statement

Uganda's MoH Strategic Plan II projects a UGX 5,809.87 Bn (34.3%) funding gap across FY2025/26–FY2029/30, domestic health allocations at 6.1–7.2% of the national budget, 28% out-of-pocket spending, 68% sector efficiency, and shrinking off-budget donor inflows. Against that backdrop, MoH prioritizes Results-Based Financing (RBF, mainstreamed in PHC for RMNCAH and expanding to hospitals), Health Technology Assessments and health economic evaluations (SI 5.4–5.5), third-party insurance ring-fencing, and Public-Private Partnerships for Health (PPPH).

Sauti's operational architecture already produces server-side timestamps, ML-DSA-65 signed audit trails, and (in M3) corroborated arrival grades—making it naturally suited to supply observed unit-cost data and tamper-evident RBF referral claims—provided it never introduces caller fees, insurance screening on intake, or modelled health-impact claims during the pilot.

## Decision Drivers

* Zero caller fees or insurance screening on intake (Hard Constraint 2 and equity): all funding attribution happens purely in server-side accounting.
* Observed operational costs only (Model Card §6): no modelled DALYs or lives-saved multipliers.
* Strict RBF verification gates: only incidents with `corroborated` arrival grade, server-timestamped facility arrival (`T7`), destination facility code, and non-empty audit reference enter RBF claim packs; exclusions are counted transparently (open item O5).
* Zero new personal-data tables (Hard Constraint 12): pure accounting logic over non-PII incident facts and ungated operational rates (`config/cost_rates.yaml`).

## Considered Options

* **A pure `internal/financing` domain package backed by ungated `config/cost_rates.yaml` and exposed via `sautictl report financing`.**
* Embed billing or NHIS eligibility checks in Tool 1 intake: rejected. Violates Hard Constraint 2 (basic-phone emergency speed), introduces patient PII, and harms equity.
* Wait until M4 mobile money settlement exists before designing unit-cost/RBF models: rejected. Establishing the pure `FundingSource`, HTA cost model and RBF claim contract now ensures M4's payout ledger plugs straight into MoH's financing mechanisms without rework.

## Decision Outcome

Chosen: pure `internal/financing` package + `config/cost_rates.yaml` + `sautictl report financing`.

* `ParseCostRates` decodes `config/cost_rates.yaml` strictly and validates non-negative UGX unit rates and positive exchange rate.
* `EvaluateUnitCosts` computes total variable, fixed/training, per-incident, per-corroborated-arrival, and variable per-RMNCAH-incident costs (UGX and USD) using checked 64-bit integer arithmetic and role-specific payouts over observed `responder.arrived` events by role (`vht`, `transporter`, preserving zero-responder incidents without counting un-arrived acceptances), counts observed `AmbulanceDispatchesSaved`, enforces `ObservedOnly: true` and `CallerFeeUGX: 0`, and attributes variable costs across closed server-side `FundingSource` pools (`pilot_grant`, `gou_phc_rbf`, `gou_hospital_rbf`, `third_party_motor_pool`, `hdp_rmncah`, `ppph_corporate`).
* `BuildRBFClaimPack` emits aggregate facility-level verified referral claims (`RMNCAH_OBSTETRIC_REFERRAL`, `RMNCAH_NEWBORN_REFERRAL`, `EMS_TRAUMA_REFERRAL`, `EMS_OTHER_REFERRAL`) keyed by MFL and DHIS2 org-unit IDs, strictly enforcing corroborated arrival + audit provenance + `T7`.

### Consequences

* Good: equips Sauti with HTA-ready observed unit-cost evidence and RBF-ready verification exports aligned directly to Uganda's MoH Strategic Plan II financing pillars.
* Good: keeps financing completely decoupled from dispatch latency and caller intake (Hard Constraints 2 and 14).
* Neutral: until M3 arrival corroboration and M4 payout reconciliation are populated in production, `sautictl report financing` reports zero corroborated RBF claims and estimates variable costs from `config/cost_rates.yaml`.

### Confirmation

* `internal/financing/financing_test.go::TestLoadRepositoryCostRates`
* `internal/financing/financing_test.go::TestEvaluateUnitCostsAndFundingSourceAttribution`
* `internal/financing/financing_test.go::TestBuildRBFClaimPackEnforcesVerificationGates`
* `cmd/sautictl/report_test.go::TestReportFinancingCommand`
