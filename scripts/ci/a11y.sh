#!/usr/bin/env bash
# Playwright + axe WCAG 2.2 AA against a local console-api. No live telephony.
# Binds 127.0.0.1:7861 so host ports 8081/8082 stay unused.
set -euo pipefail
cd "$(dirname "$0")/../.."

: "${SAUTI_TEST_PG_DSN:?SAUTI_TEST_PG_DSN is required}"
# Shared servers still require an agreed role password. The CI a11y job
# owns a throwaway cluster, so it mints one here instead of committing a
# password-shaped workflow value.
if [[ -z ${SAUTI_TEST_ROLE_PASSWORD:-} ]]; then
  if [[ ${GITHUB_ACTIONS:-} == true ]]; then
    SAUTI_TEST_ROLE_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_hex(24))')
    export SAUTI_TEST_ROLE_PASSWORD
  else
    echo "SAUTI_TEST_ROLE_PASSWORD is required" >&2
    exit 1
  fi
fi
: "${SAUTI_TEST_ROLE_PASSWORD:?SAUTI_TEST_ROLE_PASSWORD is required}"

export SAUTI_ENV=dev
export SAUTI_DEV_DB_PASSWORD="$SAUTI_TEST_ROLE_PASSWORD"
export SAUTI_CONFIG_DIR=config
suffix=${SAUTI_A11Y_SUFFIX:-a11y}
go run ./cmd/sautictl dev-bootstrap --admin-dsn "$SAUTI_TEST_PG_DSN" --suffix "$suffix" --migrate
go run ./cmd/sautictl gazetteer load --file config/gated/gazetteer.yaml \
  --dsn "$(python3 - "$SAUTI_TEST_PG_DSN" "$suffix" "$SAUTI_TEST_ROLE_PASSWORD" <<'PY'
import sys, urllib.parse
admin, suffix, password = sys.argv[1:]
u = urllib.parse.urlparse(admin)
print(urllib.parse.urlunparse(u._replace(netloc=f"op_owner:{password}@{u.hostname}:{u.port or 5432}", path=f"/sauti_operational{suffix}")))
PY
)"

keys=$(mktemp -d)
trap 'rm -rf "$keys"; if [[ -n ${api_pid:-} ]]; then kill "$api_pid" 2>/dev/null || true; fi' EXIT
go run ./cmd/sautictl dev-keygen --dir "$keys"

hostport=$(python3 - "$SAUTI_TEST_PG_DSN" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
print(f"{u.hostname}:{u.port or 5432}")
PY
)
pass="$SAUTI_TEST_ROLE_PASSWORD"
export SAUTI_OP_DSN="postgres://op_console:${pass}@${hostport}/sauti_operational${suffix}?sslmode=disable"
export SAUTI_OP_SESSION_DSN="postgres://op_session:${pass}@${hostport}/sauti_operational${suffix}?sslmode=disable"
export SAUTI_OP_READONLY_DSN="postgres://op_readonly:${pass}@${hostport}/sauti_operational${suffix}?sslmode=disable"
export SAUTI_DEVKEYS_DIR="$keys"
export SAUTI_HTTP_ADDR=127.0.0.1:7861
export SAUTI_ADMIN_ADDR=127.0.0.1:9104
export SAUTI_CONSOLE_DEV_AUTH=true
export SAUTI_CONSOLE_WEB_DIR=web/console/dist

if [ "${SAUTI_SKIP_PNPM_INSTALL:-0}" != "1" ]; then
  pnpm --dir web/console install --frozen-lockfile --ignore-scripts
fi
pnpm --dir web/console build
pnpm --dir web/console exec playwright install --with-deps chromium

go run ./cmd/console-api &
api_pid=$!
for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:7861/" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
curl -fsS "http://127.0.0.1:7861/" >/dev/null

CONSOLE_E2E_URL=http://127.0.0.1:7861 pnpm --dir web/console test:e2e
