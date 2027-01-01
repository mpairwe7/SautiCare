---
status: accepted
date: 2026-12-31
decision-makers: Sauti engineering (repository owner)
consulted: ADR-0014; ADR-0039; ADR-0041; ADR-0052; ADR-0053; ADR-0073; OWASP ASVS 5.0.0; NIST SSDF 1.1
informed: Principal Investigator, Data Protection Officer
---
# ADR-0078: Production start refuses a gated flag that is on, and eval tools name their environment

## Context and Problem Statement

Laboratory processes already refuse `SAUTI_ENV=production` while protocol content is pending, and they refuse an unset `SAUTI_ENV`. Two gaps remained. `Bundle.ProductionReady` did not read `config/gated/flags.yaml`, so an approved protocol could still start with a study flag on. `cmd/asr-eval` and `cmd/landmark-eval` refused only the exact string `production`, so an unset environment still ran. The voice controller ran the speech-assist start checks only outside production. The dispatch worker opened the operational store before it refused the missing OpenBao keys. CI built the binaries and did not start them.

Hugging Face still starts `cmd/demo` with `SAUTI_ENV` unset. That exception stays.

## Decision Outcome

- Production start refuses every gated flag that is on. Turning a flag on still needs the ethics amendment and the amendment gate. A later record must lift this refuse before a flag may run in production.
- `asr-eval` and `landmark-eval` require `SAUTI_ENV` of `dev` or `test`. Unset, misspelt or `production` is refused.
- `ivr-controller` runs `BuildSpeechAssist` and `RefuseLiveSpeechAssist` on the production path before the OpenBao refuse.
- `dispatch-worker` refuses production OpenBao keys after the SMS and protocol checks, and before it opens the operational store.
- `console-api` builds a phoned-in case with the same `Production` flag as intake.
- `scripts/ci/binary-smoke.sh` starts each built command except `sautictl` with `SAUTI_ENV=production` and requires a non-zero exit. `sautictl` is an operator CLI, not a long-running process.

This record does not turn any flag on. It does not make the system production-ready. Production still refuses pending protocol content, missing OpenBao keys, a laboratory identity provider, and the remaining P0 controls.

## Consequences

A copied configuration with a flag on fails `ProductionReady` even when the protocol files are approved. Laboratory use of the eval tools must set `SAUTI_ENV=dev` or `test`; `scripts/dev/eval-asr-dev.sh` already defaults to `dev`. The public demo is unchanged.

## Confirmation

`internal/config/config_test.go::TestCommittedGatedFlagsStayOff`, `::TestProductionReadyRefusesAGatedFlag`; `cmd/intake-gw/main_test.go::TestIntakeGWProductionRefusesPendingProtocol`; `cmd/outbox-relay/main_test.go::TestOutboxRelayProductionRefusesPendingProtocol`; `cmd/dispatch-worker/main_test.go::TestProductionRefusesPendingProtocolWithoutTheStore`, `::TestProductionOpenBaoRefusesBeforeTheStore`; `cmd/ivr-controller/prod_test.go::TestProductionSpeechAssistStaysRefused`; `cmd/asr-eval/main_test.go::TestEvalRefusesUnsetEnvironment`, `::TestEvalRefusesProduction`; `cmd/landmark-eval/main_test.go::TestLandmarkEvalRefusesUnsetEnvironment`, `::TestLandmarkEvalRefusesProduction`; `scripts/ci/binary-smoke.sh`.
