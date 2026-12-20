---
status: accepted
date: 2026-12-20
decision-makers: Sauti engineering
consulted: Uganda MoH Strategic Plan II (2025/26-2029/30) §8 M&E Framework, Annex I SI 3.11, 4.3-4.5, 5.2; Model Card §6; ADR-0006; ADR-0045
informed: PI, Medical Director, DPO, MoH M&E counterparts
---
# ADR-0046: MoH Strategic Plan II KPI, MPDSR and H-NAP aggregate reporting

## Context and Problem Statement

Uganda's MoH Strategic Plan II defines national five-year indicators across EMS (transport arrival by ambulance 7.4% to 27%, pre-hospital response intervals), RMNCAH and MPDSR (maternal death notification 95% to 100%, perinatal death notification 61.2% to 100%), and climate/outbreak preparedness (H-NAP 2025–2030), all reported on Uganda's July–June financial year with quarterly reviews and an August Annual Performance Report compiled from DHIS2.

Sauti already records authoritative server-side timestamps T1–T7, triage categories, age bands, merges and dispatch control events, but previously had no reporting engine or DHIS2 export. How should Sauti produce MoH Strategic Plan II reports without introducing PII leakage, violating Model Card §6 (observed metrics only), or crossing the operational/analytic store boundary (archcheck R4)?

## Decision Drivers

* Zero personal data in aggregate exports (Hard Constraint 8 and traceability requirement R15).
* Small-cell disclosure control (`k >= 5` floor, plus complementary suppression against single-cell differencing) for rare counts such as maternal and perinatal deaths so suppressed raw counts never serialize to JSON or CSV.
* Observed operational counts and server-side timestamps only: no modelled mortality or DALY figures (Model Card §6).
* Store isolation: `internal/reporting` is pure Go with no I/O imports; `sautictl report moh-sp2` reads `op_readonly` only and never joins operational and analytic stores (archcheck R4).
* Uganda's July–June financial year (EAT, UTC+3) maps directly to DHIS2 periods (`YYYYJuly`, `YYYYQ1`–`Q4`).

## Considered Options

* **A pure `internal/reporting` context fed by read-only operational queries (`op_readonly`) and exposed through `sautictl report moh-sp2`.**
* Push directly to a remote DHIS2 server from `dispatch-worker`: rejected. Violates Hard Constraint 14 (dispatch never depends on reporting), Hard Constraint 1/egress allowlist, and lacks a signed data-sharing agreement.
* Build SQL views directly inside `db/analytic`: deferred to M6 when the pseudonymiser populates `analytic.meds_records`; operational aggregate reporting is needed before go-live without touching `db/analytic`.

## Decision Outcome

Chosen: pure `internal/reporting` domain package + `op_readonly` reporting queries + `sautictl report moh-sp2`.

* `FY` implements Uganda's July–June financial year in EAT (UTC+3), DHIS2 period codes (`2026July`, `2026Q3`–`2027Q2`), and the August Annual Performance Report deadline.
* `Build` excludes merged duplicate rows from primary caseload while summing `AbsorbedCount` into H-NAP multi-caller metrics, computes median/p90 intervals across T1–T7, tracks transport mode shares against MoH's 7.4%→27% benchmark, resolves historical ward/facility org-unit identifiers against the gazetteer version effective at each incident's `T1`, marks unavailable MPDSR outcomes explicitly (`outcomes_available: false`, omitted from DHIS2 CSV rather than published as zeros), keeps breakdown row membership independent of `OutcomeKind`, and applies uniform single-period and cross-period (Q1–Q4 vs Annual) small-cell + complementary suppression so combining breakdowns or periods cannot reconstruct rare counts.
* `WriteDHIS2CSV` emits DHIS2's 6-column CSV format (`dataElement,period,orgUnit,categoryOptionCombo,attributeOptionCombo,value`, with empty columns 4–5 for default option combos and value in column 6), aggregating wards sharing an org-unit, exporting facility MPDSR breakdowns when outcomes are recorded, and omitting unobserved rate/median/outcome rows.

### Consequences

* Good: produces immediate DHIS2-ready MoH SP II reports with zero schema changes to personal data and zero impact on dispatch latency.
* Good: enforces small-cell disclosure control structurally at the type level (`Count *int` omitted when suppressed).
* Neutral: transport mode and clinical outcome fields remain `unknown`/empty in operational rows until M3 field forms populate them; the aggregator handles missing values cleanly.

### Confirmation

* `internal/reporting/report_test.go::TestUgandaFiscalYearWindowsAndPeriods`
* `internal/reporting/report_test.go::TestBuildReportKPIsDisclosureControlAndDHIS2`
* `internal/reporting/report_test.go::TestUnavailableOutcomesOmittedFromMPDSRAndDHIS2`
* `internal/reporting/report_test.go::TestComplementarySuppressionAndDHIS2EdgeCases`
* `internal/reporting/report_test.go::TestMPDSRRowMembershipIndependentOfOutcomesAndCrossPeriodProtected`
* `internal/platform/pg/opstore/reporting_integration_test.go::TestReportingFactsQuery`
* `cmd/sautictl/report_test.go::TestReportMoHSP2Command`
