# Metrics

**Type:** Reference (Diátaxis) · **Last updated:** 2026-12-31 · **Checked by:** `governance/tests/test_documents_follow_the_code.py` (that the names, kinds and alerts agree with the code and the alert rules)

Every metric that a program of Sauti exports, and the alerts that read it. A program serves its metrics at `/metrics`, on the address in `SAUTI_ADMIN_ADDR` ([environment](environment.md)). Two differ: `ems-link serve` uses its flag `-admin`, and `asr-sidecar` uses `SAUTI_ASR_LISTEN`. An alert's name links to its runbook. The rules are in `build/prometheus/sauti-rules.yml`.

A counter starts again at 0 when its program starts. A metric with no alert is for a person who looks for a cause.

## asr-sidecar

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_asr_dev_busy_total` | counter | DEV/TEST ASR requests refused because the sidecar was busy. | — |
| `sauti_asr_dev_duration_seconds` | histogram | DEV/TEST ASR transcribe duration in seconds. | — |
| `sauti_asr_dev_errors_total` | counter | DEV/TEST ASR transcribe failures, timeouts and busy rejects. | — |
| `sauti_asr_dev_ready` | gauge | 1 when the DEV/TEST sidecar has warmed up. | — |
| `sauti_asr_dev_requests_total` | counter | DEV/TEST ASR transcribe requests. | — |

## console-api

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_console_active_streams` | gauge | Active WatchBoard streaming subscribers. | — |
| `sauti_console_auth_failures_total` | counter | Total rejected authentication or authorization checks. | — |
| `sauti_console_csp_reports_total` | counter | Total sanitized CSP or Trusted Types reports received. | — |
| `sauti_console_hub_snapshots_total` | counter | Total shared BoardHub snapshots built from PostgreSQL. | — |
| `sauti_console_phone_reveals_total` | counter | Total authorized RevealCallerPhone attempts. | [SautiConsolePhoneRevealBurst](../runbooks/console-api-operations.md) |
| `sauti_console_rate_limited_total` | counter | Total HTTP or RPC requests rejected by rate limiters. | — |
| `sauti_console_rpc_errors_total` | counter | Total Connect RPC calls returning server/internal errors. | [SautiConsoleAPIErrorBudgetFastBurn](../runbooks/console-api-operations.md) |
| `sauti_console_rpc_requests_total` | counter | Total Connect RPC calls handled by console-api. | [SautiConsoleAPIErrorBudgetFastBurn](../runbooks/console-api-operations.md) |

## dispatch-worker

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_dispatch_last_pass_age_seconds` | gauge | Seconds since the leader's last successful pass, or since its term began if it has completed none (0 on a standby). | [SautiDispatchPassStale](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_leader` | gauge | 1 while this instance leads dispatch. | [SautiDispatchLeaderMissing](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_loop_stuck` | gauge | 1 while a stalled dispatch loop still runs, so that this instance cannot lead until it is restarted. | [SautiDispatchLoopStuck](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_oldest_overdue_seconds` | gauge | How late the most overdue dispatch wake is. | [SautiDispatchOverdueHigh](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_overdue_read_ok` | gauge | 1 after a successful read of the overdue dispatch wakes, 0 after a failed one. | [SautiDispatchOverdueUnreadable](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_pass_failures_total` | counter | Dispatch passes that failed and were escalated. | [SautiDispatchPassFailing](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_stalls_total` | counter | Leader terms that ended because the dispatch loop had stalled. | [SautiDispatchStalled](../runbooks/dispatch-worker-down.md) |
| `sauti_dispatch_suspended` | gauge | 1 while dispatch is suspended (O6). | [SautiDispatchSuspended](../runbooks/suspension-and-resumption.md) |
| `sauti_sms_refused_total` | counter | SMS messages the provider refused: nothing was sent. | [SautiSMSFailing](../runbooks/sms-gateway-down.md) |
| `sauti_sms_sent_total` | counter | SMS messages the provider took. | [SautiSMSFailing](../runbooks/sms-gateway-down.md) |
| `sauti_sms_unknown_total` | counter | SMS messages whose result is unknown: the provider did not answer or was too busy, or Sauti could not read what the message needs. | [SautiSMSFailing](../runbooks/sms-gateway-down.md) |

## ems-link

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_ems_failed_total` | counter | Partner requests that ended in a 5xx status. | — |
| `sauti_ems_feed_age_seconds` | gauge | Seconds since the 912 feed last read the operational store. | — |
| `sauti_ems_messages_duplicate_total` | counter | Messages from partners that were recorded before. | — |
| `sauti_ems_messages_recorded_total` | counter | Messages from partners that were recorded. | — |
| `sauti_ems_partner_silence_seconds` | gauge | Seconds since the quietest expected partner was last answered. | — |
| `sauti_ems_rate_limited_total` | counter | Partner requests refused by a limit. | — |
| `sauti_ems_refused_total` | counter | Partner requests refused with a 4xx status. | — |
| `sauti_ems_requests_total` | counter | Requests from partners of the 912 link. | — |
| `sauti_ems_waiting_messages` | gauge | Messages that the partner's own address has not taken yet. | — |
| `sauti_ems_withheld_incidents` | gauge | Incidents whose latest state could not be shared with 912. | — |

## intake-gw

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_abandonment_sweep_failures_total` | counter | Runs of the abandonment sweeper that failed, as a whole or for an incident. | [SautiAbandonmentSweepFailing](../runbooks/intake-gateway-errors.md) |
| `sauti_dispatch_watchdog_failures_total` | counter | Runs of the dispatch watchdog that failed, as a whole or for an incident. | [SautiDispatchWatchdogFailing](../runbooks/intake-gateway-errors.md) |
| `sauti_escalation_gauges_leader` | gauge | 1 while this instance leads and exports the escalation gauges. | [SautiEscalationSignalStale](../runbooks/escalation-signal-stale.md) |
| `sauti_escalation_oldest_unacknowledged_seconds` | gauge | Age of the oldest unacknowledged escalation (0 when none). | [SautiEscalationUnacknowledged](../runbooks/no-eligible-responders.md) |
| `sauti_escalations_unacknowledged` | gauge | Open incidents with an escalation no coordinator has acknowledged. | — |
| `sauti_reports_from_one_number_unread` | gauge | 1 while the reports per phone number cannot be read. | [SautiReportsPerNumberUnread](../runbooks/surge.md) |
| `sauti_reports_from_one_number` | gauge | The most emergencies one phone number has opened in the last hour (0 on a standby, and while it cannot be read). | [SautiManyReportsFromOneNumber](../runbooks/surge.md) |
| `sauti_ussd_callback_duration_seconds` | histogram | USSD callback duration in seconds. | [SautiUSSDLatencyHigh](../runbooks/intake-gateway-errors.md) |
| `sauti_ussd_callbacks_total` | counter | USSD callbacks received with the right path token. | [SautiUSSDVoiceFallbackHigh](../runbooks/intake-gateway-errors.md), [SautiUSSDVoiceFallbackLowVolume](../runbooks/intake-gateway-errors.md) |
| `sauti_ussd_menu_failures_total` | counter | USSD callbacks whose number could not be looked up, or whose responder got no menu. | [SautiResponderMenuFailing](../runbooks/intake-gateway-errors.md) |
| `sauti_ussd_rejected_total` | counter | USSD callbacks refused before intake (wrong service code, media type or size): the caller got no answer. | [SautiUSSDCallbacksRefused](../runbooks/intake-gateway-errors.md) |
| `sauti_ussd_voice_fallback_total` | counter | USSD callbacks answered with the free voice line after a processing failure. | [SautiUSSDVoiceFallbackHigh](../runbooks/intake-gateway-errors.md), [SautiUSSDVoiceFallbackLowVolume](../runbooks/intake-gateway-errors.md) |
| `sauti_ussd_wrong_token_total` | counter | Requests to the USSD route without its token: a stranger's, or the network's with an old callback URL. | [SautiUSSDWrongToken](../runbooks/intake-gateway-errors.md) |

## ivr-controller

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_ivr_asterisk_unsupported` | gauge | 1 when Asterisk is not a release that Sauti supports, or does not tell its version. | [SautiAsteriskUnsupported](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_calls_not_placed_total` | counter | Calls that Sauti wanted to place and could not: Asterisk refused one, or a round of calls failed. | [SautiOutboundCallsFailing](../runbooks/voice-alerts-failing.md) |
| `sauti_ivr_calls_open` | gauge | Calls being served. | — |
| `sauti_ivr_calls_total` | counter | Calls that Asterisk gave to Sauti. | [SautiVoiceHandoverHigh](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_dropped_at_door_total` | counter | Calls that ended, or went to a coordinator, while the caller was offered a choice. | — |
| `sauti_ivr_events_connected` | gauge | 1 while this instance receives Asterisk's events, without which no call is served. | [SautiVoiceLineDown](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_handed_over_total` | counter | Calls put through to a coordinator because Sauti could not go on. | [SautiVoiceHandoverHigh](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_handover_escalation_lost_total` | counter | Hand-over escalations still refused after 10 minutes of retries. | [SautiIVRHandoverLost](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_handovers_unrecorded` | gauge | Hand-over escalations not yet stored; a restart would lose them. | [SautiIVRHandoverUnrecorded](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_lookup_failures_total` | counter | Callers who heard the emergency questions because Sauti could not look their number up, or whose waiting report could not ring the coordinator line. | [SautiVoiceLookupFailing](../runbooks/ivr-controller-down.md) |
| `sauti_ivr_outbound_lines_full` | gauge | 1 while calls that Sauti places wait for one of SAUTI_OUTBOUND_LINES. | [SautiOutboundLinesFull](../runbooks/voice-alerts-failing.md) |
| `sauti_ivr_outbound_ready` | gauge | 1 while this instance leads outbound calls and receives their events. | [SautiOutboundCallsDown](../runbooks/voice-alerts-failing.md) |
| `sauti_ivr_put_through_total` | counter | Red and silent callers put through to a coordinator as intended. | — |

## outbox-relay

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_audit_chain_diverged` | gauge | 1 when the ledger no longer matches the last witnessed checkpoint. | [SautiAuditChainDiverged](../runbooks/audit-ledger-verification-failure.md) |
| `sauti_audit_checkpoints_total` | counter | Signed audit checkpoints written. | [SautiAuditCheckpointsStopped](../runbooks/audit-ledger-verification-failure.md) |
| `sauti_event_default_partition_rows` | gauge | Events in the DEFAULT partition, as the leader last read them. | [SautiEventPartitionsMissing](../runbooks/event-partition-maintenance.md) |
| `sauti_event_partitions_ahead` | gauge | Coming months that have their event partition, up to the first that has none; 0 when the leader cannot read them, and on a standby. | [SautiEventPartitionsMissing](../runbooks/event-partition-maintenance.md) |
| `sauti_outbox_halted` | gauge | 1 while a poison row holds the audit relay. | [SautiOutboxPoison](../runbooks/outbox-poison-row.md) |
| `sauti_outbox_lag_seconds` | gauge | Age of the oldest undelivered audit outbox row. | [SautiOutboxRelayLag](../runbooks/outbox-relay-lag.md) |
| `sauti_outbox_leader` | gauge | 1 while this instance holds the relay leader lock. | [SautiAuditCheckpointsStopped](../runbooks/audit-ledger-verification-failure.md), [SautiEventPartitionsMissing](../runbooks/event-partition-maintenance.md), [SautiOutboxLeaderMissing](../runbooks/outbox-relay-lag.md) |
| `sauti_outbox_poison_total` | counter | Outbox rows that violated the audit payload contract. | — |
| `sauti_outbox_relayed_total` | counter | Outbox rows delivered to the audit ledger. | — |

## console-api and intake-gw

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_http_errors_total` | counter | HTTP requests that returned a 5xx status from the program. | [SautiConsoleAPIRequestsFailing](../runbooks/console-api-operations.md) |
| `sauti_http_inflight` | gauge | HTTP requests currently in flight on the program. | — |
| `sauti_http_request_duration_seconds` | histogram | HTTP request duration in seconds on the program. | [SautiConsoleAPILatencyHigh](../runbooks/console-api-operations.md) |
| `sauti_http_requests_total` | counter | HTTP requests handled by the program. | [SautiConsoleAPIRequestsFailing](../runbooks/console-api-operations.md) |

## console-api, dispatch-worker, intake-gw, ivr-controller and outbox-relay

| Metric | Kind | Meaning | Alert |
|---|---|---|---|
| `sauti_db_connections_in_use` | gauge | Operational store connections in use. For console-api these gauges cover only the primary operational pool (`SAUTI_OP_DSN`). They do not include the session pool or the optional reporting pool. | [SautiDatabaseConnectionsHigh](../runbooks/surge.md) |
| `sauti_db_connections_max` | gauge | Operational store connections this process may use. For console-api this is the primary operational pool only. | [SautiDatabaseConnectionsHigh](../runbooks/surge.md) |

