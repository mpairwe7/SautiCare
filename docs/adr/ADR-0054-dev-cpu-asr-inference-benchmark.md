---
status: accepted
date: 2026-12-23
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0052; ADR-0053; NIST AI RMF 1.0 MEASURE function
informed: Principal Investigator, Data Protection Officer, Medical Director
---
# ADR-0054: CPU inference benchmark for the DEV/TEST ASR sidecar

## Context and Problem Statement

ADR-0052 pinned a loopback whisper.cpp quantization for local wiring. ADR-0053 added AIR-004 controls and a synthetic capture path. Developers still needed measured CPU latency, throughput, busy reject and timeout behaviour on that pinned artifact. Those numbers are engineering limits of the DEV sidecar on one workstation. They are not a clinical word-error rate, not a Luganda evaluation, and not production SALT capacity.

## Decision Drivers

* Keep the production identity on approved SALT; the DEV GGUF stays labeled as OpenAI Whisper tiny
* Measure only synthetic tones and silence; never live caller audio
* Report warmup, p50/p95, throughput, busy/503, timeout, hardware and sample counts
* `speech_assist` stays false; live capture stays ethics-blocked
* Do not invent a WER from synthetic tones

## Considered Options

* Treat a successful transcribe of synthetic tones as a Luganda or clinical WER
* Skip CPU measurement and document only unit tests
* Record a local CPU inference benchmark of the pinned DEV GGUF, with explicit limits

## Decision Outcome

Chosen option: **a local CPU inference benchmark of the pinned DEV/TEST sidecar, recorded with hardware, method, pins and limits.**

1. **Method.** `scripts/dev/synth-asr-wavs.py` writes synthetic WAVE files. `scripts/dev/bench-asr-cpu.py` warms the sidecar, then measures sequential latency, clip-length latency, sequential throughput, concurrent busy/503, and timeout against a second sidecar with a short request deadline. The harness refuses a listener whose `/healthz` role is not `dev-test-asr`.
2. **Pins.** `ggerganov/whisper.cpp` revision `5359861c739e955e79d9a303bcbc70fb988958b1`, file `ggml-tiny-q5_1.bin`, SHA-256 `818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7`.
3. **2026-12-23 run.** One workstation: 13th Gen Intel Core i7-1355U, 10 cores / 12 threads, 15 GiB RAM, Linux 6.12. Sidecar `127.0.0.1:8178`, whisper engine, request timeout 20 s. Timeout sidecar `127.0.0.1:8179`, request timeout 150 ms. Wall time 137 s. Results live in [ASR model pins](../reference/asr-models.md) and [How to benchmark DEV ASR on CPU](../how-to/bench-dev-asr-cpu.md).
4. **DEV-activated flows.** Loopback sidecar, synthetic transcription, `cmd/asr-eval` wiring, and the synthetic AIR-004 session (`--session`) may run while `speech_assist` stays false. Local console development sign-in may run on a free loopback port.
5. **Production-gated flows.** `speech_assist: false`. Live caller recording stays blocked (`assist.EthicsAmendment` false; ARI still cannot record). Production SALT GPU serving is not deployed. Ports 8081, 8082 and SSRA-CX APIs stay unused.

### Consequences

* Good: operators can see CPU latency and fail-closed busy/timeout behaviour of the DEV sidecar.
* Good: the numbers cannot be mistaken for a clinical WER or for SALT capacity.
* Bad: a later machine, model pack or whisper.cpp build can move the latencies; re-run the harness after such a change.
* Neutral: 4 s tone clips can land slightly faster than 0.2 s clips on this CPU; the harness records that variance instead of smoothing it.

### Confirmation

`internal/platform/asr/sidecar_test.go::TestSidecarBusyAndTimeout`, `::TestWarmupSucceedsWhenRequestTimeoutIsShort`, `::TestSidecarDurationHistogramRecordsSeconds`; `internal/assist/session_test.go::TestDevSyntheticSessionRunsWhileFlagOff`, `::TestDevSyntheticStillBlocksLiveCapture`; `internal/platform/wiring/assist_test.go::TestBuildDevSyntheticSpeechSessionIgnoresSpeechAssistFlag`; `cmd/asr-eval/main_test.go::TestEvalSessionRefusesProduction`; `internal/config/config_test.go::TestLoadRepoConfigDefaults`.
