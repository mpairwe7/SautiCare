# ADR-0051: Console M5 enterprise hardening, `op_session` isolation, and `BoardHub` stream coalescing

- **Status:** Accepted
- **Date:** 2026-12-20
- **Milestone:** M5 (enterprise hardening)

## Context and Problem Statement

An internal FDE, security, privacy, and reliability audit of M5 (`ADR-0049` / `ADR-0050`) identified production gaps across identity isolation, audit completeness, Uganda DPPA 2019 §23 compliance, live-stream scaling, reverse-proxy resilience, and CI supply-chain coverage:

1. `op_console` previously owned both operational reads/writes and `op.console_sessions`, allowing a compromised dispatch credential to mint console sessions, while OIDC pending login state lived in process memory (breaking multi-replica HA).
2. `op.enqueue_console_audit` salted hashes without persisting the salt in the operational store, responder gate/qualification/availability mutations bypassed console audit wrappers, and `SplitIncident` lacked an optimistic `expected_merge_seq` guard against retried splits after re-merge.
3. OIDC verification needed multi-audience `azp`, ambiguous multi-role fail-closed rejection, optional NIST SP 800-63-4 MFA/ACR enforcement, RFC 9470 step-up re-authentication (`auth_time` freshness) for caller phone reveal and dispatch suspension, sliding idle timeout, RP-Initiated Logout, and OIDC Back-Channel Logout 1.0 (`POST /auth/backchannel-logout`).
4. Each concurrent `WatchBoard` subscriber polled PostgreSQL independently inside multiple transactions and touched the session row on every tick, causing connection amplification and defeating idle session expiry.
5. `web/console/` was not yet gated in `.github/workflows/ci.yml`, scanned by `osv-scanner`, or exported in `scripts/ci/sbom.sh`, and several operational UX paths (`locationCallbacks`, responder gate/qualification editing, DPPA §23 PDPO Form 7 & `directed_no_notify` direct breach closure, WCAG 2.2 SC 4.1.3 escalation alerts) were incomplete.

## Decision Outcome

1. **Migration `0046_console_m5_hardening.sql` and dedicated `op_session` role:**
   - Adds `op_session` to `pg.StoreOperational.RuntimeRoles()`, retires legacy pre-0046 sessions, makes `auth_time` nullable (preserving unknown auth age), moves session, HA pending-auth, and atomic back-channel logout replay-plus-revocation RPCs (`upsert_console_session_v2`, `lookup_console_session_v2`, `revoke_console_sessions_by_sid`, `revoke_console_sessions_by_subject`, `put_console_pending_auth`, `consume_console_pending_auth`, `apply_console_backchannel_logout`) exclusively to `op_session`, and revokes legacy session functions and `op.update_breach_stage` from `op_console`.
   - Adds append-only `op.console_audit_events` persisting `(payload, payload_salt, payload_sha256)` alongside `op.outbox` (immutable via `SA403` trigger), adds audited console wrappers for responder gates, qualifications, and availability, adds `op.split_incident_checked` (`SA409` -> `Aborted` on `expected_merge_seq` mismatch), fixes active-shift-first responder ordering (`(v.period @> now()) DESC`), adds Uganda DPPA 2019 §23 `pdpo_form7_ref` / `subject_notice_directive` enforcement in `op.update_breach_stage_v2`, and indexes reveal log, open follow-ups, sessions (including `idle_expires_at`), logout JTIs, pending auth, and console audit events.
2. **OIDC, BFF, RFC 9470 step-up, and `BoardHub` stream coalescing:**
   - `internal/platform/oidc` adds multi-aud `azp` checks, fail-closed multi-role resolution, `RequireMFA`/`AllowedACRs`, `EndSessionURL`, `VerifyLogoutToken`, hard-capped `DPoPVerifier.seen` (`8192`), and two Go fuzz targets (`FuzzSplitCompactJWSAndJWK`, `FuzzDPoPVerifyProof`).
   - `internal/platform/consoleapi` splits `SessionStore` onto `SAUTI_OP_SESSION_DSN`, persists OIDC state and `logout_token` `jti` replay state in PostgreSQL, adds `POST /auth/backchannel-logout`, `POST /api/v1/csp-report`, W3C Trusted Types report-only CSP, trusted proxy CIDR parsing (`SAUTI_TRUSTED_PROXY_CIDRS`), HTTPS origin enforcement under `SecureCookies`, RFC 9470 step-up freshness on `RevealCallerPhone` and `SuspendDispatch` (plus `prompt=login` & `max_age=0` via `/auth/login?step_up=1`), `defer clear(plain)` on decrypted phones, `h2c` HTTP/2 cleartext support behind TLS proxies, `X-Accel-Buffering: no`, and 8 `sauti_console_*` Prometheus metrics with 3 promtool-tested alerts (`SautiConsoleAPIDown`, `SautiConsoleAPIErrorBudgetFastBurn`, `SautiConsolePhoneRevealBurst`).
   - `boardHub` coalesces concurrent `WatchBoard` subscribers per `include_terminal` into one shared `REPEATABLE READ` polling loop (including `DispatchSurge` and `ActiveIncidents`/`Truncated` inside the single snapshot transaction), wakes immediately on console mutations, filters `TaskCounts` per role, and performs passive (`touch=false`) session checks so live streams cannot defeat idle timeouts.
3. **Web console UX, CI gating, SBOM, and deployment templates:**
   - Completes `TasksView` (priority `Location callbacks needed` queue opening `IncidentDrawer`, follow-up `Declined` + `outcome_code`, DSR optional `incident_id` + `Reject` + `resolution_code`, Uganda DPPA §23 Form 7 ref, directive selector, and direct close from `notified_authority`), `BoardView` search/filter/sort + truncation banner, `RespondersView` gate/qualification modal, `Shell` stale-data alert + WCAG 2.2 SC 4.1.3 escalation live region + opt-in chime, `ErrorBoundary` retry, `RevealDialog` & `AuditView` step-up SSO prompts, and `stream.ts` `online`/`visibilitychange` fast reconnect.
   - Wires `scripts/ci/web.sh` into `.github/workflows/ci.yml` (`unit` job, actions pinned by full commit SHA), adds `web/console/pnpm-lock.yaml` to `scripts/ci/vuln.sh` and `scripts/ci/sbom.sh` (CycloneDX 1.6 `dist/sbom-console.cdx.json`), adds `oidc` fuzzers to `scripts/ci/fuzz-smoke.sh`, and provides `deploy/console-api/Dockerfile` (distroless nonroot) and `deploy/console-api/nginx-console.conf` (HTTP/2 unbuffered streaming).

### Consequences

- `cmd/console-api` now requires `SAUTI_OP_SESSION_DSN` (`op_session` role) in addition to `SAUTI_OP_DSN` (`op_console` role); `/readyz` checks both pools.
- Concurrent `WatchBoard` dashboards scale with `O(1)` database queries per refresh window rather than `O(N)` per open browser tab.
- Every pull request now gates TypeScript 7.1, Biome, Vitest, Vite 8 build, frontend OSV/licence scans, CycloneDX frontend SBOM, OIDC/DPoP fuzzing, and console Prometheus alert rules.

## Confirmation

Verified by `internal/platform/pg/opstore/console_integration_test.go`, `internal/platform/oidc/oidc_test.go`, `internal/platform/consoleapi/consoleapi_test.go`, `web/console/src/lib/stream.test.tsx`, `web/console/src/components/console.test.tsx`, live Playwright + `@axe-core/playwright` (`web/console/tests/console.spec.ts`), `scripts/ci/{fmt,arch,sqlc-diff,unit,integration,fuzz-smoke,promtool,vuln,sbom,governance,web}.sh`, and alternating `BoardHub` 64-subscriber benchmarks against PostgreSQL 18.7.
