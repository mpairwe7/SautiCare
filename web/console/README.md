# web/console

The coordinator console: a React 19 single-page app built with Vite 8. It shows the live board on a MapLibre map with PMTiles, tasks, what 912 has answered, logs, the study view, the Reliability tab, and responder history, and talks only to `cmd/console-api` through the contracts in `api/proto/sauti/v1`. `readonly_observer` does not see the MoH & Financing tab or Reliability security counters. Reliability shows the laboratory start gates from `GET /api/v1/ops/snapshot`.

- **Milestone:** M5 Console (`docs/superpowers/plans/2026-11-12-phased-roadmap.md`, phase 6; spec §5), proven by Vitest, and by a Playwright and axe suite against a running `console-api`.
- **Owner:** the repository owner (`*` in `.github/CODEOWNERS`).
- **Constraints:** no access from outside Uganda (hard constraint 13); personal data appears only through the API's audited reveal (roadmap phase 6). Build output and test reports are gitignored.

Where this sits in the reference architecture: [`docs/reference/repository-layout.md`](../../docs/reference/repository-layout.md). Decisions: [ADR-0050](../../docs/adr/ADR-0050-coordinator-console-typescript-7-1-react-19-web-app.md), [ADR-0051](../../docs/adr/ADR-0051-console-m5-enterprise-hardening-and-boardhub.md), [ADR-0061](../../docs/adr/ADR-0061-console-design-system-and-wcag-2-2-aa-baseline.md).

## Design system

The target is WCAG 2.2 AA in the light and dark themes.

| Where | What it holds |
|---|---|
| `src/index.css` | colour, type and focus tokens for both themes, high contrast, forced colours, reduced motion and print |
| `src/ui/` | the only buttons, fields, tables, dialogs, notices and query states |
| `src/lib/labels.ts`, `src/lib/errors.ts` | server codes and errors in words |
| `src/components/` | views, built from `src/ui/` |

To add a screen, compose `src/ui/`. A raw `<button>`, `<select>`, `<table>` or a hex colour in a view fails `src/ui/tokens.test.ts`. An action that cannot be undone uses `ConfirmButton` and states its consequence. A value the server has not sent is `null`, which `Stat` shows as "Not known", never `0`.

## Local development

`cmd/console-api` defaults to `127.0.0.1:8081`. On this workstation that port is often already taken by an unrelated llama-server. Do not stop that process. Bind the console API to another loopback port and point Vite at it:

```bash
# after console-api is listening, for example on 127.0.0.1:7861
SAUTI_CONSOLE_API_URL=http://127.0.0.1:7861 pnpm dev
```

Vite listens on `127.0.0.1:5173` and proxies `/sauti.v1.ConsoleService`, `/auth` and `/api` to `SAUTI_CONSOLE_API_URL` (default `http://127.0.0.1:8081`). The proxy rewrites `Origin` to the API origin so local CSRF checks accept Vite sign-in.

The built SPA can also be served by `console-api` itself with `SAUTI_CONSOLE_WEB_DIR=web/console/dist`. Playwright uses `CONSOLE_E2E_URL` (default `http://127.0.0.1:8081`):

```bash
CONSOLE_E2E_URL=http://127.0.0.1:7861 PLAYWRIGHT_CHROMIUM_EXECUTABLE=/usr/bin/google-chrome pnpm test:e2e
```

The UI suite needs no database or API. It serves the build under the production security policy with synthetic fixtures, and checks every view with axe, on narrow screens, with 200% text, by keyboard and in failure states:

```bash
PLAYWRIGHT_CHROMIUM_EXECUTABLE=/usr/bin/google-chrome pnpm test:ui
```

Local sign-in uses `SAUTI_CONSOLE_DEV_AUTH=true` in `dev`/`test` only. Production OIDC is a separate deployment step. See [`cmd/console-api/README.md`](../../cmd/console-api/README.md).
