# How to prepare a production OIDC IdP (not live)

**Type:** How-to (Diátaxis) · **Decision:** [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)

This guide prepares a future HTTPS issuer for coordinator login. It does **not** deploy Uganda hosting, issue real client secrets, or make production console-api start. Lab Keycloak stays on `scripts/lab/keycloak-lab.sh` (`http://127.0.0.1:7862`). Production refuses that host.

1. Host Keycloak 26 (or another OIDC provider) in production mode behind TLS, with an explicit `hostname` such as `https://idp.example.ug`. Do not use `start-dev`.
2. Create a confidential client `sauti-console`. Enable the authorization-code flow only. Require PKCE `S256`. Register exactly `https://console.example.ug/auth/callback`.
3. Require MFA (OTP or WebAuthn) on the browser flow. Publish `amr`/`acr` so console-api can enforce AAL2. Do not rely on SMS as the second factor.
4. Require an IdP that supports RFC 9207 `iss` in authorization responses, and enable that parameter. Production console-api sets `RequireAuthzIss` and refuses a callback that omits or mismatches `iss`.
5. Store the client secret in OpenBao. Set production console-api environment from [`docs/reference/environment.md`](../reference/environment.md). If the IdP publishes token or JWKS endpoints on a different HTTPS host from the issuer, add those hosts to `SAUTI_OIDC_ALLOWED_HOSTS`. Keep `SAUTI_CONSOLE_DEV_AUTH` unset.
6. Confirm `SAUTI_ENV=production` still fails on this tree while `protocol_status` is `pending`.

Templates: [`deploy/idp/`](../../deploy/idp/README.md). OpenBao keys: [`docs/runbooks/openbao-console-keys.md`](../runbooks/openbao-console-keys.md).
