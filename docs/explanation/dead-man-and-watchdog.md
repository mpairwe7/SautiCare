# Dead-man switch and Watchdog

**Type:** Explanation (Diátaxis) · **Related:** [alerting pipeline runbook](../runbooks/alerting-pipeline-down.md), [ADR-0041](../adr/ADR-0041-evaluation-strategy-and-quality-gates.md)

The `Watchdog` alert in `build/prometheus/sauti-rules.yml` fires at every evaluation. Its arrival proves the path from Prometheus through Alertmanager (`build/alertmanager/alertmanager.yml`) to a receiver. A Watchdog that stops arriving is the only signal that Prometheus, Alertmanager, or the paging path itself is down.

The dead-man receiver lives off the monitoring host. Lab routing uses loopback placeholder URLs. P0 provisions the live switch, the window, and the Uganda-hosted receiver. This document does not claim that production paging hardware was deployed or drilled.

## Local drill

`tests/drills/run-local.sh` checks that the Watchdog rule, the Alertmanager dead-man route, and the ledger/restore scripts exist. A run against lab DSNs is recorded as local/dev only.
