# Runbook: Coordinator Console API (`console-api`) operations

| Field | Value |
|---|---|
| Owner | Platform operations / On-call engineer |
| Severity | SEV-2 (dispatch continues on USSD and voice if console is down) |
| Alert / trigger | `SautiConsoleAPIDown`, `SautiConsoleAPIErrorBudgetFastBurn`, `SautiConsoleAPIRequestsFailing`, `SautiConsoleAPILatencyHigh`, `SautiConsolePhoneRevealBurst`, or `/readyz` failure |
| Last reviewed: | 2026-12-30 |
| Last drilled | not yet drilled |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary
Operational procedure for diagnosing and restoring `cmd/console-api`, `op_session` / OIDC BFF session issues, `BoardHub` live `WatchBoard` streams, audited phone reveal spikes, and DHIS2 CSV reporting.

## Triggers and detection
- `SautiConsoleAPIDown`: no healthy `console-api` metrics scrape target is up for 2 minutes (`up{job="console-api"} < 1` or absent). For database readiness failures, probe `GET http://<admin-addr>/readyz` (returns `503` on `op_db` or `op_session_db`).
- `SautiConsoleAPIErrorBudgetFastBurn`: Connect RPC server error rate exceeded 5% over 5 minutes (`sauti_console_rpc_errors_total` / `sauti_console_rpc_requests_total`).
- `SautiConsoleAPIRequestsFailing`: more than 5% of all HTTP requests, and at least 3, were answered with a server error in 5 minutes (`sauti_http_errors_total` / `sauti_http_requests_total` of the job `console-api`). If it fires without `SautiConsoleAPIErrorBudgetFastBurn`, the requests fail outside the RPCs. Find out which ones before you act: the reverse proxy's access log has the path and the status, and the same request made again shows the text. `session store unavailable` is the likely cause, and then the console may refuse everyone: see it below. `reporting store unavailable` on `/api/v1/reports/moh-sp2.csv` is only the report: see the last line of this list. `OIDC is not configured` or `too many pending logins` on `/auth/login` stops sign-ins and leaves open consoles alone.
- `SautiConsoleAPILatencyHigh`: console-api HTTP p95 (`sauti_http_request_duration_seconds`) exceeded 2 seconds over 5 minutes. `WatchBoard` streams and static assets are excluded from that histogram.
- `SautiConsolePhoneRevealBurst`: audited caller phone reveal attempts (`sauti_console_phone_reveals_total`) exceeded 20 in 15 minutes; requires immediate DPO review of `op.reveal_log`.
- Reliability tab (`GET /api/v1/ops/snapshot`): observed console counters and the start gates (`environment`, `laboratory`, `production_ready`, `protocol_status`, `gated_flags_on`, `speech_assist`). `readonly_observer` sees dispatch freshness and those gates, not study reports or security counters. No caller number appears in metrics or this snapshot.
- Coordinators report stalled `WatchBoard` streams or inability to sign in via `/auth/login` or RFC 9470 step-up re-authentication prompts.
- `503 session store unavailable` on `/auth/session` or any console call: `op_session` did not answer. Open consoles keep their session, show stale data and retry. Fix the database connection. The error does not end a session, but sessions still expire as usual, so staff whose session ran out during the fault sign in again. If the fault goes on, open consoles sign out by themselves, and nobody can sign in until it is fixed. That happens two to three minutes after the fixed end of a session, or about seven minutes after one idle period (`SAUTI_SESSION_IDLE_TIMEOUT`, 30 minutes by default) without an answer: five to notice the fault and two to be sure of it. If the server still answers some calls that staff make, each one starts the idle period again. A session check that gets through ends the countdown.
- `912's answers cannot be read` in the log, once for each loss: `ems-link serve` does not answer at `SAUTI_EMS_ANSWERS_URL` (development systems only). The console shows the last answers and since when they are old. Dispatch, and calls to the 912 desk, do not depend on it. Start `ems-link serve` again. The answers from before are lost.
- `a case that 912 phoned in is not complete` in the log, with the request ID, the member of staff and the cause: the store failed while a case was entered (only with `ems_phoned_cases` on). The coordinator was told to press the button again, which completes the same case. Ask them whether the console gave them a reference. If it did not, they must enter the case again: Sauti may have nothing. If the first write failed, nothing is stored. If a later one failed, the abandonment sweeper takes up what is stored under the same rules as a caller's report ([Tool 1 flow](../reference/tool1-flow.md)): one that is neither dangerous nor red and has no ward alerts nobody.
- `/readyz` names `op_intake_db`: the login of `SAUTI_OP_INTAKE_DSN` does not reach the store. Cases from 912 cannot be entered. Everything else works.
- Section 912 says that Sauti has stopped ringing, and no `ems_desk_unanswered` event followed: `ivr-controller` stopped between two calls. Check that process.
- `console call failed` in the log, with the procedure, the request ID and the cause: the console showed `internal console error` or that a store is unavailable. The answer that the browser got has the same ID in its `X-Request-Id` header. `report export failed` is the same for the CSV export.
- `session creation failed` in the log, with `end the session before it` in the cause: a sign-in failed, because the session that the browser had could not be ended. The person sees `session error`. The old session still holds until it runs out. Check the store of `op_session`, then sign in again.
- The console says that the live stream is unavailable, and its operations page says `Fallback poll`: the stream has failed more than three times in a row. Most often the network, the proxy or `console-api` is the cause, so begin with the first checks below. If `console-api` answers, look at the limits: 64 live boards for the process (`sauti_console_active_streams`), and 8 for one sign-in. The browser's network tools then show `resource_exhausted` for `WatchBoard`. Only in that case does it help to close tabs.
- Reporting tab displays `Reporting store is unavailable` (`SAUTI_OP_READONLY_DSN` unset or unreachable).

## Impact
Coordinators lose browser visibility, audited phone reveal, and M5 task/report UI while the console is unavailable. Core USSD/IVR intake and automated dispatch do not depend on `console-api` (Rule 14). They do depend on the operational store. If `/readyz` fails on `op_db`, do not assume that dispatch is working: follow [If the operational store is down](dispatch-worker-down.md#if-the-operational-store-is-down) as well. Its steps do not need the store.

## Diagnosis
1. Check `curl -sSf --max-time 5 http://127.0.0.1:9104/livez`, then `/readyz` with `--max-time 10` (it asks up to three stores in turn, each for at most 2 seconds), and `/metrics` (in the container image, 9104 answers only inside the container: see "Metrics of the container image" below; verify `sauti_console_active_streams`, `sauti_console_rpc_errors_total`, `sauti_console_auth_failures_total`, `sauti_console_phone_reveals_total`, `sauti_http_request_duration_seconds`, `sauti_http_errors_total`).
2. Verify both `op_console` (`SAUTI_OP_DSN`) and `op_session` (`SAUTI_OP_SESSION_DSN`) PostgreSQL connectivity (plus optional `op_readonly`). A production DSN uses `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)). The operational pool gauges are `sauti_db_connections_in_use` and `sauti_db_connections_max`. They cover only the primary operational pool, not the session or reporting pools.
3. Inspect structured JSON logs (redacted by `internal/platform/logging`) for OIDC discovery errors, expired JWKS, `SAUTI_TRUSTED_PROXY_CIDRS` mismatches, back-channel logout revocations, or rate-limit rejections. Logs carry `trace_id`, `span_id` and `request_id` from W3C Trace Context; they must not carry a caller number or a callback path token.
4. Confirm `SAUTI_CONSOLE_DEV_AUTH` is unset or `false` outside `dev`/`test`, and confirm the reverse proxy disables buffering (`proxy_buffering off; gzip off;`) on `/sauti.v1.ConsoleService/WatchBoard` per `deploy/console-api/nginx-console.conf`.

## Mitigation
1. If PostgreSQL restarted, verify that every operational migration is applied (as the store owner, `SELECT max(version) FROM public.schema_migrations;` names the last file in `db/operational/migrations` of the release that runs), verify `op_session` role credentials from OpenBao, and restart `console-api`.
2. If `SautiConsolePhoneRevealBurst` fires, inspect `op.reveal_log` and `op.console_audit_events` with the DPO, revoke compromised sessions via IdP Back-Channel Logout (`POST /auth/backchannel-logout`) or `op.revoke_console_sessions_by_subject`, and log an R12 breach (PDPO Form 7) if unauthorized disclosure occurred.
3. If OIDC discovery fails transiently, verify IdP reachability and `SAUTI_OIDC_ISSUER` HTTPS certificate validity.
4. Never grant `op_console` direct `SELECT` on `op.sessions` or session-table write access, and never edit `op.reveal_log`, `op.console_audit_events`, `op.incident_events`, or audit rows by hand.

### Metrics of the container image
The image (`deploy/console-api/Dockerfile`) publishes port 8081 only. Health and metrics listen on `127.0.0.1:9104` inside the container, so a Prometheus outside it cannot read them. Either run the scraper in the same network namespace (one pod), or set `SAUTI_ADMIN_ADDR=:9104` and publish the port on a private address of the host: `-p <private address>:9104:9104`. Never publish it on a public interface: `/metrics` has no sign-in.

## Escalation
Escalate persistent `op.reveal_log` failures, `SautiConsolePhoneRevealBurst`, suspected unauthorized reveal attempts, or breached R12/R13 timers immediately to the Data Protection Officer and Principal Investigator (voice for urgent safety/clinical escalations — ISP §5.6).

## Verification
1. `/livez` returns `200` with `{"status":"ok","checks":{"self":"ok"}}`, and `/readyz` returns `200` with `op_db: "ok"` and `op_session_db: "ok"` (plus `op_ro_db: "ok"` when `SAUTI_OP_READONLY_DSN` is set, and `op_intake_db: "ok"` with `ems_phoned_cases` on).
2. Sign in via `/auth/login` (or `/auth/dev-login` in dev/test only) and confirm `WatchBoard` transitions to `Live stream` and `sauti_console_active_streams >= 1`.
3. Confirm `GET /api/v1/reports/moh-sp2.csv?fy=FY2026/27` returns `200 text/csv` when `SAUTI_OP_READONLY_DSN` is configured.

## References
- [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)
- [ADR-0050](../adr/ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md)
- [ADR-0051](../adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md)
- [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)
- [Production console OIDC login](console-production-oidc.md)
- [OpenBao keys for console-api](openbao-console-keys.md)
- [ADR-0064](../adr/ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md)
- [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md)
- [API reference](../reference/api.md)
