#!/usr/bin/env bash
# Exercise the built popup and worker without starting a proxy or contacting external sites.
set -euo pipefail
cd "$(dirname "$0")/.."
pnpm -C extension build
pnpm -C extension exec playwright test popup.e2e.ts --forbid-only
