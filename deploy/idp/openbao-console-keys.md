# OpenBao keys for console-api (not live)

Production `console-api` reads identifier period keys from OpenBao. This note is an operator checklist. It does not create a cluster, unseal keys, or mark Sauti production-ready.

1. Run OpenBao with TLS (`tls_min_version` at least `tls12`) on a non-loopback HTTPS address in Uganda.
2. Enable KV v2 at `secret/` and Transit at `transit/`. Prefer Transit `external-key` backed by an HSM when that hardware exists (OpenBao 2.7 External Keys).
3. Create Transit key `sauti-identifiers`. Wrap each 32-byte AES-256 period key with Transit encrypt; store only the ciphertext.
4. Write KV v2 secret `secret/sauti/operational/identifiers` with `current_id`, `current_wrapped`, and optional `previous_id` / `previous_wrapped`.
5. Give `console-api` a least-privilege AppRole that can read that KV path and decrypt with `sauti-identifiers`. Inject `SAUTI_OPENBAO_ADDR` plus `SAUTI_OPENBAO_TOKEN` or AppRole credentials at process start. Never commit them.
6. If OpenBao is sealed, unreachable, or missing the secret, `console-api` refuses to start.

HSM procurement, unseal ceremony, and Uganda hosting remain external.
