# ADR-0050: Coordinator console web app (TypeScript 7.1, React 19, Vite 8, Tailwind CSS 4)

- **Status:** Accepted
- **Date:** 2026-12-20
- **Milestone:** M5 (roadmap phase 6)

## Context and Problem Statement

Coordinators, DPOs, PIs, and medical directors need a reliable, accessible, low-bandwidth web console matching Sauti's brand tokens and operating without external CDN dependencies (Hard Constraint 1 / offline-resilient Uganda deployment).

## Decision Outcome

1. **December 2026 verified stack (`web/console/`):**
   - **TypeScript 7.1.2** (native Go compiler) with `strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `noPropertyAccessFromIndexSignature`, `verbatimModuleSyntax`, and `erasableSyntaxOnly`.
   - **React 19.3.1** + **Vite 8.4.4** (Rolldown bundler with `react`, `rpc`, and `map` manual chunks) + **Tailwind CSS 4.3.5** (`@theme` CSS-first tokens).
   - **Connect-ES v2.4.2** + **Protobuf-ES v2.17.0** unified v2 codegen with `erasable_syntax=true` + **TanStack Query v5.108.9**.
   - **MapLibre GL 6.23.0** + **PMTiles 4.5.0** (when both `VITE_PMTILES_URL` and a self-hosted `VITE_PMTILES_STYLE_URL` are configured with WebGL2, rendering GeoJSON facility and incident overlays) with an automatic SVG 500 m operational grid fallback when either setting or WebGL2 is unavailable.
   - **Biome 2.6.11**, **Vitest 5.1.2**, and **Playwright 1.66.1** + **`@axe-core/playwright` 4.14.1**.
2. **Operate-mode UI and privacy hygiene:**
   - Self-hosted `Hanken Grotesk` (`public/fonts/hanken-grotesk-latin.woff2`); zero external CDN requests verified in Playwright.
   - Brand palette matches `cmd/demo/web/app.css` (`#100d10` near-black, `#c9f44b` lime fill only, `#466d00` text-safe step, `#f6f5f1` warm paper background, `tabular-nums`, non-color-alone severity marker shapes).
   - Five tabs: **Live Board**, **Tasks & Tool 4** (consent-first, pending banner, 14-day DSR, R12 breach timers), **Responders**, **Audit & Control**, and **MoH & Financing** (observed-only, `outcomes_available: false`, UGX unit costs, DHIS2 CSV export).
   - `RevealDialog` uses native `<dialog>`, requires explicit `RevealReason`, bypasses TanStack Query cache completely, holds `phoneE164` in component state only, and auto-clears after 60 seconds, on Escape, close, or unmount.

### Consequences

- `web/console/dist/` is served optionally by `cmd/console-api` via `SAUTI_CONSOLE_WEB_DIR` with immutable caching on `/assets/*` and `no-cache` on `index.html`.
- `scripts/ci/web.sh` gates typecheck, Biome lint, Vitest unit tests, and Vite production builds.

## Confirmation

Verified by `web/console/src/lib/format.test.ts` (Vitest 5.1.2), TypeScript 7.1.2 `tsc --noEmit`, Biome 2.6.11 `biome check .`, Vite 8.4.4 `vite build`, and live Playwright + `@axe-core/playwright` WCAG 2.2 AA audit (`web/console/tests/console.spec.ts`) against `cmd/console-api` and PostgreSQL 18.7.
