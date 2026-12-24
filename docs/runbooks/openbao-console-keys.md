# Runbook: OpenBao keys for console-api

| Field | Value |
|---|---|
| Owner | Platform operations / On-call engineer |
| Severity | SEV-2 (console cannot reveal caller phones; dispatch continues) |
| Alert / trigger | Production `console-api` exits because OpenBao is unconfigured, sealed, or unreachable |
| Last reviewed: | 2026-12-24 |
| Last drilled | not yet drilled |
| Drill every | 90 days (lab); production hardware drills wait for P0 |

## Summary
Restore the production `KeyProvider` so `console-api` can unwrap identifier keys from OpenBao. There is no production key file. This tree still refuses production while protocol content is pending.

## Triggers and detection
- Process error names `openbao: unconfigured` or `openbao: unreachable or refused`.
- OpenBao `/v1/sys/health` is not 200.
- KV or Transit returns a non-200 status, or the unwrapped key is not 32 bytes.

## Impact
Console phone reveal cannot start. Do not copy development `keys.json` onto a production host.

## Diagnosis
1. Confirm `SAUTI_OPENBAO_ADDR` is HTTPS and not a loopback or `.local` host.
2. Confirm a token or AppRole `role_id`/`secret_id` is present and not logged.
3. `GET $SAUTI_OPENBAO_ADDR/v1/sys/health` — 200 active, 503 sealed, 501 uninitialized.
4. Read `SAUTI_OPENBAO_KV_MOUNT`, `SAUTI_OPENBAO_KV_PATH`, `SAUTI_OPENBAO_TRANSIT_MOUNT` and `SAUTI_OPENBAO_TRANSIT_KEY` first. The defaults are KV path `secret/sauti/operational/identifiers` and Transit key `sauti-identifiers`.

## Mitigation
1. Unseal OpenBao through the recorded ceremony. Do not disable TLS to "make it work".
2. Restore AppRole credentials from the operator secret path. Rotate a leaked secret_id.
3. If the identifiers secret is missing, restore it from the OpenBao backup; do not invent key bytes in git.
4. Restart `console-api` only after health is 200.

## Escalation
Escalate seal, HSM, or suspected key compromise to platform operations and the Data Protection Officer. Crypto-shredding remains a DPO-controlled OpenBao operation.

## Verification
1. OpenBao health is 200.
2. `console-api` still refuses this committed tree because protocol content is pending.
3. After later gates pass, process start unwraps `operational.identifiers` and `/auth/login` is served only with a real HTTPS IdP.

## References
- [ADR-0013](../adr/ADR-0013-envelope-encryption-and-dev-keys.md)
- [ADR-0060](../adr/ADR-0060-production-oidc-openbao-console-login.md)
- [`deploy/idp/openbao-console-keys.md`](../../deploy/idp/openbao-console-keys.md)
