# Console API reference

**Type:** Reference (Diátaxis) · **Contracts:** [`api/proto/sauti/v1/console.proto`](../../api/proto/sauti/v1/console.proto) · **Decisions:** [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)

`cmd/console-api` serves the Connect RPC v2 `sauti.v1.ConsoleService` protocol (JSON and Protobuf), BFF session endpoints, and DHIS2 CSV exports over HTTP.

## Authentication & BFF endpoints

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/auth/login` | Redirects to OIDC provider using Authorization Code + PKCE S256 |
| `GET` | `/auth/callback` | Validates single-use `state`, exchanges code, verifies ID token & nonce, stores SHA-256 session hash in `op.console_sessions`, sets `HttpOnly; SameSite=Strict` cookie |
| `POST` | `/auth/dev-login` | Enabled **only** when `SAUTI_ENV` is `dev` or `test` and `SAUTI_CONSOLE_DEV_AUTH=true`; refused in production |
| `POST` | `/auth/logout` | Deletes server-side session row and clears cookie |
| `GET` | `/auth/session` | Returns current principal (`401` if unauthenticated) |
| `GET` | `/api/v1/reports/moh-sp2.csv` | Authenticated 6-column DHIS2 CSV export (`fy`, `quarter`, `min_cell_size >= 5`) |

## Security invariants

- Zero caller phone numbers are returned by any board, list, detail, or stream RPC.
- `RevealCallerPhone` requires an explicit `RevealReason` enum (`CALLBACK`, `SAFETY_ESCALATION`, `DSR_VERIFICATION`, `LEGAL_ORDER`), writes `op.reveal_log` + `op.outbox` before decryption (recording authorization and ciphertext release — not confirmed plaintext display if decryption fails), sets `Cache-Control: no-store`, rate-limits to 10/min per staff member, and returns `ttl_seconds: 60`.
- `ListTasks` enforces the same per-section RBAC as the standalone `ListFollowUps`, `ListDSRs`, and `ListBreaches` RPCs (e.g., `readonly_observer` receives escalations, location callbacks, and expiring responders only; `pi` does not receive breaches).
- `POST /auth/logout` returns `503` and retains the cookie when database revocation fails so the client can retry.
- `SAUTI_DPOP_ENABLED=true` is restricted to proof-capable non-browser clients; `cmd/console-api` refuses combining it with `SAUTI_CONSOLE_WEB_DIR` until browser WebCrypto key enrolment ships.
- `GetFinancingSummary` returns observed unit costs immediately, while RBF verified referral claim counts remain unavailable until M3 arrival-grade and audit-reference corroboration are wired (reported in `disclaimer` and surfaced in the console UI rather than as a verified zero).
- Unknown RPC procedures fail closed (`PermissionDenied`).
- Mutating HTTP requests enforce CSRF `Origin` / `Sec-Fetch-Site` validation.
- Strict CSP (`default-src 'self'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store` on `/sauti.v1.*`, `/auth/*`, and `/api/*`.

## Role matrix

| Capability | coordinator | dpo | pi | medical_director | readonly_observer |
|---|:---:|:---:|:---:|:---:|:---:|
| Board, stream, incident, tasks, responders, gazetteer, control log, reports, financing | yes | yes | yes | yes | yes |
| `ListRevealLog` | yes | yes | yes | yes | no |
| `RevealCallerPhone` | yes | yes | no | no | no |
| Dispatch suspend/resume, split, ack escalation, responder mutations | yes | no | no | yes | no |
| `ListFollowUps` / `ListDSRs` | yes | yes | yes | yes | no |
| `SetFollowUpConsent` / `RecordFollowUpAttempt` | yes | no | yes | yes | no |
| `CreateDSR` / `AdvanceDSR` | yes | yes | no | no | no |
| `ListBreaches` / `RecordBreach` / `UpdateBreachStage` | yes | yes | no | yes | no |
