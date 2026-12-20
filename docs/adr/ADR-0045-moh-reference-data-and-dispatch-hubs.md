---
status: accepted
date: 2026-12-20
decision-makers: Sauti engineering
consulted: Uganda MoH Strategic Plan II (2025/26-2029/30) §2.1 EMS & RMNCAH, Annex I SI 3.11, 4.3, 4.5, 5.2; ADR-0020
informed: PI, Medical Director, DPO, operations
---
# ADR-0045: MoH institutional reference data and regional dispatch hubs in the gazetteer

## Context and Problem Statement

Uganda's MoH Strategic Plan II scales regional 912 Call and Dispatch Centers (11 hubs across Naguru, Masaka, Arua, Lira, Mbale, Mbarara and five additional centres), builds a national Health Facilities Geospatial Attribute Data Framework (SI 5.2), and highlights wide readiness disparities across health facilities (only 10 of 199 HC IVs offer all nine CEmONC signal functions; 0% of general hospitals and HC IVs currently have Level II newborn care units; 15% of hospitals and HC IVs have functional emergency care units).

Previously `op.facilities` stored coordinates, names, a public phone number and `forwarding_enabled` only, and `op.wards` held no national org-unit identifier or regional dispatch hub binding. How should Sauti store institutional MoH facility capability metadata and regional dispatch hubs without creating personal data or breaking the study gazetteer freeze?

## Decision Drivers

* Zero personal data: institutional codes, capabilities and public hub numbers do not trigger Hard Constraint 12 (new personal record categories).
* Backward compatibility: existing gazetteer files without hub or capability fields must still load unchanged with explicit `unknown` defaults.
* Frozen reference integrity: hub and capability data must share the gazetteer's versioned immutability and SHA-256 digest (ADR-0020).
* Interoperability readiness: MFL and DHIS2 org-unit IDs enable direct alignment with MoH M&E reporting and shared reference data.

## Considered Options

* **Extend the frozen gazetteer (`0043_moh_sp2_reference_data.sql`) with `op.dispatch_hubs`, ward DHIS2/hub links and facility MFL/DHIS2/tier/capability/hours columns.**
* Store facility readiness in a mutable operational table updated ad hoc: rejected for Phase 1 because it weakens study reproducibility and mixes mutable state into reference data. Live diversion flags remain a Phase 2 integration topic.
* Hardcode one national 912 endpoint in environment variables: rejected because scaling beyond one district requires routing to regional MoH Call and Dispatch Centers.

## Decision Outcome

Chosen: extend the frozen gazetteer in migration `0043_moh_sp2_reference_data.sql`.

* `op.dispatch_hubs` stores regional Call & Dispatch Centers with `hub_code`, bilingual names, E.164 public phone and `active` flag, protected by `op.gazetteer_frozen()` and `op.gazetteer_unpublished()`.
* `op.wards` gains `dhis2_orgunit_id` and a nullable foreign key `dispatch_hub_id` referencing `op.dispatch_hubs (version, id)`.
* `op.facilities` gains `mfl_code`, `dhis2_orgunit_id`, `facility_level`, closed-vocabulary `capabilities` (`bemonc`, `cemonc_9`, `theatre`, `blood_transfusion`, `nicu`, `newborn_level2`, `etat`, `emergency_unit`, `icu`, `oxygen`, `sickle_cell`), and `operating_hours`.

### Consequences

* Good: multi-hub regional scaling and DHIS2 org-unit alignment become pure gazetteer configuration.
* Good: capability metadata is ready immediately for reporting and for flagged capability-aware forwarding (ADR-0047).
* Neutral: changing a facility's static capability requires loading a new gazetteer version (a deviation record during an active study window).

### Confirmation

* `internal/location/gazetteer_test.go::TestParseFileMoHReferenceDataAndHubs`
* `internal/platform/pg/opstore/gazetteer_integration_test.go::TestGazetteerMoHReferenceRoundTripAndFreeze`
