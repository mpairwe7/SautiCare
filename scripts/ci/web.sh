#!/usr/bin/env bash
# Coordinator console frontend checks (TypeScript 7.1, Biome, Vitest, Vite 8).
set -euo pipefail
cd "$(dirname "$0")/../../web/console"

if [ "${SAUTI_SKIP_PNPM_INSTALL:-0}" != "1" ]; then
  pnpm install --frozen-lockfile --ignore-scripts
fi
./node_modules/.bin/tsc --noEmit
./node_modules/.bin/biome check .
./node_modules/.bin/vitest run
./node_modules/.bin/vite build
