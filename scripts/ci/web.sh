#!/usr/bin/env bash
# Coordinator console frontend checks (TypeScript 7.1, Biome, Vitest, Vite 8).
set -euo pipefail
cd "$(dirname "$0")/../../web/console"

pnpm install --frozen-lockfile --ignore-scripts
./node_modules/.bin/tsc --noEmit
./node_modules/.bin/biome check .
./node_modules/.bin/vitest run
./node_modules/.bin/vite build
