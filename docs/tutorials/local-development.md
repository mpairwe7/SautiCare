# Tutorial: run Sauti Dispatch locally

**Type:** Tutorial (Diátaxis) · About 15 minutes · Linux x86-64

By the end you will have run the test suites against a real PostgreSQL 18 and watched the M0 demo move one incident from a simulated phone into a verified, tamper-evident audit ledger.

## 1. Prerequisites

- Go: any version with `GOTOOLCHAIN=auto`. The module pins `toolchain go1.27.5`, and Go downloads it on first use.
- `curl` and `tar`, to fetch the pinned tools.
- Python 3.11 or newer, for the governance gates.
- No Docker is needed: each integration test process starts a private embedded PostgreSQL 18.6 with random credentials. The first run downloads it, about 30 MB.
- To use a shared server instead, set both `SAUTI_TEST_PG_DSN` and `SAUTI_TEST_ROLE_PASSWORD`.

## 2. Unit tests

```bash
scripts/ci/unit.sh
```

The unit script requires a C compiler so that the race detector runs ([ADR-0081](../adr/ADR-0081-production-store-tls-and-runtime-bounds.md)).

## 3. Integration tests and the M0 demo

```bash
go test -tags integration -count=1 -v ./tests/e2e/
```

You should see eight `✓ step` lines: the dial, the events, the relay, a ledger with no phone numbers, a signed checkpoint, verification, a detected tamper, and an idempotent retry. Then:

```bash
scripts/ci/integration.sh      # every integration test
```

## 4. The quality gates CI runs

```bash
scripts/ci/fmt.sh && scripts/ci/arch.sh && scripts/ci/sqlc-diff.sh
python3 -m venv .venv && .venv/bin/pip install --require-hashes --no-deps -r governance/requirements.txt
PYTHON=.venv/bin/python AMENDGATE_BASE=main scripts/ci/governance.sh
```

## 5. Run the processes against a development server (optional)

With a disposable PostgreSQL 18 superuser URL in `SAUTI_TEST_PG_DSN`:

```bash
export SAUTI_DEV_DB_PASSWORD=change-me-dev-only
go run ./cmd/sautictl dev-bootstrap --admin-dsn "$SAUTI_TEST_PG_DSN" --migrate
go run ./cmd/sautictl dev-keygen --dir .devkeys
cp .env.example .env   # adjust the host and port in the DSNs to your server
set -a; . ./.env; set +a
go run ./cmd/sautictl gazetteer load --file config/gated/gazetteer.yaml --dsn "${SAUTI_OP_DSN/op_intake:/op_owner:}"
go run ./cmd/intake-gw &
SAUTI_OP_DSN="${SAUTI_OP_DSN/op_intake:/op_relay:}" SAUTI_ADMIN_ADDR=127.0.0.1:9103 go run ./cmd/outbox-relay &
```

intake-gw does not start without a gazetteer, the list of wards and landmarks that a caller chooses from. The `gazetteer load` line stores the one of this repository. Only the owner of the store, `op_owner`, may do that. You can repeat the line: the same version changes nothing.

`.env` is written for intake-gw. The relay needs its own operational role, `op_relay`, to claim and mark outbox rows (`op_intake` cannot). It also needs its own health and metrics address, because `SAUTI_ADMIN_ADDR=127.0.0.1:9100` is intake-gw's and a second process cannot bind it. The last line overrides both for the relay only. `127.0.0.1:9103` is the relay's default.

Next, read `docs/explanation/architecture.md`, then the ADR index.
