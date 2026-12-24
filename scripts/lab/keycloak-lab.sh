#!/usr/bin/env bash
# Local Keycloak fixture with Podman. Not a Uganda-hosted IdP and not
# production OIDC. Listens on 127.0.0.1:7862. Production console-api still
# refuses a lab issuer.
set -euo pipefail
if [[ ${SAUTI_ENV:-} == production ]]; then
  echo "keycloak-lab: refusing production" >&2
  exit 1
fi
if ! command -v podman >/dev/null; then
  echo "keycloak-lab: podman is required" >&2
  exit 1
fi
name=sauti-keycloak-lab
if podman ps -a --format '{{.Names}}' | grep -qx "$name"; then
  podman start "$name" >/dev/null
else
  # Throwaway lab admin password. Do not reuse in production. Not a secret
  # of the live system.
  podman run -d --name "$name" \
    -p 127.0.0.1:7862:8080 \
    -e KC_BOOTSTRAP_ADMIN_USERNAME=lab \
    -e KC_BOOTSTRAP_ADMIN_PASSWORD=lab-only-not-for-production \
    quay.io/keycloak/keycloak:26.0 start-dev
fi
echo "keycloak-lab: http://127.0.0.1:7862 (lab only; production still requires a real https issuer and MFA)"
echo "keycloak-lab: enable OTP or WebAuthn in the lab realm before console MFA tests; this script does not deploy a Uganda IdP"
