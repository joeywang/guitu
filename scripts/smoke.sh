#!/usr/bin/env bash
# End to end check of guitu-proxy and guitu-api on loopback.
# Usage: bash scripts/smoke.sh   (run from the repository root; needs internet access)
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
proxy_port=18080
api_port=18787
api="http://127.0.0.1:$api_port/v1"
work="$(mktemp -d)"
email="smoke@example.com"
export GUITU_SECRET="smoke-secret"
export GUITU_NODE_TOKEN="smoke-node-token"

go -C "$root/proxy" build -o "$root/bin/" ./cmd/...

"$root/bin/guitu-api" -listen "127.0.0.1:$api_port" -db "$work/guitu.db" \
  -rules "$root/rules/rules.json" -nodes "http://127.0.0.1:$proxy_port" 2>"$work/api.log" &
api_pid=$!
"$root/bin/guitu-proxy" -listen "127.0.0.1:$proxy_port" -rules "$root/rules/rules.json" \
  -report-url "$api/nodes/usage" -report-every 1s 2>"$work/proxy.log" &
proxy_pid=$!
trap 'kill "$proxy_pid" "$api_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
sleep 1

failures=0
expect() {
  local label="$1" want="$2" got="$3"
  if [ "$got" = "$want" ]; then
    echo "PASS  $label ($got)"
  else
    echo "FAIL  $label: got $got, want $want"
    failures=$((failures + 1))
  fi
}

post() {
  curl -s -o "$work/body" -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$@"
}

expect "request a sign in code" 204 "$(post -d "{\"email\":\"$email\"}" "$api/auth/code")"
code="$(sed -n 's/.*sign in code for .*: \([0-9]\{6\}\)$/\1/p' "$work/api.log" | tail -1)"
expect "wrong code is refused" 401 "$(post -d "{\"email\":\"$email\",\"code\":\"nope\"}" "$api/auth/verify")"
expect "right code signs in" 200 "$(post -d "{\"email\":\"$email\",\"code\":\"$code\"}" "$api/auth/verify")"
session="$(jq -r .session "$work/body")"

expect "credential without a session is refused" 401 "$(post "$api/credentials")"
expect "credential with a session" 200 "$(post -H "Authorization: Bearer $session" "$api/credentials")"
username="$(jq -r .username "$work/body")"
password="$(jq -r .password "$work/body")"

connect_status() {
  curl -s -o /dev/null -w '%{http_connect}' --max-time 20 -x "http://127.0.0.1:$proxy_port" "$@" || true
}

expect "tunnel to an allowed site" 200 \
  "$(connect_status --proxy-user "$username:$password" https://www.bilibili.com/)"
expect "site outside the allowlist" 403 \
  "$(connect_status --proxy-user "$username:$password" https://example.com/)"
expect "tunnel without a credential" 407 \
  "$(connect_status https://www.bilibili.com/)"
expect "tunnel with a wrong password" 407 \
  "$(connect_status --proxy-user "$username:wrong" https://www.bilibili.com/)"

sleep 3
used="$(curl -s -H "Authorization: Bearer $session" "$api/me" | jq -r .used_today_bytes)"
if [ "$used" -gt 0 ] 2>/dev/null; then
  echo "PASS  node reported usage to the API ($used bytes on the account)"
else
  echo "FAIL  no usage on the account after a tunnel: $used"
  failures=$((failures + 1))
fi

"$root/bin/guitu-api" -db "$work/guitu.db" grant "$email" 30 >/dev/null
expect "plan after a membership grant" member \
  "$(curl -s -H "Authorization: Bearer $session" "$api/me" | jq -r .plan)"

exit "$failures"
