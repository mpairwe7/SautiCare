# OWASP ASVS 5.0 requirement-level checklist

**Type:** Reference (Diátaxis) · **Standard:** OWASP ASVS 5.0.0 · **Claimed level in** [`docs/explanation/security-model.md`](../explanation/security-model.md): Level 2, Level 3 for authentication and the linkage vault.

This checklist is governance evidence. It is not a penetration test, not a statement that production is ready, and not a substitute for the independent M7 test.

Status values: **evidence** (a named test or gate exists), **partial** (a control exists and a later milestone completes it), **gap** (not yet evidenced).

| ID | Requirement (short) | Status | Evidence |
|---|---|---|---|
| V1.2.1 | Input validation at trust boundaries | evidence | `internal/platform/africastalking/ussd_test.go::TestATParsesFormAndRendersCONEND` |
| V2.1.1 | Password / authenticator policy | partial | Production OIDC required (`cmd/console-api/prod_test.go::TestCheckProductionOIDC`); IdP deployment is P0 |
| V3.3.1 | Session cookie flags | evidence | `internal/platform/consoleapi/consoleapi_test.go::TestConsoleAPISecurityRBACRevealAndStream` |
| V4.1.1 | Access control enforced server-side | evidence | Console RBAC matrix; close limited to coordinator and medical director |
| V6.2.1 | Authentication look-up | partial | Dev authenticator refused in production (`cmd/console-api/main_test.go::TestRunRefusesDevAuthInProduction`) |
| V7.1.1 | Session timeout | evidence | Console idle timeout (`docs/reference/environment.md`) |
| V8.2.1 | Least privilege | evidence | Five-store roles (`internal/platform/pg/bootstrap/bootstrap_integration_test.go::TestBootstrapIsolatesStores`) |
| V11.3.1 | Encryption at rest | partial | Envelope encryption; OpenBao/HSM is P0 (`internal/crypto/crypto_test.go::TestSealOpenRoundTrip`) |
| V13.2.1 | Outbound allowlist | evidence | `internal/platform/egress/egress_test.go::TestEgressDeniesUnlistedHost` |
| V14.2.1 | Secrets not in source | evidence | `scripts/ci/secrets.sh`; production secrets from OpenBao (P0) |
| V15.1.1 | Dependency inventory | evidence | CycloneDX SBOM job |
| V16.2.1 | Security logging without unnecessary PII | evidence | `internal/platform/logging/redact_test.go::TestRedactionMasksPhoneInsideErrorValues`; `internal/platform/obshttp/obshttp_test.go::TestTraceLineOmitsPathAndRedactsNumbers` |
| V16.4.1 | Audit trail | evidence | Hash-chained ledger (`internal/audit/verify_test.go::TestVerifyDetectsBrokenHash`) |

Gaps that stay fail-closed: production OpenBao, Uganda hosting, recorded IVR prompts, live OIDC IdP, and the independent pentest.
