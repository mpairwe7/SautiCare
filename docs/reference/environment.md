# Environment variables

**Type:** Reference (Diátaxis) · Template: `.env.example`

Processes read deployment settings from the environment (12-factor), so a later move to Kubernetes is a re-host. No secret is ever committed. In production, OpenBao agent renders credentials onto each machine (P0).

| Variable | Used by | Meaning | Default |
|---|---|---|---|
| `SAUTI_ENV` | all | `dev`, `test` or `production`, spelt exactly so. With anything else, or unset, a process does not start: a live host must not fall back to development behaviour. Production refuses dev keys, pending protocol content and every gated flag that is on ([ADR-0078](../adr/ADR-0078-production-start-gated-flags.md)); `sautictl demo m0` requires `dev` or `test`. `asr-eval` and `landmark-eval` accept only `dev` or `test`. `cmd/demo` may run with `SAUTI_ENV` unset, because the Hugging Face Space does not set it; it still refuses `production` ([ADR-0039](../adr/ADR-0039-public-demo-on-hugging-face.md)) | — (required, except the public demo) |
| `SAUTI_CONFIG_DIR` | intake-gw, ivr-controller, outbox-relay, dispatch-worker, console-api, ems-link | path to `config/` | `config` |
| `SAUTI_DEVKEYS_DIR` | intake-gw, ivr-controller, outbox-relay, dispatch-worker, console-api | development key directory (`sautictl dev-keygen`) | `.devkeys` |
| `SAUTI_OP_DSN` | intake-gw (`op_intake`), ivr-controller (`op_ivr`), outbox-relay (`op_relay`), dispatch-worker (`op_dispatch`), console-api (`op_console`) | operational store DSN, least-privileged role. Production refuses a value that is not `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)). Laboratory DSNs keep `sslmode=disable` | — (required) |
| `SAUTI_DSN` | sautictl | the DSN of any command when `--dsn` is not given. Keep the password in the file that `PGPASSFILE` names ([cli-sautictl.md](cli-sautictl.md)). A store connection requires `SAUTI_ENV` of `dev`, `test` or `production`. When `SAUTI_ENV=production`, sautictl refuses a value that is not `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)) | — |
| `SAUTI_AUDIT_DSN` | outbox-relay (`audit_appender`); `sautictl verify-coverage` (`audit_reader`) when `--audit-dsn` is not given | audit store DSN. Production outbox-relay refuses a value that is not `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)) | — (required) |
| `SAUTI_HTTP_ADDR` | intake-gw / console-api | callback listener / console API and optional SPA. outbox-relay still reads it, with a warning, when `SAUTI_ADMIN_ADDR` is not set ([ADR-0035](../adr/ADR-0035-leader-liveness-and-shutdown.md)) | `:8080` / `127.0.0.1:8081` |
| `SAUTI_ADMIN_ADDR` | intake-gw / ivr-controller / dispatch-worker / outbox-relay / console-api | health and metrics listener; each default is a different port, so that the processes can share a host | `127.0.0.1:9100` / `127.0.0.1:9101` / `127.0.0.1:9102` / `127.0.0.1:9103` / `127.0.0.1:9104` |
| `SAUTI_ARI_URL` | ivr-controller | Asterisk HTTP server carrying ARI. Plain `http` only on loopback; another host needs `https` | `http://127.0.0.1:8088` |
| `SAUTI_SOUNDS_DIR` | ivr-controller | Asterisk's sounds directory. Production does not start unless it holds a file for every prompt of the catalogue (`telephony/prompts/catalogue.yaml`, or the file in `SAUTI_PROMPTS_CATALOGUE`), and `silence/1` from Asterisk's core sounds. If Asterisk runs on another host, mount its directory here: a separate copy proves nothing about what Asterisk can play | `/var/lib/asterisk/sounds` |
| `SAUTI_ARI_USER` | ivr-controller | ARI user | `sauti` |
| `SAUTI_ARI_PASSWORD` | ivr-controller | ARI password (secret: OpenBao in production) | required |
| `SAUTI_ARI_APP` | ivr-controller | Stasis application the dialplan hands calls to; after a restart or a reconnect, calls left in it with no worker are handed to a coordinator | `sauti-ivr` |
| `SAUTI_ARI_ALERT_APP` | ivr-controller | Stasis application of outbound alert calls | `sauti-alerts` |
| `SAUTI_ARI_DIAL` | ivr-controller | endpoint template for alert calls with `{number}` (e.g. `PJSIP/{number}@sauti-trunk`; the trunk is provisioned in P0); unset: no voice alerts | — |
| `SAUTI_ARI_CALLER_ID` | ivr-controller | Sauti's one toll-free number, so that a person who rings back reaches the front door ([ADR-0067](../adr/ADR-0067-one-code-and-one-number.md)): what responders see on an alert call, what both parties of the masked bridge see, and what coordinators see on escalation calls (placeholder until P0); unset, or `SAUTI_ARI_DIAL` unset: no masked bridge, and every call goes straight to the emergency questions | — |
| `SAUTI_CALLER_ID` | Asterisk dialplan (`[globals]` in `telephony/asterisk/extensions.conf`, not a process variable) | the number a coordinator sees on a call the fallback puts through, set before it answers or dials; P0 sets it to the value of `SAUTI_ARI_CALLER_ID`. The name is "SAUTI" and the reference (`SAUTI_REF`, set by ivr-controller). Empty: no number is shown, never the caller's (rule 5; ADR-0034) | empty |
| `SAUTI_COORDINATOR_DIAL` | ivr-controller (and the dialplan fallback) | the coordinator line rung about every escalation until a coordinator presses 1 (an endpoint; placeholder until P0); works with or without `SAUTI_ARI_DIAL`; unset: escalations are not rung | — |
| `SAUTI_COORDINATOR_BACKUP_DIAL` | ivr-controller | tier 2: the backup line rung as well once an escalation has had `escalation.backup_after_calls` unanswered rings; the first 1 on either acknowledges (an endpoint; placeholder until P0; ADR-0034). Lab/dev: unset warns. Production refuses to start without a non-placeholder value | — |
| `SAUTI_COORDINATOR_LINES` | ivr-controller | how many calls the coordinator line takes at once (1–50); never more are ringing or answered at once, the most severe escalation first | `1` |
| `SAUTI_OUTBOUND_NO_INPUT` | ivr-controller | the longest that an answered forwarding or coordinator call may go without a key it offers before Sauti hangs up, freeing the line (a Go duration, `1m`–`10m`: a coordinator's message can last more than half a minute). Most silent calls end earlier: the message is said again after 10 s without a key, at most twice, and then Sauti hangs up ([ADR-0069](../adr/ADR-0069-voice-calls-never-go-silent.md)). The escalation, unacknowledged, rings again at its 2-minute interval | `2m` |
| `SAUTI_OUTBOUND_LINES` | ivr-controller | from how many open calls of Sauti on (1–500) its alert calls and 912 desk calls wait, to leave lines for callers ([ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md)). It is a threshold and no guarantee: calls to a coordinator, to a health centre and on the bridge count but never wait, and while Asterisk does not list its channels, alert calls do not wait either. Set it to the lines of the trunk, less those that you keep for callers and one for each coordinator. To guarantee lines for callers, have the trunk reserve them for incoming calls | — (no limit) |
| `SAUTI_AT_PATH_TOKEN` | intake-gw | secret callback path token, ≥ 24 characters | — (required) |
| `SAUTI_AT_DELIVERY_TOKEN` | intake-gw | secret path token of the SMS delivery-report callback (`/v1/sms/delivery/at/<token>`), ≥ 24 characters; unset: not served | — |
| `SAUTI_AT_API_KEY` | dispatch-worker | Africa's Talking API key (secret: OpenBao in production); unset: simulated delivery, development and tests only | — |
| `SAUTI_AT_USERNAME` | dispatch-worker | Africa's Talking application username. Outside production only `sandbox` is accepted, except with a loopback URL; production refuses it | `sandbox` |
| `SAUTI_AT_SMS_URL` | dispatch-worker | messaging base URL (the egress allowlist holds exactly its host). `https`, or loopback. Outside production only the sandbox or loopback is accepted; production refuses both | `https://api.sandbox.africastalking.com` |
| `SAUTI_AT_SENDER_ID` | dispatch-worker | alphanumeric sender ID (≤ 11); production requires it | — |
| `SAUTI_USSD_SERVICE_CODES` | intake-gw | comma-separated accepted service codes. They must include the `ussd_code` of `config/front-door.yaml`, or intake-gw does not start. Each serves callers and responders ([ADR-0067](../adr/ADR-0067-one-code-and-one-number.md)). `SAUTI_USSD_RESPONDER_CODES` is gone: intake-gw refuses to start while it is set | — (required) |
| `SAUTI_RULES_ROOT` | intake-gw, ivr-controller; console-api with `ems_phoned_cases` on | directory holding `triage-rules/` (the signed bundle named by `config/gated/triage.yaml`) | `.` |
| `SAUTI_WITNESS_DIR` | outbox-relay | write-once checkpoint witness directory | `var/witness` |
| `SAUTI_ORIGIN` | outbox-relay | ledger origin name in checkpoints | `sauti-dispatch` |
| `SAUTI_DEV_DB_PASSWORD` | sautictl dev-bootstrap, sautictl demo | the dev server's password for all Sauti roles. Roles are server-global, so the demo reuses it and never changes it. | — (required) |
| `SAUTI_TEST_PG_DSN` | tests, `sautictl demo m0` | superuser URL of a shared PostgreSQL 18 test server; unset → each test process starts a private embedded PostgreSQL with random credentials | — |
| `SAUTI_TEST_ROLE_PASSWORD` | tests | role password on a shared test server; **required with `SAUTI_TEST_PG_DSN`**, because every test process shares the roles (CI derives it from the run ID) | — |
| `SAUTI_OP_SESSION_DSN` | console-api (`op_session`) | operational store DSN for dedicated session and HA OIDC pending-auth role (`0046`). Production refuses a value that is not `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)) | — (required for `console-api`) |
| `SAUTI_OP_INTAKE_DSN` | console-api (`op_intake`) | operational store DSN with which a case that 912 phones in is recorded; read only while `ems_phoned_cases` is on ([ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md)) | — (required with the flag) |
| `SAUTI_OP_READONLY_DSN` | console-api; ems-link `serve` | optional `op_readonly` DSN enabling MoH SP II and UGX financing reports; required by `ems-link serve`, which only reads ([ADR-0063](../adr/ADR-0063-three-ways-to-work-with-912.md)). When set in production, console-api refuses a value that is not `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)) | — |
| `SAUTI_CONSOLE_WEB_DIR` | console-api | optional built SPA directory (`web/console/dist`) served alongside the API | — |
| `SAUTI_CONSOLE_API_URL` | Vite dev server (`web/console`) | origin the SPA proxies `/auth`, `/api` and Connect RPC to; override when console-api is not on `:8081` | `http://127.0.0.1:8081` |
| `SAUTI_CONSOLE_DEV_AUTH` | console-api | `true` enables `/auth/dev-login` in `dev`/`test` only (refused in `production`) | `false` |
| `SAUTI_CONSOLE_ALLOWED_ORIGINS` | console-api | comma-separated CSRF/Origin allowlist beyond same-origin `Host` | — |
| `SAUTI_CONSOLE_TILE_ORIGIN` | console-api | optional self-hosted PMTiles/tile origin added to CSP `connect-src` | — |
| `SAUTI_EMS_ANSWERS_URL` | console-api | optional address of `ems-link serve`'s `/answers`, for example `http://127.0.0.1:7872/answers`, so that the console can show what 912 has answered. A loopback IP only; refused in `production` ([ADR-0064](../adr/ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md)) | — |
| `VITE_PMTILES_URL`, `VITE_PMTILES_STYLE_URL` | console build (`pnpm build`) | address of the tile file and of its map style, compiled into the console. Without both, the map is a 500 m grid. Self-hosted only ([O-5](open-decisions.md#o-5-map-tiles)) | — |
| `SAUTI_TRUSTED_PROXY_CIDRS` | console-api | comma-separated CIDR/IP list of reverse proxies trusted to supply `X-Forwarded-For` and `X-Forwarded-Proto` | — |
| `SAUTI_SESSION_IDLE_TIMEOUT` | console-api | sliding idle timeout for coordinator sessions, inside the fixed end 12 hours after sign-in (Go duration; passive `WatchBoard` checks and calls marked `Sauti-Unattended` do not extend it) | `30m` |
| `SAUTI_STEP_UP_MAX_AGE` | console-api | RFC 9470 max `auth_time` age for `RevealCallerPhone` and `SuspendDispatch` (Go duration; `0` disables in dev/test) | `15m` |
| `SAUTI_OIDC_ISSUER` | console-api | OIDC issuer URL. Plain `http` is refused at start, except to the same machine outside production. Production also refuses loopback and `.local` hosts | — |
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
| `SAUTI_ASR_URL` | ivr-controller (read at start-up), asr-eval | loopback DEV/TEST sidecar URL; ignored while `speech_assist` is false; reserved ports 8081, 8082, 8003, 18001 and 8090 are refused | `http://127.0.0.1:8178` |
| `SAUTI_ASR_LISTEN` | asr-sidecar | loopback listen address | `127.0.0.1:8178` |
| `SAUTI_ASR_MODEL_PATH` | asr-sidecar | local pinned ggml/GGUF file; runtime never downloads | `var/asr-models/ggml-tiny-q5_1.bin` |
| `SAUTI_ASR_MODEL_SHA256` | asr-sidecar | expected SHA-256 of the local file | pin in `internal/platform/asr/pins.go` |
| `SAUTI_ASR_WHISPER_BIN` | asr-sidecar | whisper.cpp CLI used when `SAUTI_ASR_ENGINE=whisper` | `whisper-cli` |
| `SAUTI_ASR_ENGINE` | asr-sidecar | `whisper` or `stub` (stub is DEV/TEST wiring only) | `whisper` |
| `SAUTI_ASR_TIMEOUT` | asr-sidecar | per-request timeout; independent of the 3 s ARI operation budget. Warm-up uses at least the default 8 s budget when this value is shorter | `8s` |
| `SAUTI_PAYMENT_RAILS` | payments | optional path to `config/payment_rails.yaml`; lab defaults apply when unset. Production still refuses without OpenBao and live credentials. Collection runtime stays off; callers are never charged ([ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md), [post-merge record](post-merge-pr31-pr32.md)) | — |
| `SAUTI_RETENTION_LOG` | retention-agent | file that the laboratory run adds its destruction log to | `sauti-retention-lab.log` in the temporary directory |
