# Architecture

**Type:** Explanation (Diátaxis) · **Spec:** `docs/superpowers/specs/2026-11-12-sauti-dispatch-design.md` · **ADRs:** [index](../adr/README.md)

Sauti Dispatch connects a person reporting a medical emergency, from any basic phone, to the nearest trained Village Health Team member and community transporter. It records the protocol timestamps T1–T7 that the pilot study analyses. One principle shapes the whole design: **all intelligence sits on the server**. Callers and responders need nothing beyond a 2G handset with no data and no airtime (Build Prompt §1; Engineering Guide §3).

## C4 level 1: system context

```mermaid
C4Context
title Sauti Dispatch — system context
Person(caller, "Caller", "Patient, bystander, VHT or transporter; basic phone")
Person(responder, "Responder", "VHT member or community transporter; basic phone")
Person(coord, "Study coordinator", "Console on a known device")
System(sauti, "Sauti Dispatch", "Go services in Uganda: intake, triage, dispatch, audit")
System_Ext(at, "Africa's Talking", "USSD/SMS transport only")
System_Ext(sip, "Ugandan SIP trunks", "Voice for the IVR and alerts")
System_Ext(momo, "MTN MoMo / Airtel Money", "Responder payouts")
System_Ext(hc, "Registered health centres", "Forwarded requests (voice + SMS)")
Rel(caller, at, "USSD *XXX#")
Rel(caller, sip, "Toll-free IVR")
Rel(at, sauti, "Callbacks (HTTPS)")
Rel(sip, sauti, "SIP via Asterisk")
Rel(sauti, responder, "USSD push, SMS, voice alerts")
Rel(coord, sauti, "Console (Connect RPC)")
Rel(sauti, momo, "Disbursements")
Rel(sauti, hc, "Forwarding")
```

## C4 level 2: containers (processes and stores)

```mermaid
C4Container
title Sauti Dispatch — containers (laboratory MVP; production controls remain P0)
Container(intake, "intake-gw", "Go", "USSD callbacks, sessions, (M1) Tool 1 + triage")
Container(relay, "outbox-relay", "Go", "Outbox to audit ledger; signed checkpoints")
Container(ctl, "sautictl", "Go CLI", "migrate, verify-ledger, verify-projections, demo")
Container(dispatch, "dispatch-worker", "Go + DBOS", "Rings, alert ladder, forwarding (M2)")
Container(ivr, "ivr-controller", "Go + Asterisk ARI", "Tool 1 on the voice line (M1); alert calls, masked bridge (M2)")
Container(console, "console-api + console", "Go Connect / React", "Live board (M5)")
ContainerDb(op, "operational", "PostgreSQL 18", "Incidents, events, outbox")
ContainerDb(audit, "audit", "PostgreSQL 18", "Hash-chained ledger")
ContainerDb(an, "analytic", "PostgreSQL 18", "Pseudonymised MEDS")
ContainerDb(lk, "linkage", "PostgreSQL 18", "Study ID to incident ID")
ContainerDb(media, "media", "PostgreSQL 18", "Consented interview audio")
Rel(intake, op, "op_intake: write functions only")
Rel(relay, op, "op_relay: claim / mark outbox")
Rel(relay, audit, "audit_appender: append")
Rel(dispatch, op, "op_dispatch")
```

## Bounded contexts and the dependency rule

Each bounded context in `internal/` holds pure domain logic and application services, and declares its ports as Go interfaces:

- `incident`: the aggregate, reducer, reference and commands.
- `audit`: the ledger, relay, checkpoints and verifier.
- `crypto`: envelope encryption, MACs and ML-DSA.
- `config`: versioned configuration, including the Tool 1 catalogue.
- `intake`: the Tool 1 state machine and the USSD flow: resume, sealing of identifiers, abandonment sweeper (M1).
- `triage`: the signed CEL decision table (M1, ADR-0019).
- `location`: the UTM 36N grid and the gazetteer port (M1, ADR-0020).
- `pii`: masked identifier types.
- `assist`: optional speech-assist port, inert while `speech_assist` is false (P2, ADR-0052, ADR-0053). It must not import `triage`.

Adapters live in `internal/platform/`; `cmd/` holds the composition roots, and `internal/platform/wiring` composes intake with every start-up check so all processes and tests build it the same way. A context never imports an adapter, and contexts import each other only along declared edges. `tools/archcheck` enforces both rules in CI ([ADR-0002](../adr/ADR-0002-hexagonal-modular-monolith.md)). Its rule R5 lets only `intake`, the wiring and `sautictl` import `triage`, so no other package can classify ([ADR-0043](../adr/ADR-0043-approved-bundle-and-logic-version.md)).

## The write path

```mermaid
sequenceDiagram
    participant AT as Africa's Talking
    participant GW as intake-gw (op_intake)
    participant OP as operational DB
    participant R as outbox-relay
    participant AU as audit DB
    AT->>GW: POST callback (sessionId, text)
    GW->>OP: op.open_incident(...) / op.append_incident_event(...)
    Note over OP: one transaction: idempotency check, version check,<br/>lifecycle check, event row with clock_timestamp(),<br/>projection update, audit outbox row (hash only)
    OP-->>GW: incident, reference, T1
    GW-->>AT: CON/END screen (stored for retries)
    R->>OP: op.claim_outbox (FOR UPDATE SKIP LOCKED)
    R->>AU: audit.append (hash chain, idempotent)
    R->>OP: op.mark_outbox_delivered; commit
    R->>AU: every 5 min: ML-DSA-65 signed checkpoint + witness
```

Three properties follow from this design:

- **Dispatch never waits on audit.** If the audit store is down, the outbox simply grows ([ADR-0004](../adr/ADR-0004-outbox-and-relay.md)).
- **The database is the arbiter of time and of the lifecycle.** A buggy service can neither forge T-times nor skip states ([ADR-0003](../adr/ADR-0003-single-write-path.md)).
- **The audit ledger cannot hold a caller's number.** It stores the payload's hash, never its content ([ADR-0005](../adr/ADR-0005-audit-ledger-checkpoints.md)).

## Robustness mechanisms

| Mechanism | Where |
|---|---|
| Idempotency at every boundary | `op.event_keys`, `op.ussd_steps`, `audit.entries.entry_id` |
| Optimistic concurrency | `expected_version` in `op.append_incident_event` |
| Single active relay with automatic failover | `internal/platform/pg/leader.go` |
| Fail safe to a human | USSD always answers with the voice line; a voice call Sauti cannot serve goes to the on-call coordinators (dialplan fallback); escalation port (M2) |
| Dispatch-only readiness | `internal/platform/health/health.go` |
| Defence in depth for PII | `internal/pii/pii.go` masking types, `internal/platform/logging/redact.go`, typed audit columns |
| Egress allowlist | `internal/platform/egress/egress.go` |
| Verifiers | `sautictl verify-ledger`, `sautictl verify-projections` |

## What is built, and what still waits

The laboratory path now covers Tool 1 on USSD and the voice line, signed triage, location, resume, deduplication, dispatch, USSD field-status capture with pending Tool 2 codes, assignment release, the coordinator console (including close), DSR and breach clocks, consent-gated lab export and retention logs, lab payment rails (direct MoMo payout, aggregator PIN, mandate/telco) and local M7 drills. Collection from callers stays off. Callers are never charged. Production still refuses pending protocol content, pending clinical expectations, a live OpenBao/HSM, recorded prompts, real coordinator/trunk dial, a live Uganda-hosted OIDC issuer, and live MoMo/Airtel credentials. Console-api can open a fail-closed OpenBao adapter after those later gates ([ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)); this committed tree still refuses pending protocol content. Infrastructure-as-code, Uganda hosting and the independent pentest remain P0/M7 live work. `speech_assist` stays false. See `docs/superpowers/plans/2026-11-12-phased-roadmap.md`, [ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md), [ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md) and the [PR 31 / PR 32 post-merge record](../reference/post-merge-pr31-pr32.md).

## Speech assist (flagged off)

Keypad Tool 1 is the required path. Optional speech assist may capture a spoken landmark, read it back, and fall back to the keypad; it never decides severity or dispatch ([ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md), [ADR-0053](../adr/ADR-0053-speech-assist-air004-controls-and-gated-capture.md)).

- **Runtime today.** `speech_assist` is false. `internal/assist` stays inert on the live line. The ARI client still cannot record ([ADR-0023](../adr/ADR-0023-ivr-through-in-house-ari-client.md)). Live capture stays blocked until an ethics amendment (`assist.EthicsAmendment`).
- **AIR-004 controls (built, flag off).** Landmark only; ward-gazetteer match; read-back; keypad confirm; two failures to keypad; in-memory discard; never severity. ASR down or busy falls to the keypad. Speech has its own 8 s budget, circuit breaker and `/speechz`; it does not join `/readyz`.
- **Development and testing.** A loopback sidecar (`cmd/asr-sidecar`, `127.0.0.1:8178`) serves a pinned whisper.cpp q5_1 quantization for synthetic audio. That artifact is not SALT. `cmd/asr-eval/` is a wiring harness, not a clinical WER study. A 2026-12-23 CPU benchmark recorded p50 1.149 s on 0.2 s tones ([ADR-0054](../adr/ADR-0054-dev-cpu-asr-inference-benchmark.md)).
- **Production (recommended, not deployed).** In-country GPU running approved Sunbird `asr-whisper-large-v3-salt` (or a later PI-approved ASR), revision-pinned, no GGUF unless independently evaluated, no foreign fallback, audio held in memory then discarded.
- **Out of scope.** SSRA-CX ASR/LLM services, Cloudflare or Gemini fallbacks, and the host llama-server processes on 8081/8082. SautiCare does not put an LLM on the triage or dispatch path.
- **Console reliability.** The Reliability tab reads observed console counters from `GET /api/v1/ops/snapshot`. HTTP RED metrics and W3C trace IDs come from `internal/platform/obshttp`. `readonly_observer` does not receive study reports or security counters. Metrics and logs carry no caller number.
