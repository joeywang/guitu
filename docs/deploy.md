# Deploying Guitu

## Temporary test from a laptop

Build the kit from the repository root on non-root AMD64 or ARM64 Linux with mise, Bash, Make, a C compiler, Python 3.9+, zip, unzip and GNU coreutils. Review `mise.toml`, then run `mise trust mise.toml`, `mise install`, `mise run doctor`, `mise run setup` and `mise exec -- make package`. This tests both launch modes with simulated SSH. The ZIP contains both Linux builds and `extension/dist`.

Compare the ZIP's SHA-256 with the build output before running it on your Mac or Linux laptop. From the repository root, substitute your own SSH destination:

```sh
python3 build/guitu-remote-test.zip user@host
```

Wait for **API and node verified**. Keep the terminal open. Stop with Ctrl+C; the test database is temporary. Add `--check` to start, verify and immediately stop instead. Android Preview still needs USB and the two `adb reverse` commands for ports 8787 and 28080. Only unzip if you need the Chrome extension or want to inspect the files.

Use a Mac or Linux computer with Python 3.9+ and OpenSSH. Choose a trusted, single-user Linux AMD64 or ARM64 test VM with Python 3.9+, an executable home directory, a non-root account, and SSH local forwarding enabled. Verify its host key separately and use key-based login (SSH alias for a custom port). Both computers need loopback ports 8787 and 28080 free. Do not open firewall ports.

Alternatively, extract into an empty directory and enter `guitu-remote-test/` before running:

```sh
sha256sum -c SHA256SUMS  # macOS: shasum -a 256 -c SHA256SUMS
python3 scripts/remote-test.py user@host --check
python3 scripts/remote-test.py user@host
```

Both commands upload and start a disposable API and one node. The first tests them and exits. The second keeps SSH open. The script selects the remote architecture, checks SHA-256 during transfer and checks both services remotely and through the forwards. Visit http://127.0.0.1:8787/status. In a fresh Chrome profile open `chrome://extensions`, enable Developer mode, Load unpacked → `extension/dist`. Enter a synthetic address like `tester@example.test`, request a code, and run the printed SSH command in a second private terminal. The local test mailer logs the code on the VM; do not share logs. Enable the extension only for approved test traffic. Automatic service probes are off, so status alone does not establish external connectivity.

Disable the extension, then press Ctrl+C. The worker stops both processes and removes its private `.guitu-test-*` directory, including SQLite and logs. Each run starts fresh. A missing heartbeat stops a running session after 45 seconds; incomplete uploads time out after five minutes. An abrupt machine crash or forced kill can leave files; inspect the specific session directory before removing anything. No sudo, system services, public listeners, real email, or payment services are needed. Loopback is shared by users on each machine; do not use shared hosts. This is not a public TLS, two-hop or persistent deployment.

## Persistent systemd installation

Each host runs one role as a static Linux binary under systemd. There are no containers: the binaries need nothing beside them, a mainland exit host cannot rely on pulling images, and the proxy wants the host's network directly.

| Role | Binary | Unit | Listens on | Settings file |
|---|---|---|---|---|
| `api` | `guitu-api` | `guitu-api` | `127.0.0.1:8787` by default | `/etc/guitu/api.env` |
| `node` | `guitu-proxy` | `guitu-node` | `:443` for browsers | `/etc/guitu/node.env` |
| `exit` | `guitu-exit` | `guitu-exit` | `:8443` for entry nodes only | `/etc/guitu/exit.env` |

A `node` is a one hop node, or an entry node when its flags include `-exit`.

## On the host, once

1. A Linux host with systemd and an ssh user that can `sudo`.
2. Copy `deploy/env/<role>.env.example` to `/etc/guitu/<role>.env`, fill it in, and make it `root:root` mode `0600`. Secrets live only there, never in the repository.
3. Put certificates under `/etc/guitu/tls/`, owned `root:guitu`, mode `0640` (the first deploy creates the `guitu` user; until then, place them after it).
   - `node`: the public certificate and key browsers see, plus, for an entry node, `entry.pem`, `entry.key` and `ca.pem` for the tunnel.
   - `exit`: `exit.pem`, `exit.key` and `ca.pem`.
4. Open the role's port in the firewall. An exit's port should accept only the entry nodes' addresses.

## Deploy

```
make test
make deploy HOST=user@host ROLE=node
```

`make deploy` builds static binaries for linux/amd64 into `build/linux-amd64/`, then `scripts/deploy.sh` copies the role's binary, `rules/rules.json` and its unit to the host and installs them. When the unit was running before, its binary, rules and unit are kept first as `.previous` copies; a unit that was down is not saved, so a failed deploy never replaces the last working version. After the restart it checks, five seconds later, that the unit is running and systemd has not had to restart it. On failure it prints the last log lines and the rollback command, or says there is no earlier working version. For an arm host, add `GOARCH=arm64`.

## Restarts

On a restart systemd sends SIGTERM. The node and the exit then stop taking connections, give open tunnels up to `-drain-timeout` (30s) to end, and cut what is left; the node then sends a last usage report. Each unit's `TimeoutStopSec` is longer than that; raise both together.

The listener closes when the drain starts. On a host that is the only node, new tunnels are refused for the whole drain, so the example sets `-drain-timeout 5s`; with two or more nodes, browsers move to another node and the default 30s lets more tunnels finish. Usage the API did not acknowledge by the end of the stop is written to `-unsent-usage` (`/var/lib/guitu/unsent-usage.json`) and sent after the next start under its original batch identifiers, so the API counts it once. The API remembers identifiers for a day, so a node down longer than that could count a report twice if its acknowledgement was lost. New tunnels move to another exit while an exit restarts, so restart exits one at a time. The API stops at once: every write is a transaction.

## Roll back

A failed deploy prints the exact command. By hand, restore the three `.previous` copies, then reload and restart:

```
ssh user@host sudo cp -p /opt/guitu/bin/<binary>.previous /opt/guitu/bin/<binary>
ssh user@host sudo cp -p /etc/guitu/rules.json.<role>.previous /etc/guitu/rules.json
ssh user@host sudo cp -p /etc/systemd/system/guitu-<role>.service.previous /etc/systemd/system/guitu-<role>.service
ssh user@host sudo systemctl daemon-reload
ssh user@host sudo systemctl restart guitu-<role>
```

## Look

```
ssh user@host systemctl status guitu-<role>
ssh user@host journalctl -u guitu-<role> -f
```

## Not covered yet

- The API serves plain HTTP. A browser reaches it over HTTPS, so it needs TLS in front or of its own. A reverse proxy in front would make every caller the proxy's address to the per address sign in limits (`design.md`, sign in section), so that choice comes with a change to the API.
- How certificates are issued and renewed.
- Backups of `/var/lib/guitu/guitu.db`.
