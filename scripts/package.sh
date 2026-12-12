#!/usr/bin/env bash
# Build only the throwaway test kit, never a deployment configuration.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build
stage=$(mktemp -d "$PWD/build/kit.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
kit=$stage/guitu-remote-test
mkdir -p "$kit"/{extension/dist,scripts,rules}
for arch in amd64 arm64; do
  for role in api proxy; do
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go -C proxy build -trimpath -buildvcs=false \
      -ldflags='-s -w' -o "$kit/build/linux-$arch/guitu-$role" "./cmd/guitu-$role"
  done
done
pnpm -C extension build
cp extension/dist/{popup.html,popup.js,background.js,manifest.json} "$kit/extension/dist/"
cp scripts/{remote-test,test_remote}.py "$kit/scripts/"
cp rules/rules.json "$kit/rules/"
awk '/^## Persistent systemd installation$/ {found=1; exit} {print} END {if (!found) exit 1}' docs/deploy.md > "$kit/README.md"
(
  cd "$kit"
  for file in README.md build/*/* extension/dist/* scripts/* rules/*; do
    test -s "$file"
    sha256sum "$file"
  done > SHA256SUMS
  cd ..
  cp guitu-remote-test/scripts/remote-test.py __main__.py
  zip -qr kit.zip __main__.py guitu-remote-test
  GUITU_TEST_ARCHIVE="$PWD/kit.zip" timeout 90 python3 guitu-remote-test/scripts/test_remote.py -v Deployment.test_session
  unzip -q kit.zip -d extracted
  cd extracted/guitu-remote-test
  sha256sum --check SHA256SUMS
  timeout 90 python3 scripts/test_remote.py -v
)
mv "$stage/kit.zip" build/guitu-remote-test.zip
sha256sum build/guitu-remote-test.zip
