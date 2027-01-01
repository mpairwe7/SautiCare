---
status: accepted
date: 2026-12-31
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0011; ADR-0077; ADR-0078; OWASP ASVS 5.0.0 (30 May 2025, checked 2026-12-31); OWASP Top 10:2025; PostgreSQL 18 SSL Support (checked 2026-12-31); NIST SP 800-52 Rev. 2; Go race detector (checked 2026-12-31)
informed: Principal Investigator, Data Protection Officer
---
# ADR-0081: Production stores verify TLS, and runtime listeners stay bounded

## Context and Problem Statement

ADR-0078 made production refuse pending protocol content and a gated flag that is on. After that refuse, a later production host could still open a store with `sslmode=disable`, leave an admin listener with only a header timeout, and hide console-api pool exhaustion from `SautiDatabaseConnectionsHigh`. The CI binary smoke test accepted any non-zero exit, so a missing USSD code or eval argument could look like a production refuse. The board field `capability_aware_forwarding` was a constant, not the gated flag.

## Options

No other option is on record.

## Decision Outcome

- Production refuses a store DSN that does not use `sslmode=verify-full` on every address pgx may try, including a Unix-socket fallback. intake-gw, ivr-controller, dispatch-worker, outbox-relay, console-api and `sautictl` enforce that check. PostgreSQL 18 documents `verify-full` as the mode that checks both the certificate and the host name (checked 2026-12-31). Laboratory DSNs keep `sslmode=disable`.
- Store pools opened through `pg.Connect` or `pg.ConnectWholeStore`, and one-shot connections opened through `pg.Dial`, set a 5 second connect timeout for each address. `sautictl dev-bootstrap` sets the same timeout on its superuser and owner connections. The M0 demo's admin connections keep that run's ten-minute deadline and do not set the per-address timeout. The public demo's readiness connection uses a two-second deadline on each try and does not set that per-address timeout. Its later provisioning connection uses the signal-cancelled context, with no separate deadline, so that connection may wait until shutdown.
- Admin listeners of intake-gw, ivr-controller, dispatch-worker, outbox-relay and console-api bound header, read, write and idle time. The public intake listener also bounds idle keep-alive.
- console-api exports `sauti_db_connections_in_use` and `sauti_db_connections_max` for its operational pool.
- The board reads `capability_aware_forwarding` from this console process's loaded gated flag, which stays off. The label names that console flag.
- `scripts/ci/binary-smoke.sh` supplies the prerequisites of each command and requires the expected production-refusal text.
- The console reverse-proxy template speaks TLS 1.3 only.
- Unit and integration CI fail when the race detector cannot run.

This record does not turn any flag on. It does not approve protocol content. It does not make the system production-ready. Certificates, Uganda hosting and OpenBao stay P0.

## Consequences

A production host that still uses a laboratory DSN fails at start. A slow metrics client cannot hold an admin connection open without bound. A copied report of pool use now includes the console. DHIS2, cookies, CSP and HSTS are unchanged.

## Confirmation

`internal/platform/pg/tls_test.go::TestProductionDSNRequiresVerifiedTLS`; `cmd/sautictl/report_test.go::TestReportRefusesUnverifiedProductionDSN`, `::TestStoreCommandRequiresEnvironment`, `::TestBootstrapRefusesProductionBeforeConnect`; `internal/platform/health/health_test.go::TestAdminServerBoundsConnections`; `internal/platform/consoleapi/stream_test.go::TestTheProcessRefusesWhenEveryBoardSlotIsTaken`, `::TestBoardReadsCapabilityAwareForwarding`; `cmd/asr-eval/main_test.go::TestEvalRefusesUnsetEnvironment`, `::TestEvalRefusesProduction`; `cmd/dispatch-worker/main_test.go::TestProductionOpenBaoRefusesBeforeTheStore`; `cmd/demo/main_test.go::TestRefusesProductionAndRealProviders`; `scripts/ci/binary-smoke.sh`; `scripts/ci/unit.sh`.
