# Environment variables

**Type:** Reference (Diátaxis) · Template: `.env.example`

Processes read deployment settings from the environment (12-factor), so a later move to Kubernetes is a re-host. No secret is ever committed. In production, OpenBao agent renders credentials onto each machine (P0).

| Variable | Used by | Meaning | Default |
|---|---|---|---|
| `SAUTI_ENV` | all | `dev`, `test` or `production`; production refuses dev keys and pending protocol content; `sautictl demo m0` requires `dev` or `test` | `dev` |
| `SAUTI_CONFIG_DIR` | intake-gw, outbox-relay, dispatch-worker | path to `config/` | `config` |
| `SAUTI_DEVKEYS_DIR` | intake-gw, outbox-relay, dispatch-worker | development key directory (`sautictl dev-keygen`) | `.devkeys` |
| `SAUTI_OP_DSN` | intake-gw (`op_intake`), outbox-relay (`op_relay`), dispatch-worker (`op_dispatch`) | operational store DSN, least-privileged role | — (required) |
| `SAUTI_DSN` | sautictl escalations | the `op_readonly` DSN when `--dsn` is not given | — |
| `SAUTI_AUDIT_DSN` | outbox-relay (`audit_appender`) | audit store DSN | — (required) |
| `SAUTI_HTTP_ADDR` | intake-gw / outbox-relay / console-api | callback listener / health and metrics listener / console API and optional SPA | `:8080` / `127.0.0.1:9101` / `127.0.0.1:8081` |
| `SAUTI_ADMIN_ADDR` | intake-gw / ivr-controller / dispatch-worker | health and metrics listener | `127.0.0.1:9100` / `127.0.0.1:9101` / `127.0.0.1:9102` |
| `SAUTI_ARI_URL` | ivr-controller | Asterisk HTTP server carrying ARI; loopback only | `http://127.0.0.1:8088` |
| `SAUTI_ARI_USER` | ivr-controller | ARI user | `sauti` |
| `SAUTI_ARI_PASSWORD` | ivr-controller | ARI password (secret: OpenBao in production) | required |
| `SAUTI_ARI_APP` | ivr-controller | Stasis application the dialplan hands calls to; after a restart or a reconnect, calls left in it with no worker are handed to a coordinator | `sauti-ivr` |
| `SAUTI_ARI_ALERT_APP` | ivr-controller | Stasis application of outbound alert calls | `sauti-alerts` |
| `SAUTI_ARI_DIAL` | ivr-controller | endpoint template for alert calls with `{number}` (e.g. `PJSIP/{number}@sauti-trunk`; the trunk is provisioned in P0); unset: no voice alerts | — |
| `SAUTI_ARI_CALLER_ID` | ivr-controller | Sauti's number: what responders see on an alert call, what both parties of the masked bridge see, and what coordinators see on escalation calls (placeholder until P0); unset: no masked bridge | — |
| `SAUTI_CALLER_ID` | Asterisk dialplan (`[globals]` in `telephony/asterisk/extensions.conf`, not a process variable) | the number a coordinator sees on a call the fallback puts through, set before it answers or dials; P0 sets it to the value of `SAUTI_ARI_CALLER_ID`. The name is "SAUTI" and the reference (`SAUTI_REF`, set by ivr-controller). Empty: no number is shown, never the caller's (rule 5; ADR-0034) | empty |
| `SAUTI_COORDINATOR_DIAL` | ivr-controller (and the dialplan fallback) | the coordinator line rung about every escalation until a coordinator presses 1 (an endpoint; placeholder until P0); works with or without `SAUTI_ARI_DIAL`; unset: escalations are not rung | — |
| `SAUTI_COORDINATOR_BACKUP_DIAL` | ivr-controller | tier 2: the backup line rung as well once an escalation has had `escalation.backup_after_calls` unanswered rings; the first 1 on either acknowledges (an endpoint; placeholder until P0; ADR-0034). Lab/dev: unset warns. Production refuses to start without a non-placeholder value | — |
| `SAUTI_COORDINATOR_LINES` | ivr-controller | how many calls the coordinator line takes at once (1–50); never more are ringing or answered at once, the most severe escalation first | `1` |
| `SAUTI_OUTBOUND_NO_INPUT` | ivr-controller | how long an answered forwarding or coordinator call may go without a key it offers before Sauti hangs up, freeing the line (a Go duration, `30s`–`10m`); the escalation, unacknowledged, rings again at its 2-minute interval | `2m` |
| `SAUTI_AT_PATH_TOKEN` | intake-gw | secret callback path token, ≥ 24 characters | — (required) |
| `SAUTI_AT_DELIVERY_TOKEN` | intake-gw | secret path token of the SMS delivery-report callback (`/v1/sms/delivery/at/<token>`), ≥ 24 characters; unset: not served | — |
| `SAUTI_AT_API_KEY` | dispatch-worker | Africa's Talking API key (secret: OpenBao in production); unset: simulated delivery, development and tests only | — |
| `SAUTI_AT_USERNAME` | dispatch-worker | Africa's Talking application username | `sandbox` |
| `SAUTI_AT_SMS_URL` | dispatch-worker | messaging base URL (the egress allowlist holds exactly its host) | `https://api.sandbox.africastalking.com` |
| `SAUTI_AT_SENDER_ID` | dispatch-worker | optional alphanumeric sender ID (≤ 11) | — |
| `SAUTI_USSD_SERVICE_CODES` | intake-gw | comma-separated accepted service codes | — (required) |
| `SAUTI_USSD_RESPONDER_CODES` | intake-gw | comma-separated service codes of the responder menu (accept, decline, availability); unset: no responder menu | — |
| `SAUTI_RULES_ROOT` | intake-gw | directory holding `triage-rules/` (the signed bundle named by `config/gated/triage.yaml`) | `.` |
| `SAUTI_WITNESS_DIR` | outbox-relay | write-once checkpoint witness directory | `var/witness` |
| `SAUTI_ORIGIN` | outbox-relay | ledger origin name in checkpoints | `sauti-dispatch` |
| `SAUTI_DEV_DB_PASSWORD` | sautictl dev-bootstrap, sautictl demo | the dev server's password for all Sauti roles. Roles are server-global, so the demo reuses it and never changes it. | — (required) |
| `SAUTI_TEST_PG_DSN` | tests, `sautictl demo m0` | superuser URL of a shared PostgreSQL 18 test server; unset → each test process starts a private embedded PostgreSQL with random credentials | — |
| `SAUTI_TEST_ROLE_PASSWORD` | tests | role password on a shared test server; **required with `SAUTI_TEST_PG_DSN`**, because every test process shares the roles (CI derives it from the run ID) | — |
| `SAUTI_OP_SESSION_DSN` | console-api (`op_session`) | operational store DSN for dedicated session and HA OIDC pending-auth role (`0046`) | — (required for `console-api`) |
| `SAUTI_OP_READONLY_DSN` | console-api | optional `op_readonly` DSN enabling MoH SP II and UGX financing reports | — |
| `SAUTI_CONSOLE_WEB_DIR` | console-api | optional built SPA directory (`web/console/dist`) served alongside the API | — |
| `SAUTI_CONSOLE_API_URL` | Vite dev server (`web/console`) | origin the SPA proxies `/auth`, `/api` and Connect RPC to; override when console-api is not on `:8081` | `http://127.0.0.1:8081` |
| `SAUTI_CONSOLE_DEV_AUTH` | console-api | `true` enables `/auth/dev-login` in `dev`/`test` only (refused in `production`) | `false` |
| `SAUTI_CONSOLE_ALLOWED_ORIGINS` | console-api | comma-separated CSRF/Origin allowlist beyond same-origin `Host` | — |
| `SAUTI_CONSOLE_TILE_ORIGIN` | console-api | optional self-hosted PMTiles/tile origin added to CSP `connect-src` | — |
| `SAUTI_TRUSTED_PROXY_CIDRS` | console-api | comma-separated CIDR/IP list of reverse proxies trusted to supply `X-Forwarded-For` and `X-Forwarded-Proto` | — |
| `SAUTI_SESSION_IDLE_TIMEOUT` | console-api | sliding idle timeout for coordinator sessions (Go duration; passive `WatchBoard` checks do not extend it) | `30m` |
| `SAUTI_STEP_UP_MAX_AGE` | console-api | RFC 9470 max `auth_time` age for `RevealCallerPhone` and `SuspendDispatch` (Go duration; `0` disables in dev/test) | `15m` |
| `SAUTI_OIDC_ISSUER` | console-api | OIDC issuer URL (`https://` required in production; loopback and `.local` lab hosts refused) | — |
| `SAUTI_OIDC_CLIENT_ID` | console-api | OIDC client identifier | — |
| `SAUTI_OIDC_CLIENT_SECRET` | console-api | OIDC confidential client secret (required in production; OpenBao in production) | — |
| `SAUTI_OIDC_REDIRECT_URI` | console-api | OIDC callback URL; production requires exact HTTPS `/auth/callback` on a non-lab host. Lab examples use `http://127.0.0.1:7861/auth/callback` (not 8081/8082) | — |
| `SAUTI_OIDC_POST_LOGOUT_URI` | console-api | optional RP-Initiated Logout redirect URI returned in `POST /auth/logout` | — |
| `SAUTI_OIDC_REQUIRE_MFA` | console-api | `true` enforces NIST SP 800-63-4 MFA/ACR claims (`amr` or `SAUTI_OIDC_ALLOWED_ACRS`) on ID tokens. Production always enforces MFA and refuses `false` | `false` |
| `SAUTI_OIDC_ALLOWED_ACRS` | console-api | comma-separated accepted OIDC `acr` values when MFA is required | — |
| `SAUTI_OIDC_ALLOWED_HOSTS` | console-api | extra HTTPS hosts for IdP token, JWKS or related endpoints when they differ from the issuer host; the issuer host is always allowed | — |
| `SAUTI_DPOP_ENABLED` | console-api | `true` enables RFC 9449 DPoP proof verification and session JKT binding | `false` |
| `SAUTI_OPENBAO_ADDR` | console-api (production) | HTTPS OpenBao API address; loopback, `.local` and HTTP refused | — |
| `SAUTI_OPENBAO_TOKEN` | console-api (production) | OpenBao token; or use AppRole instead. Never commit | — |
| `SAUTI_OPENBAO_ROLE_ID` | console-api (production) | AppRole role_id when no token is injected | — |
| `SAUTI_OPENBAO_SECRET_ID` | console-api (production) | AppRole secret_id when no token is injected | — |
| `SAUTI_OPENBAO_CACERT` | console-api (production) | optional PEM CA bundle for the OpenBao TLS listener | — |
| `SAUTI_OPENBAO_KV_MOUNT` | console-api (production) | KV v2 mount holding wrapped identifier keys | `secret` |
| `SAUTI_OPENBAO_KV_PATH` | console-api (production) | KV path of wrapped identifier period keys | `sauti/operational/identifiers` |
| `SAUTI_OPENBAO_TRANSIT_MOUNT` | console-api (production) | Transit mount used to unwrap period keys | `transit` |
| `SAUTI_OPENBAO_TRANSIT_KEY` | console-api (production) | Transit key name | `sauti-identifiers` |
| `SAUTI_OPENBAO_NAMESPACE` | console-api (production) | optional OpenBao namespace header | — |
| `SAUTI_ASR_URL` | ivr-controller (read at start-up) | loopback DEV/TEST sidecar URL; ignored while `speech_assist` is false; reserved ports 8081, 8082, 8003, 18001 and 8090 are refused | `http://127.0.0.1:8178` |
| `SAUTI_ASR_LISTEN` | asr-sidecar | loopback listen address | `127.0.0.1:8178` |
| `SAUTI_ASR_MODEL_PATH` | asr-sidecar | local pinned ggml/GGUF file; runtime never downloads | `var/asr-models/ggml-tiny-q5_1.bin` |
| `SAUTI_ASR_MODEL_SHA256` | asr-sidecar | expected SHA-256 of the local file | pin in `internal/platform/asr/pins.go` |
| `SAUTI_ASR_WHISPER_BIN` | asr-sidecar | whisper.cpp CLI used when `SAUTI_ASR_ENGINE=whisper` | `whisper-cli` |
| `SAUTI_ASR_ENGINE` | asr-sidecar | `whisper` or `stub` (stub is DEV/TEST wiring only) | `whisper` |
| `SAUTI_ASR_TIMEOUT` | asr-sidecar | per-request timeout; independent of the 3 s ARI operation budget. Warm-up uses at least the default 8 s budget when this value is shorter | `8s` |
| `SAUTI_PAYMENT_RAILS` | payments | optional path to `config/payment_rails.yaml`; lab defaults apply when unset. Production still refuses without OpenBao and live credentials. Collection runtime stays off; callers are never charged ([ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md), [post-merge record](post-merge-pr31-pr32.md)) | — |
