# Runbook: Production console OIDC login

| Field | Value |
|---|---|
| Owner | Platform operations / On-call engineer |
| Severity | SEV-2 (dispatch continues on USSD and voice if console login is down) |
| Alert / trigger | Coordinators cannot complete `/auth/login`, OIDC discovery errors, or MFA assurance rejections |
| Last reviewed: | 2026-12-24 |
| Last drilled | not yet drilled |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary
Restore coordinator OIDC login against a real HTTPS IdP. This runbook does not declare production live. This tree still refuses `SAUTI_ENV=production` while protocol content is pending.

## Triggers and detection
- `/auth/login` returns 503 (`OIDC is not configured`) or 502 (`identity provider unavailable`).
- Logs show discovery, nonce, ID-token `iss`, audience, or MFA assurance failures. Authorization-response `iss` failures return HTTP 401 without a dedicated log line.
- Production process exits at start because the issuer is HTTP, loopback, missing a client secret, or `SAUTI_OIDC_REQUIRE_MFA=false`.

## Impact
Coordinators cannot open the console. USSD and voice intake continue. Do not enable `SAUTI_CONSOLE_DEV_AUTH` in production.

## Diagnosis
1. Confirm `SAUTI_OIDC_ISSUER` is HTTPS and not localhost, `127.0.0.1`, `::1`, or `*.local`.
2. Confirm `SAUTI_OIDC_REDIRECT_URI` is exactly `https://<console-host>/auth/callback`.
3. Fetch `<issuer>/.well-known/openid-configuration` and check `issuer`, HTTPS endpoints, PKCE `S256`, and RFC 9207 `authorization_response_iss_parameter_supported`.
4. Confirm a completed callback includes `iss` matching the configured issuer. Production refuses a missing or mismatched authorization-response `iss` with HTTP 401 even when logs do not name that check.
5. Confirm the realm requires OTP or WebAuthn and that ID tokens carry AAL2 `amr` or an allowed `acr`.
6. Confirm `SAUTI_CONSOLE_DEV_AUTH` is unset. If token or JWKS hosts differ from the issuer host, confirm they are listed in `SAUTI_OIDC_ALLOWED_HOSTS`.

## Mitigation
1. Restore IdP TLS, hostname, and discovery. Do not point production at lab Keycloak on `127.0.0.1:7862`.
2. Re-register the exact redirect URI. Do not add wildcard redirects.
3. If MFA claims are missing, fix the IdP authenticators and mappers; do not set `SAUTI_OIDC_REQUIRE_MFA=false`.
4. Rotate a leaked client secret through OpenBao, then restart `console-api`.

## Escalation
Escalate IdP certificate, MFA, or suspected mix-up/`iss` failures to platform operations and the Data Protection Officer.

## Verification
1. Production start still refuses pending protocol content on this repository.
2. After clinical approval and a live IdP, `/auth/login` redirects with `response_type=code` and `code_challenge_method=S256`.
3. A callback with a mismatched `iss` or an `access_token` query parameter is rejected.

## References
- [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)
- [ADR-0049](../adr/ADR-0049-console-api-connect-v2-oidc-bff-and-m5-workflows.md)
- [Prepare a production OIDC IdP](../how-to/prepare-production-oidc-idp.md)
