# ADR-0049: Console API (Connect RPC v2), OIDC/DPoP BFF, and M5 privacy/follow-up workflows

- **Status:** Accepted
- **Date:** 2026-12-20
- **Milestone:** M5 (roadmap phase 6)

## Context and Problem Statement

The coordinators' console API (`cmd/console-api/`), M5 pure bounded contexts (`internal/consent/`, `internal/dsr/`, `internal/followup/`), and operational migration (`0045_console_m5.sql`) are required to operate Sauti Dispatch safely without exposing caller phone numbers on board, list, detail, or stream views (Hard Constraint 5) or permitting unlogged overrides (Hard Constraint 7).

## Decision Outcome

1. **Contract-first Connect RPC v2 (`api/proto/sauti/v1/console.proto`):**
   - Expose 28 RPCs (`ConsoleService`) via `connectrpc.com/connect/v2@v2.2.0` and `google.golang.org/protobuf@v1.36.11`, linted by Buf v2 `STANDARD` rules.
   - No board, list, detail, or `WatchBoard` server-stream message contains a caller phone number. Only `RevealCallerPhone` returns `phone_e164` with `ttl_seconds: 60`.
2. **Database-enforced security boundaries (`0045_console_m5.sql`):**
   - `op_console` receives no direct `SELECT` on `op.sessions`.
   - `op.reveal_caller_phone(incident_id, reason, staff_id)` atomically writes an append-only row to `op.reveal_log` and an outbox row (`op.outbox.id = v_rev_id`, matching `audit.ParseOutboxPayload`) before returning the sealed phone ciphertext and `session_id` (for AAD binding).
   - `op.follow_ups`, `op.dsr_requests`, `op.breach_register`, and `op.console_sessions` enforce closed enums, consent-first Tool 4 completion, terminal `withdrawn` consent, the 3-attempt cap, 48-hour late-contact flagging (Scenario 17), statutory 14-day DSR clocks (R13), and forward-only 24h/48h/72h/7d breach timers (R12).
   - `op.alerts` grants `SELECT (ring, wave)` to `op_console` for incident detail views.
   - `op.upsert_console_session` guards against cross-staff overwrites on conflict.
3. **Zero-extra-dependency OIDC/PKCE BFF & optional RFC 9449 DPoP (`internal/platform/oidc/`):**
   - Server-side BFF sessions are stored as SHA-256 hashes in `op.console_sessions` with `HttpOnly; SameSite=Strict` cookies (`__Host-` + `Secure` in production).
   - JWT verification uses Go stdlib crypto (`RS256`, `ES256`, `ES384`, `EdDSA`), rejecting `alg=none`, private JWK fields, bad issuer/audience/nonce, and expired tokens.
   - `DevAuthenticator` and `/auth/dev-login` refuse to start when `SAUTI_ENV=production`.
4. **Defense-in-depth HTTP middleware (`internal/platform/consoleapi/`):**
   - Fail-closed RBAC matrix per Connect procedure (`coordinator`, `dpo`, `pi`, `medical_director`, `readonly_observer`).
   - Strict CSP (`default-src 'self'`, zero external CDNs), `nosniff`, `DENY` framing, `no-referrer`, `no-store` on API/auth responses, CSRF `Origin`/`Sec-Fetch-Site` checks, bounded token-bucket rate limiting (10/min on `RevealCallerPhone`), and `http.MaxBytesReader`.
   - `GET /api/v1/reports/moh-sp2.csv` serves DHIS2 6-column CSV exports from `op_readonly` (`SAUTI_OP_READONLY_DSN`).

### Consequences

- `tool4_status` remains `"pending"` and `capability_aware_forwarding` remains `false` (Rule 11).
- Production startup remains gated on OpenBao (P0), mirroring `cmd/intake-gw`.

## Confirmation

Verified by `internal/consent/consent_test.go`, `internal/dsr/dsr_test.go`, `internal/followup/followup_test.go`, `internal/platform/oidc/oidc_test.go`, `internal/platform/consoleapi/consoleapi_test.go`, `cmd/console-api/main_test.go`, and PostgreSQL 18.7 integration test `internal/platform/pg/opstore/console_integration_test.go::TestConsoleM5SecurityAndWorkflows`.
