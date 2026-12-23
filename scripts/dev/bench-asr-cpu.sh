#!/usr/bin/env bash
# CPU inference benchmark for the loopback DEV/TEST ASR sidecar.
# Synthetic audio only. Not a clinical WER and not production SALT capacity.
set -euo pipefail
cd "$(dirname "$0")/../.."
WAV_DIR=${1:-var/asr-bench-wavs}
python3 scripts/dev/synth-asr-wavs.py "$WAV_DIR"
echo "DEV CPU ASR benchmark; synthetic tones/silence only; not a clinical WER."
python3 scripts/dev/bench-asr-cpu.py --wav-dir "$WAV_DIR" "${@:2}"
