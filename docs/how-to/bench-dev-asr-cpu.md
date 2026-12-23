# How to benchmark DEV ASR on CPU

**Type:** How-to (Diátaxis) · **Code:** `scripts/dev/bench-asr-cpu.py` · **Decision:** [ADR-0054](../adr/ADR-0054-dev-cpu-asr-inference-benchmark.md)

This harness measures CPU inference of the loopback DEV/TEST sidecar on synthetic WAVE files. It does not measure clinical word error rate, Luganda accuracy, or production SALT capacity.

## 1. Start the sidecars

Follow [Run the development ASR sidecar](run-dev-asr-sidecar.md). For the timeout case, start a second loopback sidecar with a short request deadline, for example `127.0.0.1:8179` and `SAUTI_ASR_TIMEOUT=150ms`. Warm-up still uses at least the default 8 s budget.

## 2. Run the benchmark

```bash
`scripts/dev/bench-asr-cpu.sh` var/asr-bench-wavs --timeout-url http://127.0.0.1:8179 --latency-n 30 --clip-n 12
```

The wrapper writes the synthetic WAVE files, then prints warmup, p50/p95 latency, sequential throughput, concurrent busy/503, timeout codes, and process RSS.

## 3. 2026-12-23 local result

Hardware: 13th Gen Intel Core i7-1355U, 10 cores / 12 threads, 15 GiB RAM, Linux 6.12. Model pin: `ggml-tiny-q5_1.bin` SHA-256 `818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7`. Engine: local whisper.cpp. Main sidecar timeout 20 s. Timeout sidecar 150 ms.

| Case | Samples | Result |
|---|---|---|
| Warmup | 3 × 0.2 s tone | HTTP 200; about 1.16 s each |
| Latency, 0.2 s tone | 30 | p50 1.149 s, p95 1.187 s, mean 1.155 s |
| Latency, 1 s / 2 s / 4 s / 8 s tones | 12 each | p50 1.149 / 1.173 / 1.090 / 1.221 s; p95 1.162 / 1.199 / 1.115 / 1.236 s |
| Latency, 0.2 s silence | 8 | p50 1.019 s, p95 1.027 s |
| Throughput, sequential 2 s tone | 20 | 20 ok in 23.54 s (0.850 req/s) |
| Busy reject | 8 concurrent pairs | 8 × HTTP 200 and 8 × HTTP 503 |
| Timeout on 8179 | 5 × 2 s tone | 5 × HTTP 504; p50 0.157 s |
| Memory | sidecar RSS 16 544 KiB; peak `whisper-cli` RSS 132 788 KiB | recorded after the timed cases |

Limits: synthetic tones and silence only; one CPU; DEV tiny quantization; not a clinical WER; not Luganda; not SALT; not a concurrency target beyond the single-flight busy reject.

## 4. What this does not do

- It does not turn `speech_assist` on.
- It does not record live callers.
- It does not call SSRA-CX or ports 8081/8082.
- It does not replace [Evaluate DEV ASR wiring](eval-dev-asr.md).
