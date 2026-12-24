#!/usr/bin/env bash
# Local ledger verification scaffold. Synthetic / lab stores only.
# This script does not claim a restore drill ran on production hardware.
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${SAUTI_AUDIT_DSN:?set SAUTI_AUDIT_DSN to a lab audit_reader DSN}"
: "${SAUTI_DEVKEYS_DIR:?set SAUTI_DEVKEYS_DIR}"
: "${SAUTI_WITNESS_DIR:?set SAUTI_WITNESS_DIR}"
go run ./cmd/sautictl verify-ledger --dsn "$SAUTI_AUDIT_DSN" --devkeys-dir "$SAUTI_DEVKEYS_DIR" --witness-dir "$SAUTI_WITNESS_DIR"
