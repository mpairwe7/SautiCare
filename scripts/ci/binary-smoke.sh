#!/usr/bin/env bash
# EV-6: every cmd/ binary builds. Production-facing commands then start with
# SAUTI_ENV=production and must refuse for the production gate, not for a
# missing prerequisite. This is not a production deploy and does not start
# live telephony, OpenBao or SALT serving.
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p bin
go build -o bin/ ./cmd/...
command -v timeout >/dev/null || { echo "binary smoke: timeout is required" >&2; exit 1; }
err=$(mktemp "${TMPDIR:-/tmp}/sauti-binary-smoke.XXXXXX")
trap 'rm -f "$err"' EXIT

# Laboratory store URLs for a parse-only TLS check. Nothing connects.
export SAUTI_ENV=production
export SAUTI_CONFIG_DIR="$PWD/config"
export SAUTI_OP_DSN='postgres://op@127.0.0.1:5432/sauti_operational?sslmode=verify-full'
export SAUTI_OP_SESSION_DSN='postgres://op@127.0.0.1:5432/sauti_operational?sslmode=verify-full'
export SAUTI_AUDIT_DSN='postgres://audit@127.0.0.1:5432/sauti_audit?sslmode=verify-full'
export SAUTI_USSD_SERVICE_CODES='*384*1#'
export SAUTI_AT_API_KEY=smoke
export SAUTI_AT_SENDER_ID=SAUTI
export SAUTI_AT_SMS_URL='https://api.africastalking.com/version1/messaging'
export SAUTI_AT_USERNAME=sauti
export SAUTI_ARI_DIAL='PJSIP/{number}@sauti-trunk'
export SAUTI_ARI_CALLER_ID='0800-XXX-XXX'
export SAUTI_COORDINATOR_DIAL='PJSIP/coordinator@sauti-trunk'
export SAUTI_COORDINATOR_BACKUP_DIAL='PJSIP/backup@sauti-trunk'
export SAUTI_CONSOLE_DEV_AUTH=false
export SAUTI_OIDC_ISSUER='https://idp.example.ug/realms/sauti'
export SAUTI_OIDC_CLIENT_ID=sauti-console
export SAUTI_OIDC_CLIENT_SECRET=not-a-real-secret
export SAUTI_OIDC_REDIRECT_URI='https://console.example.ug/auth/callback'
export SAUTI_OPENBAO_ADDR='https://openbao.sauti.ug:8200'
export SAUTI_OPENBAO_TOKEN='s.lab-not-a-real-token'

refuse_production() {
  local name=$1
  local want=$2
  shift 2
  local bin=bin/$name
  [[ -x $bin ]] || { echo "binary smoke: missing $bin" >&2; exit 1; }
  set +e
  if [[ $name == demo ]]; then
    # The demo also refuses a leftover store DSN. A production start must name
    # SAUTI_ENV, not the laboratory URL that this script sets for the stores.
    env -i PATH="$PATH" HOME="${HOME:-/tmp}" SAUTI_ENV=production \
      timeout 8s "$bin" "$@" >/dev/null 2>"$err"
  else
    timeout 8s "$bin" "$@" >/dev/null 2>"$err"
  fi
  local code=$?
  set -e
  if [[ $code -ne 1 ]]; then
    echo "binary smoke: $name exit $code, want 1: $(tr '\n' ' ' < "$err")" >&2
    exit 1
  fi
  if ! grep -F -q -- "$want" "$err"; then
    echo "binary smoke: $name refused without $(printf %q "$want"): $(tr '\n' ' ' < "$err")" >&2
    exit 1
  fi
}

for dir in cmd/*/; do
  name=$(basename "$dir")
  case $name in
    sautictl) continue ;;
    asr-eval) refuse_production "$name" "production uses the in-country SALT GPU stack" -dir "${TMPDIR:-/tmp}" -language en ;;
    landmark-eval) refuse_production "$name" "production SALT serving stays undeployed" ;;
    intake-gw|console-api|outbox-relay|dispatch-worker)
      refuse_production "$name" "not production ready"
      ;;
    ivr-controller) refuse_production "$name" "recorded prompts" ;;
    *) refuse_production "$name" "production" ;;
  esac
done
echo "binary smoke: built $(find bin -maxdepth 1 -type f | wc -l) commands; production start refused"
