# Production IdP and OpenBao templates (not live)

These files describe a future Uganda-hosted HTTPS Keycloak issuer and OpenBao key store for `cmd/console-api`. They are **not deployed**. Nothing here starts a live IdP, issues production client secrets, or makes `SAUTI_ENV=production` succeed on this repository.

Lab Keycloak remains `scripts/lab/keycloak-lab.sh` on `http://127.0.0.1:7862`. Production refuses that issuer.

See [`docs/how-to/prepare-production-oidc-idp.md`](../../docs/how-to/prepare-production-oidc-idp.md) and [ADR-0060](../../docs/adr/ADR-0060-production-oidc-openbao-console-login.md).

Do not bind ports 8081 or 8082. Lab console callbacks, when needed, use `http://127.0.0.1:7861/auth/callback`.
