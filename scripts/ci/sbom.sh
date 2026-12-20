#!/usr/bin/env bash
# CycloneDX SBOM of the shipped Go module and coordinator console (Build Prompt §17).
# Spec 1.6 is ECMA-424; 1.7 is available and noted in ADR-0015.
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p dist
go tool -modfile=build/tools.mod cyclonedx-gomod mod -licenses -json \
  -output-version 1.6 -output dist/sbom.cdx.json .
echo "SBOM (Go): dist/sbom.cdx.json ($(wc -c < dist/sbom.cdx.json) bytes)"
scripts/tools/install-scanners.sh >/dev/null
rc=0
bin/osv-scanner scan source --lockfile=web/console/pnpm-lock.yaml \
  --all-packages --format=cyclonedx-1-6 --output-file=dist/sbom-console.cdx.json || rc=$?
if [ "$rc" -ne 0 ] && [ "$rc" -ne 1 ]; then
  exit "$rc"
fi
test -s dist/sbom-console.cdx.json
echo "SBOM (Console): dist/sbom-console.cdx.json ($(wc -c < dist/sbom-console.cdx.json) bytes)"
