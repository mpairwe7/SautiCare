#!/usr/bin/env bash
# Local synthetic/dev ASR wiring check. Does not compute clinical WER.
# speech_assist stays false. Not a production SALT evaluation (ADR-0053).
set -euo pipefail
cd "$(dirname "$0")/../.."
DIR=${1:-}
if [[ -z "$DIR" ]]; then
  echo "usage: scripts/dev/eval-asr-dev.sh <wav-dir> [en|lg] [--session]" >&2
  exit 1
fi
shift
LANG=en
if [[ "${1:-}" == "en" || "${1:-}" == "lg" ]]; then
  LANG=$1
  shift
fi
echo "DEV wiring check; not a clinical WER."
SAUTI_ENV=${SAUTI_ENV:-dev} SAUTI_ASR_URL=${SAUTI_ASR_URL:-http://127.0.0.1:8178} go run ./cmd/asr-eval -dir "$DIR" -language "$LANG" "$@"
