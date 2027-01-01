# Runbook: surge — more emergencies than responders

| Field | Value |
|---|---|
| Owner | coordinator lead, with the technical operator on call |
| Severity | SEV-2 (calls wait longer for a responder); SEV-1 if red calls wait past the red escalation time |
| Alert / trigger | `sautictl dispatch status` shows `surge: YES`; many `no_eligible_responder` or `red_no_acceptance` escalations; the calls that wait and the free responders on the console's Reliability tab; the warnings `SautiManyReportsFromOneNumber`, `SautiReportsPerNumberUnread` and `SautiDatabaseConnectionsHigh` |
| Last reviewed: | 2026-12-27 |
| Last drilled | not yet drilled |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary
In a surge, more calls are waiting for a first acceptance than there are responders free (eligible, holding no open assignment). Nothing is dropped ([ADR-0028](../adr/ADR-0028-masked-bridge-and-surge.md)):
- Every call with a role still open wakes every ring interval and alerts whoever has become free.
- Calls are served most severe first, then the oldest call (T2) first.
- Coordinators are escalated to as usual.

## Triggers and detection
- `sautictl dispatch status --dsn <op_readonly DSN>` prints `surge: YES (N waiting, M free responders)`.
- As `op_readonly`, the queue in the order dispatch serves it:

  ```sql
  SELECT i.reference, i.severity, i.t2
    FROM op.incidents i
   WHERE i.state = 'dispatching'
   ORDER BY CASE i.severity WHEN 'red' THEN 0 WHEN 'yellow' THEN 1 ELSE 2 END, i.t2;
  ```

- `SautiManyReportsFromOneNumber`: one phone number opened 5 or more emergencies in an hour (`sauti_reports_from_one_number`). See "Many reports from one number" below.
- `SautiReportsPerNumberUnread`: for 10 minutes intake-gw could not count them (`sauti_reports_from_one_number_unread`; log line `reports per number not read`, with the cause). Reports go on as normal. Treat it as a slow or failing database.
- `SautiDatabaseConnectionsHigh`: for 2 minutes a process used at least 90 percent of its database connections (`sauti_db_connections_in_use` of `sauti_db_connections_max`). For console-api those gauges cover only the primary operational pool, not the session or reporting pools. See "Database connections nearly used up" below.

## Impact
Calls wait longer for a responder; red calls may pass the 3-minute red escalation (decision 2), which escalates them to a coordinator.

## Diagnosis
1. Is it real demand (a mass-casualty event, a road crash) or lost capacity? Check `free responders` against the registry: many responders switched off, an availability period ended at a shift change, or gates lapsed (insurance, certification).
2. Are responders stuck on assignments that should have been released (incidents closed late)?

## Mitigation
1. Coordinators work the escalation list, most severe first, and hand calls to health centres or other services as the protocol allows.
2. Ask off-duty responders to switch on through the USSD menu (option 3). Each switch-on is picked up within one ring interval.
3. Close incidents that are over, so their responders are free again.
4. Do **not** suspend dispatch to "clear the queue". Suspension stops alerts to responders altogether (O6). It is for an unsafe system, not for load.

### Many reports from one number
Nothing is blocked, and nothing should be: a family or a village may share one phone, and each report is served as any other. In the hour after a new lookup key comes into use, one number counts as two, so the alert may come late, or not at all if no more reports come.
1. As `op_intake` on Sauti's servers, list the reports, one line for each number. The number itself is not shown:

   ```sql
   SELECT array_agg(DISTINCT i.reference) AS reports
     FROM op.sessions s JOIN op.incidents i ON i.id = s.incident_id
    WHERE s.phone_mac IS NOT NULL AND s.started_at > now() - interval '1 hour' AND i.created_at > now() - interval '1 hour'
    GROUP BY s.phone_mac HAVING count(DISTINCT s.incident_id) >= 5;
   ```
2. A coordinator opens the incidents on the console and rings the caller. One person with many patients needs more help, not less.
3. If the reports are false, the coordinator closes each one, so that its responders are free again. Tell the Data Protection Officer and the PI before you ask the network about the number.

### Database connections nearly used up
1. The metric's `instance` names the process. Look for slow statements, as a database operator with `pg_read_all_stats`: `SELECT pid, application_name, state, wait_event_type, now() - query_start AS running FROM pg_stat_activity WHERE state <> 'idle' ORDER BY running DESC NULLS LAST;`
2. If many wait for one lock, find its holder with `pg_blocking_pids(<pid>)`.
3. If the disk is slow, each commit is slow, and everything waits. Look for a backup, a checkpoint or another program on the same disk.

## Escalation
Coordinator lead immediately for red calls waiting past 3 minutes; the PI if the surge lasts more than an hour (a reportable event for the study).

## Verification
`surge: no`, and the queue query returns no red calls older than the red escalation time.

## References
[ADR-0028](../adr/ADR-0028-masked-bridge-and-surge.md), [ADR-0024](../adr/ADR-0024-dispatch-planners-and-postgresql-scheduler.md), [no-eligible-responders.md](no-eligible-responders.md), [suspension-and-resumption.md](suspension-and-resumption.md), Build Prompt §10.4.
