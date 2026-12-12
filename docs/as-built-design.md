# Guitu prototype: design as built (slice 1)

Historical snapshot: 2026-12-01. See the [original proposal](technical-spec.md), [milestones](build-log.md) and [current component map](README.md).

## 1. What slice 1 is

Everything runs on one laptop. The exit node is local, so no site is unlocked. The slice proves four things: the browser routes only listed sites to the node, the node accepts only signed and unexpired credentials, the node refuses any destination outside the list, and bytes are counted per user.

```
 Chrome                                   loopback
+---------------------------+       +----------------------------+
| popup  -- messages -->    |       | guitu-devapi  :8787        |
| background service worker |------>|  GET  /v1/rules            |
|   controller (tested)     |       |  POST /v1/credentials      |
|   PAC script (generated)  |       +----------------------------+
+-------------+-------------+       +----------------------------+
              | listed sites only   | guitu-proxy   :8080        |
              +-------------------->|  CONNECT host:443          |---> the real site
                                    |  auth, allowlist, counting |
 every other site ---> direct       +----------------------------+
```

## 2. Repository layout

| Path | Role |
|---|---|
| `proxy/auth.go` | `Issue` and `Verify` for credentials |
| `proxy/allowlist.go` | Domain and subdomain matching |
| `proxy/handler.go` | The node's HTTP handler (the tunnel) |
| `proxy/usage.go` | Bytes per user, with `Snapshot` and `Drain` |
| `proxy/rules.go` | Rule file loading, `RoutedDomains` |
| `proxy/devapi.go` | The stand in API handler |
| `proxy/cmd/guitu-proxy/main.go` | Node binary |
| `proxy/cmd/guitu-devapi/main.go` | Stand in API binary |
| `rules/rules.json` | The services and their domains |
| `extension/src/pac.ts` | Builds the routing script |
| `extension/src/controller.ts` | All extension logic, with injected dependencies |
| `extension/src/background.ts` | Wires the controller to Chrome's APIs |
| `extension/src/popup.ts`, `popup.html` | The popup |
| `extension/src/api.ts` | API client; `API_BASE` points at the stand in |
| `scripts/smoke.sh` | End to end check of the binaries |

## 3. Credentials

| Field | Value |
|---|---|
| Username | `<user id>.<plan>.<expiry in unix seconds>` |
| Password | `hex(HMAC-SHA256(node secret, username))` |
| Lifetime | 15 minutes (`CredentialLifetime`) |

Why this shape:

- The node verifies with the shared secret alone. No database, no call home, and it keeps serving if the API is down.
- A leaked credential dies within 15 minutes.
- The plan travels inside the signed username, so the node can later apply per plan limits without a lookup.
- Changing the expiry or plan in the username breaks the signature. A test covers this.

Constraint: the user id and plan must not contain dots. `Verify` returns one of three errors: malformed, bad signature, expired. Comparison is constant time.

## 4. The node (`Handler`)

Request handling, in order:

1. Anything other than `CONNECT` gets 405. The node does not carry plain HTTP.
2. A missing or invalid `Proxy-Authorization` gets 407 with `Proxy-Authenticate: Basic realm="guitu"`. The browser then asks the extension for credentials.
3. The destination must be port 443 and a listed domain or a subdomain of one, else 403. The node never dials a refused destination. A test asserts this.
4. Dial the destination (10 second timeout); failure gets 502.
5. Take over the connection, answer `200 Connection Established`, and copy bytes both ways. Each write is counted against the user.

Design decisions:

- **Allowlist on the node, not only in the extension.** A modified client cannot turn the node into an open proxy. This limits abuse, cost and legal exposure.
- **Port 443 only.** Stops use of the node for mail, SSH or other protocols.
- **Custom Go binary** in place of Caddy or sing-box, because signed credentials, the allowlist and per user counting are needed together and fit in a few hundred lines.
- **HTTP/2 disabled on the TLS listener**, because taking over a connection for a tunnel is not possible under HTTP/2 in Go's server.
- Usage is drained and logged once a minute. Reporting to an API comes later.

Subdomain matching is by exact name or by a `.domain` suffix, so `evilbilibili.com` and `bilibili.com.evil.io` do not match. The same rule is implemented in the PAC script and tested on both sides.

## 5. Rules file

```json
{ "version": 1,
  "services": [
    { "id": "bilibili", "name": "B站", "kind": "video",
      "gate": ["bilibili.com", "..."], "media": ["bilivideo.com", "..."],
      "route_media": false } ] }
```

- `gate`: hosts that check where the visitor is. Always routed.
- `media`: hosts that serve the content. Routed only when `route_media` is true.
- This split exists to test the cost hypothesis from `README.md` section 2.2: if media can go direct, bandwidth per user falls sharply. All three services start with `route_media: false`.
- Both the node's allowlist and the extension's PAC are built from `RoutedDomains`, so they agree.
- The domain lists are from memory and unverified.

## 6. The stand in API

| Endpoint | Returns |
|---|---|
| `GET /v1/rules` | The rules file as JSON |
| `POST /v1/credentials` | `{ username, password, expires_at, nodes: [{ scheme, host, port }] }` for user `dev`, plan `member` |

It has the response shapes the real API will have, so the extension does not change when the real one arrives. It gives a credential to any caller and therefore listens on loopback only.

## 7. The extension

### 7.1 Structure

All decisions sit in `controller.ts`, which receives four dependencies: an API client, a proxy setter, a state store and a clock. Tests pass fakes for all four. `background.ts` passes the real Chrome ones. This is why 12 of the 17 tests can cover behavior without a browser.

### 7.2 State

Stored in `chrome.storage.local` under `state`:

| Field | Meaning |
|---|---|
| `enabled` | Whether the proxy rules are installed |
| `domains` | Routed domains at the time of enabling |
| `services` | Id, name and kind, for the popup |
| `credential` | Current credential and node list |
| `error` | Why it switched itself off, if it did |

### 7.3 Behaviors

| Action | What happens |
|---|---|
| Enable | Fetch rules and a credential together, build the PAC, install it, save state. On any failure: clear the proxy, save `enabled: false` with the error |
| Disable | Clear the proxy, forget the credential |
| Tick (every minute, by alarm) | If on and the credential has 120 seconds or less left, fetch a new one and reinstall the PAC. If that fails before expiry, carry on. If it fails after expiry, switch off and clear the proxy |
| Proxy asks for a password | Answer only if on, and only if the asking proxy's host and port match one of our nodes. Never answer the same request id twice, so a rejected credential cannot loop |
| Browser start or extension install | Recreate the alarm; if state says on, enable again with fresh data |

### 7.4 The PAC script

- Generated locally from the fetched domain list. Domains are embedded with `JSON.stringify`, as data. A test checks that a hostile entry cannot inject script.
- Listed hosts return the nodes in order (`HTTPS host:port` or `PROXY host:port`). Everything else returns `DIRECT`.
- **No `DIRECT` fallback for listed hosts.** If the node is dead the site fails visibly. A silent fallback would show the foreign version of the site while the popup says "on", which breaks the "never claim success falsely" rule.

### 7.5 Manifest

Permissions: `proxy`, `storage`, `alarms`, `webRequest`, `webRequestAuthProvider`. Host permissions list only the service domains and the local API. No `<all_urls>` host permission.

### 7.6 Popup

One toggle, a headline, a line of explanation and the service list. The "on" text says plainly that routing is on but unlocking is not yet checked, since the self test does not exist in this slice.

## 8. Tests

| Suite | Count | Covers |
|---|---|---|
| `auth_test.go` | 6 | Round trip, expiry, wrong password, wrong secret, tampered expiry, malformed usernames |
| `allowlist_test.go` | 2 | Domains, subdomains, case, lookalike names, empty list |
| `proxy_test.go` | 7 | 407 without or with bad credentials, 403 outside the list and on other ports, 405 for plain HTTP, a working tunnel with byte counts, `Drain` |
| `rules_test.go` | 4 | Loading, routed domains with and without media, invalid and empty files |
| `devapi_test.go` | 3 | Rules served, issued credential accepted by `Verify`, method check |
| `pac.test.ts` | 5 | Routing, direct for others, no fallback, injection safety, no nodes |
| `controller.test.ts` | 12 | Enable, failure on enable, disable, renewal timing, renewal failure before and after expiry, proxy password answers |
| `scripts/smoke.sh` | 5 checks | Real binaries: tunnel to an allowed site, 403, 407 twice, rules served |

All were written before the code they cover.

## 9. How to run

From the root of the `guitu` repo:

```sh
go -C proxy test -race ./...
pnpm -C extension install
pnpm -C extension test
bash scripts/smoke.sh

export GUITU_SECRET=dev-secret
bin/guitu-proxy  -listen 127.0.0.1:8080 -rules rules/rules.json     # terminal 1
bin/guitu-devapi -listen 127.0.0.1:8787 -rules rules/rules.json -node-port 8080   # terminal 2
pnpm -C extension build
```

Then load `extension/dist` as an unpacked extension at `chrome://extensions`.

## 10. Differences from the specification

| Specification | As built | Why |
|---|---|---|
| WXT framework | Plain TypeScript, esbuild, Vitest | Fewer moving parts for a prototype |
| API on Cloudflare Workers with D1 | Local Go stand in | No accounts yet; same response shapes |
| Email sign in, plans, limits | One fixed user `dev` | Later slice |
| Rate limit and concurrency cap per node | Not built | Later slice |
| Self test and status page | Not built | Needs the per service probes from week 0 |
| Usage reported to the API | Logged once a minute | Later slice |

## 11. Known gaps and risks

- The extension has never been loaded in Chrome. The Chrome wiring is untested.
- Whether Chrome fires the proxy password event for requests covered only by the listed host permissions is assumed, not confirmed.
- Domain lists are unverified.
- `pnpm install` skipped esbuild's install script; the build works without it on this machine.
- The gate tests in `README.md` section 2.4 are all still open.
