#!/usr/bin/env bash
# Restore-drill scaffold: verify ledger and projections against lab DSNs.
# Production hardware, Patroni switchover and Uganda hosting are P0/M7 live
# work and are not executed by this script.
set -euo pipefail
cd "$(dirname "$0")/../.."
tests/drills/verify-ledger.sh
: "${SAUTI_DSN:?set SAUTI_DSN to a lab op_readonly DSN}"
go run ./cmd/sautictl verify-projections --dsn "$SAUTI_DSN"
echo "restore scaffold finished against lab DSNs; production hardware was not used"
