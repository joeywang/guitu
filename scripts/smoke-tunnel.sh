#!/usr/bin/env bash
# End to end check of two hops on loopback: curl -> guitu-proxy as entry -> guitu-exit -> the site.
# Usage: bash scripts/smoke-tunnel.sh   (run from the repository root; needs internet access and openssl)
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
entry_port=18081
exit_port=18443
# Nothing listens here, so every run also shows the entry moving on to the second exit.
dead_exit_port=18444
api_port=18788
api="http://127.0.0.1:$api_port/v1"
work="$(mktemp -d)"
email="tunnel@example.com"
export GUITU_SECRET="smoke-secret"
export GUITU_NODE_TOKEN="smoke-node-token"

go -C "$root/proxy" build -o "$root/bin/" ./cmd/...

new_key() {
  openssl ecparam -name prime256v1 -genkey -noout -out "$1" 2>/dev/null
}
issue() {
  local name="$1" ca="$2"
  new_key "$work/$name.key"
  openssl req -new -key "$work/$name.key" -subj "/CN=$name" -out "$work/$name.csr" 2>/dev/null
  printf 'subjectAltName=IP:127.0.0.1\n' >"$work/$name.ext"
  openssl x509 -req -in "$work/$name.csr" -CA "$work/$ca.pem" -CAkey "$work/$ca.key" -CAcreateserial \
    -days 1 -extfile "$work/$name.ext" -out "$work/$name.pem" 2>/dev/null
}
new_authority() {
  new_key "$work/$1.key"
  printf 'basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign\n' >"$work/$1.ext"
  openssl req -new -key "$work/$1.key" -subj "/CN=$1" -out "$work/$1.csr" 2>/dev/null
  openssl x509 -req -in "$work/$1.csr" -signkey "$work/$1.key" -days 1 \
    -extfile "$work/$1.ext" -out "$work/$1.pem" 2>/dev/null
}
new_authority ca
new_authority other-ca
issue exit ca
issue entry ca
issue stranger other-ca

"$root/bin/guitu-api" -listen "127.0.0.1:$api_port" -db "$work/guitu.db" \
  -rules "$root/rules/rules.json" -nodes "http://127.0.0.1:$entry_port" -probe-every 3s 2>"$work/api.log" &
api_pid=$!
"$root/bin/guitu-exit" -listen "127.0.0.1:$exit_port" -rules "$root/rules/rules.json" \
  -cert "$work/exit.pem" -key "$work/exit.key" -ca "$work/ca.pem" 2>"$work/exit.log" &
exit_pid=$!
"$root/bin/guitu-proxy" -listen "127.0.0.1:$entry_port" -rules "$root/rules/rules.json" \
  -exit "127.0.0.1:$dead_exit_port,127.0.0.1:$exit_port" -tunnel-cert "$work/entry.pem" -tunnel-key "$work/entry.key" \
  -tunnel-ca "$work/ca.pem" -name uk1 -exit-check-every 2s -exit-report-url "$api/nodes/exits" \
  2>"$work/entry.log" &
entry_pid=$!
trap 'kill "$entry_pid" "$exit_pid" "$api_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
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
expect "sign in" 200 "$(post -d "{\"email\":\"$email\",\"code\":\"$code\"}" "$api/auth/verify")"
session="$(jq -r .session "$work/body")"
expect "credential" 200 "$(post -H "Authorization: Bearer $session" "$api/credentials")"
username="$(jq -r .username "$work/body")"
password="$(jq -r .password "$work/body")"

through_entry() {
  curl -s -o /dev/null --max-time 20 -x "http://127.0.0.1:$entry_port" "$@" || true
}

expect "page loads across two hops, past an exit that is down" 200 \
  "$(through_entry -w '%{http_connect}' --proxy-user "$username:$password" https://www.bilibili.com/)"
expect "entry still asks for a credential" 407 \
  "$(through_entry -w '%{http_connect}' https://www.bilibili.com/)"
expect "entry still refuses a site outside the list" 403 \
  "$(through_entry -w '%{http_connect}' --proxy-user "$username:$password" https://example.com/)"

# 000 means the TLS handshake itself was refused, so no HTTP status exists.
to_exit() {
  curl -s -o /dev/null -w '%{http_code}' --max-time 10 --http2 --cacert "$work/ca.pem" "$@" \
    "https://127.0.0.1:$exit_port/" || true
}
expect "exit refuses a caller with no certificate" 000 "$(to_exit)"
expect "exit refuses a certificate from another authority" 000 \
  "$(to_exit --cert "$work/stranger.pem" --key "$work/stranger.key")"
expect "exit answers an entry certificate, and only CONNECT" 405 \
  "$(to_exit --cert "$work/entry.pem" --key "$work/entry.key")"

# The API's probes go through the entry like any browser, so what they report is what the exit sees.
probe_statuses() {
  curl -s "$api/status" | jq -c '[.. | .status? // empty | strings | select(. != "untested")] | unique'
}
wait_for_probes() {
  local filter="$1"
  for _ in $(seq 1 20); do
    if [ "$(probe_statuses | jq "$filter")" = "true" ]; then
      echo true
      return
    fi
    sleep 1
  done
  echo "false, statuses $(probe_statuses)"
}
expect "status probes get an answer across two hops" true \
  "$(wait_for_probes 'length > 0 and all(. != "error")')"
# One line per exit as the entry last reported it: address, reachable, in use.
reported_exits() {
  curl -s -H "Authorization: Bearer $GUITU_NODE_TOKEN" "$api/nodes/exits" |
    jq -r '.nodes[] | select(.node == "uk1") | .exits[] | "\(.exit) \(.reachable) \(.in_use)"' | paste -sd, -
}
wait_for_exits() {
  local want="$1"
  for _ in $(seq 1 20); do
    if [ "$(reported_exits)" = "$want" ]; then
      break
    fi
    sleep 1
  done
  reported_exits
}
live="127.0.0.1:$exit_port"
dead="127.0.0.1:$dead_exit_port"
expect "entry reports the dead exit as down and the live one in use" \
  "$dead false false,$live true true" "$(wait_for_exits "$dead false false,$live true true")"
expect "exit report without the node token" 401 \
  "$(curl -s -o /dev/null -w '%{http_code}' "$api/nodes/exits")"

kill "$exit_pid"
expect "with the exit gone every status probe fails" true \
  "$(wait_for_probes 'length > 0 and all(. == "error")')"
expect "entry reports both exits down" \
  "$dead false false,$live false true" "$(wait_for_exits "$dead false false,$live false true")"

exit "$failures"
