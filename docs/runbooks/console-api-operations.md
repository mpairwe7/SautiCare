# Runbook: Coordinator Console API (`console-api`) operations

| Field | Value |
|---|---|
| Owner | Platform operations / On-call engineer |
| Severity | SEV-2 (dispatch continues on USSD and voice if console is down) |
| Alert / trigger | `console-api` `/readyz` failure or elevated `401`/`429`/`5xx` rate |
| Last reviewed: | 2026-12-20 |
| Last drilled | not yet drilled |

## Summary
Operational procedure for diagnosing and restoring `cmd/console-api`, OIDC/BFF session issues, live `WatchBoard` streams, and DHIS2 CSV reporting.

## Triggers and detection
- `GET http://<admin-addr>/readyz` returns `503` (`op_db: fail`).
- Coordinators report stalled `WatchBoard` streams or inability to sign in via `/auth/login`.
- Reporting tab displays `Reporting store is unavailable` (`SAUTI_OP_READONLY_DSN` unset or unreachable).

## Impact
Coordinators lose browser visibility, audited phone reveal, and M5 task/report UI while the console is unavailable. Core USSD/IVR intake and automated dispatch are unaffected (Rule 14).

## Diagnosis
1. Check `curl -sf http://127.0.0.1:9104/livez` and `/readyz`.
2. Verify `op_console` (and optional `op_readonly`) PostgreSQL connectivity.
3. Inspect structured JSON logs (redacted by `internal/platform/logging`) for OIDC discovery errors, expired JWKS, or rate-limit rejections.
4. Confirm `SAUTI_CONSOLE_DEV_AUTH` is unset or `false` outside `dev`/`test`.

## Mitigation
1. If PostgreSQL restarted, verify `op_console` migrations through `0045_console_m5` are applied and restart `console-api`.
2. If OIDC discovery fails transiently, verify IdP reachability and `SAUTI_OIDC_ISSUER` HTTPS certificate validity.
3. Never grant `op_console` direct `SELECT` on `op.sessions` and never edit `op.reveal_log`, `op.incident_events`, or audit rows by hand.

## Escalation
Escalate persistent `op_reveal_log` failures, suspected unauthorized reveal attempts, or breached R12/R13 timers immediately to the Data Protection Officer and Principal Investigator (voice for urgent safety/clinical escalations — ISP §5.6).

## Verification
1. `/livez` and `/readyz` return `200` with `{"status":"ok"}`.
2. Sign in via `/auth/login` (or `/auth/dev-login` in dev/test only) and confirm `WatchBoard` transitions to `Live stream`.
3. Confirm `GET /api/v1/reports/moh-sp2.csv?fy=FY2026/27` returns `200 text/csv` when `SAUTI_OP_READONLY_DSN` is configured.

## P0 production hardening items
- Split session issuance (`op.console_sessions` write/lookup/delete) onto a dedicated `op_session` PostgreSQL role so legacy `op_console` dispatch credentials cannot mint console identities.
- Add an explicit `merge_seq` precondition to `SplitIncident` / `op.split_incident` before GA so lost-response retries cannot accidentally undo a subsequent re-merge of the same incident pair.

## References
- [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)
- [ADR-0050](../adr/ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md)
- [API reference](../reference/api.md)
