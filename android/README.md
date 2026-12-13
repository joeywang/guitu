# Guitu Android preview

For a dedicated Android 9+ ARM64 test phone or x86_64 emulator, not a daily-use VPN. This is a single-node USB development build. Do not replace an important existing VPN. Android normally allows one active VPN per user. Use only a trusted computer, phone, network and test VM. Other processes on the device can reach loopback. No real accounts.

## Build the Linux kit from source

Start in the **repository root**, not `android/`, at the same revision as your preview APK. Use a non-root AMD64 or ARM64 Linux account with an executable home directory, [mise](https://mise.jdx.dev/), Bash, Make, a C compiler, Python 3.9+, zip, unzip and GNU coreutils. Leave loopback ports 8787 and 28080 free. Review `mise.toml` before trusting it. No existing ZIP or SSH server is needed to build and test.

```sh
git rev-parse HEAD
mise trust mise.toml
mise install
mise run doctor
mise run setup
mise exec -- make package
sha256sum build/guitu-remote-test.zip
```

The package test runs the native API and node locally with simulated SSH, first directly from the ZIP and then after extraction. Check that both suites report `OK` and the final digest matches the one printed by `make package`. If copying the ZIP to a Mac or Linux USB computer, verify the same digest there (`shasum -a 256` on macOS).

## Start the kit and connect over USB

1. On the USB computer use Python 3.9+ and OpenSSH. Replace `user@host` with a non-root account on a trusted, single-user AMD64 or ARM64 Linux test VM with Python 3.9+, an executable home directory and SSH local forwarding enabled. Verify the host key independently and configure key-based login first. Both machines need loopback ports 8787 and 28080 free; do not expose them publicly. From the repository root (or adjust the ZIP path if copied), run:

```sh
python3 build/guitu-remote-test.zip user@host --check
python3 build/guitu-remote-test.zip user@host
```

The first command verifies both services and exits. For the second, wait for `API and node verified`, open http://127.0.0.1:8787/status and keep the terminal open. For the extracted alternative see [Temporary test from a laptop](../docs/deploy.md#temporary-test-from-a-laptop).

2. USB is required for a physical phone. Connect it with USB debugging authorized and keep it attached throughout. Download and extract the Android preview workflow artifact. In a second terminal in the extracted APK directory, compare `COMMIT` with the source revision above and run `sha256sum -c SHA256SUMS`. Each run uses a new temporary test certificate; uninstall previous previews first (removes app data). With Android platform-tools and one authorized test device, run:

```sh
adb install guitu-preview.apk
adb reverse tcp:8787 tcp:8787
adb reverse tcp:28080 tcp:28080
```

3. In Guitu Preview request a code for the fixed synthetic account. Read the code privately using the kit's printed command. Select a test app, enter the code, tap Connect and review Android's consent prompt. Selection changes apply on the next connection. Verify a permitted HTTPS destination in the selected app and compare with an unselected app. The active indicator reports a local VPN interface, not a successful remote connection.
4. Disconnect before unplugging USB. Remove both test forwards with `adb reverse --remove tcp:8787` and `adb reverse --remove tcp:28080`, then press Ctrl+C in the kit terminal. Wait for confirmation that the services stopped and temporary files (including the test database and logs) were removed. If SSH ended abnormally, check the session's `.guitu-test-*` directory on the VM. Turn off USB debugging when finished.

The Android service includes only checked launcher applications, not itself. The bridge uses tun2socks core and gVisor to answer ordinary IPv4 DNS with temporary addresses and forward corresponding TCP 443 streams to Guitu using HTTP CONNECT through USB and SSH. The node enforces its own domain rules and sees names; the app does not decrypt HTTPS. Other selected-app traffic may fail, including cached IPs, custom DNS, IPv6, UDP/QUIC and apps requiring other ports. No always-on or kill switch. Revocation, expiration (roughly 15 minutes) or service exit restores normal Android routing. USB loss can interrupt requests until disconnect. Credentials are not saved. Test with a fresh app session.

Build on Ubuntu x86_64 with Go as pinned in bridge/go.mod, JDK 17, SDK platform 35, build tools 35.0.1 and NDK 27.3.13750724. Set ANDROID_HOME, then run `go -C android/bridge test -race ./...` and `bash android/build.sh` from the repository root. No Play publishing. The compiled APK includes Go dependency license texts in assets/licenses.
