# How to run lab OIDC and voice fixtures

**Type:** How-to (Diátaxis) · **Decision:** [ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md)

These fixtures are laboratory only. They do not deploy a Uganda-hosted IdP or a live Ugandan trunk. Production console-api and ivr-controller still refuse without a real https issuer, recorded prompts, backup coordinator dial and OpenBao. Production wiring and fail-closed OpenBao adapter notes are in [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md); this tree still refuses pending protocol content.

1. Start the Keycloak lab fixture with Podman on loopback port 7862: `scripts/lab/keycloak-lab.sh`.
2. Enable OTP or WebAuthn in the lab realm before testing MFA claims. Production refuses `SAUTI_OIDC_REQUIRE_MFA=false` and refuses a localhost issuer.
3. Check the committed Asterisk dialplan: `scripts/lab/asterisk-lab.sh`. The prompt catalogue stays `placeholder` until recordings exist.
4. Keep existing host services on 7860/7861/5173/8178. Do not use ports 8081 or 8082.

Pentest, clinician sign-off, carrier DIDs and OpenBao remain external gates. They cannot be faked in this repository.
