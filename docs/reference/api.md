# Console API reference

**Type:** Reference (Diátaxis) · **Contracts:** [`api/proto/sauti/v1/console.proto`](../../api/proto/sauti/v1/console.proto) · **Decisions:** [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md), [ADR-0051](../adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md)

`cmd/console-api` serves the Connect RPC v2 `sauti.v1.ConsoleService` protocol (JSON and Protobuf over HTTP/1.1 and `h2c`), BFF session endpoints, and DHIS2 CSV exports.

## Authentication & BFF endpoints

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/auth/login` | Persists PKCE S256 verifier and nonce in `op.console_pending_auth` (via `op_session`) and redirects to the OIDC provider |
| `GET` | `/auth/callback` | Consumes single-use `state` + transaction-binding cookie, exchanges code, verifies ID token (`azp`, `nonce`, single unambiguous role, optional MFA/ACR), stores SHA-256 session hash with `auth_time`/`sid`/`idle_expires_at` via `op_session`, sets `HttpOnly; SameSite=Strict` cookie |
| `POST` | `/auth/dev-login` | Enabled **only** when `SAUTI_ENV` is `dev` or `test` and `SAUTI_CONSOLE_DEV_AUTH=true`; refused in production |
| `POST` | `/auth/logout` | Deletes server-side session row via `op_session`, clears cookie, and returns optional RP-Initiated Logout `end_session_url` |
| `POST` | `/auth/backchannel-logout` | Verifies OIDC Back-Channel Logout 1.0 `logout_token` JWT and revokes matching sessions by `sid` or `sub` |
| `GET` | `/auth/session` | Returns current principal (`auth_time`, `idle_expires_at`; `401` if unauthenticated) |
| `POST` | `/api/v1/csp-report` | Unauthenticated CSP / Trusted Types violation telemetry collector (redacted, bounded body) |
| `GET` | `/api/v1/reports/moh-sp2.csv` | Authenticated 6-column DHIS2 CSV export (`fy`, `quarter`, `min_cell_size >= 5`); `readonly_observer` is refused |
| `GET` | `/api/v1/ops/snapshot` | Authenticated observed-only console counters for the Reliability tab. `readonly_observer` receives process counters without `security` |

## Security invariants

- Dedicated PostgreSQL role separation (`0046`): `op_session` owns all `op.console_sessions` and `op.console_pending_auth` writes/lookups/revocations; `op_console` has no direct `SELECT` on `op.sessions` and no session-issuance privilege.
- Zero caller phone numbers are returned by any board, list, detail, or stream RPC.
- `RevealCallerPhone` and `SuspendDispatch` enforce RFC 9470 step-up freshness (`SAUTI_STEP_UP_MAX_AGE`, returning `FailedPrecondition` + `WWW-Authenticate` when `auth_time` is stale). `RevealCallerPhone` requires an explicit `RevealReason` enum (`CALLBACK`, `SAFETY_ESCALATION`, `DSR_VERIFICATION`, `LEGAL_ORDER`), writes `op.reveal_log` and `op.outbox` before decryption, zeroes decrypted bytes via `defer clear(plain)`, sets `Cache-Control: no-store`, rate-limits to 10/min per staff member, and returns `ttl_seconds: 60`.
- `SplitIncident` accepts an optimistic `expected_merge_seq` guard (`op.split_incident_checked`, returning `Aborted` on sequence drift) and responder gate/qualification/availability mutations route through audited console SQL wrappers.
- `UpdateBreachStage` records Uganda DPPA 2019 §23 `pdpo_form7_ref` and `subject_notice_directive` (`pending_pdpo`, `directed_notify`, `directed_no_notify`), allowing direct closure from `notified_authority` when the PDPO directs no subject notification.
- `WatchBoard` coalesces concurrent subscribers in `boardHub` (shared `REPEATABLE READ` snapshot including `DispatchSurge` and truncation counts, role-filtered `TaskCounts`, immediate wake on console mutations, `X-Accel-Buffering: no`, and passive `touch=false` session expiry checks).
- `ListTasks` enforces the same per-section RBAC as the standalone `ListFollowUps`, `ListDSRs`, and `ListBreaches` RPCs (e.g., `readonly_observer` receives escalations, location callbacks, and expiring responders only; `pi` does not receive breaches).
- `POST /auth/logout` returns `503` and retains the cookie when database revocation fails so the client can retry.
- `SAUTI_DPOP_ENABLED=true` is restricted to proof-capable non-browser clients; `cmd/console-api` refuses combining it with `SAUTI_CONSOLE_WEB_DIR` until browser WebCrypto key enrolment ships.
- `GetFinancingSummary` returns observed unit costs immediately, while RBF verified referral claim counts remain unavailable until M3 arrival-grade and audit-reference corroboration are wired (reported in `disclaimer` and surfaced in the console UI rather than as a verified zero).
- Unknown RPC procedures fail closed (`PermissionDenied`).
- Mutating HTTP requests enforce CSRF `Origin` / `Sec-Fetch-Site` validation (requiring HTTPS origin when `SecureCookies` is enabled) and rightmost-untrusted proxy IP extraction using `SAUTI_TRUSTED_PROXY_CIDRS`.
- Strict CSP (`default-src 'self'`), W3C Trusted Types `Content-Security-Policy-Report-Only`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store` on `/sauti.v1.*`, `/auth/*`, and `/api/*`.

## Role matrix

| Capability | coordinator | dpo | pi | medical_director | readonly_observer |
|---|:---:|:---:|:---:|:---:|:---:|
| Board, stream, incident, tasks, responders, gazetteer, control log | yes | yes | yes | yes | yes |
| Reports, financing, DHIS2 CSV | yes | yes | yes | yes | no |
| Reliability snapshot (`GET /api/v1/ops/snapshot`) | yes | yes | yes | yes | yes, without security counters |
| `ListRevealLog` | yes | yes | yes | yes | no |
| `RevealCallerPhone` | yes | yes | no | no | no |
| Dispatch suspend/resume, split, ack escalation, close incident, responder mutations | yes | no | no | yes | no |
| `ListFollowUps` / `ListDSRs` | yes | yes | yes | yes | no |
| `SetFollowUpConsent` / `RecordFollowUpAttempt` | yes | no | yes | yes | no |
| `CreateDSR` / `AdvanceDSR` | yes | yes | no | no | no |
| `ListBreaches` / `RecordBreach` / `UpdateBreachStage` | yes | yes | no | yes | no |
