#!/usr/bin/env bash
# Fetch the pinned DEV/TEST whisper.cpp quantization into the local HF cache
# and copy it to var/asr-models/. Never writes secrets. Not a production
# SALT download (ADR-0052).
set -euo pipefail
cd "$(dirname "$0")/../.."

REPO="ggerganov/whisper.cpp"
REV="5359861c739e955e79d9a303bcbc70fb988958b1"
FILE="ggml-tiny-q5_1.bin"
SHA="818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7"
DEST_DIR="var/asr-models"
DEST="$DEST_DIR/$FILE"

if ! command -v hf >/dev/null 2>&1; then
  echo "hf CLI is required (https://huggingface.co/docs/huggingface_hub/guides/cli)" >&2
  exit 1
fi

mkdir -p "$DEST_DIR"
# Public MIT weights: do not pass a token on the command line.
hf download "$REPO" "$FILE" --revision "$REV" --local-dir "$DEST_DIR"

if [[ ! -f "$DEST" ]]; then
  echo "download did not produce $DEST" >&2
  exit 1
fi

got=$(sha256sum "$DEST" | awk '{print $1}')
if [[ "$got" != "$SHA" ]]; then
  echo "sha256 mismatch for $DEST: got $got want $SHA" >&2
  exit 1
fi
echo "pinned DEV/TEST model ready: $DEST"
echo "identity: whisper.cpp tiny q5_1, NOT Sunbird asr-whisper-large-v3-salt"
