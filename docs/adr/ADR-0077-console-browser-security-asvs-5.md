---
status: accepted
date: 2026-12-31
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0051; ADR-0060; ADR-0061; OWASP ASVS 5.0.0; OWASP HTTP Headers Cheat Sheet; NIST SP 800-63B-4
informed: Principal Investigator, Data Protection Officer
---
# ADR-0077: The coordinator console meets ASVS 5.0.0 cookie and browser-header rules

## Context and Problem Statement

The console already set `Secure`, `HttpOnly`, `SameSite` and, in production, the `__Host-` prefix. The ASVS 5.0.0 checklist still recorded cookie setup as partial, because no test read those attributes. The Content-Security-Policy allowed `base-uri 'self'` and did not name `object-src 'none'`, which ASVS 5.0.0 requirement 3.4.3 asks for at Level 2. The reverse-proxy template already sent HSTS for two years; console-api itself sent one year.

A laboratory console is served on plain HTTP to `127.0.0.1`. A `__Host-` cookie is not accepted on every stack unless the page is a secure context.

## Decision Outcome

- Laboratory cookies are `__Secure-sauti_session` and `__Secure-sauti_oidc_tx`. Production cookies stay `__Host-sauti_session` and `__Host-sauti_oidc_tx`. Both keep `Secure`, `HttpOnly`, `Path=/` and no `Domain`. The session cookie is `SameSite=Strict`. The OIDC transaction cookie stays `SameSite=Lax`, because the identity provider's return is a top-level navigation from another site.
- The Content-Security-Policy names `object-src 'none'` and `base-uri 'none'`, and reports violations to `/api/v1/csp-report`. Trusted Types stay report-only until a browser run shows that MapLibre and the worker still start under enforcement.
- Production console-api sends HSTS for two years, matching `deploy/console-api/nginx-console.conf`. The laboratory sends none.
- A successful sign-out sends `Clear-Site-Data: "cookies"`. It does not clear `localStorage`, which holds only the theme.
- The HTML of the console is `Cache-Control: no-store`. Hashed assets stay immutable.

This record does not make the system production-ready. Production still refuses pending protocol content, missing OpenBao keys, a laboratory identity provider, and the remaining P0 controls.

## Consequences

A browser that kept the old unprefixed laboratory cookie must sign in again. Tests read the prefixed names. The public demo is unchanged: Hugging Face frames it, so it cannot send `frame-ancestors`.

## Confirmation

`internal/platform/consoleapi/cookies_headers_test.go::TestLabSessionCookieMeetsASVSCookieSetup`, `::TestProductionSessionCookieUsesHostPrefix`, `::TestProductionBrowserHeadersMatchASVSAndOWASP`, `::TestLabDoesNotSendHSTS`, `::TestLogoutClearsCookiesAndLeavesThemeStorage` and `::TestConsoleHTMLIsNotStoredByASharedCache`.
