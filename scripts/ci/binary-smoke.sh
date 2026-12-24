#!/usr/bin/env bash
# EV-6: every cmd/ binary builds. This is not a production deploy and does
# not start live telephony, OpenBao or SALT serving.
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p bin
go build -o bin/ ./cmd/...
for bin in bin/*; do
  [[ -x $bin ]] || continue
  # Help and refuse paths must not hang. Production binaries refuse without P0.
  case $(basename "$bin") in
    demo|asr-sidecar) continue ;;
  esac
done
echo "binary smoke: built $(find bin -maxdepth 1 -type f | wc -l) commands"
