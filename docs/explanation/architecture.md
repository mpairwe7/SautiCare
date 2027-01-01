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
System_Ext(ems, "912 call and dispatch centre", "Ambulances. PROPOSED: draft contract, not agreed, not live")
System_Ext(fac, "Health facility module", "Handovers. PROPOSED: draft contract, not agreed, not live")
Rel(caller, at, "USSD *XXX#")
Rel(caller, sip, "Toll-free IVR")
Rel(at, sauti, "Callbacks (HTTPS)")
Rel(sip, sauti, "SIP via Asterisk")
Rel(sauti, responder, "USSD push, SMS, voice alerts")
Rel(coord, sauti, "Console (Connect RPC)")
Rel(sauti, momo, "Disbursements")
Rel(sauti, hc, "Forwarding")
BiRel(sauti, ems, "PROPOSED: 912 link")
BiRel(sauti, fac, "PROPOSED: handover")
```

## C4 level 2: containers (processes and stores)

```mermaid
C4Container
title Sauti Dispatch — containers (laboratory MVP, production controls remain P0)
Container(intake, "intake-gw", "Go", "The USSD code: Tool 1, signed triage, the responder menu")
Container(relay, "outbox-relay", "Go", "Outbox to audit ledger; signed checkpoints")
Container(ctl, "sautictl", "Go CLI", "Migrations, verification, dispatch control, reports")
Container(dispatch, "dispatch-worker", "Go + DBOS", "Rings, alert ladder, forwarding")
Container(ivr, "ivr-controller", "Go + Asterisk ARI", "The free number: Tool 1, alert calls, masked bridge")
Container(console, "console-api + console", "Go Connect / React", "Live board, case control, data requests, breaches")
Container(emslink, "ems-link", "Go", "Laboratory only: sandbox, practice desk and read-only feed for the draft 912 contract")
ContainerDb(op, "operational", "PostgreSQL 18", "Incidents, events, outbox")
ContainerDb(audit, "audit", "PostgreSQL 18", "Hash-chained ledger")
ContainerDb(an, "analytic", "PostgreSQL 18", "Pseudonymised MEDS")
ContainerDb(lk, "linkage", "PostgreSQL 18", "Study ID to incident ID")
ContainerDb(media, "media", "PostgreSQL 18", "Consented interview audio")
Rel(intake, op, "op_intake: write functions only")
Rel(relay, op, "op_relay: claim / mark outbox")
Rel(relay, audit, "audit_appender: append")
Rel(dispatch, op, "op_dispatch")
Rel(emslink, op, "op_readonly: development systems only")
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
- `emslink`: the messages of the draft link with 912, derived from the event log; it imports `incident`, `location` and `pii` (ADR-0062).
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
    R->>OP: op.mark_outbox_delivered, then commit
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
| One leader for each kind of work. A leader that is gone or stopping frees its place, and dispatch-worker also gives it up when its loop hangs ([ADR-0035](../adr/ADR-0035-leader-liveness-and-shutdown.md)) | `internal/platform/pg/leader.go`, `internal/platform/lifecycle/stall.go` |
| One code and one number for everyone; a caller who cannot be looked up still gets the emergency questions ([ADR-0067](../adr/ADR-0067-one-code-and-one-number.md)) | `internal/platform/wiring/frontdoor.go`, `internal/platform/ivr/frontdoor.go` |
| Fail safe to a human ([every case](../reference/automatic-and-human.md)) | USSD always answers with the voice line; a voice call Sauti cannot serve goes to the on-call coordinators (dialplan fallback); an escalation rings a coordinator until somebody acknowledges it |
| Bridge calls whose process stopped are found again, and a deaf voice line, failing SMS, refused callbacks and a held audit relay each raise an alert ([ADR-0068](../adr/ADR-0068-nothing-is-lost-unseen.md)) | `internal/platform/ivr/bridge.go`, `build/prometheus/sauti-rules.yml` |
| A voice call never goes silent: a message without an answer is said again at most twice, then the line is free ([ADR-0069](../adr/ADR-0069-voice-calls-never-go-silent.md)) | `internal/platform/ivr/outbound.go` |
| A test system texts nobody, and the code and the number have one source ([ADR-0070](../adr/ADR-0070-tools-and-tests-reach-nobody-by-mistake.md)) | `config/front-door.yaml`, `internal/config/frontdoor.go` |
| The logs refuse to be changed ([ADR-0071](../adr/ADR-0071-no-record-goes-missing-unseen.md)), and the tables log what is no incident event ([ADR-0072](../adr/ADR-0072-who-did-what-is-in-the-ledger.md)) | `db/operational/migrations/0054_tamper_evident_logs.sql`, `db/operational/migrations/0055_control_changes.sql` |
| Dispatch-only readiness | `internal/platform/health/health.go` |
| Defence in depth for PII | `internal/pii/pii.go` masking types, `internal/platform/logging/redact.go`, typed audit columns |
| Egress allowlist | `internal/platform/egress/egress.go` |
| Lines kept free for callers: Sauti's alert calls and desk calls wait while its share of the trunk is in use ([ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md)) | `internal/platform/ivr/lines.go` |
| One incident never holds up another on the draft 912 link | `internal/emslink/delivery.go` |
| Verifiers | `sautictl verify-ledger`, `sautictl verify-coverage`, `sautictl verify-projections` |

## What is built, and what still waits

The laboratory path now covers Tool 1 on USSD and the voice line, signed triage, location, resume, deduplication, dispatch, USSD field-status capture with pending Tool 2 codes, assignment release, the coordinator console (including close), DSR and breach clocks, consent-gated lab export and retention logs, lab payment rails (direct MoMo payout, aggregator PIN, mandate/telco) and local M7 drills. Collection from callers stays off. Callers are never charged. Production still refuses pending protocol content, pending clinical expectations, a live OpenBao/HSM, recorded prompts, real coordinator/trunk dial, a live Uganda-hosted OIDC issuer, and live MoMo/Airtel credentials. Console-api can open a fail-closed OpenBao adapter after those later gates ([ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)); this committed tree still refuses pending protocol content. Infrastructure-as-code, Uganda hosting and the independent pentest remain P0/M7 live work. `speech_assist` stays false. See `docs/superpowers/plans/2026-11-12-phased-roadmap.md`, [ADR-0058](../adr/ADR-0058-field-verification-expectations-and-remaining-software-gates.md), [ADR-0059](../adr/ADR-0059-payment-rails-payouts-and-planning-assumptions.md) and the [PR 31 / PR 32 post-merge record](../reference/post-merge-pr31-pr32.md). [Design changes since 24 December 2026](../reference/design-changes.md) says what came later, and which parts are built and switched off.

## Link with 912 (draft, not live)

Sauti covers the report, the triage and the community responder. 912 covers ambulances. [ADR-0062](../adr/ADR-0062-ems-link-contract-and-sandbox.md) proposes how the two exchange an incident, and [ADR-0063](../adr/ADR-0063-three-ways-to-work-with-912.md) builds three ways to work together. All ship off. [ADR-0064](../adr/ADR-0064-coordinators-see-912s-answers-and-unconfirmed-calls.md) shows coordinators what 912 has answered. [ADR-0073](../adr/ADR-0073-people-and-telephones-before-messages.md) makes a coordinator the link for the time before any message is agreed: they speak to red callers, are rung when the 912 desk does not confirm, and enter cases that 912 phones in. Neither the Ministry of Health nor 912 has agreed to it.

The link sits beside the core and changes nothing in it. Every change to an incident is already an event with a time from the database, so the messages are derived from the event log and need no table of their own. Dispatch never waits for the link.

```mermaid
sequenceDiagram
    participant EV as Event log (operational DB)
    participant B as emslink.Builder
    participant S as emshttp server (mutual TLS)
    participant E as 912 desk
    Note over EV,B: development systems only, with op_readonly
    EV-->>B: events of one incident
    B->>S: whole record from T2 (message ID = event ID)
    E->>S: read messages after a position
    S-->>E: messages, next position, as_of
    E->>S: a person has seen it
    S->>E: Sauti asks for an ambulance
    E->>S: 912 accepts or declines, then unit status
    S-->>E: recorded, and whether the request still stands
    participant C as console-api
    C->>S: what has 912 answered? (this computer only)
    S-->>C: each request and 912's answers, not stored
```

| Layer | Where | What it holds |
|---|---|---|
| Contract | `api/ems/v1/openapi.yaml` | messages, meanings, limits, a sensitivity label for each field |
| Domain | `internal/emslink` | checks, derivation, delivery, what each partner may see and send |
| Adapter | `internal/platform/emshttp` | certificates, limits, log, counters |
| Feed | `internal/platform/emsfeed` | reads the event log and fills the messages |
| Process | `cmd/ems-link` | `demo`, `sandbox`, `desk` and `serve`, on this computer only |
| Console | `GetEMSLink` in `internal/platform/consoleapi`, `web/console/src/components/EmsView.tsx` | shows 912's answers and unconfirmed calls, and what it cannot know |
| Option A | `internal/platform/ivr/emsdesk.go`, in `ivr-controller` | rings the ward's 912 centre, and a coordinator if nobody there confirms in about 3 minutes. Off by default |
| Cases that 912 phones in | `internal/intake/entry.go`, `internal/platform/consoleapi/cases.go`, `web/console/src/components/PhonedCases.tsx` | takes a coordinator's answers through the same intake as a caller's. Off by default |
| Option C | `internal/responder/community.go`, in `sautictl` | moves community users with their consent |

What Sauti records about the link are codes of the existing `incident.flagged` event, so no table was added. One part is missing on purpose. What 912 sends is kept in memory, because it is a new kind of record that the DPO must approve. The [interface reference](../reference/ems-link.md) lists what must be agreed and built before a live link, and [traceability](../traceability.md#draft-link-with-912-adr-0062) maps each rule to its test.

## Speech assist (flagged off)

Keypad Tool 1 is the required path. Optional speech assist may capture a spoken landmark, read it back, and fall back to the keypad; it never decides severity or dispatch ([ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md), [ADR-0053](../adr/ADR-0053-speech-assist-air004-controls-and-gated-capture.md)).

- **Runtime today.** `speech_assist` is false. `internal/assist` stays inert on the live line. The ARI client still cannot record ([ADR-0023](../adr/ADR-0023-ivr-through-in-house-ari-client.md)). Live capture stays blocked until an ethics amendment (`assist.EthicsAmendment`).
- **AIR-004 controls (built, flag off).** Landmark only; ward-gazetteer match; read-back; keypad confirm; two failures to keypad; in-memory discard; never severity. ASR down or busy falls to the keypad. Speech has its own 8 s budget, circuit breaker and `/speechz`; it does not join `/readyz`.
- **Development and testing.** A loopback sidecar (`cmd/asr-sidecar`, `127.0.0.1:8178`) serves a pinned whisper.cpp q5_1 quantization for synthetic audio. That artifact is not SALT. `cmd/asr-eval/` is a wiring harness, not a clinical WER study. A 2026-12-23 CPU benchmark recorded p50 1.149 s on 0.2 s tones ([ADR-0054](../adr/ADR-0054-dev-cpu-asr-inference-benchmark.md)).
- **Production (recommended, not deployed).** In-country GPU running approved Sunbird `asr-whisper-large-v3-salt` (or a later PI-approved ASR), revision-pinned, no GGUF unless independently evaluated, no foreign fallback, audio held in memory then discarded.
- **Out of scope.** SSRA-CX ASR/LLM services, Cloudflare or Gemini fallbacks, and the host llama-server processes on 8081/8082. SautiCare does not put an LLM on the triage or dispatch path.
- **Console reliability.** The Reliability tab reads observed console counters and the laboratory start gates from `GET /api/v1/ops/snapshot` ([ADR-0079](../adr/ADR-0079-dashboards-show-start-gates.md)). HTTP RED metrics and W3C trace IDs come from `internal/platform/obshttp`. `readonly_observer` does not receive study reports or security counters. Metrics and logs carry no caller number. The MoH and financing reports show the same gates, and the report disclaimer names them ([ADR-0080](../adr/ADR-0080-production-analytics-carry-start-gates.md)). intake-gw, ivr-controller, dispatch-worker, outbox-relay, console-api and `sautictl` refuse a production store DSN that is not `sslmode=verify-full` on every address it may try ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)).
