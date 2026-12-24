#!/usr/bin/env bash
# Nightly vulnerability, longer fuzz and verifier scaffolding. Lab only.
set -euo pipefail
cd "$(dirname "$0")/../.."
scripts/ci/vuln.sh
FUZZTIME=${FUZZTIME:-2m} scripts/ci/fuzz-smoke.sh
go test -count=1 ./internal/audit/ ./tests/drills/ ./tests/load/
echo "nightly: vuln, fuzz and verifier scaffolding finished; production drills were not run"
