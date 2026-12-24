# internal/pseudonymiser

Consent-gated export of coded study records. Lab tests use synthetic study IDs only. A restore replays the suppression ledger before the analytic store goes back online. Production refuses live export without OpenBao.

- **Milestone:** M6 Research data.
- **Owner:** the repository owner.
- **Constraints:** never imports `internal/platform`; no caller identifier leaves this context.
