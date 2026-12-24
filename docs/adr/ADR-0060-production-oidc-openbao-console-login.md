---
status: accepted
date: 2026-12-24
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0013; ADR-0049; ADR-0051; ADR-0056; ADR-0058; RFC 9700; OAuth 2.1 draft-18; NIST SP 800-63B-4; OWASP ASVS 5.0 V10
informed: Principal Investigator, Data Protection Officer
---
# ADR-0060: Production console OIDC wiring and a fail-closed OpenBao key provider

## Context and Problem Statement

Production `console-api` refused to start after the pending-protocol check, even when a later operator had a real HTTPS IdP. The last software refusal was an unconditional "OpenBao arrives in P0" exit, and no production `KeyProvider` existed. Lab Keycloak on loopback HTTP, `SAUTI_CONSOLE_DEV_AUTH`, and `SAUTI_OIDC_REQUIRE_MFA=false` had to stay refused. Clinical protocol and Tool files remain pending, so this record cannot mark the system production-ready.

## Decision Outcome

`internal/platform/openbao` implements `crypto.KeyProvider` against OpenBao KV v2 and Transit (OpenBao 2.7 HTTP API, standard library only). Period keys stay wrapped in OpenBao and are unwrapped only in process memory. Production requires an HTTPS, non-loopback OpenBao address plus a token or AppRole credentials. Health other than initialized/unsealed/active, a missing secret, Transit failure, or a key that is not 32 bytes fails closed. There is no production key file.

After `ProductionReady()`, production OIDC checks, and OpenBao configuration, `console-api` continues into the existing BFF path only when OpenBao unwraps the identifiers key and OIDC discovery succeeds over HTTPS. Production still requires a real HTTPS issuer, confidential client secret, exact HTTPS `/auth/callback`, and MFA. Dev auth stays forbidden.

OIDC hardening follows December 2026 current practice: authorization code + PKCE S256 only, implicit/hybrid query tokens refused, RFC 9207 `iss` checked, discovery issuer exact match, ID token `nonce`/`aud`/`azp`, MFA from `amr`/`acr` at AAL2 without counting PSTN SMS/voice, back-channel logout `typ=logout+jwt`, and NIST SP 800-63B-4 session bounds already in tree (12 h absolute; 30 min idle is the default, configurable with `SAUTI_SESSION_IDLE_TIMEOUT`).

IdP and OpenBao deployment notes in `deploy/idp/` and the production runbooks are templates. They are not a live Uganda-hosted issuer or a live OpenBao cluster.

## Consequences

This committed tree still refuses `SAUTI_ENV=production` because `config/gated/protocol.yaml` is `pending` and Tool 1/2/field/SMS/responder files remain placeholders. A later approved clinical bundle would still refuse a lab issuer, HTTP issuer, disabled MFA, missing client secret, missing OpenBao, unreachable OpenBao, or failed discovery. Uganda hosting, TLS/mTLS termination, HSM-backed Transit external keys, a live HTTPS IdP, and MFA enrollment remain external gates. Other processes (`intake-gw`, payments, retention) still refuse production without their own OpenBao wiring. `speech_assist` stays false.

## Confirmation

`internal/platform/openbao/openbao_test.go::TestProductionConfigRefusesMissingAndLab`, `internal/platform/openbao/openbao_test.go::TestOpenFailsClosedWhenUnreachable`, `internal/platform/openbao/openbao_test.go::TestOpenFailsClosedWhenSealed`, `internal/platform/openbao/openbao_test.go::TestOpenUnwrapsTransitKeys`, `cmd/console-api/prod_test.go::TestCheckProductionOIDC`, `cmd/console-api/prod_test.go::TestCheckProductionOpenBao`, `cmd/console-api/main_test.go::TestRunRefusesDevAuthInProduction`, `cmd/console-api/main_test.go::TestRunRefusesProductionWhileProtocolPending`, `internal/platform/oidc/oidc_test.go::TestOIDCRefusesPlainPKCEAndMismatchedAuthzIss`, `internal/platform/consoleapi/consoleapi_test.go::TestOIDCCallbackRejectsMixupIssAndImplicitTokens`.
