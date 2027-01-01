# Architecture Decision Records

**Type:** Reference (Diátaxis) · Format: [MADR 4.0](https://adr.github.io/madr/) · Owners: platform engineering

Each record has the mandatory sections *Context and Problem Statement*, *Decision Outcome*, *Consequences* and *Confirmation*. Records are never edited after acceptance except to mark them superseded; a new record supersedes an old one. `python3 -m tools.freshness --check` fails CI if a record is missing here or lacks a mandatory section.

| ADR | Title | Status | Date |
|---|---|---|---|
| [ADR-0001](ADR-0001-record-architecture-decisions.md) | Record architecture decisions with MADR 4.0 | Accepted | 2026-11-12 |
| [ADR-0002](ADR-0002-hexagonal-modular-monolith.md) | Hexagonal modular monolith with enforced boundaries | Accepted | 2026-11-12 |
| [ADR-0003](ADR-0003-single-write-path.md) | Single write path enforced by the database | Accepted | 2026-11-12 |
| [ADR-0004](ADR-0004-outbox-and-relay.md) | Transactional outbox and a dedicated outbox-relay process | Accepted | 2026-11-12 |
| [ADR-0005](ADR-0005-audit-ledger-checkpoints.md) | Hash-chained audit ledger with ML-DSA-65 checkpoints and a witness | Accepted | 2026-11-12 |
| [ADR-0006](ADR-0006-five-stores-and-roles.md) | Five stores with per-store roles | Accepted | 2026-11-12 |
| [ADR-0007](ADR-0007-incident-reference.md) | Incident reference: nine random digits plus a Damm check digit, read 3-3-4 | Accepted | 2026-11-12 |
| [ADR-0008](ADR-0008-interim-hosting-and-confidentiality.md) | Interim GitHub hosting, confidential documents excluded, Forgejo-ready CI | Accepted | 2026-11-12 |
| [ADR-0009](ADR-0009-governing-document-discrepancies.md) | Resolution of discrepancies between governing documents | Accepted | 2026-11-12 |
| [ADR-0010](ADR-0010-forward-only-migrator.md) | In-house forward-only, checksummed migrator | Accepted | 2026-11-12 |
| [ADR-0011](ADR-0011-sqlc-and-postgresql-18.md) | sqlc v1.31.1 with PostgreSQL 18-only DDL | Accepted | 2026-11-12 |
| [ADR-0012](ADR-0012-test-database-environments.md) | Test database environments | Accepted | 2026-11-12 |
| [ADR-0013](ADR-0013-envelope-encryption-and-dev-keys.md) | Envelope encryption, row-bound AAD, keyed lookup hash and development keys | Accepted | 2026-11-12 |
| [ADR-0014](ADR-0014-configuration-and-amendment-gate.md) | Versioned configuration, fingerprints and the amendment gate | Accepted; superseded in part by ADR-0042 | 2026-11-12 |
| [ADR-0015](ADR-0015-dependency-and-supply-chain-policy.md) | Dependency policy and supply-chain pinning | Accepted | 2026-11-12 |
| [ADR-0016](ADR-0016-living-documentation-mapping.md) | Living-documentation mapping of the global engineering rules | Accepted | 2026-11-12 |
| [ADR-0017](ADR-0017-metrics-exposition.md) | In-house Prometheus metrics until the OpenTelemetry SDK | Accepted | 2026-11-12 |
| [ADR-0018](ADR-0018-session-state-in-postgresql.md) | Tool 1 session state in PostgreSQL; Valkey deferred | Accepted | 2026-11-12 |
| [ADR-0019](ADR-0019-signed-triage-decision-table.md) | Triage as a signed CEL decision table | Accepted; superseded in part by ADR-0043 | 2026-11-12 |
| [ADR-0020](ADR-0020-location-grid-and-gazetteer.md) | UTM 36N grid in Go and a frozen gazetteer with pg_trgm matching | Accepted | 2026-11-12 |
| [ADR-0021](ADR-0021-sealed-answers-and-keyed-step-keys.md) | Screen-answer identifiers sealed; USSD step keys keyed hashes | Accepted | 2026-11-12 |
| [ADR-0022](ADR-0022-deduplication-merge-and-split.md) | Deduplication at T2 into the incident already dispatching; coordinator split | Accepted | 2026-11-12 |
| [ADR-0023](ADR-0023-ivr-through-in-house-ari-client.md) | The voice line runs Tool 1 through an in-house ARI client | Accepted | 2026-11-12 |
| [ADR-0024](ADR-0024-dispatch-planners-and-postgresql-scheduler.md) | Dispatch as pure planners and a PostgreSQL scheduler (supersedes DBOS in spec §4.2, §14) | Accepted; superseded in part by ADR-0035 | 2026-11-13 |
| [ADR-0025](ADR-0025-dispatch-store-and-first-accept-wins.md) | Dispatch facts through their own functions; first acceptance wins in the database | Accepted | 2026-11-13 |
| [ADR-0026](ADR-0026-dispatch-suspension-and-stopping-rule.md) | Dispatch suspension and the stopping rule (O6) | Accepted | 2026-11-13 |
| [ADR-0027](ADR-0027-channels-and-the-alert-ladder.md) | Responder, caller and facility channels (SMS, responder USSD menu, voice) and the alert ladder (O2: no USSD push) | Accepted; superseded in part by ADR-0034 and ADR-0067 | 2026-11-13 |
| [ADR-0028](ADR-0028-masked-bridge-and-surge.md) | The masked bridge (no number shared, nothing recorded), surge queueing, and what follows acceptance | Accepted; superseded in part by ADR-0034 and ADR-0067 | 2026-11-13 |
| [ADR-0029](ADR-0029-interaction-standards-for-voice-ussd-sms.md) | Interaction standards for voice, USSD and SMS: keys, retries, a person at the end of every failure, read-back, language, trust cues, time budgets and escalation tiers | Accepted; superseded in part by ADR-0067 | 2026-11-13 |
| [ADR-0034](ADR-0034-every-failure-path-ends-with-a-person.md) | Every failure path ends with a person: hand-overs escalate, the bridge and alert calls never strand anyone, safety nets escalate undispatched and stalled incidents, every unacknowledged reason is announced, tier 2 and the dead-man gauge | Accepted | 2026-11-14 |
| [ADR-0035](ADR-0035-leader-liveness-and-shutdown.md) | A leader that is gone, stuck or stopping frees its place: server-side probes, one bounded shutdown, step-down on a stall, a pinged ARI stream, migration lock limits, one retry of a throttled SMS | Accepted | 2026-12-27 |
| [ADR-0039](ADR-0039-public-demo-on-hugging-face.md) | A public demo on a Hugging Face Space, with synthetic data only | Accepted | 2026-11-14 |
| [ADR-0040](ADR-0040-repository-layout-follows-the-reference-architecture.md) | Repository layout follows the reference architecture | Accepted | 2026-11-14 |
| [ADR-0041](ADR-0041-evaluation-strategy-and-quality-gates.md) | Evaluation strategy and quality gates: test what a person receives, properties for safety invariants, mutation testing, complete clinical expectations, provider contracts, binary smoke tests, run-proven pointers, tested alert rules, a fail-closed merge gate, drill freshness, severity by consequence | Accepted | 2026-11-14 |
| [ADR-0042](ADR-0042-fail-closed-merge-gate.md) | A fail-closed merge gate: the CI pipeline's required checks on the head from the ruleset's app (any other check warns), CodeRabbit's review of the head and a quiet window, each thread settled by CodeRabbit's last word or an explicit deferral, the resolve command posted only after clean verdicts, the head pinned, main verified after the merge; owner decision O-1: no human review; O-2: an unreviewed head merges if GitHub reports it CLEAN or UNSTABLE | Accepted; superseded in part by ADR-0074 | 2026-11-15 |
| [ADR-0043](ADR-0043-approved-bundle-and-logic-version.md) | Only the approved bundle runs, and every classification names it: an approved digest pins the signed bundle; migration 0039 and the fold refuse a classification without a logic version; the severity ratchet, fold-SQL parity and fail-safe red as property tests; archcheck R5 keeps triage to intake | Accepted | 2026-11-15 |
| [ADR-0044](ADR-0044-one-alert-per-responder.md) | One alert per responder, for the incident nearest to them: migration 0042 refuses a second pending alert; the planner moves a responder only to a strictly nearer, no less urgent incident; an incident whose responders are all held waits instead of escalating at once | Accepted | 2026-11-16 |
| [ADR-0045](ADR-0045-moh-reference-data-and-dispatch-hubs.md) | MoH institutional reference data and regional dispatch hubs in the gazetteer (`0043`): `op.dispatch_hubs`, ward DHIS2 org-unit and hub links, and facility MFL/DHIS2/tier/capability/hours metadata frozen with the gazetteer | Accepted | 2026-12-20 |
| [ADR-0046](ADR-0046-moh-sp2-kpi-mpdsr-hnap-reporting.md) | MoH Strategic Plan II KPI, MPDSR and H-NAP aggregate reporting: Uganda July–June FY calendar, Annex I indicators, observed-only guard, `k >= 5` small-cell disclosure control and DHIS2 CSV export via `sautictl report moh-sp2` | Accepted | 2026-12-20 |
| [ADR-0047](ADR-0047-capability-forwarding-newborn-band-and-responder-qualifications.md) | Flagged capability-aware facility forwarding (`capability_aware_forwarding: false`), `newborn` placeholder age band (`tool1-placeholder-0.2`), and responder qualifications with Go–SQL certification expiry parity (`0044`) | Accepted | 2026-12-20 |
| [ADR-0048](ADR-0048-unit-cost-hta-and-rbf-verification-engine.md) | Observed-only unit-cost/HTA evaluator (zero caller fees), server-side blended funding-source attribution and strict audit-verified RBF referral claim packs (`internal/financing`, `config/cost_rates.yaml`, `sautictl report financing`) | Accepted | 2026-12-20 |
| [ADR-0049](ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md) | Console API (Connect RPC v2), OIDC/DPoP BFF, RBAC matrix, audited caller phone reveal, and M5 follow-up/DSR/breach workflows (`0045`, `internal/consent`, `internal/dsr`, `internal/followup`, `cmd/console-api`) | Accepted; superseded in part by ADR-0077 | 2026-12-20 |
| [ADR-0050](ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md) | Coordinator console web app in TypeScript 7.1.2, React 19.3.1, Vite 8.4.4, Tailwind CSS 4.3.5, Connect-ES v2.4.2, and MapLibre GL 6.23.0 + PMTiles 4.5.0 with SVG fallback (`web/console/`) | Accepted | 2026-12-20 |
| [ADR-0051](ADR-0051-console-m5-enterprise-hardening-and-boardhub.md) | Console M5 enterprise hardening (`0046`), `op_session` role isolation, RFC 9470 step-up auth, OIDC back-channel logout, Uganda DPPA §23 breach directives, `BoardHub` stream coalescing, CI/SBOM web gates, and deploy templates | Accepted | 2026-12-20 |
| [ADR-0052](ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md) | Development GGUF ASR sidecar on loopback, and the production speech-assist stack that stays on approved SALT | Accepted | 2026-12-23 |
| [ADR-0053](ADR-0053-speech-assist-air004-controls-and-gated-capture.md) | AIR-004 speech-assist controls, independent speech budget, and ethics-blocked live capture | Accepted | 2026-12-23 |
| [ADR-0054](ADR-0054-dev-cpu-asr-inference-benchmark.md) | CPU inference benchmark for the DEV/TEST ASR sidecar: warmup, p50/p95, throughput, busy/503 and timeout on synthetic audio; not a clinical WER | Accepted | 2026-12-23 |
| [ADR-0055](ADR-0055-assignment-release-and-coordinator-close.md) | Assignment `released_at` on final field status and close; coordinator `CloseIncident` RPC with RBAC | Accepted | 2026-12-23 |
| [ADR-0056](ADR-0056-record-register-privacy-clocks-and-production-refusals.md) | DPO record-category register, DPPA s.23 `due_immediate`, s.27 reconsideration, and production dial/OIDC refusals | Accepted | 2026-12-23 |
| [ADR-0057](ADR-0057-lab-payments-pseudonymiser-and-retention.md) | Lab payment, pseudonymiser and retention simulators; production refuses without OpenBao and live providers | Accepted | 2026-12-23 |
| [ADR-0058](ADR-0058-field-verification-expectations-and-remaining-software-gates.md) | USSD field verification, pending clinical expectations, lab OIDC/IVR/drill paths, and remaining fail-closed software gates | Accepted | 2026-12-24 |
| [ADR-0059](ADR-0059-payment-rails-payouts-and-planning-assumptions.md) | Three payment rails (direct MoMo, aggregator PIN, mandate/telco); payout-first runtime; collection and VAT/IRA figures stay planning assumptions | Accepted | 2026-12-24 |
| [ADR-0060](ADR-0060-production-oidc-openbao-console-login.md) | Production console OIDC wiring and a fail-closed OpenBao KeyProvider; pending protocol still refuses start | Accepted | 2026-12-24 |
| [ADR-0061](ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md) | One design system for the coordinator console, held to WCAG 2.2 AA by tests | Accepted | 2026-12-26 |
| [ADR-0062](ADR-0062-ems-link-contract-and-sandbox.md) | A draft contract for the link with 912, with a sandbox, a practice desk and no live connection | Accepted | 2026-12-26 |
| [ADR-0063](ADR-0063-three-ways-to-work-with-912.md) | Three ways to work with 912: desk calls, messages from the event log, and the move of community users. Built and switched off | Accepted | 2026-12-27 |
| [ADR-0064](ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md) | Coordinators see what 912 has answered, read live and not stored, and the calls to its desk that nobody confirmed | Accepted; superseded in part by ADR-0065 | 2026-12-27 |
| [ADR-0065](ADR-0065-what-shows-that-912-has-a-request.md) | What shows that 912 has a request, and what the console says without proof | Accepted; superseded in part by ADR-0066 | 2026-12-27 |
| [ADR-0066](ADR-0066-only-a-clear-no-shows-that-912-has-nothing.md) | Only a clear "no" shows that 912 has nothing | Accepted | 2026-12-27 |
| [ADR-0067](ADR-0067-one-code-and-one-number.md) | One USSD code and one toll-free number for callers and responders; triage stays a signed table of rules | Accepted | 2026-12-27 |
| [ADR-0068](ADR-0068-nothing-is-lost-unseen.md) | No emergency, message or fault is lost unseen: a narrower merge, lost calls found again, and an alert for each silent failure | Accepted | 2026-12-27 |
| [ADR-0069](ADR-0069-voice-calls-never-go-silent.md) | A voice call never goes silent, and says what the listener needs | Accepted | 2026-12-27 |
| [ADR-0070](ADR-0070-tools-and-tests-reach-nobody-by-mistake.md) | A slip reaches nobody, and a text says only what is true: one file for the code and the number, test systems that text nobody, commands that ask first | Accepted | 2026-12-27 |
| [ADR-0071](ADR-0071-no-record-goes-missing-unseen.md) | No record goes missing unseen: the logs refuse to be changed, and a command compares them with the ledger | Accepted | 2026-12-27 |
| [ADR-0072](ADR-0072-who-did-what-is-in-the-ledger.md) | Who did what is in the ledger, also when it is no incident event | Accepted | 2026-12-28 |
| [ADR-0073](ADR-0073-people-and-telephones-before-messages.md) | People and telephones, for the time before messages with 912 are agreed: a coordinator speaks to red and silent callers, rings if the 912 desk does not confirm in time, and enters cases that 912 phones in. Built and switched off | Accepted | 2026-12-28 |
| [ADR-0074](ADR-0074-no-unreviewed-merge-without-a-request.md) | A change merges unreviewed only after somebody asked CodeRabbit for its review | Accepted | 2026-12-29 |
| [ADR-0075](ADR-0075-a-repeated-callback-means-the-same-thing.md) | A repeated callback of the responder menu means the same thing: one key press is one record, and gets one answer | Accepted | 2026-12-30 |
| [ADR-0076](ADR-0076-a-decision-counts-for-what-was-on-the-screen.md) | A decision on the console counts for what was on the screen: a later decision is never undone unseen, nothing is sent late, and a session has its own limits | Accepted | 2026-12-30 |
| [ADR-0077](ADR-0077-console-browser-security-asvs-5.md) | The coordinator console meets ASVS 5.0.0 cookie and browser-header rules | Accepted | 2026-12-31 |
| [ADR-0078](ADR-0078-production-start-gated-flags.md) | Production start refuses a gated flag that is on, and eval tools name their environment | Accepted | 2026-12-31 |
| [ADR-0079](ADR-0079-dashboards-show-start-gates.md) | Dashboards and analytics show the laboratory start gates | Accepted | 2026-12-31 |
| [ADR-0080](ADR-0080-production-analytics-carry-start-gates.md) | Production analytics carry the laboratory start gates | Accepted | 2026-12-31 |
| [ADR-0081](ADR-0081-production-store-tls-and-runtime-bounds.md) | Production stores verify TLS, and runtime listeners stay bounded | Accepted | 2026-12-31 |

ADR-0030 to ADR-0033 and ADR-0036 to ADR-0038 were reserved by the M3 and UX-hardening plans (`docs/superpowers/plans/`) and never written. What ADR-0036 was to decide is in ADR-0071 and ADR-0072. Do not use these numbers again.

ADR-0058 landed with [PR 31](https://github.com/mpairwe7/SautiCare/pull/31) (merge `58bd77241d93372f80f9b30a95c808f55ab8669b`). ADR-0059 landed with [PR 32](https://github.com/mpairwe7/SautiCare/pull/32) (merge `7405f3f86d3b0d0d3cf46362ad1f5264bf13cc89`). Accepted records are not edited after merge. A few earlier ones were corrected or marked in place, by PR 37, PR 40, PR 42, PR 49 and PR 56, and the git history has their first text. For PR 31 and PR 32, confirming tests, `main` CI and remaining production gates are in [`docs/reference/post-merge-pr31-pr32.md`](../reference/post-merge-pr31-pr32.md). For ADR-0060 and later, [design changes](../reference/design-changes.md) has the pull request, the merge time and the migration of each record.
