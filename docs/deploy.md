# Deploying Guitu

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

The listener closes when the drain starts. On a host that is the only node, new tunnels are refused for the whole drain, so the example sets `-drain-timeout 5s`; with two or more nodes, browsers move to another node and the default 30s lets more tunnels finish.

With `-unsent-usage` configured (`/var/lib/guitu/unsent-usage.json` in the example), an orderly stop saves pending reports if the checkpoint write succeeds. After restart, retries retain the original batch IDs, dates and attempt counts. The default retry budget is 60 attempts per report; a crash can lose usage not yet checkpointed. Future UTC dates are rejected until the API clock catches up.

- If the API already committed a report but the acknowledgement was lost, a retry with the same nonempty batch ID adds no bytes as long as the API database retains that ID. There is no time limit on replay protection.
- If the API never committed the report, the retry is its first delivery. The API counts the bytes for the reported UTC day, or the day of receipt for an undated report.

Allow for one row in `usage_batches` per distinct nonempty ID. If the database is lost or restored from a backup missing the ID, the API cannot recognize that replay. Reports without IDs cannot be deduplicated.

New tunnels move to another exit while an exit restarts, so restart exits one at a time. The API stops at once: every write is a transaction.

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
