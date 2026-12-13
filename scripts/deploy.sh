#!/usr/bin/env bash
# Install one role's binary, rules and systemd unit on a host, keep the previous binary, restart, check.
# Usage: bash scripts/deploy.sh user@host api|node|exit [build/linux-amd64]   (normally through make deploy)
# The host needs sudo for the ssh user and /etc/guitu/<role>.env in place; see docs/deploy.md.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
host="${1:?host is required, as in user@host}"
role="${2:?role is required: api, node or exit}"
out="${3:-build/linux-amd64}"

case "$role" in
  api)  binary=guitu-api ;;
  node) binary=guitu-proxy ;;
  exit) binary=guitu-exit ;;
  *) echo "unknown role '$role': use api, node or exit" >&2; exit 2 ;;
esac
unit="guitu-$role"
built="$root/$out/$binary"
[[ -f "$built" ]] || { echo "$built is missing; run make build" >&2; exit 2; }

staging="/tmp/guitu-deploy-$role"
ssh "$host" "rm -rf '$staging' && mkdir -p '$staging'"
scp -q "$built" "$root/deploy/systemd/$unit.service" "$root/rules/rules.json" "$host:$staging/"

ssh "$host" sudo bash -s -- "$staging" "$binary" "$unit" "$role" <<'REMOTE'
set -euo pipefail
staging="$1" binary="$2" unit="$3" role="$4"

if [[ ! -f "/etc/guitu/$role.env" ]]; then
  echo "/etc/guitu/$role.env is missing; copy deploy/env/$role.env.example there and fill it in" >&2
  exit 1
fi
id guitu >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin guitu
install -d -o root -g root -m 0755 /opt/guitu/bin
install -d -o root -g guitu -m 0750 /etc/guitu

# Only a version that was running becomes the rollback target, so a failed deploy never replaces it.
if systemctl is-active --quiet "$unit"; then
  cp -p "/opt/guitu/bin/$binary" "/opt/guitu/bin/$binary.previous"
  cp -p /etc/guitu/rules.json "/etc/guitu/rules.json.$role.previous"
  cp -p "/etc/systemd/system/$unit.service" "/etc/systemd/system/$unit.service.previous"
fi
install -o root -g root -m 0755 "$staging/$binary" "/opt/guitu/bin/$binary"
install -o root -g guitu -m 0640 "$staging/rules.json" /etc/guitu/rules.json
install -o root -g root -m 0644 "$staging/$unit.service" "/etc/systemd/system/$unit.service"
rm -rf "$staging"

start_failed() {
  echo "$unit $1; last log lines:" >&2
  journalctl -u "$unit" -n 30 --no-pager >&2 || echo "journal unavailable" >&2
  if [[ -f "/opt/guitu/bin/$binary.previous" ]]; then
    echo "roll back with: sudo bash -c 'cp -p /opt/guitu/bin/$binary.previous /opt/guitu/bin/$binary && cp -p /etc/guitu/rules.json.$role.previous /etc/guitu/rules.json && cp -p /etc/systemd/system/$unit.service.previous /etc/systemd/system/$unit.service && systemctl daemon-reload && systemctl restart $unit'" >&2
  else
    echo "no earlier working version on this host; stop it with: sudo systemctl stop $unit" >&2
  fi
  exit "$2"
}

systemctl daemon-reload
systemctl enable --quiet "$unit"
systemctl restart "$unit" || start_failed "restart failed" "$?"
sleep 5
# A unit that crashed and was restarted can be active again by now; NRestarts counts those restarts.
if ! systemctl is-active --quiet "$unit" || [[ "$(systemctl show -p NRestarts --value "$unit")" != 0 ]]; then
  start_failed "did not stay up" 1
fi
echo "$unit is running $(sha256sum "/opt/guitu/bin/$binary" | cut -c1-12)"
REMOTE
