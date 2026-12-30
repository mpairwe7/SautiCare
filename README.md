# Sauti Dispatch

Emergency dispatch for Mukono, Uganda, the pilot site. A person reports a medical emergency from **any phone**: a basic 2G handset, with no data and no airtime. Sauti then:

1. classifies it red, yellow or green with deterministic rules;
2. alerts the nearest trained Village Health Team member and community transporter;
3. tracks the incident to the health facility;
4. pays the responders by mobile money;
5. records the timestamps T1–T7 that the pilot study analyses.

All intelligence sits on the server, and all personal data stays in Uganda.

> **Status: laboratory MVP, not production-ready.** Callers and responders share one USSD code and one free number ([ADR-0067](docs/adr/ADR-0067-one-code-and-one-number.md)). The repository carries intake, signed triage, dispatch, voice, the coordinator console, DSR/breach clocks, assignment release and coordinator close, USSD field-status capture with pending Tool 2 codes, a DPO record-category register, lab payment rails (direct MoMo, aggregator PIN, mandate/telco), lab pseudonymiser/retention paths, and local M7 drills. Callers are never charged. Collection runtime stays off. Clinical content (Tool 1 wording, Tool 2 codes, Tool 4 scripts) remains *pending*. `speech_assist` stays false. Processes refuse `SAUTI_ENV=production` until protocol content is approved, OpenBao keys exist, and the remaining P0 controls are in place. Console-api now has a fail-closed OpenBao adapter and production OIDC checks ([ADR-0060](docs/adr/ADR-0060-production-oidc-openbao-console-login.md)); this tree still refuses pending clinical content. See the [phased roadmap](docs/superpowers/plans/2026-11-12-phased-roadmap.md), [ADR-0058](docs/adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md), [ADR-0059](docs/adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md) and the [PR 31 / PR 32 post-merge record](docs/reference/post-merge-pr31-pr32.md).
>
> **What changed since, and why:** [Design changes since 24 December 2026](docs/reference/design-changes.md) has the decision, the pull request and the migration of each change. It also lists what is built and switched off, such as the work with 912, the ambulance service.

## Quick start

```bash
scripts/ci/unit.sh                                         # unit tests
go test -tags integration -count=1 -v ./tests/e2e/         # M0 demo on embedded PostgreSQL 18.6
go build -o bin/ ./cmd/... && bin/demo --pg-bin <PostgreSQL 18 bin directory> --addr 127.0.0.1:7860
                                                           # the whole system behind a web UI, synthetic data only
```

The last line is the MVP demo. To run it on your own computer, step by step with a presentation walkthrough, follow [Run the prototype on your own computer](docs/tutorials/run-the-prototype-locally.md). It is also packaged for a Hugging Face Space: see [the demo runbook](docs/runbooks/demo-hf-space.md) and [ADR-0039](docs/adr/ADR-0039-public-demo-on-hugging-face.md).

See [the local development tutorial](docs/tutorials/local-development.md) for the gates CI runs.

## Layout

| Path | Contents |
|---|---|
| `cmd/` | one binary per process: `intake-gw`, `dispatch-worker`, `outbox-relay`, `ivr-controller`, `console-api`, `sautictl`, `demo` (the MVP demo runner), lab `payments` / `pseudonymiser` / `retention-agent`, `ems-link` (sandbox, practice desk and read-only feed for the draft link with 912), and the DEV/TEST harnesses `asr-sidecar`, `asr-eval` and `landmark-eval` |
| `internal/` | bounded contexts (`incident`, `audit`, `crypto`, `config`, `intake`, `pii`) and adapters (`internal/platform/`) |
| `db/` | forward-only, checksummed SQL migrations and sqlc queries for the five stores |
| `config/` | versioned behavioural configuration; `config/gated/` is frozen during the study window |
| `docs/` | Diátaxis documentation, ADRs, runbooks, traceability, Model Card |
| `governance/`, `threat-model/` | AI risk register and AIBOM, amendment records, STRIDE/LINDDUN threat model and their gates |
| `scripts/ci/` | CI logic shared by GitHub Actions now and Forgejo Actions (P0) |
| `Dockerfile`, `deploy/hf-space/`, `scripts/deploy/` | the demo image, its Hugging Face Space card and the upload staging script (ADR-0039) |
| `tools/` | `archcheck` (module boundaries), `amendgate` (protocol change control), `freshness` (docs as code), `mergegate` (merges a pull request once CI and the review are settled) |
| `triage-rules/`, `telephony/`, `tests/`, `build/` | signed triage decision tables; Asterisk dialplan and prompts; end-to-end tests plus M7 load and drill scaffolding (lab only); the pinned tool module |
| `api/`, `web/` | console contracts (`api/proto/sauti/v1`), the draft contract with 912 (`api/ems/v1`, not agreed and not live) and the coordinator console (`web/console`) |
| `analytics/`, `deploy/` | enclave analytics planned for M6; `deploy/` holds the demo image, Hugging Face Space card, and console-api container templates |

[Repository layout](docs/reference/repository-layout.md) maps every path to the reference architecture, with each planned location's milestone and each deviation's reason.

## Engineering rules

- **Hard constraints.** The 14 hard constraints in the Build Prompt (§3) are non-negotiable, and `docs/traceability.md` maps each one to its proof.
- **Architecture changes.** Every architectural decision is recorded as an ADR in `docs/adr/` in the same pull request, with a row in [design changes](docs/reference/design-changes.md).
- **Merging.** Merges require green CI and resolved CodeRabbit findings.
- **Confidential documents.** The governing documents are confidential and are never committed.

## Licence

See `LICENSE`.
