# How to run the coordinator console locally

**Type:** How-to (Diátaxis) · **Code:** `cmd/console-api/`, `web/console/` · **Decisions:** [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md), [ADR-0050](../adr/ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md), [ADR-0061](../adr/ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md)

Local development uses `SAUTI_ENV=dev` and `SAUTI_CONSOLE_DEV_AUTH=true`. Production OIDC is a separate deployment step. Do not stop unrelated host processes to free a port.

## 1. Build the SPA

```bash
cd web/console && pnpm install --frozen-lockfile --ignore-scripts && pnpm build
```

## 2. Start `console-api`

The process default is `127.0.0.1:8081`. If that port is already taken, bind another loopback address such as `127.0.0.1:7861`:

```bash
export SAUTI_ENV=dev
export SAUTI_HTTP_ADDR=127.0.0.1:7861
export SAUTI_ADMIN_ADDR=127.0.0.1:9104
export SAUTI_CONSOLE_WEB_DIR=web/console/dist
export SAUTI_CONSOLE_DEV_AUTH=true
# SAUTI_OP_DSN, SAUTI_OP_SESSION_DSN, optional SAUTI_OP_READONLY_DSN,
# SAUTI_CONFIG_DIR and SAUTI_DEVKEYS_DIR must also be set.
# Laboratory DSNs may use sslmode=disable. Production refuses a DSN that is
# not sslmode=verify-full on every address it may try (ADR-0081).
go run ./cmd/console-api
```

Open `http://127.0.0.1:7861`. Choose a staff role on the local development sign-in panel. The Reliability tab reads `GET /api/v1/ops/snapshot`. It shows the start gates: environment, laboratory, pending protocol, production readiness, gated flags that are on, and speech assist. `readonly_observer` sees those gates and dispatch freshness there and does not see study reports or security counters. The MoH and financing reports show the same gates, and each report disclaimer names them.

### See the form for cases that 912 phones in

The form is off ([ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md)). Do not switch it on in `config/gated/flags.yaml`: that file is under the amendment gate. Use a copy of the configuration.

```bash
cp -r config /tmp/sauti-config
sed -i 's/^ems_phoned_cases: false/ems_phoned_cases: true/' /tmp/sauti-config/gated/flags.yaml
export SAUTI_CONFIG_DIR=/tmp/sauti-config
# SAUTI_OP_INTAKE_DSN must be set too: the same database, role op_intake.
go run ./cmd/console-api
```

Sign in as a coordinator and open the section **912**.

## 3. Vite against a non-default API port

```bash
SAUTI_CONSOLE_API_URL=http://127.0.0.1:7861 pnpm --dir web/console dev
```

Vite listens on `http://127.0.0.1:5173` and proxies API traffic to `SAUTI_CONSOLE_API_URL`. The proxy rewrites `Origin` to that API origin so coordinator sign-in is not rejected as cross-origin.

## 4. Playwright

```bash
CONSOLE_E2E_URL=http://127.0.0.1:7861 pnpm --dir web/console test:e2e
```

The suite creates unique synthetic DSR and breach codes on each run, so leftover rows from an earlier pass do not collide.

To check the screens without a database or an API, run the UI suite. It builds the console and serves it with synthetic fixtures:

```bash
pnpm --dir web/console test:ui
```

On a workstation without Playwright's own browser, set `PLAYWRIGHT_CHROMIUM_EXECUTABLE` to an installed Chrome for either suite.

## 5. What this does not do

- It does not configure production OIDC.
- It does not turn `speech_assist` on.
- It does not include live voice or IVR. The MVP demo at `http://127.0.0.1:7860` is USSD and synthetic data only.
