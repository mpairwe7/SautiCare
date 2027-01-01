#!/usr/bin/env bash
# Unit tests (no build tags). The race detector needs cgo. CI sets
# CGO_ENABLED=1. A run without it fails, so a missing detector cannot pass.
set -euo pipefail
cd "$(dirname "$0")/../.."
if [ "$(go env CGO_ENABLED)" != "1" ]; then
  echo "unit tests: CGO_ENABLED must be 1 so the race detector runs" >&2
  exit 1
fi
go test -race -shuffle=on -count=1 ./...
