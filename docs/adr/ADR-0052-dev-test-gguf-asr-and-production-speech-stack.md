---
status: accepted
date: 2026-12-23
decision-makers: Sauti engineering (repository owner)
consulted: architecture audit of speech assist; ADR-0023; ADR-0039; SSRA-CX ADR-033 and ADR-034 (serving patterns only)
informed: Principal Investigator, Data Protection Officer, Medical Director
---
# ADR-0052: Development GGUF ASR sidecar, and the production speech-assist stack

## Context and Problem Statement

P2 speech assist is flagged off (`speech_assist: false`). The model card and AIBOM name Sunbird `asr-whisper-large-v3-salt`. The IVR ARI client cannot record (ADR-0023). An architecture audit found no ASR client in SautiCare, and found that SSRA-CX serves a different ASR artifact (`Sunbird/faster-whisper-51-african-languages`) with Cloudflare and Gemini fallbacks that would violate SautiCare residency rule 3.1 / AIR-005.

Developers still need a local, CPU, quantized path to prove wiring with synthetic audio. Production needs a documented in-country stack that does not silently swap model identity.

## Decision Drivers

* Keep the production model-card identity: Sunbird SALT, not a DEV GGUF and not an SSRA-CX model
* No official SALT GGUF exists; inventing one would falsify the production identity
* Keypad Tool 1 stays required; ASR is optional landmark assist and never decides severity or dispatch
* No foreign speech or LLM fallback; no LLM on the triage or dispatch path
* Live caller recording needs an ethics amendment and an IVR recording design that does not exist yet
* Loopback, local files only, health check, timeout, busy reject, no cloud fallback (SSRA-CX sidecar pattern, without SSRA-CX APIs)

## Considered Options

* Call SSRA-CX `/v1/voice/asr` or ports 8003 / 18001 / 8090
* Convert SALT safetensors to GGUF in this change and treat the conversion as production
* Serve a clearly labeled whisper.cpp DEV/TEST quantization on loopback, keep SALT as the production identity
* Point SautiCare at the host llama-server processes on 8081 / 8082

## Decision Outcome

Chosen option: **a loopback DEV/TEST sidecar with a pinned whisper.cpp quantization, and a documented production stack that stays on approved SALT (or a later PI-approved artifact).**

1. **No official SALT GGUF.** `Sunbird/asr-whisper-large-v3-salt` at revision `0f597078d4a057f164403aac9e79943703013346` publishes gated F32 safetensors only. This change does not convert those weights and does not rename a generic Whisper GGUF as SALT.
2. **DEV/TEST artifact.** CPU local ASR uses `ggerganov/whisper.cpp` revision `5359861c739e955e79d9a303bcbc70fb988958b1`, file `ggml-tiny-q5_1.bin`, SHA-256 `818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7` (32 152 673 bytes, q5_1). These files are whisper.cpp ggml/GGUF-family quantized weights. They are OpenAI Whisper tiny, not Ugandan SALT, and not SSRA `faster-whisper-51-african-languages`. Optional larger DEV pack: `ggml-base-q5_1.bin` SHA-256 `422f1ae452ade6f30a004d7e5c6a43195e4433bc370bf23fac9cc591f01a8898`.
3. **Sidecar.** `cmd/asr-sidecar` binds `127.0.0.1:8178`, verifies the local file hash (`local_files_only`), exposes `/healthz`, times out, rejects a concurrent request with 503 busy, accepts synthetic audio only, and has no cloud fallback. Production `SAUTI_ENV` refuses to start it. Ports 8081, 8082, 8003, 18001 and 8090 are refused.
4. **Port and flag.** `internal/assist` is the port. `internal/platform/asr` is the adapter. `wiring.BuildSpeechAssist` is inert while `speech_assist` is false. `speech_assist` stays false. ivr-controller reads the flag and refuses live speech assist even if the flag is turned on, because the ARI client still cannot record.
5. **Production stack (not built here).** In-country GPU; approved SALT or a later PI-approved ASR; SHA/revision pin; no GGUF unless independently evaluated; no foreign fallback; landmark only, read-back, keypad confirmation; audio in memory then discard. SSRA-CX models are not the SautiCare production stack. SautiCare does not put an LLM on the triage or dispatch path.
6. **SSRA-CX.** Serving patterns (loopback sidecar, busy reject, offline cache) may be reused. SautiCare does not call SSRA-CX APIs.

### Consequences

* Good: developers can prove ASR wiring on CPU with a pinned, labeled artifact; production identity stays auditable.
* Good: flag-off tests and archcheck R5 keep speech assist away from triage.
* Bad: the DEV GGUF cannot stand in for Luganda WER or for production readiness.
* Neutral: live IVR speech remains blocked on ethics, recording, WER evaluation and P0 hosting.

### Confirmation

`internal/assist/assist_test.go::TestFlagOffNeverCallsInner`; `internal/platform/wiring/assist_test.go::TestBuildSpeechAssistFlagOffIsInert`; `internal/platform/asr/client_test.go::TestNewClientRefusesNonLoopbackAndReservedPorts`; `internal/platform/asr/sidecar_test.go::TestSidecarHealthAndTranscribe`, `::TestSidecarBusyAndTimeout`; `cmd/asr-sidecar/main_test.go::TestSidecarRefusesProduction`; `internal/config/config_test.go::TestLoadRepoConfigDefaults`; `tools/archcheck/check_test.go::TestOnlyIntakeWiringAndSautictlImportTriage`; `internal/platform/ari/client_test.go::TestNoRecordingEndpointsUsed`.
