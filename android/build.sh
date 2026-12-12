#!/usr/bin/env bash
# Linux x86-64 Android SDK build. Temporary test certificate, never a store key.
set -euo pipefail
cd "$(dirname "$0")"
sdk=${ANDROID_HOME:?set ANDROID_HOME}
tools=$sdk/build-tools/35.0.1
jar=$sdk/platforms/android-35/android.jar
llvm=$sdk/ndk/27.3.13750724/toolchains/llvm/prebuilt/linux-x86_64/bin
mkdir -p out
work=$(mktemp -d "$PWD/out/build.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work"/{java,dex,lib/arm64-v8a,lib/x86_64,assets/licenses}
javac --release 8 -d "$work/test" src/Expiry.java test/ExpiryTest.java
java -cp "$work/test" org.guitu.preview.ExpiryTest
for target in arm64:arm64-v8a:aarch64 amd64:x86_64:x86_64; do
  IFS=: read -r arch abi cpu <<< "$target"
  GOOS=android GOARCH="$arch" CGO_ENABLED=1 CC="$llvm/$cpu-linux-android28-clang" \
    go -C bridge build -trimpath -buildvcs=false -buildmode=c-shared -ldflags='-s -w -extldflags=-Wl,-z,max-page-size=16384' -o "$work/lib/$abi/libguitu.so" .
  "$llvm/llvm-nm" -D "$work/lib/$abi/libguitu.so" > "$work/symbols"
  grep -q Java_org_guitu_preview_Tunnel_startBridge "$work/symbols"
  grep -q Java_org_guitu_preview_Tunnel_stopBridge "$work/symbols"
  rm -f "$work/lib/$abi/libguitu.h"
done
go -C bridge list -m -f '{{if not .Main}}{{.Path}} {{.Dir}}{{end}}' all > "$work/modules"
while read -r name dir; do
  if [[ -n "$dir" && -f "$dir/LICENSE" ]]; then
    cp "$dir/LICENSE" "$work/assets/licenses/${name//\//_}.txt"
  fi
done < "$work/modules"
cp "$(go env GOROOT)/LICENSE" "$work/assets/licenses/Go.txt"
"$tools/aapt2" compile --dir res -o "$work/res.zip"
"$tools/aapt2" link -I "$jar" -A "$work/assets" --manifest AndroidManifest.xml -o "$work/base.apk" "$work/res.zip"
javac --release 8 -cp "$jar" -d "$work/java" src/*.java
"$tools/d8" --min-api 28 --lib "$jar" --output "$work/dex" "$work"/java/org/guitu/preview/*.class
cd "$work"
cp dex/classes.dex .
zip -q base.apk classes.dex lib/*/libguitu.so
"$tools/zipalign" -f -P 16 4 base.apk aligned.apk
keytool -genkeypair -keystore test.p12 -alias test -storepass android -keypass android -keyalg RSA -keysize 2048 -validity 365 -dname 'CN=Guitu Disposable Preview'
"$tools/apksigner" sign --ks test.p12 --ks-pass pass:android --out ../guitu-preview.apk aligned.apk
cd ..
"$tools/apksigner" verify --verbose guitu-preview.apk
sha256sum guitu-preview.apk > SHA256SUMS
sha256sum --check SHA256SUMS
