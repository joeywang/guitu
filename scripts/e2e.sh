#!/usr/bin/env bash
# Browser test: loads the built extension in Chromium against a real guitu-api and guitu-proxy.
# Usage: bash scripts/e2e.sh   (run from the repository root; needs internet access)
# Requires the local extension API port 8787 and test node port 28080 to be free.
# Also uses port 28082 for a second node. The API lists a dead node first (127.0.0.2:28081, nothing listens
# there), then the two live ones, so the test covers both holding a node back and choosing between nodes.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
export GUITU_SECRET="e2e-secret"
export GUITU_NODE_TOKEN="e2e-node-token"
export GUITU_API_LOG="$work/api.log"

go -C "$root/proxy" build -o "$root/bin/" ./cmd/...
pnpm -C "$root/extension" build

"$root/bin/guitu-api" -listen 127.0.0.1:8787 -db "$work/guitu.db" \
  -rules "$root/rules/rules.json" -nodes http://127.0.0.2:28081,http://localhost:28082,http://127.0.0.1:28080 -probe-every 5s -fake-payments -fake-ads 2>"$GUITU_API_LOG" &
api_pid=$!
"$root/bin/guitu-proxy" -listen 127.0.0.1:28080 -rules "$root/rules/rules.json" \
  -report-url http://127.0.0.1:8787/v1/nodes/usage -report-every 1s 2>"$work/proxy.log" &
proxy_pid=$!
"$root/bin/guitu-proxy" -listen 127.0.0.1:28082 -rules "$root/rules/rules.json" \
  -report-url http://127.0.0.1:8787/v1/nodes/usage -report-every 1s 2>"$work/proxy2.log" &
second_proxy_pid=$!
trap 'kill "$proxy_pid" "$second_proxy_pid" "$api_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
sleep 1

pnpm -C "$root/extension" exec playwright test extension.e2e.ts
