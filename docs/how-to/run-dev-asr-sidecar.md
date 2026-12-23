# How to run the development ASR sidecar

**Type:** How-to (Diátaxis) · **Code:** `cmd/asr-sidecar/` · **Decision:** [ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md)

Synthetic audio only. Do not send real caller recordings. `speech_assist` stays false. This sidecar is not production SALT serving.

## 1. Fetch the pinned DEV/TEST weights

```bash
scripts/dev/fetch-asr-dev-model.sh
```

The script uses the `hf` CLI, pins the Hub revision, and checks SHA-256. It does not write tokens into the repository.

## 2. Start the sidecar on loopback

Wiring without `whisper-cli` (stub engine, DEV/TEST only):

```bash
SAUTI_ENV=dev SAUTI_ASR_ENGINE=stub go run ./cmd/asr-sidecar
```

CPU transcription with a local whisper.cpp binary:

```bash
SAUTI_ENV=dev SAUTI_ASR_ENGINE=whisper SAUTI_ASR_WHISPER_BIN=whisper-cli go run ./cmd/asr-sidecar
```

Health and unlabeled DEV metrics:

```bash
curl -sS http://127.0.0.1:8178/healthz
curl -sS http://127.0.0.1:8178/metrics
```

The process refuses `SAUTI_ENV=production`, refuses a non-loopback bind, refuses reserved ports 8081, 8082, 8003, 18001 and 8090, warms up before `/healthz` is ready, and refuses to download a missing model. Language must be `en` or `lg`. Landmark WAVE audio longer than 8 s is refused.

To check wiring on synthetic WAVE files, see [Evaluate DEV ASR wiring](eval-dev-asr.md). To measure CPU latency, see [Benchmark DEV ASR on CPU](bench-dev-asr-cpu.md).

## 3. What this does not do

- It does not enable live IVR recording ([ADR-0023](../adr/ADR-0023-ivr-through-in-house-ari-client.md)).
- It does not turn `speech_assist` on.
- It does not call SSRA-CX, Cloudflare, Gemini, or the host llama-server on 8081/8082.
- It does not evaluate Luganda WER.
