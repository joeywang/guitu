# Guitu Android preview

For a dedicated Android 9+ ARM64 test phone or x86_64 emulator, not a daily-use VPN. This is a single-node USB development build. Do not replace an important existing VPN. Android normally allows one active VPN per user. Use only a trusted computer, phone, network and test VM. Other processes on the device can reach loopback. No real accounts.

1. Start the separate Guitu remote test kit on your computer: `python3 scripts/remote-test.py user@host`. Keep it open. Confirm the local status page and node check pass. This branch does not include that ZIP.
2. Download the Android preview workflow artifact, check COMMIT and `sha256sum -c SHA256SUMS`. Each run uses a new temporary test certificate; uninstall previous previews first (removes app data). With Android platform-tools and an authorized test device, run:

```sh
adb install guitu-preview.apk
adb reverse tcp:8787 tcp:8787
adb reverse tcp:28080 tcp:28080
```

3. In Guitu Preview request a code for the fixed synthetic account. Read the code privately using the kit's printed command. Select a test app, enter the code, tap Connect and review Android's consent prompt. Selection changes apply on the next connection. Verify a permitted HTTPS destination in the selected app and compare with an unselected app. The active indicator reports a local VPN interface, not a successful remote connection.
4. Disconnect before unplugging USB. Remove both test forwards with `adb reverse --remove tcp:8787` and `adb reverse --remove tcp:28080`, then stop the kit. Turn off USB debugging when finished.

The Android service includes only checked launcher applications, not itself. The bridge uses tun2socks core and gVisor to answer ordinary IPv4 DNS with temporary addresses and forward corresponding TCP 443 streams to Guitu using HTTP CONNECT through USB and SSH. The node enforces its own domain rules and sees names; the app does not decrypt HTTPS. Other selected-app traffic may fail, including cached IPs, custom DNS, IPv6, UDP/QUIC and apps requiring other ports. No always-on or kill switch. Revocation, expiration (roughly 15 minutes) or service exit restores normal Android routing. USB loss can interrupt requests until disconnect. Credentials are not saved. Test with a fresh app session.

Build on Ubuntu x86_64 with Go as pinned in bridge/go.mod, JDK 17, SDK platform 35, build tools 35.0.1 and NDK 27.3.13750724. Set ANDROID_HOME, then run `go -C android/bridge test -race ./...` and `bash android/build.sh` from the repository root. No Play publishing. The compiled APK includes Go dependency license texts in assets/licenses.
