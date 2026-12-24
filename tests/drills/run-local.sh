#!/usr/bin/env bash
# Local M7 drill runner. Synthetic / lab only. Does not claim production
# hardware, Patroni switchover, or a Uganda-hosted page.
set -euo pipefail
cd "$(dirname "$0")/../.."
python3 - <<'PY'
from pathlib import Path
rules = Path("build/prometheus/sauti-rules.yml").read_text()
am = Path("build/alertmanager/alertmanager.yml").read_text()
assert "alert: Watchdog" in rules, "Watchdog rule missing"
assert "deadman" in am and "Watchdog" in am, "dead-man route missing"
print("local drill: Watchdog and dead-man route present")
PY
go test -count=1 ./tests/drills/ ./tests/load/
if [[ -n ${SAUTI_AUDIT_DSN:-} && -n ${SAUTI_DEVKEYS_DIR:-} && -n ${SAUTI_WITNESS_DIR:-} ]]; then
  tests/drills/verify-ledger.sh
else
  echo "local drill: ledger verify skipped (set lab SAUTI_AUDIT_DSN, SAUTI_DEVKEYS_DIR, SAUTI_WITNESS_DIR)"
fi
if [[ -n ${SAUTI_DSN:-} ]]; then
  tests/drills/restore-scaffold.sh
else
  echo "local drill: restore scaffold skipped (set lab SAUTI_DSN)"
fi
echo "local/dev drill finished; production hardware was not used"
