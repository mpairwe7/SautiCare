# cmd/console-api

The coordinators' API process: Connect RPC v2 with server streaming for the live board, OIDC/DPoP BFF middleware, audited caller-phone reveal, M5 follow-up/DSR/breach workflows, DHIS2 CSV export, and `GET /api/v1/ops/snapshot` for the Reliability tab. It serves the contracts in `api/proto/sauti/v1` and runs as the operational role `op_console` (spec §4.2). Sessions use the dedicated `op_session` role. `readonly_observer` cannot read study reports and does not receive snapshot security counters.

- **Milestone:** M5 Console (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 6; spec §11, M5).
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** no coordinator override outside the listed exceptions (hard constraint 7); no access from outside Uganda (hard constraint 13); audit entries carry incident and staff IDs only (hard constraint 8).

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md). Decisions: [ADR-0049](../../docs/adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md), [ADR-0051](../../docs/adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md). Operations: [`docs/runbooks/console-api-operations.md`](../../docs/runbooks/console-api-operations.md). API: [`docs/reference/api.md`](../../docs/reference/api.md).

## Local start

Default listener: `SAUTI_HTTP_ADDR=127.0.0.1:8081`. Admin/health: `SAUTI_ADMIN_ADDR=127.0.0.1:9104`.

Port 8081 is reserved on some developer hosts for an unrelated llama-server. If that port is occupied, leave the other process alone and bind elsewhere:

```bash
export SAUTI_ENV=dev
export SAUTI_HTTP_ADDR=127.0.0.1:7861
export SAUTI_ADMIN_ADDR=127.0.0.1:9104
export SAUTI_CONSOLE_WEB_DIR=web/console/dist
export SAUTI_CONSOLE_DEV_AUTH=true
# plus SAUTI_OP_DSN (op_console), SAUTI_OP_SESSION_DSN (op_session),
# optional SAUTI_OP_READONLY_DSN, SAUTI_CONFIG_DIR, SAUTI_DEVKEYS_DIR
go run ./cmd/console-api
```

`SAUTI_CONSOLE_DEV_AUTH=true` is refused in production. Production sign-in needs a real HTTPS OIDC issuer, client secret, MFA and OpenBao; that is not part of the local demo. This repository still refuses `SAUTI_ENV=production` while protocol content is pending ([ADR-0060](../../docs/adr/ADR-0060-production-oidc-openbao-console-login.md)). The Vite dev server proxies to `SAUTI_CONSOLE_API_URL` (see [`web/console/README.md`](../../web/console/README.md)).
