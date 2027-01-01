# How to evaluate development ASR wiring

**Type:** How-to (Diátaxis) · **Code:** `cmd/asr-eval/` · **Decision:** [ADR-0053](../adr/ADR-0053-speech-assist-air004-controls-and-gated-capture.md), [ADR-0054](../adr/ADR-0054-dev-cpu-asr-inference-benchmark.md)

This harness checks that the loopback sidecar can transcribe synthetic or development WAVE files. It does not measure clinical word error rate and it does not use live caller audio.

## 1. Start the sidecar

Follow [Run the development ASR sidecar](run-dev-asr-sidecar.md).

## 2. Run the harness

```bash
python3 scripts/dev/synth-asr-wavs.py var/asr-bench-wavs
scripts/dev/eval-asr-dev.sh var/asr-bench-wavs en
scripts/dev/eval-asr-dev.sh var/asr-bench-wavs en --session
```

`SAUTI_ENV` must be `dev` or `test`. The script sets `dev` when the variable is unset. `-language` must be `en` or `lg`. Auto-detect is refused. `--session` drives the DEV synthetic AIR-004 path while `speech_assist` stays false. Each WAVE file opens a new session, so failure counts do not leak across files. Tone transcripts such as `[MUSIC PLAYING]` do not match a ward landmark, so the first unmatched offer reports retry (`kind=3`) rather than a read-back.

## 3. What the output means

Without `--session`, the command prints one line per WAVE file and a matched count. That count is a wiring check against an optional `-expect` substring. With `--session`, a match means a gazetteer read-back, not a free-text location. Neither count is a Luganda WER, a SALT evaluation, or a deployment threshold.

On 2026-12-23, the six synthetic files transcribed (silence `you`, tones as whistling/music) and the session path recorded unmatched retries because those transcripts are not landmarks. CPU latency for the same sidecar is in [Benchmark DEV ASR on CPU](bench-dev-asr-cpu.md).

## 4. What this does not do

- It does not turn `speech_assist` on.
- It does not record live callers ([ADR-0023](../adr/ADR-0023-ivr-through-in-house-ari-client.md)).
- It does not call SSRA-CX.
