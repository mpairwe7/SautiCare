# Security and privacy model

**Type:** Explanation (Diátaxis) · **Threat model:** `threat-model/threats.yaml` · **Verification standard:** OWASP ASVS 5.0 (Level 2; Level 3 for authentication and the linkage vault)

Sauti processes health data about people in emergencies, including children, so its posture follows the sensitivity of the data rather than the size of the company (Engineering Guide §15). The controls below map to the Information Security Policy (ISP v3.0) by section number. The policy text is confidential and is not reproduced here.

| Concern | Control | ASVS 5.0 chapter | Policy |
|---|---|---|---|
| Data stays in Uganda | egress allowlist, and no plain HTTP except to the same machine; no foreign services; (P0) nftables default-deny | V13, V14 | ISP §4, §5.4, §9 |
| Separation of identifiable and research data | five databases, per-store roles, CONNECT revoked from PUBLIC; archcheck R4 | V8, V15 | ISP §5.1–5.2 |
| Sessions of the console | kept by a database role of their own, `op_session`, which cannot read or change a case | V7, V8 | ISP §5.1 |
| Linkage vault | reason-gated resolution, every attempt logged | V8, V16 | ISP §5.1, §5.5 |
| Encryption at rest | AES-256-GCM with row-bound AAD; per-period keys; dev keys refuse production | V11, V14 | ISP §5.3; RMRP §4 |
| Tamper evidence | SHA-256 chain, append-only triggers on the ledger and on every log of the operational store, ML-DSA-65 checkpoints, witness; `sautictl verify-coverage` compares the logs with the ledger ([ADR-0071](../adr/ADR-0071-no-record-goes-missing-unseen.md)) | V16 | ISP §5.5 |
| Who did what | each change that staff make on the console has the staff ID, in the event log, `op.dispatch_control_log`, `op.reveal_log` or `op.console_audit_events`. `sautictl` takes a staff ID to suspend, resume or split, and for nothing else. A change of a responder, duty time, gazetteer, bridge call or coordinator's ring is logged by the table itself, with the database role and no person ([ADR-0072](../adr/ADR-0072-who-did-what-is-in-the-ledger.md)) | V16 | ISP §5.5 |
| No PII in telemetry | masking types; structural log redaction; audit stores hashes only; HTTP/USSD/ASR metrics use unlabeled counters and histograms; correlation IDs are trace/request IDs, never a caller number | V16 | ISP §5.6 |
| Least privilege on study reports | `readonly_observer` may read the board and Reliability freshness; MoH/financing reports and console security counters stay with coordinator, DPO, PI and medical director | V8 | ISP §5.1 |
| Authoritative time | database-set timestamps | V16 | ISP §5.2 |
| Input handling at the edge | form parsing limits, constant-time token, service-code allowlist, fuzzing | V1, V2, V4 | — |
| Supply chain | SHA-pinned actions, digest-pinned images, checksum-verified tools, SBOM, govulncheck, OSV, gitleaks | V15 | Build Prompt §17 |
| Change control | amendment gate; the merge gate `tools/mergegate/__init__.py` and the ruleset "main protection" ([ADR-0042](../adr/ADR-0042-fail-closed-merge-gate.md)); CODEOWNERS (not enforced, by the owner's decision O-1 in the evaluation audit) | V15 | Build Prompt rule 3.11 |

**Post-quantum position.** Checkpoints use ML-DSA-65 now, because the audit and analytic records are kept for five years and NIST IR 8547 retires quantum-vulnerable signatures after 2030. TLS with the X25519MLKEM768 hybrid key exchange arrives with the P0 infrastructure.

Requirement-level evidence for the ASVS 5.0 claim is in [`docs/reference/asvs-5.0-checklist.md`](../reference/asvs-5.0-checklist.md). That checklist is governance evidence, not a penetration test. Cookie and browser-header rules of December 2026 are in [ADR-0077](../adr/ADR-0077-console-browser-security-asvs-5.md). [Production readiness, December 2026](production-readiness-2026-12.md) records what still blocks go-live.

**Known gaps (tracked).**
- The draft link with 912 is not live ([ADR-0062](../adr/ADR-0062-ems-link-contract-and-sandbox.md), threat T-042). It has mutual TLS, known public keys, limits for each partner and closed content. Real certificates, hosts in Uganda, alerts on a silent partner, a data-sharing agreement and the DPO's approval are still missing.
- The console shows what 912 has answered from the memory of `ems-link` on the same computer, without proof of which program answers ([ADR-0064](../adr/ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md), threat T-044). `console-api` refuses that address in production.
- With `ems_phoned_cases` on, `console-api` holds the login of `op_intake` beside `op_console` ([ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md), threat T-045). A fault in the console process could then open incidents. The flag is off, production refuses it, and without it the process never reads that login.
- A table's owner or a superuser can still take a trigger off ([ADR-0071](../adr/ADR-0071-no-record-goes-missing-unseen.md)). Only a log on another machine can show that (pgAudit, P0).
- `op_readonly` can read the type, the incident and the person of each entry that waits in or went through the outbox. The Data Protection Officer must accept that before go-live, or the check needs a role of its own.
- Nothing deletes old records yet. The retention agent on live stores is milestone M6 ([stores](../reference/stores.md#retention)).
- Production key management (OpenBao + HSM), mTLS and a deployed IdP arrive in P0. Production console-api now refuses a missing or non-https OIDC issuer before the OpenBao refuse.
- Processes refuse `SAUTI_ENV=production` until protocol content is approved and every gated flag is off ([ADR-0078](../adr/ADR-0078-production-start-gated-flags.md)). Production still refuses because OpenBao arrives in P0. Those checks are not one shared sequence. intake-gw refuses pending protocol or a gated flag that is on, then refuses a production store DSN that is not `sslmode=verify-full` on every address it may try, then refuses because OpenBao is missing. ivr-controller, dispatch-worker and outbox-relay follow that same DSN-then-OpenBao order after their own earlier production checks. console-api refuses pending protocol or a gated flag that is on, then a missing or non-https OIDC issuer, then missing OpenBao, then an unverified production store DSN. `sautictl` store commands refuse an unset or misspelt `SAUTI_ENV` and an unverified production DSN; they do not check protocol readiness or OpenBao ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)).
- Dashboards show those start gates. The snapshot holds no secret and no caller number ([ADR-0079](../adr/ADR-0079-dashboards-show-start-gates.md)).
- The independent penetration test happens before go-live (M7) and is not claimed here.
