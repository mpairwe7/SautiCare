#!/usr/bin/env bash
# Local M7 load scaffold. Synthetic data only. Does not drive live telephony.
set -euo pipefail
cd "$(dirname "$0")/../.."
go test -count=1 ./tests/load/
echo "load scaffold: named budget 200 sessions / 50 incidents; k6 against simulators is the next lab run"
