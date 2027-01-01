# Production readiness, December 2026

**Type:** Explanation (Diátaxis) · **Baseline:** `main` on 31 December 2026 · **Does not claim:** that Sauti is production-ready

Sauti Dispatch is a laboratory emergency-dispatch system for Mukono. This page records what a December 2026 reading of current standards finds, which gaps software can close, and which gaps only a person, a host in Uganda, or an approved protocol can close. It quotes no confidential governing document.

Standards below were checked on 31 December 2026. Where a page could not be opened, the entry says so.

## Verdict

The system is **not production-ready**. Processes still refuse `SAUTI_ENV=production` while protocol content is pending. That refusal is the correct behaviour.

What already holds, and should not be weakened to look finished:

- Deterministic signed triage. No model classifies a caller.
- Fail-closed production start.
- Caller numbers stay hidden except after an audited reveal.
- Data-residency egress allowlist.
- WCAG 2.2 AA as the console baseline. WCAG 3.0 is still a Working Draft (W3C, 10 September 2026).

## Standards checked

| Standard | Edition seen | What it asks of Sauti |
|---|---|---|
| [OWASP ASVS](https://asvs.owasp.org/) | 5.0.0, published 30 May 2025; still the stable release | Cookie prefixes, CSP `object-src 'none'` and `base-uri 'none'`, HSTS of at least one year |
| [OWASP HTTP Headers Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/HTTP_Headers_Cheat_Sheet.html) | current page, 2026 | HSTS, CSP, Permissions-Policy, CORP, COOP |
| [NIST SP 800-63B-4](https://pages.nist.gov/800-63-4/sp800-63b.html) | July 2025; CSRC lists an Implementation Resource Hub from 6 October 2026 | AAL2: overall timeout of 24 hours, inactivity of 1 hour. The console uses 12 hours and 30 minutes. The DPO still decides [D-6](../reference/open-decisions.md#d-6-how-long-an-unattended-board-stays-in-view) |
| [WCAG 2.2](https://www.w3.org/TR/WCAG22/) | W3C Recommendation, 12 December 2024 | Console target. A conformance claim still needs tests with people ([P-11](../reference/open-decisions.md#p-11-tests-with-people-and-real-devices)) |
| [WHO prehospital operational guidance](https://www.who.int/publications/i/item/9789240114067) | 15 September 2025 | Toll-free access, 24-hour dispatch, location verification, documentation, backup when systems fail, certified dispatchers |
| [IEC 62304](https://webstore.iec.ch/en/publication/22794) | Edition 1.1 (2006+AMD1:2015). Edition 2 is not published | If the PI adopts it, use edition 1.1. Edition 2 remains a committee draft as of December 2026 |
| [Uganda DPPA, 2019](https://bills.parliament.ug/attachments/Data%20Protection%20and%20Privacy%20Act%202019.pdf) | Cap. 97; draft 2026 instruments validated in April 2026, not gazetted as of November 2026 | PDPO registration, a DPO, breach clocks, automated-decision notice |
| [OpenSSF OSPS Baseline](https://baseline.openssf.org/) | v2026.08.28 | Status checks, secret scanning, dependency inventory |
| [SLSA](https://slsa.dev/spec/v1.2/) | v1.2 | Signed release provenance remains P0 |
| [CycloneDX / ECMA-424](https://ecma-international.org/publications-and-standards/standards/ecma-424/) | 1.7, 2nd edition, December 2025 | The repository still emits 1.6 until the release workflow ([ADR-0015](../adr/ADR-0015-dependency-and-supply-chain-policy.md)) |
| [PostgreSQL 18.7](https://www.postgresql.org/about/news/postgresql-187-1712-1616-1520-1425-and-19-rc-2-released-3442/) and [PostgreSQL 19.0](https://www.postgresql.org/about/news/postgresql-19-released-3449/) | 12 November 2026 and 19 November 2026 | CI already runs 18.7. Local embedded tests still start 18.6, because `embedded-postgres/v2` v2.0.1 accepts no newer server. PostgreSQL 19.0 is generally available; [ADR-0011](../adr/ADR-0011-sqlc-and-postgresql-18.md) still pins the stores to 18 until a recorded upgrade |

Uganda commissioned a regional ambulance call and dispatch centre in Arua on 19 November 2026, linked to the national 912 plan. Sauti's draft link with 912 stays off until 912 agrees.

## Gaps that software closed on this date

[ADR-0077](../adr/ADR-0077-console-browser-security-asvs-5.md) records the console browser controls: cookie prefixes, the ASVS 3.4.3 CSP directives, two-year HSTS in production, `Clear-Site-Data` on sign-out, and `no-store` for the console HTML. Tests named in that record prove them.

[ADR-0078](../adr/ADR-0078-production-start-gated-flags.md) records the production start gates that software can close: every gated flag stays off, eval tools require `SAUTI_ENV` of `dev` or `test`, the voice controller and the dispatch worker refuse on the production path before they open keys or the store, and CI starts each production-facing binary and requires a refuse. The public demo may still start with `SAUTI_ENV` unset.

[ADR-0079](../adr/ADR-0079-dashboards-show-start-gates.md) records that the Reliability tab and the MoH and financing dashboards show those start gates. [ADR-0080](../adr/ADR-0080-production-analytics-carry-start-gates.md) records that the MoH and financing report payloads, and `sautictl report` JSON, carry the same gates. [ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md) records that intake-gw, ivr-controller, dispatch-worker, outbox-relay, console-api and `sautictl` refuse a production store DSN that is not `sslmode=verify-full` on every address it may try, that store pools, one-shot store connections and `sautictl dev-bootstrap` wait at most 5 seconds on each address, that admin listeners bound every phase of a connection, that console-api exports its operational pool gauges, that the board reads `capability_aware_forwarding` from this console process's gated flag that stays off, that CI requires the expected production-refusal text, that the console proxy template speaks TLS 1.3 only, and that unit and integration CI fail when the race detector cannot run. PostgreSQL 18 documents `verify-full` as the mode that checks the certificate and the host name (checked 2026-12-31). The readings do not make the system production-ready. Certificates, Uganda hosting and OpenBao stay P0.

## Gaps that still block go-live

Most of these wait on a person, a host, or a recorded decision. The last three are engineering work that still needs an owner or a library release.

| Gap | Why it is open | Who decides |
|---|---|---|
| Tool 1 wording, Tool 2 codes, Tool 4 scripts, Luganda labels, IVR recordings | Clinical content is never invented | PI, Medical Director, translators |
| Mukono gazetteer of real places | The committed gazetteer is invented test wards | PI, operator |
| OpenBao, HSM, TLS, mTLS, Uganda hosting, backups, restore drills | P0 infrastructure | operator |
| Live HTTPS identity provider with MFA | Laboratory Keycloak is not the production IdP | operator |
| PDPO registration and DPO record-category sign-off | Hard constraint 12; MoH circular of April 2026 for health facilities | DPO |
| Independent penetration test | M7 | owner |
| Usability with low-literacy callers and coordinators | IEC 62366-1; WHO dispatcher competence | PI |
| Hand dispatch when the operational store is down | [P-12](../reference/open-decisions.md#p-12-dispatch-by-hand-when-the-operational-store-is-down) | PI, Medical Director, operator, DPO |
| Abandoned yellow calls before the ward | G-1; [P-1](evaluation-audit-2026-11.md) | PI |
| CycloneDX 1.7 and signed releases | Owner decision; release workflow | owner |
| Local tests on PostgreSQL 18.7 | Waiting on a newer embedded-postgres release | engineering, when the library allows it |
| PostgreSQL 19 upgrade | 19.0 is GA and 18 remains supported until November 2030; the stores and sqlc pin are still 18 | engineering, with a new decision record |

## What this page is not

It is not a penetration test, not a clinical safety case, and not permission to start production. The [security model](security-model.md), the [ASVS checklist](../reference/asvs-5.0-checklist.md) and the [remaining production gates](../reference/post-merge-pr31-pr32.md#remaining-production-gates) stay the operational record.
