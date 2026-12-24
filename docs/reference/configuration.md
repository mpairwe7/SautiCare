# Configuration reference

**Type:** Reference (Diátaxis) · **Source of truth:** `config/` · **ADR:** [ADR-0014](../adr/ADR-0014-configuration-and-amendment-gate.md)

Behavioural configuration is versioned YAML in Git, loaded by `internal/config/load.go` with strict decoding: an unknown key is an error. Everything under `config/gated/` counts toward the **dispatch-parameter fingerprint** (`sha256:<hex>`), which is stamped as the logic/parameter version. While `study_window_active` is true, the amendment gate (`tools/amendgate`) freezes all of it. Deployment settings such as DSNs and addresses come from environment variables instead ([environment.md](environment.md)).

| File | Key | Value (2026-11-12) | Source / decision |
|---|---|---|---|
| `config/study.yaml` | `study_window_active` | `false` | Build Prompt rule 3.11 |
| `config/gated/protocol.yaml` | `protocol_status` | `pending` | Protocol v2.0 and Tools 1–7 not yet received; blocks production |
| | `protocol_version` | `"2.0"` | |
| `config/gated/intake.yaml` | `resume_window` | `10m` | D4, ADR-0009 (Guide §4) |
| | `dispatch_trigger_screen` | `7` | D5, ADR-0009 (Build Prompt §10.1) — defines T2; at `8`, a typed landmark matched at screen 7 is carried in the USSD step |
| | `default_screen_char_limit` | `160` | O7: until MTN/Airtel confirm in writing |
| | `screen_char_limits` | `{}` | per network code once confirmed |
| | `fuzzy_match_min_similarity` | `0.45` | Build Prompt §12: below it, ward-level location + `needs_location_callback`; field-tested in M7 |
| | `abandon_after` | `120s` | Build Prompt §10.3, Guide §4: abandonment flag and danger-yes escalation |
| | `dedup_window` / `dedup_max_zone_distance` | `15m` / `1` | Build Prompt §10.3: same category, within one zone, 15 minutes (ADR-0022) |
| `config/gated/tool1.yaml` | the eight screens' copy, options, danger questions, first-aid lines, messages | **placeholder** (`status: placeholder`, `PENDING-TOOL1`) | Tool 1 not received; [tool1-flow.md](tool1-flow.md); blocks production; `messages.help_coming` must carry `{ref}` and `{first_aid}` in every language |
| `config/gated/triage.yaml` | `rules_file`, `trusted_keys`, `approved_sha256` | `triage-rules/tool1.yaml`; one `dev-` key; the sha256 of the committed bundle | ADR-0019: who may sign clinical rules; a `dev-` key blocks production. ADR-0043: only the bundle whose sha256 (64 lower-case hex) is `approved_sha256` runs, in every environment; production refuses an empty value. Re-signing the bundle means updating the digest in the same change (`sha256sum triage-rules/tool1.yaml`) |
| `config/gated/gazetteer.yaml` | dispatch hubs, wards, landmarks, aliases, stages, facilities and MoH capability metadata (versioned) | synthetic `placeholder-2026-12-20` | ADR-0020, ADR-0045; separately versioned (not in the fingerprint); at most eight wards; `sautictl gazetteer load`; blocks production (intake and dispatch) |
| `triage-rules/tool1.yaml` (+ `.sig`, `scenarios.yaml`, `expected.yaml`) | signed decision table and pending expectations | `tool1-placeholder-0.2`, `protocol_status: pending`; expectations `PENDING-MD-PI` | ADR-0019, ADR-0047, ADR-0058; gated. Production refuses pending expectations |
| `config/gated/field.yaml` | field timers and plausibility bound | placeholder; `min_per_zone` 60s | ADR-0058; production refuses pending field copy |
| `config/gated/tool2.yaml` | pending Tool 2 codes | `pending_tool2_*`, `status: placeholder` | ADR-0058; clinical Tool 2 wording is not invented |
| `config/gated/sms.yaml` | `templates` (alert, alert_amended, stand_down, availability_expiring, helper_on_the_way, forwarded_to_facility, facility_forward; en, lg) | `PENDING-SMS` placeholders, `status: placeholder` | hard constraint 6, decision 1: each template carries only its own placeholders. Responder alerts carry the incident number, colour and category, plus ward and landmark in the amended templates. The caller's "forwarded" notice also names the facility and its public number; the availability reminder carries a time. Never a name, a clinical answer or the caller's number. Every message is one GSM-7 segment with the longest names in force (checked at start); production refuses placeholders |
| `config/gated/dispatch.yaml` | `mode` | `protocol` | ring 1 only until the decisions 1, 2, 6 amendment |
| | `ring_step_metres` / `ring_interval` | `500` / `60s` | Build Prompt §10.4, decision 2 |
| | `max_radius_metres` | `2500` | decision 2 |
| | `cascade_timeout` | `90s` | Build Prompt §10.4; Guide §6 |
| | `red_parallel_count` | `3` (per role) | Protocol (O9) |
| | `forward_ack_timeout` | `60s` | decision 2 |
| | `voice_fallback_after` | `20s` | decision 8 |
| | `red_escalation_after` | `3m` | decision 2 (protocol answer): coordinator alerted for red with a role unaccepted, both modes |
| | `follow_up_after` | `20m` (PENDING the PI) | interim until M3's arrival verification (ADR-0028, rule 14): an incident still open this long after its first acceptance is escalated once (`assigned_follow_up`), so a coordinator checks with the caller |
| | `stopping_rule` | `{window: 30, max_failure_rate: 0.15}` | Guide §14, O6: red dispatch failure above 15% across 30 consecutive red incidents suspends dispatch automatically; the worker refuses a window below 1 or a rate that is not a number strictly between 0 and 1 (`.nan` included) |
| | `ranking_order` | `zone_distance, response_history, least_recently_dispatched` | decision 4 **open**: safe default |
| | `ranking_version` | `default-2026-11-12` | stamped on incidents (M2) |
| | `escalation.backup_after_calls` | `3` (PENDING the PI) | tier 2 (ADR-0029 rule 8, ADR-0034): after this many unanswered rings of one escalation, the backup line `SAUTI_COORDINATOR_BACKUP_DIAL` rings as well; at least 1 |
| `config/gated/flags.yaml` | `android_app`, `caller_link`, `speech_assist`, `app_api` | all `false` | decision 10; speech assist stays off until an ethics amendment ([ADR-0052](../adr/ADR-0052-dev-test-gguf-asr-and-production-speech-stack.md), [ADR-0053](../adr/ADR-0053-speech-assist-air004-controls-and-gated-capture.md), [ADR-0054](../adr/ADR-0054-dev-cpu-asr-inference-benchmark.md)) |
| `config/asr-dev.yaml` (ungated) | DEV/TEST whisper.cpp pin: repo, revision, filename, SHA-256, loopback listen | `ggml-tiny-q5_1.bin` | ADR-0052: not the production SALT identity; not in the fingerprint |
| | `out_of_area_escalate_after_danger` | `false` (protocol flag, PENDING the PI and the amendment gate) | F-07, ADR-0034: on, "Somewhere else" after a danger yes or a red classification flags and escalates the incident (`out_of_area_after_danger`) and leaves it open instead of closing it |
| | `capability_aware_forwarding` | `false` (protocol flag, PENDING the Medical Director and PI) | ADR-0047: on, facility forwarding ranks forwarding-enabled facilities by MoH clinical capability match (CEmONC, NICU, Emergency Unit) before Chebyshev distance, falling back to nearest |
| `config/gated/screens.yaml` | `internal_error` (`en`, `lg`) | names the free voice line; Luganda `PENDING-TRANSLATION` | blocks production |
| `config/platform.yaml` (ungated) | `checkpoint_interval` | `5m` | Build Prompt §4 |
| | `outbox_batch_size` / `relay_poll_interval` | `100` / `1s` | tuning |
| `config/cost_rates.yaml` (ungated) | UGX unit rates (`ugx_per_usd`, telecom, payouts, hosting, training) | published/proposal Uganda rates (`4480` UGX/USD) | ADR-0048: observed-only HTA unit-cost evaluation (`sautictl report financing`); never charged to callers |
| `config/payment_rails.yaml` (ungated) | Payment-rail fees, VAT, PIN/mandate/telco failure bands | placeholder pending contracts, URA ruling and IRA opinion | ADR-0059: lab/planning defaults; `collection_runtime: false`; callers never charged; 18% VAT base case; not dispatch revenue constants. Merge evidence: [post-merge record](post-merge-pr31-pr32.md) |

`Bundle.ProductionReady()` refuses to start with `SAUTI_ENV=production` while `protocol_status` or the Tool 1 catalogue's `status` is not `approved`, or while any screen contains `XXX`, `PENDING-TOOL1` or `PENDING-TRANSLATION`. `wiring.BuildIntake` also refuses a placeholder gazetteer, a pending or `dev-`signed triage bundle and an empty `approved_sha256`, and `wiring.BuildDispatch` (dispatch-worker) refuses a placeholder gazetteer: its synthetic facilities' numbers reach nobody. `config.Load` fails on any file under `config/gated/` it does not use.

**What is gated.** The gated paths are `config/gated/**`, `config/study.yaml`, `triage-rules/**` and the gate list `governance/gated-paths.txt` itself. The effective gate is the union of this built-in minimum, the list at the base ref and the list in the change, so a change can only widen it. Gated paths must be regular files, not symlinks, and are hashed as tracked at HEAD. `config/platform.yaml` is ungated operational tuning by design.

**Changing a value.** Before the study window, change it in a pull request. During the window, add an amendment record to `governance/amendments.yaml` holding the ethics reference, the approval date and the sha256 of the new file content; CI rejects the change otherwise.
