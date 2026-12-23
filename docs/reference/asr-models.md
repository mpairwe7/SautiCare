# ASR model pins

**Type:** Reference (Diátaxis) · **Decision:** [ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md) · **Pins in code:** `internal/platform/asr/pins.go`, `config/asr-dev.yaml`

SSRA-CX model-routing artifacts are not the SautiCare production stack. SautiCare does not call SSRA-CX APIs.

## Production (recommended; flagged off)

| Field | Value |
|---|---|
| Identity | Sunbird `asr-whisper-large-v3-salt` |
| Hub revision | `0f597078d4a057f164403aac9e79943703013346` |
| Format | F32 safetensors (gated). No official GGUF |
| Serving | GPU in Uganda; SHA/revision pin; no foreign fallback |
| Use | landmark only, ward-gazetteer match, read-back, keypad confirmation; audio in memory then discard |
| Flag | `speech_assist: false` until an ethics amendment and DPIA update |
| Live capture | blocked while `speech_assist` is false and while `assist.EthicsAmendment` is false (ADR-0053) |

A later PI-approved ASR may replace SALT only by changing the model card, AIBOM and this pin together. GGUF is not a production format unless independently evaluated.

## Development and testing

| Field | Value |
|---|---|
| Identity | DEV/TEST whisper.cpp quantization of OpenAI Whisper tiny; **not SALT** |
| Repo | `ggerganov/whisper.cpp` |
| Revision | `5359861c739e955e79d9a303bcbc70fb988958b1` |
| File | `ggml-tiny-q5_1.bin` |
| Quantization | q5_1 (whisper.cpp ggml/GGUF-family) |
| Size | 32 152 673 bytes |
| SHA-256 | `818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7` |
| Optional larger DEV pack | `ggml-base-q5_1.bin`, SHA-256 `422f1ae452ade6f30a004d7e5c6a43195e4433bc370bf23fac9cc591f01a8898` |
| Sidecar | `cmd/asr-sidecar` on `127.0.0.1:8178` |
| Audio | synthetic only |

Fetch: `scripts/dev/fetch-asr-dev-model.sh`. Runtime never downloads weights (`local_files_only`). Sidecar `/metrics` exposes unlabeled `sauti_asr_dev_*` counters and a duration histogram.

## CPU inference benchmark (2026-12-23, ADR-0054)

This is not a clinical WER and not a Luganda evaluation. Method: [Benchmark DEV ASR on CPU](../how-to/bench-dev-asr-cpu.md). Hardware: 13th Gen Intel Core i7-1355U, 10 cores / 12 threads, 15 GiB RAM.

| Measure | Result |
|---|---|
| Warmup | 3 requests, HTTP 200, about 1.16 s |
| 0.2 s tone latency | n=30; p50 1.149 s; p95 1.187 s; mean 1.155 s |
| Clip latency | 1–8 s tones n=12 each; p50 between 1.090 s and 1.221 s |
| Sequential throughput | 20 × 2 s tones; 0.850 req/s |
| Busy | 8/8 concurrent pairs returned one 200 and one 503 |
| Timeout | 5/5 requests to a 150 ms sidecar returned 504 at p50 0.157 s |
| Limits | synthetic audio only; DEV tiny quantization; one workstation |

DEV-activated: sidecar, synthetic eval, synthetic AIR-004 session. Production-gated: `speech_assist: false`, live capture, SALT serving.
