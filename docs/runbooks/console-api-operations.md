# Runbook: Coordinator Console API (`console-api`) operations

| Field | Value |
|---|---|
| Owner | Platform operations / On-call engineer |
| Severity | SEV-2 (dispatch continues on USSD and voice if console is down) |
| Alert / trigger | `SautiConsoleAPIDown`, `SautiConsoleAPIErrorBudgetFastBurn`, `SautiConsoleAPILatencyHigh`, `SautiConsolePhoneRevealBurst`, or `/readyz` failure |
| Last reviewed: | 2026-12-23 |
| Last drilled | not yet drilled |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary
Operational procedure for diagnosing and restoring `cmd/console-api`, `op_session` / OIDC BFF session issues, `BoardHub` live `WatchBoard` streams, audited phone reveal spikes, and DHIS2 CSV reporting.

## Triggers and detection
- `SautiConsoleAPIDown`: no healthy `console-api` metrics scrape target is up for 2 minutes (`up{job="console-api"} < 1` or absent). For database readiness failures, probe `GET http://<admin-addr>/readyz` (returns `503` on `op_db` or `op_session_db`).
- `SautiConsoleAPIErrorBudgetFastBurn`: Connect RPC server error rate exceeded 5% over 5 minutes (`sauti_console_rpc_errors_total` / `sauti_console_rpc_requests_total`).
- `SautiConsoleAPILatencyHigh`: console-api HTTP p95 (`sauti_http_request_duration_seconds`) exceeded 2 seconds over 5 minutes. `WatchBoard` streams and static assets are excluded from that histogram.
- `SautiConsolePhoneRevealBurst`: audited caller phone reveal attempts (`sauti_console_phone_reveals_total`) exceeded 20 in 15 minutes; requires immediate DPO review of `op.reveal_log`.
- Reliability tab (`GET /api/v1/ops/snapshot`): observed console counters only. `readonly_observer` sees dispatch freshness, not study reports or security counters. No caller number appears in metrics or this snapshot.
- Coordinators report stalled `WatchBoard` streams or inability to sign in via `/auth/login` or RFC 9470 step-up re-authentication prompts.
- Reporting tab displays `Reporting store is unavailable` (`SAUTI_OP_READONLY_DSN` unset or unreachable).

## Impact
Coordinators lose browser visibility, audited phone reveal, and M5 task/report UI while the console is unavailable. Core USSD/IVR intake and automated dispatch are unaffected (Rule 14).

## Diagnosis
1. Check `curl -sf http://127.0.0.1:9104/livez`, `/readyz`, and `/metrics` (verify `sauti_console_active_streams`, `sauti_console_rpc_errors_total`, `sauti_console_auth_failures_total`, `sauti_console_phone_reveals_total`, `sauti_http_request_duration_seconds`, `sauti_http_errors_total`).
2. Verify both `op_console` (`SAUTI_OP_DSN`) and `op_session` (`SAUTI_OP_SESSION_DSN`) PostgreSQL connectivity (plus optional `op_readonly`).
3. Inspect structured JSON logs (redacted by `internal/platform/logging`) for OIDC discovery errors, expired JWKS, `SAUTI_TRUSTED_PROXY_CIDRS` mismatches, back-channel logout revocations, or rate-limit rejections. Logs carry `trace_id`, `span_id` and `request_id` from W3C Trace Context; they must not carry a caller number or a callback path token.
4. Confirm `SAUTI_CONSOLE_DEV_AUTH` is unset or `false` outside `dev`/`test`, and confirm the reverse proxy disables buffering (`proxy_buffering off; gzip off;`) on `/sauti.v1.ConsoleService/WatchBoard` per `deploy/console-api/nginx-console.conf`.

## Mitigation
1. If PostgreSQL restarted, verify operational migrations through `0046_console_m5_hardening` are applied, verify `op_session` role credentials from OpenBao, and restart `console-api`.
2. If `SautiConsolePhoneRevealBurst` fires, inspect `op.reveal_log` and `op.console_audit_events` with the DPO, revoke compromised sessions via IdP Back-Channel Logout (`POST /auth/backchannel-logout`) or `op.revoke_console_sessions_by_subject`, and log an R12 breach (PDPO Form 7) if unauthorized disclosure occurred.
3. If OIDC discovery fails transiently, verify IdP reachability and `SAUTI_OIDC_ISSUER` HTTPS certificate validity.
4. Never grant `op_console` direct `SELECT` on `op.sessions` or session-table write access, and never edit `op.reveal_log`, `op.console_audit_events`, `op.incident_events`, or audit rows by hand.

## Escalation
Escalate persistent `op.reveal_log` failures, `SautiConsolePhoneRevealBurst`, suspected unauthorized reveal attempts, or breached R12/R13 timers immediately to the Data Protection Officer and Principal Investigator (voice for urgent safety/clinical escalations — ISP §5.6).

## Verification
1. `/livez` returns `200` with `{"status":"ok","checks":{"self":"ok"}}`, and `/readyz` returns `200` with `op_db: "ok"` and `op_session_db: "ok"` (plus `op_ro_db: "ok"` when `SAUTI_OP_READONLY_DSN` is set).
2. Sign in via `/auth/login` (or `/auth/dev-login` in dev/test only) and confirm `WatchBoard` transitions to `Live stream` and `sauti_console_active_streams >= 1`.
3. Confirm `GET /api/v1/reports/moh-sp2.csv?fy=FY2026/27` returns `200 text/csv` when `SAUTI_OP_READONLY_DSN` is configured.

## References
- [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)
- [ADR-0050](../adr/ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md)
- [ADR-0051](../adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md)
- [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)
- [Production console OIDC login](console-production-oidc.md)
- [OpenBao keys for console-api](openbao-console-keys.md)
- [API reference](../reference/api.md)
