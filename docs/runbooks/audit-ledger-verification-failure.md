# Runbook: Audit ledger verification failure

| Field | Value |
|---|---|
| Owner | Platform engineering on call, with the Data Protection Officer |
| Severity | SEV-1 (possible integrity breach) |
| Alert / trigger | `SautiAuditChainDiverged`; `sautictl verify-ledger` exits non-zero (nightly job, restore drill, or manual run) |
| Last reviewed: | 2026-12-23 |
| Last drilled | Not yet drilled (M0, development only) |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary

The hash-chained audit ledger (ADR-0005) no longer verifies: an entry's hash does not match its canonical encoding, the sequence has a gap, a checkpoint signature is invalid, or a checkpoint vouches for entries that are gone (truncation). Treat it as a suspected personal-data or integrity breach until proven otherwise.

## Triggers and detection

* `SautiAuditChainDiverged`: `max(sauti_audit_chain_diverged) >= 1` for 1 minute.
* Nightly `sautictl verify-ledger --dsn <audit_reader> --pubkey-file <published key> --witness-dir <witness copy>` (P0 schedule).
* `sauti_audit_chain_diverged` = 1 on outbox-relay: the checkpointer refused to sign. It returns to 0 on the next successful checkpoint.
* outbox-relay exits a leadership term with "refusing to checkpoint" when the witness store does not verify at takeover. During a term, the relay reads the witness again before every checkpoint; a note that does not parse or verify logs `audit checkpoint failed` with `witness note` and no checkpoint is signed until it is resolved.
* `sautictl verify-ledger` printing `WARNING: --witness-dir holds no checkpoints` and exiting 1: the witness copy is missing (unmounted volume, wrong path). The run refuses to report `ledger OK` without it. Restore the witness copy and re-run; do not switch the job to `--no-witness`.
* Every restore drill and every analytic restore.
* Output names `first_bad_seq` and the first problem.

## Impact

* **Dispatch is not affected**: the relay keeps appending and the operational store is unaffected.
* The audit trail's evidential value for fidelity, deviations and payments (ISP §5.5) is in question from `first_bad_seq` onwards.

## Diagnosis

1. Run `sautictl verify-ledger --dsn <audit_reader> --pubkey-file <published key> --witness-dir <witness copy>` and record the full output. **Always pass the witness.** A database owner who rewrites an entry, recomputes the chain and deletes the database checkpoints fools chain-only verification; only `witnesses_bad > 0` reveals it.
2. Each witness file `checkpoint-<seq>-<time>.txt` carries the signed head at that sequence. The last witness that still verifies proves the ledger was intact up to that sequence.
3. `sauti_audit_chain_diverged = 1`, or the outbox-relay log `AUDIT LEDGER DIVERGED`, means the relay refused to sign a new checkpoint because the ledger no longer holds the head of a witnessed checkpoint: the latest one, or any note it had not seen before (including one written by `sautictl checkpoint` during the term). Treat it exactly like a verification failure. `sautictl checkpoint` refuses in the same situation. A relay refusal that follows a manual checkpoint is not caused by it: the manual note is honest evidence that history changed after it was signed. Never delete or move a witness note to make the refusal stop.
4. Check `pg_stat_activity` and the PostgreSQL logs for superuser sessions, `ALTER TABLE … DISABLE TRIGGER`, and `UPDATE`/`DELETE` on `audit.entries` or `audit.checkpoints`.
5. Cross-check: for the incidents involved, `op.incident_events` payload hashes must match `audit.entries.payload_sha256`.

## Mitigation

1. **Preserve evidence first**: take a ZFS snapshot of the audit database host and copy the witness directory read-only. Do not "repair" the ledger.
2. Revoke any credential that could have been used and rotate the `audit_owner` password through OpenBao.
3. Restore the audit store from the most recent backup whose ledger verifies up to the last good checkpoint into a side instance, for comparison only.
4. Record the event in the breach register and open a breach case (ISP §7).

## Escalation

* Immediately: the DPO and the Company Secretary, by voice.
* Within 24 hours: internal notice to the CEO, DPO, Company Secretary and PI (ISP §7).
* Immediately: PDPO notification under DPPA s.23 (`due_immediate` on the breach register; Form 7). R12's 24 h / 48 h / 72 h / 7 day clocks remain internal ISP timers. Within 7 days: the ethics committee, for study data. PDPO registration itself is out of scope.

## Verification

Close only when both hold:

1. `sautictl verify-ledger --dsn <audit_reader DSN of the active audit store> --pubkey-file <published key> --witness-dir <witness copy>`, run against the **active** ledger (the one outbox-relay appends to), reports `ledger OK` with `witnesses_bad=0`. A `ledger OK` from the side instance restored in Mitigation step 3, or from a run with `--no-witness`, does not allow closure: the side instance is for comparison only, and the active ledger may still hold altered history.
2. The breach case records the root cause.

## References

ADR-0005; `docs/reference/audit-canonical-encoding.md`; `internal/audit/verify.go`; ISP §5.5, §7.
