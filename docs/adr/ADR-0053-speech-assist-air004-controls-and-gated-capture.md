---
status: accepted
date: 2026-12-23
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0023; ADR-0052; AIR-004; NIST AI RMF 1.0 and NIST AI 600-1; ISO/IEC 42001; WHO SMART Guidelines; OWASP Top 10 for LLM Applications 2026 LLM07 claim-check-act; Frontiers in Digital Health 2026 voice-first safety framework
informed: Principal Investigator, Data Protection Officer, Medical Director
---
# ADR-0053: Speech-assist AIR-004 controls, independent speech budget, and gated capture

## Context and Problem Statement

ADR-0052 added a loopback DEV/TEST ASR sidecar and kept `speech_assist` false. The remaining audit gaps were operational: AIR-004 existed as policy text, speech had no deadline or circuit breaker of its own, transcripts were not bound to the caller ward gazetteer, auto language detect was possible, landmark audio was unbounded, the sidecar became ready before warm-up, and IVR recording remained forbidden with no synthetic capture path for the assist state machine.

Live caller recording still needs an ethics amendment, a DPIA update, P0 hosting, and a clinical WER study. Those gates stay closed.

## Decision Drivers

* Keypad Tool 1 stays required; ASR is optional landmark assist
* Speech failure must fall to the keypad, then the existing coordinator fail-safe
* Speech health must not mark the voice line or dispatch unready
* A transcript is a claim; gazetteer match, read-back and keypad confirmation are the check before any location act (OWASP LLM07:2026 claim-check-act)
* 2026 healthcare voice-safety reviews require human confirmation; aggregate WER is not a deployment gate
* ADR-0023 still forbids ARI recording of live callers
* `speech_assist` stays false

## Considered Options

* Enable live IVR recording behind `speech_assist` alone
* Keep AIR-004 as documentation only
* Implement AIR-004 in `internal/assist/`, keep ARI unable to record, and allow synthetic/dev capture only

## Decision Outcome

Chosen option: **implement the AIR-004 controls and a synthetic capture path; keep live recording ethics-blocked.**

1. **AIR-004 in code.** The assist session in `internal/assist/` captures a landmark only, reads the gazetteer name back, requires keypad confirmation (`1`), falls back to the keypad after two failures, discards audio in memory, and never decides severity or dispatch. Disclosure that an automated system is listening is returned only while the session is enabled.
2. **Gazetteer bound.** Matching uses `location.File.MatchInWard`. A transcript that does not match the caller ward is not a location. Free text is never dispatched.
3. **Language.** Only `en` or `lg` is accepted. Empty and `auto` are refused at the gate, the client, the sidecar, and whisper.cpp (`-l` is always set).
4. **Speech budget.** Speech uses an 8 s deadline, a circuit breaker, busy reject, and `/speechz`. These do not sit inside the 3 s ARI operation budget and do not join ivr-controller `/readyz`.
5. **Sidecar robustness.** Landmark WAVE audio is capped at 8 s. The sidecar warms up before `/healthz` is ready. The client refuses reserved ports and a loopback listener whose identity is not DEV/TEST SautiCare ASR. Runtime never downloads weights.
6. **Capture.** Synthetic/dev WAVE files may drive the assist session while `speech_assist` is false. Live caller capture requires `speech_assist` true **and** `assist.EthicsAmendment` true. Both stay false. The ARI client still has no record method (`TestNoRecordingEndpointsUsed`).
7. **Evaluation.** `cmd/asr-eval/` reports wiring matches on synthetic audio. It does not invent clinical WER numbers. The DEV GGUF cannot stand in for Luganda WER.
8. **Production identity.** Unchanged: Sunbird `asr-whisper-large-v3-salt` at revision `0f597078d4a057f164403aac9e79943703013346`. The DEV artifact remains OpenAI Whisper tiny via whisper.cpp, not SALT and not SSRA-CX.

### Consequences

* Good: AIR-004 is testable with synthetic audio; keypad and coordinator fail-safes stay intact; live callers are not recorded.
* Bad: live speech assist remains unavailable until ethics, recording design, P0 hosting and a clinical evaluation close.
* Neutral: turning `speech_assist` on in a local flags copy still cannot start the live IVR speech path.

### Confirmation

`internal/assist/session_test.go::TestOfferReadsBackGazetteerMatch`, `::TestTwoFailuresFallBackToKeypad`, `::TestASRDownFallsToKeypad`, `::TestLiveCaptureBlockedWhileEthicsClosed`, `::TestDisclosureWhenFlagOn`; `internal/assist/capture_test.go::TestLiveCaptureRefusedWithoutEthics`; `internal/location/wardmatch_test.go::TestMatchInWardStaysInsideCallerWard`; `internal/platform/asr/sidecar_test.go::TestSidecarRefusesAutoLanguageAndLongAudio`, `::TestHealthUnreadyUntilWarmup`; `internal/platform/asr/client_test.go::TestClientReadyRefusesForeignIdentity`, `::TestBreakerOpensAfterFailures`, `::TestSpeechTimeoutExceedsARIBudget`; `internal/platform/ivr/speech_test.go::TestSpeechASRDownFallsToKeypad`; `cmd/ivr-controller/main_test.go::TestReadinessOmitsSpeechAssist`; `cmd/asr-eval/main_test.go::TestEvalRefusesAutoLanguage`; `internal/platform/ari/client_test.go::TestNoRecordingEndpointsUsed`; `internal/config/config_test.go::TestLoadRepoConfigDefaults`.
