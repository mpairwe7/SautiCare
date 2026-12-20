# Dependencies

**Type:** Reference (Diátaxis) · **Policy:** [ADR-0015](../adr/ADR-0015-dependency-and-supply-chain-policy.md) · Verified 2026-11-12

Every dependency needs a note here before it merges, covering why it is needed, its licence, maintainer health and the fallback (Build Prompt §17).

## Shipped (runtime)

| Module | Version | Licence | Why | Health | Fallback |
|---|---|---|---|---|---|
| `github.com/jackc/pgx/v5` | v5.13.0 | MIT | PostgreSQL driver and pool (stack choice) | very active; ≥ 5.12.0 required (two GHSAs fixed) | `database/sql` + lib/pq (degraded) |
| `go.yaml.in/yaml/v4` | v4.0.0 | Apache-2.0 / MIT | strict YAML decoding of versioned configuration and (M1) triage tables | maintained by the YAML organisation (successor of go-yaml) | JSON configuration via `encoding/json` |
| indirect: `jackc/pgpassfile`, `jackc/pgservicefile`, `jackc/puddle/v2`, `golang.org/x/text`, `golang.org/x/sync` | pinned in `go.sum` | MIT / BSD-3-Clause | pgx internals | — | — |
| `cel.dev/cel-go` | v0.33.2 (2026-10-30) | Apache-2.0 | conditions of the signed triage decision table (ADR-0019); the expression language Kubernetes uses for admission policy | Google-maintained, monthly releases; module path moved from `github.com/google/cel-go` | hand-written Go `switch` behind the same `triage.Engine` interface (loses clinician-editable rules) |
| `github.com/coder/websocket` | v1.8.15 (2026-06-15) | ISC | the ARI event stream: Go's standard library has no WebSocket client (ADR-0023) | maintained by Coder; no dependencies | `golang.org/x/net/websocket` (deprecated) behind the same `ari.Client` |
| `connectrpc.com/connect/v2` | v2.2.0 | Apache-2.0 | Connect RPC v2 server, streaming and error protocol for `cmd/console-api` (ADR-0049) | Buf-maintained, active v2 line | standard `net/http` JSON/SSE handlers behind the same domain ports |
| `google.golang.org/protobuf` | v1.36.11 | BSD-3-Clause | protobuf runtime (promoted from indirect by Connect RPC v2) | Google-maintained | — |
| indirect (cel-go): `cel.dev/expr`, `github.com/antlr4-go/antlr/v4`, `google.golang.org/genproto/googleapis/{api,rpc}`, `golang.org/x/exp`, `go.yaml.in/yaml/v3` | pinned in `go.sum` | Apache-2.0 / BSD-3-Clause / MIT | CEL parser, checker and value types | — | — |

The standard library covers UUIDs (`uuid`, Go 1.27), ML-DSA (`crypto/mldsa`), HKDF, AES-GCM, HTTP, logging and metrics.

## Test only (never shipped)

| Module | Version | Licence | Why |
|---|---|---|---|
| `github.com/fergusstrange/embedded-postgres/v2` | v2.0.1 | MIT | PostgreSQL 18.6 for integration tests without a container runtime (ADR-0012) |

## Build and scan tools (pinned, not linked)

| Tool | Version | Pinning |
|---|---|---|
| Go toolchain | go1.27.5 | `toolchain` directive in `go.mod` |
| sqlc | v1.31.1 | release binary sha256 in `scripts/tools/install-sqlc.sh` |
| golangci-lint | v2.15.0 | GitHub Action pinned by commit SHA; local binary via `scripts/tools/fetch.sh` |
| gitleaks / osv-scanner | v8.30.1 / v2.7.1 | release binaries sha256 in `scripts/tools/install-scanners.sh` |
| promtool (alert rule checks and tests) | v3.13.5, Prometheus 3.13 LTS (supported to 2027-07-31) | release tarball sha256, from the release's `sha256sums.txt`, in `scripts/tools/install-promtool.sh` (verified 2026-11-14) |
| govulncheck / cyclonedx-gomod | v1.9.0 / v1.12.0 | `build/tools.mod` (`go tool -modfile=build/tools.mod …`) |
| PyYAML (governance gates) | 6.0.3 | `governance/requirements.txt` with `--require-hashes` |
| GitHub Actions | checkout v7.0.1, setup-go v7.0.0, setup-python v7.1.0, upload-artifact v7.0.2, golangci-lint-action v9.3.0 | full commit SHAs in `.github/workflows/ci.yml` |
| PostgreSQL CI image | postgres:18.6 | digest in `.github/workflows/ci.yml` |
| `protoc-gen-go` / `protoc-gen-connect-go` | v1.36.11 / v2.2.0 | `build/tools.mod` |

## Console web app (`web/console/`, pinned in `pnpm-lock.yaml`)

| Package | Version | Licence | Role |
|---|---|---|---|
| `react` / `react-dom` | 19.3.1 | MIT | UI runtime |
| `@bufbuild/protobuf` | 2.17.0 | Apache-2.0 AND BSD-3-Clause | Protobuf-ES v2 runtime |
| `@connectrpc/connect` / `@connectrpc/connect-web` | 2.4.2 | Apache-2.0 | Connect RPC v2 browser client & server streaming |
| `@tanstack/react-query` | 5.108.9 | MIT | Server-state caching (excludes `RevealCallerPhone`) |
| `maplibre-gl` / `pmtiles` | 6.23.0 / 4.5.0 | BSD-3-Clause | Self-hosted vector maps with SVG grid fallback |
| `lucide-react` | 1.94.0 | ISC | Operational UI icons |
| `typescript` (dev) | 7.1.2 | Apache-2.0 | Native Go TypeScript compiler (`erasableSyntaxOnly`) |
| `vite` / `@vitejs/plugin-react` (dev) | 8.4.4 / 6.3.1 | MIT | Rolldown bundler & React transform |
| `tailwindcss` / `@tailwindcss/vite` (dev) | 4.3.5 | MIT | CSS-first `@theme` styling |
| `@biomejs/biome` (dev) | 2.6.11 | MIT OR Apache-2.0 | Lint & format gate |
| `@bufbuild/buf` / `@bufbuild/protoc-gen-es` (dev) | 1.76.0 / 2.17.0 | Apache-2.0 | Proto lint & unified v2 codegen |
| `vitest` / `jsdom` (dev) | 5.1.2 / 27.4.0 | MIT | Unit tests |
| `@playwright/test` / `@axe-core/playwright` (dev) | 1.66.1 / 4.14.1 | Apache-2.0 / MPL-2.0 | E2E & WCAG 2.2 AA accessibility audit |
