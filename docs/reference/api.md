# Console API reference

**Type:** Reference (Diátaxis) · **Contracts:** [`api/proto/sauti/v1/console.proto`](../../api/proto/sauti/v1/console.proto) · **Decisions:** [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md), [ADR-0051](../adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md)

`cmd/console-api` serves the Connect RPC v2 `sauti.v1.ConsoleService` protocol (JSON and Protobuf over HTTP/1.1 and `h2c`), BFF session endpoints, and DHIS2 CSV exports.

## Authentication & BFF endpoints

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/auth/login` | Persists PKCE S256 verifier and nonce in `op.console_pending_auth` (via `op_session`) and redirects to the OIDC provider. A link on another site (`Sec-Fetch-Site: cross-site`) gets a `303` to `/` and begins no sign-in, because the browser leaves out the session cookie that names the session to replace. One network (an IPv4 address, or an IPv6 `/64`) may have 32 unfinished sign-ins that it began on one instance, and gets `429` above that. All networks together may have 1,024, and get `503` above that. An unfinished sign-in counts for 5 minutes |
| `GET` | `/auth/callback` | Consumes single-use `state` + transaction-binding cookie, exchanges code, verifies ID token (`azp`, `nonce`, single unambiguous role, optional MFA/ACR), stores SHA-256 session hash with `auth_time`/`sid`/`idle_expires_at` via `op_session`, sets a `Secure; HttpOnly; SameSite=Strict` cookie named `__Secure-sauti_session` in the laboratory and `__Host-sauti_session` in production. The session ends 12 hours after sign-in, or after the idle period. The lifetime of the ID token does not shorten it. The session that the browser had before the sign-in or step-up ends first. If it cannot be ended, the answer is `500` and there is no new session |
| `POST` | `/auth/dev-login` | Enabled **only** when `SAUTI_ENV` is `dev` or `test` and `SAUTI_CONSOLE_DEV_AUTH=true`; refused in production. It ends the browser's earlier session too |
| `POST` | `/auth/logout` | Deletes server-side session row via `op_session`, clears the cookie, sends `Clear-Site-Data: "cookies"`, and returns optional RP-Initiated Logout `end_session_url` |
| `POST` | `/auth/backchannel-logout` | Verifies OIDC Back-Channel Logout 1.0 `logout_token` JWT and revokes matching sessions by `sid` or `sub`. The sign-out is kept for an hour, so a sign-in with that `sid` that is still on its way back gets `401`. Without a `sid`, every sign-in of that `sub` gets `401` if its start, on the clock of console-api, is earlier than the sign-out, on the clock of the database, plus five seconds. A session or sign-in whose ID token had no `sid` is treated in this way by every sign-out that has its `sub` |
| `GET` | `/auth/session` | Returns current principal (`auth_time`, `idle_expires_at`, `idle_timeout_seconds`; `401` if unauthenticated; `503` if the session store cannot answer) |
| `POST` | `/api/v1/csp-report` | Unauthenticated CSP / Trusted Types violation telemetry collector (redacted, bounded body) |
| `GET` | `/api/v1/reports/moh-sp2.csv` | Authenticated 6-column DHIS2 CSV export (`fy`, `quarter`, `min_cell_size >= 5`); `readonly_observer` is refused. `400` says what is wrong with the request. `500` and `503` give no cause: it is in the log |
| `GET` | `/api/v1/ops/snapshot` | Authenticated observed-only console counters for the Reliability tab, plus `environment`, `laboratory`, `production_ready`, `protocol_status`, `gated_flags_on` and `speech_assist`. `readonly_observer` receives those fields and process counters without `security` ([ADR-0079](../adr/ADR-0079-dashboards-show-start-gates.md)) |

## Security invariants

- Dedicated PostgreSQL role separation (`0046`): `op_session` owns all `op.console_sessions` and `op.console_pending_auth` writes/lookups/revocations; `op_console` has no direct `SELECT` on `op.sessions` and no session-issuance privilege.
- Zero caller phone numbers are returned by any board, list, detail, or stream RPC.
- `RevealCallerPhone` and `SuspendDispatch` enforce RFC 9470 step-up freshness (`SAUTI_STEP_UP_MAX_AGE`, returning `FailedPrecondition` + `WWW-Authenticate` when `auth_time` is stale). `RevealCallerPhone` requires an explicit `RevealReason` enum (`CALLBACK`, `SAFETY_ESCALATION`, `DSR_VERIFICATION`, `LEGAL_ORDER`), takes a `CallerNumber` that says which number to show (the one that the caller rang from, unless it says `CALLBACK`), writes both to `op.reveal_log` and `op.outbox` before decryption, zeroes decrypted bytes via `defer clear(plain)`, sets `Cache-Control: no-store`, rate-limits to 10/min per staff member, and returns `ttl_seconds: 60`.
- `SuspendDispatch` and `ResumeDispatch` need `seen_changed_at`: the `changed_at` of the decision that the person was shown. Once another decision stands, they change nothing and answer `Aborted`, with the decision that stands ([ADR-0070](../adr/ADR-0070-tools-and-tests-reach-nobody-by-mistake.md)). Suspending what is suspended, or resuming what is active, is answered in the same way. The reason must be a code: `^[a-z][a-z0-9_.-]{0,63}$`.
- An error that a person did not cause reaches the browser as `internal console error`. The log has its cause, the procedure and the request ID on the line `console call failed`. A call that the browser gave up ends with `Canceled`, and is no error in `sauti_console_rpc_errors_total`.
- `SplitIncident` accepts an optimistic `expected_merge_seq` guard (`op.split_incident_checked`, returning `Aborted` on sequence drift) and responder gate/qualification/availability mutations route through audited console SQL wrappers.
- `UpdateBreachStage` records Uganda DPPA 2019 §23 `pdpo_form7_ref` and `subject_notice_directive` (`pending_pdpo`, `directed_notify`, `directed_no_notify`), allowing direct closure from `notified_authority` when the PDPO directs no subject notification.
- `BoardSnapshot.sequence` puts boards in order. The database gives it when it reads the board, and a later read has a larger one, also when nothing was written. The numbers have gaps, and they need 64 bits. Compare them and not `generated_at`, because a clock can be set back. Replace the whole board and not only the records that changed, because some fields change with the time alone, such as `ems.desk_calls_stopped` and the overdue requests. Two messages with the same number carry the same board. If the number and the time disagree, or if the number is lower because the database was restored or crashed, ask `GetBoardSnapshot`. Its answer is newer than every board that came before the request.
- `WatchBoard` coalesces concurrent subscribers in `boardHub` (shared `REPEATABLE READ` snapshot including `DispatchSurge` and truncation counts, role-filtered `TaskCounts`, immediate wake on console mutations, `X-Accel-Buffering: no`, and passive `touch=false` session expiry checks). A process has 64 streams at most, and one session 8: above that the answer is `ResourceExhausted`, and the console polls the board instead. When the server stops, or when the session is no longer stored, the stream ends without an error and the console connects again. It then gets `Unauthenticated` if it has no valid session.
- A call with the header `Sauti-Unattended: 1` is answered but does not extend an idle session. The console sends it on reloads that nobody asked for.
- `ListTasks` enforces the same per-section RBAC as the standalone `ListFollowUps`, `ListDSRs`, and `ListBreaches` RPCs (e.g., `readonly_observer` receives escalations, location callbacks, and expiring responders only; `pi` does not receive breaches).
- `GetEMSLink` gives what 912 has answered, read live from `ems-link` and never stored ([ADR-0064](../adr/ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md)). A link that cannot be read is no error: `reachable` is false, and `read_at` tells the age of the answers below. Each `IncidentSummary` has `ems`: the recorded calls to the 912 desk and the responder's request.
- `GetCaseForm` gives the questions of Tool 1 for a case that 912 phones in, and `EnterCase` takes the answers ([ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md)). Both are for coordinators and the medical director. While `ems_phoned_cases` is off, `enabled` is false and `EnterCase` is refused with `FailedPrecondition`. `request_id` names the case: the same request again gives the same case, and one with anything else on the form is refused. An answer that is missing or not on the form is refused with `InvalidArgument` before anything is stored. The number is sealed, is never returned, and is not logged.
- `POST /auth/logout` returns `503` and retains the cookie when database revocation fails so the client can retry.
- `SAUTI_DPOP_ENABLED=true` is restricted to proof-capable non-browser clients; `cmd/console-api` refuses combining it with `SAUTI_CONSOLE_WEB_DIR` until browser WebCrypto key enrolment ships.
- `GetFinancingSummary` returns observed unit costs immediately, while RBF verified referral claim counts remain unavailable until M3 arrival-grade and audit-reference corroboration are wired (reported in `disclaimer` and surfaced in the console UI rather than as a verified zero).
- Unknown RPC procedures fail closed (`PermissionDenied`).
- Mutating HTTP requests enforce CSRF `Origin` / `Sec-Fetch-Site` validation (requiring HTTPS origin when `SecureCookies` is enabled) and rightmost-untrusted proxy IP extraction using `SAUTI_TRUSTED_PROXY_CIDRS`.
- Strict CSP (`default-src 'self'`, `object-src 'none'`, `base-uri 'none'`), W3C Trusted Types `Content-Security-Policy-Report-Only`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, production HSTS of two years, and `Cache-Control: no-store` on `/sauti.v1.*`, `/auth/*`, `/api/*` and the console HTML ([ADR-0077](../adr/ADR-0077-console-browser-security-asvs-5.md)).

## Procedures and who may call them

This is every procedure of `sauti.v1.ConsoleService`. The server refuses a role that has "no" (`roleMatrix` in `internal/platform/consoleapi/security.go`), and a test compares that list with this table.

| Procedure | What it does | coordinator | dpo | pi | medical_director | readonly_observer |
|---|---|:---:|:---:|:---:|:---:|:---:|
| `GetBoardSnapshot` | the board, once | yes | yes | yes | yes | yes |
| `WatchBoard` | the board as a stream | yes | yes | yes | yes | yes |
| `GetIncident` | one case, with its events, alerts, assignments and forwards | yes | yes | yes | yes | yes |
| `FindIncident` | the ID of the case, open or closed, that has a reference. A mistyped reference fails its check digit and is `InvalidArgument` | yes | yes | yes | yes | yes |
| `GetEMSLink` | what 912 has answered | yes | yes | yes | yes | yes |
| `ListTasks` | the work lists that this role may see | yes | yes | yes | yes | yes |
| `ListControlLog` | when dispatch was suspended and resumed, by whom, and when the stopping rule was breached | yes | yes | yes | yes | yes |
| `ListRevealLog` | who opened a caller's number, and why. It never shows the number | yes | yes | yes | yes | no |
| `GetGazetteer` | the wards, places, facilities and hubs of the newest version | yes | yes | yes | yes | yes |
| `SuspendDispatch` | stop all dispatch. Needs a recent sign-in | yes | no | no | yes | no |
| `ResumeDispatch` | start it again | yes | no | no | yes | no |
| `SplitIncident` | take a wrongly merged call out of a case | yes | no | no | yes | no |
| `AcknowledgeEscalation` | tell Sauti that a coordinator has the case. The rings stop until something new is escalated | yes | no | no | yes | no |
| `AcknowledgeForward` | record that a health centre took the case by telephone, so Sauti rings no other centre | yes | no | no | yes | no |
| `CloseIncident` | close a case, with a code as the reason | yes | no | no | yes | no |
| `RevealCallerPhone` | open the number that the caller rang from, or the other one that they gave to be called back on, with a reason. Needs a recent sign-in | yes | yes | no | no | no |
| `GetCaseForm` | the questions for a case that 912 phones in. Off by default | yes | no | no | yes | no |
| `EnterCase` | enter such a case. Off by default | yes | no | no | yes | no |
| `ListResponders` | the registry, without names and numbers | yes | yes | yes | yes | yes |
| `GetResponderHistory` | a responder's recent alerts and answers | yes | yes | yes | yes | yes |
| `SetResponderGates` | certificate, insurance, kit and status | yes | no | no | yes | no |
| `SetResponderQualifications` | skills, scope and the expiry of the certificate | yes | no | no | yes | no |
| `SetResponderAvailability` | on or off duty | yes | no | no | yes | no |
| `ListFollowUps` | cases to follow up | yes | yes | yes | yes | no |
| `SetFollowUpConsent` | record consent | yes | no | yes | yes | no |
| `RecordFollowUpAttempt` | record a call to follow up | yes | no | yes | yes | no |
| `ListDSRs` | people's requests about their data | yes | yes | yes | yes | no |
| `CreateDSR` | open such a request | yes | yes | no | no | no |
| `AdvanceDSR` | move it on | yes | yes | no | no | no |
| `ListBreaches` | the breach register | yes | yes | no | yes | no |
| `RecordBreach` | record a breach | yes | yes | no | yes | no |
| `UpdateBreachStage` | move it on | yes | yes | no | yes | no |
| `GetMoHReport` | the report for the Ministry of Health. The disclaimer names the laboratory start gates | yes | yes | yes | yes | no |
| `GetFinancingSummary` | unit costs. The disclaimer names the laboratory start gates | yes | yes | yes | yes | no |

Two addresses are no procedures of that service:

| Address | coordinator | dpo | pi | medical_director | readonly_observer |
|---|:---:|:---:|:---:|:---:|:---:|
| `GET /api/v1/reports/moh-sp2.csv` | yes | yes | yes | yes | no |
| `GET /api/v1/ops/snapshot` | yes | yes | yes | yes | yes, without security counters |
