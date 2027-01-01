# OWASP ASVS 5.0 requirement-level checklist

**Type:** Reference (Diátaxis) · **Standard:** OWASP ASVS 5.0.0 · **Claimed level in** [`docs/explanation/security-model.md`](../explanation/security-model.md): Level 2, Level 3 for authentication and the linkage vault.

This checklist is governance evidence. It is not a penetration test, not a statement that production is ready, and not a substitute for the independent M7 test.

Status values: **evidence** (a named test or gate exists), **partial** (a control exists and a later milestone completes it), **gap** (not yet evidenced).

The IDs are those of version 5.0.0. They were compared with the published text on 2026-12-31. Most of the IDs of the first version of this page belonged to other requirements.

| ID | Requirement (short) | Status | Evidence |
|---|---|---|---|
| V2.2.2 | Input validation at a trusted service layer | evidence | `internal/platform/africastalking/ussd_test.go::TestATOversizeBodyRejected`, `::TestATMalformedFieldsGiveVoiceLine`, `::TestATNetworkCodeValidated` |
| V3.3.1 to V3.3.4 | Session cookie flags | evidence | Laboratory cookies use the `__Secure-` prefix; production cookies use `__Host-`. Both are `Secure`, `HttpOnly`, `Path=/` and have no `Domain` (`internal/platform/consoleapi/cookies_headers_test.go::TestLabSessionCookieMeetsASVSCookieSetup`, `::TestProductionSessionCookieUsesHostPrefix`) |
| V3.4.1, V3.4.3 to V3.4.6 | HSTS, CSP, nosniff, referrer, frame-ancestors | evidence | Production HSTS of two years, CSP with `object-src 'none'` and `base-uri 'none'`, and the other browser headers (`internal/platform/consoleapi/cookies_headers_test.go::TestProductionBrowserHeadersMatchASVSAndOWASP`; `internal/platform/consoleapi/consoleapi_test.go::TestConsoleAPISecurityRBACRevealAndStream`) |
| V6.3.3 | Multi-factor authentication | partial | Production refuses to start without it (`cmd/console-api/prod_test.go::TestCheckProductionOIDC`); IdP deployment is P0 |
| V6.3.4 | No weaker way to sign in | partial | Dev authenticator refused in production (`cmd/console-api/main_test.go::TestRunRefusesDevAuthInProduction`) |
| V7.1.1 | Session timeout | partial | Idle and fixed limits, which the identity provider's token does not change (`internal/platform/consoleapi/signin_test.go::TestTheSessionOutlivesTheIDToken`), and how they compare with NIST SP 800-63B-4: [D-6](open-decisions.md#d-6-how-long-an-unattended-board-stays-in-view). The DPO has not yet accepted them. |
| V7.2.4 | A new session at sign-in and step-up, and the old one ended | evidence | `internal/platform/consoleapi/signin_test.go::TestASignInEndsTheSessionBeforeIt`, `::TestATransactionCookieCannotNameAnotherSession` |
| V8.2.1, V8.3.1 | Function-level access, enforced server-side | evidence | `internal/platform/consoleapi/consoleapi_test.go::TestConsoleAPISecurityRBACRevealAndStream`; the [table of roles](api.md#procedures-and-who-may-call-them) equals the server's (`internal/platform/consoleapi/consoleapi_test.go::TestTheReferenceSaysWhoMayCallWhat`) |
| V11.3.2, V11.3.3 | Approved, authenticated encryption | evidence | AES-256-GCM bound to its row (`internal/crypto/crypto_test.go::TestOpenFailsWithSwappedAAD`, `::TestSealTextBindsToItsRow`) |
| V12.3.1 | Encrypted connections in and out | partial | The outbound HTTP client refuses plain HTTP except to the same machine (`internal/platform/egress/egress_test.go::TestBaseURLRefusesPlainHTTPOffThisMachine`, `::TestARedirectToPlainHTTPIsRefused`). TLS for the stores and between the processes is P0 |
| V13.2.2 | Least privilege between components | evidence | Five-store roles (`internal/platform/pg/bootstrap/bootstrap_integration_test.go::TestBootstrapIsolatesStores`); the [privilege page](stores.md#privilege-matrix) names the tables and functions that each operational role can use (`internal/platform/pg/schemas_integration_test.go::TestThePrivilegePageIsTrue`) |
| V13.2.4, V13.2.5 | Outbound allowlist | evidence | `internal/platform/egress/egress_test.go::TestEgressDeniesUnlistedHost`, `::TestEgressDeniesRedirectToUnlistedHost` |
| V13.3.1 | Secrets in a vault, and none in source | partial | `scripts/ci/secrets.sh` finds secrets in source. Secrets and keys from OpenBao and an HSM are P0 |
| V15.1.2 | Dependency inventory | evidence | CycloneDX SBOM job |
| V16.2.5 | Security logging without unnecessary PII | evidence | `internal/platform/logging/redact_test.go::TestRedactionMasksPhoneInsideErrorValues`; `internal/platform/obshttp/obshttp_test.go::TestTraceLineOmitsPathAndRedactsNumbers` |
| V16.4.2 | Logs protected from change | evidence, except against the owner of the store | Hash-chained ledger (`internal/audit/verify_test.go::TestVerifyDetectsBrokenHash`). The logs refuse changes (`internal/platform/pg/opstore/audit_integration_test.go::TestTheRecordsCannotBeChanged`, `::TestNoRuntimeRoleHasAnOwnersPowers`; `internal/platform/pg/opstore/console_integration_test.go::TestConsoleM5SecurityAndWorkflows`; `internal/platform/pg/opstore/control_integration_test.go::TestSuspensionControl`), and a command finds a changed one (`internal/platform/pg/opstore/audit_integration_test.go::TestAuditGapsFindsARewrittenRecord`; `cmd/sautictl/verify_coverage_integration_test.go::TestVerifyCoverage`) |
| V16.4.3 | Logs sent to a separate system | gap | pgAudit and a log on another machine are P0 |
| V16.5.1 | A general message for an unexpected error, with no internal detail | evidence | `internal/platform/consoleapi/faults_test.go::TestReportErrorsKeepTheStoreToThemselves`, `::TestAnUnexpectedFailureIsInTheLog` |

Gaps that stay fail-closed: production OpenBao, Uganda hosting, recorded IVR prompts, live OIDC IdP, pending protocol content, gated flags that stay off ([ADR-0078](../adr/ADR-0078-production-start-gated-flags.md)), production store TLS certificates ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)), and the independent pentest.
