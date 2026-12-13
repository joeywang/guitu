#!/usr/bin/env bash
# Exercise the deploy script locally. Only the mock transport runs the remote shell.
set -euo pipefail
work=$(mktemp -d)
trap 'command rm -rf "$work"' EXIT
mkdir -p "$work"/{scripts,build,tools}
cp scripts/deploy.sh "$work/scripts/"
touch "$work/build/guitu-proxy"
# Fail closed: no real transport, service manager or privileged commands in PATH.
for tool in bash dirname sha256sum cut; do
  ln -s "$(command -v "$tool")" "$work/tools/$tool"
done

scp() { :; }
ssh() {
  [[ $2 == sudo ]] || return 0
  local script
  IFS= read -r -d '' script || :
  script=${script//\/etc\//$work/etc/}
  script=${script//\/opt\//$work/opt/}
  bash -s -- "$work/staging" "${@:7}" <<< "$script"
}
id() { return 0; }
install() { :; }
rm() { :; }
sleep() { echo "sleep $*" >&2; }
journalctl() {
  echo "journal $*" >&2
  if [[ $scenario != inactive ]]; then return 19; fi
}
systemctl() {
  case $1 in
    daemon-reload|enable) ;;
    restart) restarted=yes; if [[ $scenario == immediate ]]; then return 17; fi ;;
    is-active) [[ ${restarted:-no} == yes && $scenario != inactive ]] ;;
    show) if [[ $scenario == restarted ]]; then echo 1; else echo 0; fi ;;
    *) return 99 ;;
  esac
}
export -f ssh scp id install rm sleep journalctl systemctl
export work scenario
mkdir -p "$work/etc/guitu" "$work/opt/guitu/bin"
touch "$work/etc/guitu/node.env" "$work/opt/guitu/bin/guitu-proxy"

check() {
  scenario=$1
  local status=0 output
  output=$(PATH="$work/tools" bash "$work/scripts/deploy.sh" mock.invalid node build 2>&1) || status=$?
  echo "$scenario ($2): status $status"
  if [[ $scenario == healthy ]]; then
    [[ $status == 0 && $output == *'guitu-node is running '* && $output != *journal* ]]
    return
  fi
  [[ $status != 0 && $output != *'is running'* && $output == *'journal -u guitu-node'* ]]
  if [[ $scenario == immediate ]]; then
    [[ $status == 17 && $output != *'sleep 5'* ]]
  else
    [[ $status == 1 && $output == *'sleep 5'* ]]
  fi
  if [[ $2 == first ]]; then
    [[ $output == *'sudo systemctl stop guitu-node'* && $output != *'roll back with:'* ]]
  else
    [[ $output == *'roll back with:'*'guitu-proxy.previous'*'rules.json.node.previous'*'guitu-node.service.previous'*'systemctl restart guitu-node'* ]]
  fi
}

for prior in first previous; do
  check immediate "$prior"
  check inactive "$prior"
  check restarted "$prior"
  touch "$work/opt/guitu/bin/guitu-proxy.previous"
done
check healthy previous
