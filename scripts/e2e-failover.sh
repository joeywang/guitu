#!/usr/bin/env bash
# Browser test of failover between two nodes: one dies in the middle of a session, one is full.
# Usage: bash scripts/e2e-failover.sh   (run from the repository root; needs internet access)
# Uses ports 8787, 28080 and 28082. The test starts and stops the nodes itself.
# Probing is off, so the API offers both nodes whatever their state and only the browser's behaviour is tested.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
export GUITU_SECRET="e2e-secret"
export GUITU_NODE_TOKEN="e2e-node-token"
export GUITU_API_LOG="$work/api.log"
export GUITU_PROXY_BIN="$root/bin/guitu-proxy"
export GUITU_RULES="$root/rules/rules.json"

go -C "$root/proxy" build -o "$root/bin/" ./cmd/...
pnpm -C "$root/extension" build

"$root/bin/guitu-api" -listen 127.0.0.1:8787 -db "$work/guitu.db" -rules "$GUITU_RULES" \
  -nodes http://127.0.0.1:28080,http://localhost:28082 -probe-every 0 2>"$GUITU_API_LOG" &
api_pid=$!
trap 'kill "$api_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
sleep 1

pnpm -C "$root/extension" exec playwright test failover.e2e.ts
