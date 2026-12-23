# Model Card: Sauti Dispatch decision logic

**Type:** Reference · **Last updated:** 2026-12-23 (DEV CPU ASR benchmark, ADR-0054) · **Owner:** Medical Director (clinical lead of record) with the PI
**Format:** Model Cards for Model Reporting (Mitchell et al., 2019), adapted for deterministic clinical decision logic. Supports ISO/IEC 42001 §7.5, the NIST AI RMF MAP function, and EU AI Act Art. 11 documentation practice. Risk register: `governance/ai_risk_manifest.yaml`.

## 1. Summary

In the pilot, **no machine-learning model makes or influences a dispatch decision** (Build Prompt rule 3.3). The decision logic is:

| Component | Kind | Status (M0) |
|---|---|---|
| Tool 1 triage decision table | deterministic ordered table, CEL conditions, ML-DSA-65 signed, totality-checked (`triage-rules/tool1.yaml`, ADR-0019) | **built (M1)**; input lists are placeholders until Tool 1; dev-signed, `protocol_status: pending` (production refuses) |
| Responder ranking | deterministic: zone distance, then response history (smoothed accept rate over 90 days), then least recently dispatched (decision 4 default, gated); the responder ID breaks ties; version stamped on every fact the planner decides (alerts, acceptances, declines, lapses, stand-downs, forwards, dispatch escalations), not on acknowledgements, forward timeouts or caller notices | active (M2, `internal/dispatch`, [ADR-0024](adr/ADR-0024-dispatch-planners-and-postgresql-scheduler.md)) |
| Sunbird `asr-whisper-large-v3-salt` speech assist | machine-learning model, self-hosted in Uganda | **flagged off** (`speech_assist: false`) |
| whisper.cpp `ggml-tiny-q5_1` DEV/TEST ASR | quantized CPU model for local wiring only | development and testing; not a production identity |
| Reinforcement-learning dispatcher | machine-learning model | not built: post-study only |

## 2. Intended use

- **Triage.** Classify a reported emergency as red, yellow or green from the caller's Tool 1 answers, anchored to the WHO Community First Aid Response guidance and authored by the emergency-medicine co-investigators.
- **Rules from the protocol, as described in Engineering Guide §5:**
  - **Red** if the immediate-danger check (screen 2) or the category danger question (screen 5) is yes.
  - **Yellow** if screen 2 is "I do not know" and screen 5 is no, or if the category is poisoning or snake bite and screen 5 is no.
  - **Green** otherwise.

  The exact wording and categories come from Tool 1, which is not yet received; the configuration stays `protocol_status: pending` until then.
- **Out of scope.** Diagnosis, treatment advice beyond the Tool 1 first-aid line, and any decision by a model.

## 3. Safety properties (enforced, tested)

- **Severity can never be lowered.** This is enforced by the Go reducer and the SQL write path, and tested over every pair of severities for both events that set one: a classification may keep or raise the severity, `severity_raised` must raise it (`internal/incident/fold_test.go::TestNoEventLowersSeverity`, `internal/platform/pg/opstore/opstore_integration_test.go::TestAppendRejectsEverySeverityLowering`). A fuzz target and its generated form over 20 000 event histories check that no accepted event lowers it (`internal/incident/fuzz_test.go::TestFoldSeverityNeverFallsProperty`). The fold refuses every payload the SQL refuses that the fold can see, and the reverse. One check is the SQL's alone: a `severity_raised` from an absorbed call is compared with that call's stored severity, which the fold does not hold, so only the SQL refuses a raise below it (`internal/platform/pg/opstore/tool1_integration_test.go::TestFoldRejectsWhatSQLRejects`, `::TestSQLRejectsWhatFoldRejects`). These tests kill the audit's three mutants that let a severity drop one step ([ADR-0043](adr/ADR-0043-approved-bundle-and-logic-version.md)). A merge of duplicate calls never lowers it either: the surviving incident takes the higher severity of any call it absorbs, and its escalation (`internal/platform/pg/opstore/dedup_integration_test.go::TestMergeCarriesSeverityAndEscalation`).
- **Every classification records the logic version** of the bundle that made it, `<version>+sha256:<12 hex>` of the bundle's bytes. A classification without one is refused by the fold and by a trigger on the event log, migration 0039 (`internal/incident/fold_test.go::TestApplyRequiresLogicVersionOnClassification`, `internal/platform/pg/opstore/opstore_integration_test.go::TestAppendRequiresLogicVersionOnClassification`). The logic version covers the rules only. It does not cover the configuration fingerprint, which is stamped on the dispatch facts ([ADR-0014](adr/ADR-0014-configuration-and-amendment-gate.md)), or the Tool 1 catalogue that maps screens to codes (audit V-06, EV-4).
- **A rule error is treated as red, flagged `triage_rule_error` and escalated** (Build Prompt §14). An answer outside the declared domain, for any of the four inputs at any point of the domain, is red with a rule error (`internal/triage/triage_test.go::TestRuntimeErrorIsRed`, and the oracle of the fuzz target `FuzzClassifyNeverPanics`); `internal/intake/service_test.go::TestTriageRuleErrorIsRedAndEscalated`. The three events are one transaction with the screen 5 answer, so a failure cannot leave the red classification without its flag and escalation (`internal/intake/atomicity_test.go::TestRuleErrorFlagAndEscalationSurviveAFailure`). The coordinator voice call is the Escalate port (M2).
- **Only the approved, signed, total table runs.** When `approved_sha256` in `config/gated/triage.yaml` is set, a bundle runs only if its sha256 matches it, so an older or withdrawn bundle signed by a trusted key is refused. Production refuses an empty digest. Outside production an empty `approved_sha256` skips the comparison, and any bundle signed by a trusted key runs; that is a development convenience, not a control (`internal/platform/wiring/intake_test.go::TestBuildIntakeRefusesAnUnapprovedBundle`, `::TestProductionRequiresAnApprovedDigest`). It loads only with a valid signature from a trusted key, only if every combination of its inputs reaches a row, and only if its inputs equal the Tool 1 catalogue's options (`internal/triage/triage_test.go::TestLoadRejectsNonTotalTable`, `internal/intake/machine_test.go::TestCatalogueMatchesTriageDomain`). The input domain is bounded at 9⁴ combinations before the totality check expands it (`internal/triage/triage_test.go::TestLoadRejectsOversizedDomain`).
- **An answer it was classified on cannot change.** A later `screen.answered` with a different value for an answered field is refused in Go and SQL, so the stored severity always matches the stored answers (`internal/incident/tool1_test.go::TestApplyRefusesAChangedAnswer`, `internal/platform/pg/opstore/tool1_integration_test.go::TestSQLRefusesAChangedAnswer`).
- **Classification happens once, after screen 5**, with all four inputs, in the same transaction as the screen 5 answer; an incident that lacks it (an earlier failure) is classified when its caller redials, before any further question (`internal/intake/atomicity_test.go::TestResumeClassifiesAnIncidentThatLacksIt`). The logic version `<version>+sha256:<12 hex>` is stamped on the event.
- **Rule changes during the study** need an ethics amendment record (amendment gate) and approval by the emergency-medicine co-investigator (CODEOWNERS, not enforced, by the owner's decision O-1 in the evaluation audit).

## 4. Evaluation

- **Clinical scenario suite.** `triage-rules/scenarios.yaml` runs in CI against the signed bundle (`internal/triage/triage_test.go::TestRepositoryBundleVerifies`), with an independent oracle over every input combination (`::TestRuleTableFromBuildPrompt`). It includes scenario 3, "poisoning with screen 5 = no is yellow", proven end to end by `tests/e2e/m1_intake_test.go::TestScenario3PoisoningIsYellow`.
- **Agreement measures.** Agreement between telephone triage and the responder's on-scene severity (Tool 2) is reported as a 3×3 cross-classification (Guide §13). It is a study output, never a training signal during the pilot.

## 5. Speech assist (flagged off)

The production identity is unchanged. Development uses a different, labeled artifact ([ADR-0052](adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md)). SSRA-CX models, including `Sunbird/faster-whisper-51-african-languages`, are not the SautiCare production stack.

### 5.1 Production stack (recommended; not enabled)

| Field | Value |
|---|---|
| Model | Sunbird AI `asr-whisper-large-v3-salt` (fine-tuned Whisper large-v3), revision `0f597078d4a057f164403aac9e79943703013346` |
| Format | gated F32 safetensors; no official GGUF. A GGUF may be used in production only after independent evaluation and a PI decision |
| Reported performance | Luganda word error rate 14.2% (Sunbird; test split not stated). SautiCare has not yet run its own WER evaluation |
| Serving | in-country GPU; SHA/revision pin; `local_files_only`; no foreign speech or LLM fallback (rule 3.1, AIR-005) |
| Allowed use, if an ethics amendment and DPIA update enable it | capture the spoken landmark only; match only inside the caller ward gazetteer; read it back ("Kalerwe market? Press 1 for yes"); two failures fall back to the keypad menu |
| Never | decide severity or dispatch; store caller audio (processed in memory and discarded); train on caller audio without ethics approval and a DTUA; place an LLM on the triage or dispatch path; accept free-text ASR as a location |
| Required path | keypad Tool 1 remains required |
| Disclosure | when the gated flag is on, the caller is told an automated system is listening for a landmark name only |

### 5.2 Development and testing stack

| Field | Value |
|---|---|
| Model | whisper.cpp `ggml-tiny-q5_1.bin` from `ggerganov/whisper.cpp` @ `5359861c739e955e79d9a303bcbc70fb988958b1` |
| SHA-256 | `818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7` |
| Why this GGUF | no trustworthy official SALT or Ugandan-ASR GGUF exists; this pinned quantization proves CPU sidecar wiring only |
| Serving | loopback sidecar `127.0.0.1:8178`; synthetic audio only; warm-up before ready; 8 s landmark cap; timeout, busy reject, circuit breaker; no cloud fallback; language `en` or `lg` only |
| Evaluation | `cmd/asr-eval/` reports wiring matches on synthetic WAVE files; it does not invent clinical WER. CPU inference on 2026-12-23 (ADR-0054): 0.2 s tone n=30, p50 1.149 s, p95 1.187 s; sequential 2 s throughput 0.850 req/s; busy reject HTTP 503; 150 ms sidecar timeout HTTP 504. Those figures are workstation CPU limits, not WER |
| DEV-activated | loopback sidecar, synthetic transcription, synthetic AIR-004 session, local console on a free loopback port |
| Production-gated | `speech_assist: false`; live capture blocked; SALT GPU stack not deployed |
| Never | live caller audio; production identity; SSRA-CX ports or APIs; host llama-server on 8081/8082 |

## 6. Ethical considerations and limitations

- **No modelled health impact.** The pilot is observational and descriptive. No dashboard or export—including MoH SP II KPI reporting ([ADR-0046](adr/ADR-0046-moh-sp2-kpi-mpdsr-hnap-reporting.md)) and unit-cost/HTA accounting ([ADR-0048](adr/ADR-0048-unit-cost-hta-and-rbf-verification-engine.md))—shows a modelled health impact figure (Guide §11).
- **Capability-aware forwarding is deterministic and flagged off.** `capability_aware_forwarding` defaults to `false` ([ADR-0047](adr/ADR-0047-capability-forwarding-newborn-band-and-responder-qualifications.md)); when enabled by clinical sign-off it uses deterministic facility capability tiers, never a learned model.
- **The future learned dispatcher.** It may only be trained on approved pilot data, and must include an equity term so poorer, less accessible settlements are not deprioritised (Guide §6).
- **Arrival is the weakest measurement.** It is attested by the responder; arrival grades and evidence flags travel with every record (M3).
