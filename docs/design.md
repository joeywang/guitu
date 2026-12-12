# Guitu design

This is a chronological design record. Sections 1–9 describe the first slice and its goals. Later sections update that baseline. For current source paths and checks use the [component map](README.md); for unresolved behavior see the [system review](review.md).

The columns about commercial products describe the usual design of the category from general engineering knowledge. No vendor publishes its internals, so they are not a confirmed description of any one product.

Contents:

1. [What the system does](#1-what-the-system-does)
2. [Architecture](#2-architecture)
3. [Flows](#3-flows)
4. [Components](#4-components)
5. [Comparison of implementations](#5-comparison-of-implementations)
6. [Security and privacy](#6-security-and-privacy)
7. [Tests](#7-tests)
8. [Known gaps](#8-known-gaps)

Optional two-hop mode: [section 25](#25-two-hops-an-entry-node-and-exit-nodes).

## 1. What the system does

A person outside mainland China opens a Chinese video or music site. The site checks where the visitor is and refuses. Guitu sends the requests for a short, published list of such sites through a server with a mainland address, so the site answers as it would at home. Every other site is untouched.

Slice 1 runs entirely on one laptop. The exit node is local, so nothing is unlocked yet. It proves four things:

1. The browser routes only the listed sites to the node.
2. The node accepts only signed credentials that have not expired.
3. The node refuses any destination outside the list.
4. Bytes are counted per user.

## 2. Architecture

### 2.1 Slice 1, as built

```mermaid
flowchart LR
  subgraph Browser["Chrome or Edge"]
    Popup["Popup"]
    BG["Background service worker<br/>controller + PAC script"]
    Popup -- messages --> BG
  end

  subgraph Laptop["Loopback"]
    API["guitu-devapi :8787<br/>GET /v1/rules<br/>POST /v1/credentials"]
    Node["guitu-proxy :8080<br/>auth, allowlist, byte counts"]
  end

  BG -- "rules and credential" --> API
  Browser -- "listed sites only (CONNECT)" --> Node
  Node --> Site["Listed site, port 443"]
  Browser -- "every other site" --> Direct["Direct"]
  Rules[("rules/rules.json")] --> API
  Rules --> Node
```

### 2.2 Target prototype

```mermaid
flowchart LR
  subgraph Browser["Chrome or Edge"]
    Ext["Extension<br/>toggle, self test, account"]
  end

  subgraph CF["Cloudflare"]
    API["API Worker<br/>accounts, plans, credentials, usage"]
    DB[("D1 database")]
    Probe["Probe Worker<br/>every 5 minutes"]
    Web["Landing, status page, checker"]
    API --- DB
    Probe --> DB
    Web --> DB
  end

  subgraph CN["Mainland China"]
    N1["Exit node 1"]
    N2["Exit node 2"]
  end

  Ext -- "sign in, rules, credential" --> API
  Ext -- "listed sites only" --> N1
  Ext -. failover .-> N2
  N1 --> Sites["Bilibili, NetEase Cloud Music, ..."]
  N2 --> Sites
  N1 -- "usage per minute" --> API
  Probe -- "does each service unlock?" --> N1
  Probe --> N2
  Pay["Payment provider"] -- webhooks --> API
```

### 2.3 A typical commercial accelerator

```mermaid
flowchart LR
  subgraph Device["Phone, computer, TV or router"]
    Apps["Any app"] --> TUN["Virtual network interface (TUN)"]
    TUN --> Stack["tun2socks:<br/>packets back into connections"]
    Stack --> Engine["Rule engine:<br/>domain, IP range, app"]
  end

  Engine -- "custom tunnel protocol" --> Entry["Entry node near the user"]
  Entry -- "premium line<br/>(IPLC, IEPL, CN2)" --> Exit["Mainland exit nodes<br/>several carriers and cities"]
  Exit --> Sites["Chinese sites and apps"]
  Engine -- "everything else" --> Direct["Direct"]
  Control["Control plane:<br/>accounts, node list, rules, billing, ads"] -. config .-> Device
```

## 3. Flows

### 3.1 Switching on

```mermaid
sequenceDiagram
  actor User
  participant Popup
  participant BG as Background (controller)
  participant API
  participant Chrome as Chrome proxy settings

  User->>Popup: click the toggle
  Popup->>BG: set-enabled true
  par
    BG->>API: GET /v1/rules
    API-->>BG: services and domains
  and
    BG->>API: POST /v1/credentials
    API-->>BG: username, password, expires_at, nodes
  end
  BG->>BG: build the PAC script from the domains
  BG->>Chrome: install the PAC script
  BG->>BG: save state (enabled, credential)
  BG-->>Popup: state
  Note over BG,Chrome: Any failure: clear the proxy, save enabled false with the error
```

### 3.2 A request to a listed site

```mermaid
sequenceDiagram
  participant Page as Page on a listed site
  participant Chrome
  participant BG as Background (controller)
  participant Node as guitu-proxy
  participant Site

  Page->>Chrome: request https://www.bilibili.com
  Chrome->>Chrome: PAC script says: use the node
  Chrome->>Node: CONNECT www.bilibili.com:443
  Node-->>Chrome: 407, proxy sign in required
  Chrome->>BG: onAuthRequired (is proxy, challenger host and port)
  BG->>BG: is it one of our nodes? already answered this request?
  BG-->>Chrome: username and password
  Chrome->>Node: CONNECT again with the credential
  Node->>Node: verify signature and expiry
  Node->>Node: port 443 and listed domain?
  Node->>Site: open TCP connection
  Node-->>Chrome: 200 Connection Established
  Chrome->>Site: TLS, end to end through the tunnel
  Note over Node: counts bytes for this user in both directions
```

The node cannot read the traffic. The browser's TLS session is with the site, and the node only copies encrypted bytes.

### 3.3 How the node decides

```mermaid
flowchart TD
  A["Request arrives"] --> B{"Method is CONNECT?"}
  B -- no --> R405["405"]
  B -- yes --> C{"Credential valid<br/>and not expired?"}
  C -- no --> R407["407 with Proxy-Authenticate"]
  C -- yes --> D{"Port 443 and<br/>domain on the list?"}
  D -- no --> R403["403, never dialed"]
  D -- yes --> E{"Destination reachable?"}
  E -- no --> R502["502"]
  E -- yes --> T["200, copy bytes both ways,<br/>count per user"]
```

### 3.4 Credential lifetime in the extension

```mermaid
stateDiagram-v2
  [*] --> Off
  Off --> On: enable succeeds
  Off --> Off: enable fails (error shown)
  On --> On: tick, more than 120 s left (nothing to do)
  On --> On: tick, 120 s or less left, renewal succeeds
  On --> On: renewal fails before expiry (keep the old credential)
  On --> Off: renewal fails after expiry (proxy cleared, error shown)
  On --> Off: user switches off
```

A tick runs once a minute from a Chrome alarm. Credentials last 15 minutes.

## 4. Components

### 4.1 Credentials

| Field | Value |
|---|---|
| Username | `<user id>.<plan>.<expiry in unix seconds>` |
| Password | `hex(HMAC-SHA256(node secret, username))` |
| Lifetime | 15 minutes |

The node checks a credential with the shared secret alone: no database and no call to the API. Changing the user, plan or expiry breaks the signature. The user id and plan must not contain dots. Comparison is constant time.

### 4.2 Exit node (`proxy/`)

| File | Role |
|---|---|
| `auth.go` | `Issue`, `Verify`; errors for malformed, bad signature, expired |
| `allowlist.go` | A host matches when it equals a listed domain or ends in `.domain` |
| `handler.go` | The decision flow in section 3.3, then the tunnel |
| `usage.go` | Bytes per user; `Snapshot` and `Drain` |
| `rules.go` | Loads the rules file; `RoutedDomains` |
| `cmd/guitu-proxy` | The binary. Plain HTTP for local use, TLS with `-cert` and `-key`. HTTP/2 is off because a tunnel needs to take over the connection |

### 4.3 Rules (`rules/rules.json`)

Each service has two host lists:

- `gate`: hosts that check the visitor's location. Always routed.
- `media`: hosts that serve the content. Routed only when `route_media` is true.

The split exists to test whether media can go direct. If it can, bandwidth per user falls sharply, which decides the economics. The node's allowlist and the extension's PAC script are both built from the same routed list, so they cannot disagree.

### 4.4 Stand in API (`proxy/devapi.go`, `cmd/guitu-devapi`)

| Endpoint | Returns |
|---|---|
| `GET /v1/rules` | The rules file |
| `POST /v1/credentials` | `{ username, password, expires_at, nodes: [{ scheme, host, port }] }` |

It uses the response shapes planned for the real API. It gives a credential to any caller, so it listens on loopback only.

### 4.5 Extension (`extension/`)

| File | Role |
|---|---|
| `src/controller.ts` | All decisions. Takes an API client, a proxy setter, a state store and a clock, so tests can pass fakes |
| `src/pac.ts` | Builds the routing script. Domains are embedded as data. Listed hosts get no direct fallback |
| `src/background.ts` | Passes Chrome's real APIs to the controller; handles the alarm, the proxy sign in event and popup messages |
| `src/popup.ts`, `popup.html` | Toggle, headline, service list |
| `src/api.ts` | API client; `API_BASE` points at the stand in |
| `manifest.json` | Permissions: `proxy`, `storage`, `alarms`, `webRequest`, `webRequestAuthProvider`. Host permissions for the listed sites and the local API only |

## 5. Comparison of implementations

### 5.1 Typical commercial product, Guitu target, Guitu slice 1

| Aspect | Typical commercial accelerator | Guitu target prototype | Guitu slice 1 (built) |
|---|---|---|---|
| Platforms | iOS, Android, Windows, macOS, TV, router, browser extension | Chrome and Edge extension | Chrome and Edge extension |
| How traffic is captured | Virtual network interface for all apps; browser proxy setting in the extension | Browser proxy setting (PAC script) | Browser proxy setting (PAC script) |
| What it covers | Every app on the device | Browser tabs only | Browser tabs only |
| Routing rules | By domain, by China IP range, by app | By domain | By domain |
| Modes | Smart and global | Smart only | Smart only |
| DNS for routed sites | Fake IP or DNS through the tunnel | Resolved by the node (the proxy receives the host name) | Resolved by the node |
| Tunnel protocol | Proprietary, usually a wrapped known protocol over UDP | HTTPS proxy with CONNECT | HTTP proxy with CONNECT on loopback; TLS flag exists |
| Handling of packet loss | Redundant packets, multiplexing, UDP transports | None; relies on TCP | None |
| Network path | Entry node near the user, premium line, mainland exit | Direct from the user to the mainland exit | Local only |
| Exit nodes | Hundreds, several carriers and cities | 2 to 4, two regions | 1, on the laptop |
| Node software | Vendor's own or an open source core | Custom Go binary | Custom Go binary |
| Destinations the node accepts | Usually any | Listed domains on port 443 only | Listed domains on port 443 only |
| Sign in to the node | Account token inside the protocol | HMAC credential, 15 minutes, per user | HMAC credential, 15 minutes, fixed user `dev` |
| Accounts | Email or phone, device binding | Email magic link | None |
| Plans and limits | Free with ads, paid VIP, 3 devices | Free without ads (daily cap), member, 3 devices | None |
| Rate and concurrency limits | Per plan and per node | Per plan rate, per node stream cap | None |
| Usage accounting | Per user, in the control plane | Node reports bytes per minute to the API | Node logs bytes per minute |
| Node selection | Client measures latency, picks the best | API assigns; PAC lists nodes in order for failover | One node |
| Proof it works | "Connected" label | Self test per service and a public status page | Not built; popup says unlocking is unchecked |
| Behavior when a node dies | Varies; often shows connected | Site fails visibly; extension switches off when the credential cannot be renewed | Same as target |
| Payments | App store purchases, WeChat Pay, Alipay, PayPal | Card through a merchant of record, behind one interface | None |
| Cancel and refund | Often outside the app | Buttons in the popup, automatic | None |
| Advertising | On the free tier, sometimes on paid | None | None |
| Control plane | Vendor backend | Cloudflare Workers, D1 | Local Go stand in |
| Rule list | Private, inside the client | Public, fetched as data | In the repo, fetched as data |
| Monthly running cost | Large: premium lines and many nodes | Under $40 | $0 |

### 5.2 Ways to capture traffic on the device

| Aspect | Browser extension (ours) | System tunnel | Router |
|---|---|---|---|
| Mechanism | Browser proxy setting driven by a PAC script | Virtual network interface plus a user space network stack | The same tunnel software on the router |
| Covers | Browser tabs | Every app on the device | Every device at home, TVs included |
| Sees | Host names | Raw IP packets | Raw IP packets |
| Needs to recover the domain | No | Yes: fake IP or reading the TLS site name | Yes |
| Must avoid routing its own tunnel into itself | No | Yes | Yes |
| Split routing | In the PAC script | Route table or a rule engine after capture | Route table or rule engine |
| Permissions | Extension install | System consent, entitlements, sometimes administrator rights | Flashing or configuring the router |
| Store rules | Extension store policy | Apple needs an organization account for tunnel apps; Google needs a declaration | None |
| Battery and CPU cost | Negligible | Noticeable when capturing everything | On the router |
| Work to build | Days | Weeks per platform | Days, on top of a working core |
| Main weakness | Does not cover apps, where most phone viewing happens | Complexity and store review | Support burden across hardware |

### 5.3 Options considered for the node software

| Aspect | Custom Go binary (chosen) | Caddy with a forward proxy plugin | sing-box or Xray |
|---|---|---|---|
| Sign in | HMAC credential with expiry, checked without a database | Static user list in config | Static users, or an external controller |
| Credentials that expire by themselves | Yes | No, needs a config reload | No, needs a controller |
| Destination allowlist | Built in, by domain and port | Possible through access rules | Possible through routing rules |
| Bytes per user | Built in | Not built in | Through a statistics interface |
| Protocols | HTTP and HTTPS CONNECT | HTTP and HTTPS CONNECT | Many, including UDP based ones |
| Works with Chrome's proxy setting directly | Yes | Yes | Only its HTTP inbound |
| Size | A few hundred lines, no dependencies | Large, general purpose server | Large, general purpose core |
| When it stops being enough | When phone apps need UDP or a custom protocol | Same | It is the natural choice at that point |

### 5.4 Ways to buy mainland bandwidth

Figures are from the research notes and are estimates, for a viewer at 3.5 Mbps for 2 hours a day (about 94.5 GB a month).

| Way | Cost per active video user a month | Bill grows with usage | Fit |
|---|---|---|---|
| Metered, about 0.8 CNY per GB | about $10.50 | Yes | Not viable against a $4.99 market price |
| Fixed bandwidth, 10 Mbps for about 525 CNY, 10% of users online together | about $2.55 | No | The stable production option |
| Promotional bundle, about 99 CNY a year with 300 GB a month | about $0.36 | No | Prototype only; promotional price and terms of service risk |
| Premium line with an entry node | Not priced; much higher | No | What incumbents sell as VIP; out of scope |

## 6. Security and privacy

| Concern | How it is handled |
|---|---|
| The node used as an open proxy | Allowlist and port check on the node, enforced before any dial |
| Stolen credential | Expires within 15 minutes |
| Tampered plan or expiry | Signature covers the whole username |
| Credential sent to the wrong proxy | The extension answers only when the asking proxy's host and port match a node it was given |
| Sign in loop on a rejected credential | A request id is answered once |
| A hostile rule list entry | Domains are embedded in the PAC script as JSON data, covered by a test |
| The node reading traffic | It cannot: TLS is end to end between the browser and the site |
| Browsing history | The node keeps bytes per user only. No URLs. Slice 1 logs no host names |
| Broad extension access | Host permissions only for the listed sites and the API |

Not yet handled: rate limits, a cap on concurrent tunnels, rotation of the node secret, and abuse by many devices on one account.

## 7. Tests

| Suite | Tests | Covers |
|---|---|---|
| `proxy/auth_test.go` | 6 | Round trip, expiry, wrong password, wrong secret, tampered expiry, malformed usernames |
| `proxy/allowlist_test.go` | 2 | Domains, subdomains, case, lookalike names, empty list |
| `proxy/proxy_test.go` | 7 | 407, 403 for unlisted hosts and other ports, 405, a working tunnel with byte counts, `Drain` |
| `proxy/rules_test.go` | 4 | Loading, routed domains, invalid and empty files |
| `proxy/devapi_test.go` | 3 | Rules served, issued credential accepted by `Verify`, method check |
| `extension/test/pac.test.ts` | 5 | Routing, direct for others, no fallback, injection safety, no nodes |
| `extension/test/controller.test.ts` | 12 | Enable, failed enable, disable, renewal timing and failure, proxy sign in answers |
| `scripts/smoke.sh` | 5 checks | The real binaries end to end |

Run them with the commands in the [README](../README.md).

## 8. Known gaps

- The domains in `rules/rules.json` come from memory and are not checked against the live sites.
- Nothing is unlocked until a node runs in mainland China, which depends on legal advice, cloud provider terms and real name verification.
- See section 9 for what slice 2 closed and what it left open.

## 9. Slice 2: what changed

Sections 2.1, 3, 4 and the "slice 1" column of table 5.1 describe slice 1. Slice 2 moved several rows of that column to the target design.

```mermaid
flowchart LR
  subgraph Browser["Chrome or Edge"]
    Popup["Popup: email, code, account, toggle"]
    BG["Background service worker"]
    Popup -- messages --> BG
  end

  subgraph Laptop["Loopback"]
    API["guitu-api :8787<br/>sign in, sessions, accounts,<br/>credentials, daily allowance"]
    DB[("SQLite")]
    Node["guitu-proxy :8080<br/>auth, allowlist, tunnel caps,<br/>speed limit, byte counts"]
    API --- DB
  end

  BG -- "code, session, credential" --> API
  Browser -- "listed sites only" --> Node
  Node -- "bytes per user, every minute" --> API
  Node --> Site["Listed site, port 443"]
```

### 9.1 Sign in

```mermaid
sequenceDiagram
  actor User
  participant Popup
  participant BG as Background
  participant API
  participant Mail as Mail (API log for now)

  User->>Popup: email
  Popup->>BG: request-code
  BG->>API: POST /v1/auth/code
  API->>Mail: 6 digit code (10 minutes, 5 guesses)
  User->>Popup: code
  Popup->>BG: verify-code
  BG->>API: POST /v1/auth/verify
  API-->>BG: session token (30 days)
  BG->>API: GET /v1/me
  API-->>BG: email, plan, usage
  BG-->>Popup: signed in
```

The API stores only hashes of codes and session tokens. A new code replaces the old one for that address. A used code is deleted.

### 9.2 Allowance

```mermaid
flowchart LR
  Node["Node counts bytes per user"] -- "every minute" --> Usage["API adds to usage_daily"]
  Usage --> Check{"Free account and<br/>used >= daily allowance?"}
  Check -- yes --> Refuse["POST /v1/credentials answers 429<br/>extension switches off and says why"]
  Check -- no --> Issue["Credential issued for 15 minutes"]
```

The allowance is checked when a credential is issued, not per byte, so the node stays stateless. The cost is that a user can run up to 15 minutes past the limit.

### 9.3 Slice 1 and slice 2 compared

| Aspect | Slice 1 | Slice 2 |
|---|---|---|
| Control plane | Stand in that gave a credential to anyone | `guitu-api` with SQLite |
| Identity | Fixed user `dev` | Account per email, user id `u<n>` in the credential |
| Sign in | None | 6 digit emailed code, session for 30 days |
| Plans | None | Free and member; membership granted from the command line |
| Daily allowance | None | 2048 MB for free accounts, enforced at credential issue |
| Speed limit | None | Per plan, shared across one user's tunnels |
| Tunnel caps | None | Per node and per user |
| Usage | Logged on the node | Reported to the API each minute; kept and retried on failure |
| Extension screens | Toggle only | Email, code, account with usage, toggle, sign out |
| Extension on a rejected session | Not applicable | Signs out and switches off |
| Browser test | None | Playwright loads the built extension in Chromium: sign in, switch on, a listed site through the node, an unlisted site direct, switch off, sign out |
| Tests | 22 Go, 17 extension, 5 smoke checks | 46 Go, 25 extension, 11 smoke checks, 1 browser test with 7 steps |

### 9.4 What the browser test settled

- The extension loads and its service worker starts.
- Chrome does raise the proxy sign in event for requests covered only by the listed host permissions, and the extension's answer is accepted by the node.
- A listed site loads through the node and its bytes reach the account.
- An unlisted site loads. Since the node refuses unlisted hosts with 403, a successful load means it went direct.

### 9.5 Still open after slice 2

- No mail provider: codes are printed in the API log.
- No payments.
- One node, no failover exercised.

Slice 3 closed two items that were open here: the self test and status page, and a limit on code requests.

## 10. Slice 3: proof it works

This is the product's differentiator: say truthfully, per service, whether it is unlocked.

### 10.1 One probe definition, two runners

```mermaid
flowchart TB
  Rules[("rules.json<br/>probe per service:<br/>url, unlocked, blocked")]

  subgraph Ext["Extension"]
    Button["一键检测"] --> Run["runSelfTest"]
  end

  subgraph API["guitu-api"]
    Timer["every 5 minutes"] --> Prober
    Prober --> Board["StatusBoard (in memory)"]
    Board --> Endpoint["GET /v1/status"]
    Endpoint --> Page["GET /status"]
  end

  Rules --> Run
  Rules --> Prober
  Run -- "switched off: direct" --> Site["Service's own endpoint"]
  Run -- "switched on: through the node" --> Node
  Prober -- "as user 'probe', through each node" --> Node["Exit node"]
  Node --> Site
```

### 10.2 How an answer is classified

```mermaid
flowchart LR
  A["Fetch the probe URL"] --> B{"Request failed?"}
  B -- yes --> E["error"]
  B -- no --> C{"Body matches 'unlocked'?"}
  C -- yes --> U["unlocked"]
  C -- no --> D{"Body matches 'blocked'?"}
  D -- yes --> K["blocked"]
  D -- no --> N["unknown"]
  P["Service has no probe"] --> T["untested"]
```

The order matters: `unlocked` is tried first, so `blocked` can be a broad pattern. Bilibili's is "any country code", with unlocked being exactly 86. A broken pattern never throws; it yields `unknown`. The Go and TypeScript classifiers follow the same rule and each has tests.

### 10.3 What the user is told

| State | Self test wording |
|---|---|
| Switched off, service blocked | "在你这里被限制" (restricted where you are) |
| Switched off, service works | "不用我们也能用" (works without us) |
| Switched on, unlocked | "已解锁" |
| Switched on, still blocked | "仍被识别为海外", with a summary line: the route is on but the service still sees you abroad, and we will not pretend it works |
| No probe | "暂无检测方法" |

A result is tied to the route it was measured on: switching on or off clears it, so an old verdict is never shown for a new state. With the node on a laptop outside China, "switched on, still blocked" is the truthful result today.

### 10.4 Design decisions

| Decision | Why |
|---|---|
| Probes live in the rule list, next to the domains | One file describes a service; client and server cannot disagree |
| Probe traffic runs as node user `probe` | It passes the same checks as a user, and its bytes belong to no account |
| The status endpoint shows node host names only | No ports, credentials or secrets leave the API |
| Results in memory, not in the database | A status recomputed every few minutes needs no storage; history is a later decision |
| The code request limit is in memory | Same reason; one process serves the prototype |

### 10.5 Slice 2 and slice 3 compared

| Aspect | Slice 2 | Slice 3 |
|---|---|---|
| Proof of unlocking | None; popup said "not yet checked" | Self test per service, direct or through the node |
| Works signed out | Nothing | The self test |
| Public status | None | `GET /v1/status` and a page at `/status` |
| Server side probing | None | Every service with a probe, through every node, on a timer |
| Code requests | Unlimited | One per address per minute |
| Rule list | Domains | Domains and probes (version 2) |
| Tests | 46 Go, 25 extension, 11 smoke checks, browser test with 7 steps | 59 Go, 33 extension, 11 smoke checks, browser test with 10 steps |

### 10.6 Still open after slice 3

- QQ Music has no probe. The NetEase probe's unlocked side has not been seen from inside China.
- No speed measurement in the self test.
- No probe history, so no uptime figures.
- No outage credit for members (needs history and payments).
- No mail provider, no payments, one node.

## 11. Slice 4: history, uptime, mail, timing

### 11.1 Probe history

Section 10.4 kept probe results in memory. Slice 4 reverses that decision: every result is a row in SQLite, and the status endpoint reads from the table.

```mermaid
flowchart LR
  P[Prober, every 5 minutes] -->|one row per service and node| T[(probes table)]
  T -->|newest row| S[GET /v1/status]
  T -->|unlocked rows over all rows, last 7 days| S
  S --> Page[/status page/]
```

| Column | Meaning |
|---|---|
| `service_id`, `node` | What was checked, and through which node |
| `status` | unlocked, blocked, unknown or error |
| `millis` | How long the probe took |
| `checked_at` | Unix seconds; indexed with the two columns above |

Uptime is `unlocked probes / all probes` in the last 7 days, per service and node, returned as `uptime_7d` with the count `probes_7d` beside it. A service with no probe in the window has no figure at all, so the page never shows 0% or 100% with nothing behind it. `unknown` and `error` count against uptime: if we cannot show it worked, we do not claim it did.

### 11.2 In memory against stored

| Aspect | Slice 3, in memory | Slice 4, stored |
|---|---|---|
| After a restart | Every service shows pending until the next round | The last result shows at once |
| Uptime figure | Not possible | 7 day share, with the number of probes |
| Cost per status request | A map lookup | Two indexed queries per service and node |
| Growth | None | About 288 rows a day per service and node at the default interval; each probe round deletes rows older than 30 days |
| Outage credit | Not possible | Possible from the same rows; not built |

### 11.3 Mail

```mermaid
flowchart LR
  A[POST /v1/auth/code] --> M{RESEND_API_KEY set?}
  M -->|yes| R[ResendMailer: POST api.resend.com/emails]
  M -->|no| L[logMailer: code printed in the API log]
```

Both sit behind the one `Mailer` interface, so the server code does not know which is in use. The key comes from the environment and never from a flag or a file in the repo. The mailer is tested against a stand in HTTP server: the request carries the key as a bearer token, the sender, one recipient and the code, and a refusal is returned as an error (the API then answers 502 as before). No real mail has been sent, because that needs an account, a key and a verified sending domain.

### 11.4 Timing in the self test

Each probed service in the popup now shows how long its probe took, such as "已解锁 · 240 ms". This is response time for one small request. It says whether the route is sluggish; it does not say how fast a video will download. A real speed figure needs a known media file per service and enough bytes to measure, which belongs with the media routing work.

### 11.5 QQ Music stays untested

A second attempt with the full request shape returned a successful envelope from the UK with an empty song address. An empty address may mean region, a missing sign in or a paid song, and nothing available from outside China separates those. A probe that guesses would break the one promise the product makes, so the service keeps the label "暂无检测方法".

### 11.6 Slice 3 and slice 4 compared

| Aspect | Slice 3 | Slice 4 |
|---|---|---|
| Probe results | In memory | `probes` table |
| Status after restart | Pending | Last known result |
| Uptime | None | 7 day share per service and node |
| Sign in codes | API log | Resend when a key is set, else API log |
| Self test | Verdict | Verdict and response time |
| Tests | 59 Go, 33 extension, 11 smoke checks, browser test with 10 steps | 66 Go, 34 extension, 11 smoke checks, browser test with 10 steps and 2 more assertions |

### 11.7 Still open after slice 4

- Outage credit for members. It needs a record of which outages were already credited, which is another table.
- Download speed; a QQ Music probe; the NetEase unlocked side.
- Payments, a mainland node, and the four gate tests.

## 12. Slice 5: more than one node

### 12.1 What changed

The API already returned a list of nodes and the routing script already wrote a chain, but only one node could be configured and nothing chose between several. Slice 5 fills that in.

```mermaid
sequenceDiagram
  participant E as Extension
  participant A as API
  participant N1 as Node sh1
  participant N2 as Node gz1
  E->>A: POST /v1/credentials
  A-->>E: credential and nodes [sh1, gz1]
  par time each node
    E->>N1: plain GET
    N1-->>E: 405 after 300 ms
  and
    E->>N2: plain GET
    N2-->>E: 405 after 80 ms
  end
  Note over E: routing script: "HTTPS gz1; HTTPS sh1"
  E->>N2: CONNECT www.bilibili.com:443
  Note over E,N2: if gz1 stops answering, the browser uses sh1 by itself
```

| Piece | Change |
|---|---|
| `proxy.ParseNodes` and `guitu-api -nodes` | A comma separated list replaces the three single node flags. Refuses anything that is not `http` or `https`, a path, an empty host, or a host listed twice |
| `extension/src/nodes.ts` | `orderNodes`: fastest first, nodes that did not answer last in the API's order, no measuring when there is one node |
| Controller | Orders the nodes whenever it fetches a credential: at switch on and at each renewal |
| Sign in codes | At most 5 requests per network address per 10 minutes, on top of one per email per minute |

### 12.2 Who chooses the node

| Approach | How | For | Against |
|---|---|---|---|
| Client times the nodes (chosen) | The extension sends a plain request to each and sorts | Measures the user's own path, which is the one that matters; no server state | Response time of a tiny request is not throughput; says nothing about load |
| Server picks | The API returns one node from load and probe results | Can steer away from a full or blocked node | Knows nothing about the user's route; needs load reporting per node |
| Both | The server filters to healthy nodes, the client orders them | Best result | More moving parts than two nodes justify |
| Browser failover alone | List the nodes in a fixed order and let the browser skip dead ones | No code | Every user piles onto the first node; a slow first node is never skipped |

The chosen approach still leans on the browser's own failover for a node that dies between two measurements.

### 12.3 Why a failed node stays in the chain

Dropping it would leave a user with no route if every measurement failed for a passing reason, such as the laptop waking from sleep. Kept last, it costs nothing while the others work, and is used again as soon as the next measurement finds it alive.

### 12.4 One host, one node

The status board and the `probes` table identify a node by host name, and the status endpoint never shows ports. Two nodes on one host would overwrite each other's results, so the node list refuses a host that appears twice.

### 12.5 The limit per network address

One code per email per minute stops a person being flooded, but not one caller walking through thousands of addresses to send mail at our cost. The second limit counts sends per caller address. It uses the direct peer address. Behind a reverse proxy that is the proxy, so deployment behind one needs the forwarded address instead; that is left until there is a deployment to shape it.

### 12.6 Slice 4 and slice 5 compared

| Aspect | Slice 4 | Slice 5 |
|---|---|---|
| Nodes configurable | One | A list |
| Node order | As configured | Fastest first, measured by the client, renewed about every 13 minutes |
| A node dies | Routed sites fail until it returns | The browser moves to the next node |
| Code request limits | Per email | Per email and per network address |
| Browser test | One live node | A dead node listed first, then the live one |
| Tests | 66 Go, 34 extension, 11 smoke checks, browser test with 10 steps | 72 Go, 39 extension, 11 smoke checks, browser test with 11 steps |

### 12.7 Still open after slice 5

- The API does not hold back a node that is full or failing its probes.
- The popup does not say which node is in use.
- No test kills a node in the middle of a session; failover between measurements rests on the browser's documented behaviour for a proxy chain.

## 13. Slice 6: the server holds back a dead node

Slice 5 chose "client times the nodes" from the table in 12.2. Slice 6 moves to the "both" row: the server filters, the client orders.

```mermaid
flowchart TD
  P[Probe rounds, stored in the probes table] --> Q{For each node: in the last 15 minutes,<br/>did every probe fail to connect?}
  Q -->|yes| H[Held back]
  Q -->|no, or no probes yet| O[Offered]
  O --> C[POST /v1/credentials returns the offered nodes]
  H --> E{Is any node offered?}
  E -->|none| F[Return the full list anyway]
  E -->|some| C
  C --> X[Extension times them, fastest first]
```

| Rule | Why |
|---|---|
| Only `error` counts, never `blocked` or `unknown` | A blocked probe means the node answered and the service refused. That is the node working; holding it back would hide the truth the self test exists to show |
| Every probe in the window must have failed | One failed probe among good ones is noise, not an outage |
| A 15 minute window, three rounds at the default interval | Old failures stop counting by themselves, so a repaired node returns without anyone acting |
| A node with no probes is offered | A new node, or a rule list with no probes, must not be shut out |
| If all nodes fail, offer all | The likeliest cause is then our own prober or its network, and locking every user out would turn a monitoring fault into an outage |

A node already in a user's chain stays there until the next credential renewal, at most about 13 minutes; the client's own timing has put it last by then.

The popup now shows the route: "线路：host" with one node, "首选线路：host（另有 N 条备用）" with several. It names the node the extension put first. The browser does not tell an extension which entry of a chain it used, so the wording says "preferred" and does not claim more.

Not built: holding back a full node. Nodes report bytes, not open tunnels, so the API has nothing to judge by. A full node answers 503. Whether the browser then tries the next node in the chain, as it does for a node that cannot be reached, is unverified and needs a test.

| Aspect | Slice 5 | Slice 6 |
|---|---|---|
| A node is dead | Client moves it last after timing it | Server stops offering it; client timing still covers the gap until renewal |
| Popup | Does not mention nodes | Names the preferred node and counts spares |
| Browser test | A dead node, then a live one | A dead node, then two live ones on separate ports |
| Tests | 72 Go, 39 extension, browser test with 11 steps | 76 Go, 42 extension, browser test with 12 steps |

## 14. Slice 7: what the browser really does with a chain

Sections 12 and 13 leaned on the browser to skip a bad node. Slice 7 tested that in Chromium, with two nodes, the order forced, and the node processes started and stopped by the test (`extension/e2e/failover.e2e.ts`, run by `scripts/e2e-failover.sh`).

| What happens to the first node | What the browser did | Error seen by the page |
|---|---|---|
| Its process is killed in the middle of a session | Moved to the second node; the page loaded | None |
| Both nodes are killed | Failed; did not load direct | `ERR_PROXY_CONNECTION_FAILED` |
| It is full and answers 503 | Did not move on; the page failed | `ERR_TUNNEL_CONNECTION_FAILED` |
| It asks for the password, then hangs up | Did not move on; the page failed | `ERR_EMPTY_RESPONSE` |

The rule that fits all four: **the browser tries the next node only when it cannot open a connection to the current one.** Once a node has accepted the connection, whatever it then says or fails to say is final for that request.

```mermaid
flowchart TD
  R[Request to a listed site] --> C{Can the browser connect to the first node?}
  C -->|no| N[Try the next node in the chain]
  C -->|yes| A{Node's answer to CONNECT}
  A -->|200| OK[Tunnel opens]
  A -->|503 full, 429, 403, or no answer| F[Page fails. The spare node is never tried]
```

### 14.1 What this changes

- **Confirmed:** a dead node is survived. Slices 5 and 6 work as designed for that case, and the "no direct fallback" promise holds when every node is gone.
- **Corrected:** section 13 hoped a full node's 503 would push the browser on. It does not. With the default cap of 200 tunnels, the 201st connection on the preferred node fails while a spare sits idle.
- **Ruled out:** making the node hang up when full. It fails the same way.

### 14.2 Ways to close the gap

| Approach | How | For | Against |
|---|---|---|---|
| The extension reacts | Listen for failed requests to listed sites with a tunnel error, move the first node to the back, rewrite the routing script | Immediate, and per user; no new server state; also covers 429 and upstream errors | The first request still fails; the user must reload; a site that is itself down could cause pointless swaps unless the swap is rate limited |
| Nodes report load, API steers | Each node reports open tunnels with its usage; the API leaves out a node near its cap | Prevents the failure before it happens | Lags by a report interval plus a credential lifetime; a new table or in memory state; does nothing for a user already on the node |
| Both | The API steers, the extension catches what slips through | Best coverage | Most work |
| Raise the cap and watch | Size nodes so the cap is never met | No code | Hides the problem until launch day |

No choice was made in slice 7. Slice 8 took the first row.

## 15. Slice 8: the extension turns the chain

```mermaid
sequenceDiagram
  participant B as Browser
  participant E as Extension
  participant N1 as Node 1 (full)
  participant N2 as Node 2
  B->>N1: CONNECT www.bilibili.com:443
  N1-->>B: 503 node is full
  B-->>E: request failed: ERR_TUNNEL_CONNECTION_FAILED
  Note over E: listed site, switched on, more than one node,<br/>no swap in the last 10 seconds
  E->>B: new routing script: "node 2; node 1"
  Note over B: the page shows an error
  B->>N2: reload: CONNECT www.bilibili.com:443
  N2-->>B: 200
```

| Rule | Why |
|---|---|
| Only `ERR_TUNNEL_CONNECTION_FAILED` | It is the one error that means a node accepted the connection and refused the tunnel. Site errors and DNS errors say nothing about the node |
| Only for a listed site | Other sites never touch a node |
| At most one swap per 10 seconds, and never two at once | A page fires many requests. Without the pause a burst of failures would spin the chain back to where it started |
| The node moves to the back, it is not dropped | Same reason as 12.3: a full node empties again |
| Nothing with one node, or when switched off | There is nothing to turn to |

The swap changes the order in the saved credential as well, so the popup's preferred node and the routing script stay in step. The next credential renewal measures all nodes again and may put the node back in front; if it is still full, one more page fails and it moves back again.

What it does not do:

- It does not save the first request. The user sees one error and must reload. Retrying a failed navigation from an extension is possible but changes what the user did, so it is left out.
- It also swaps when a node answers 429 (the user's own tunnel limit) or 502 (the node cannot reach the site). For 429 this lets a user hold tunnels on two nodes at once, which doubles their limit across the fleet. Accepted for now.
- It ignores `ERR_EMPTY_RESPONSE`, the hang up case. The real node never hangs up on purpose, and that error can also come from a site.
- It keeps the pause in memory. Chrome can stop the extension's background worker at any time, which resets the pause; the worst case is one extra swap.

| Aspect | Slice 7 | Slice 8 |
|---|---|---|
| Full node with a spare | Every page on a listed site fails until renewal | One page fails, the reload works |
| Who moves the user off a refusing node | Nobody | The extension |
| Tests | 42 extension, 3 failover tests (two asserting the gap) | 48 extension, 3 failover tests (one asserting the remaining gap) |

## 16. Slice 9: payments and membership behind one interface

### 16.1 Flow

```mermaid
sequenceDiagram
  participant U as User
  participant E as Extension
  participant A as API
  participant P as Provider (stand in)
  U->>E: 升级会员
  E->>A: POST /v1/checkout {plan}
  Note over A: payments row: pending, with a random reference
  A-->>E: pay page address
  E->>U: opens the pay page in a tab
  U->>P: pays
  P->>A: POST /v1/payments/webhook, signed
  Note over A: one transaction: payment becomes paid,<br/>member_until = max(now, member_until) + plan days
  U->>E: opens the popup
  E->>A: GET /v1/me
  A-->>E: plan: member
  Note over E: plan changed while switched on:<br/>fetch a member credential now
```

### 16.2 The interface

```go
type PaymentProvider interface {
    CheckoutURL(ref string, plan Plan, email string) (string, error)
    ParseWebhook(header http.Header, body []byte) (PaymentEvent, error)
}
```

The server calls nothing else. A real provider would implement the first method by creating a checkout session through its API with `ref` attached, and the second by checking its own signature scheme and mapping its event to "this reference was paid".

`FakeProvider` signs with HMAC-SHA256 over the body and serves its own pay page from the API. Pressing the button builds the webhook body, signs it, and hands it to the same `settle` function the webhook endpoint uses. So the stand in tests the real grant path and only the money is missing.

### 16.3 The `payments` table

| Column | Meaning |
|---|---|
| `user_id` | Who is paying |
| `provider_ref` | Random reference, unique; the only thing shared with the provider |
| `plan`, `amount_cents`, `days` | What was bought, copied at checkout so a later price change does not rewrite history |
| `status` | `pending` or `paid` |
| `created_at`, `paid_at` | Unix seconds |

### 16.4 Rules, each with a test

| Rule | Why |
|---|---|
| Checkout alone grants nothing | Only the provider's word that money arrived does |
| A webhook with a wrong signature is refused with 401 | Anyone can reach the endpoint |
| The same webhook twice extends once | Providers retry; the status check and the grant are in one transaction |
| Paying again adds to the end of the current membership | A member who renews early loses no days |
| An unknown reference is 404; a "not paid" event changes nothing | Nothing to settle |
| No provider configured: checkout answers 503, the fake pay page is 404 | The stand in page must not exist in a deployment that did not ask for it |

### 16.5 The credential follows the plan

A node credential carries the plan it was issued for, so a user who pays while switched on would keep free speed for up to 15 minutes. The extension now compares the plan each time it reads the account, and when it changed while switched on it fetches a new credential at once.

### 16.6 Ways to take payment, compared

| Approach | Who handles tax and invoices | Fit here | Against |
|---|---|---|---|
| Merchant of record (Paddle, Lemon Squeezy) | The provider | Best for one person selling abroad | Higher fee; must approve the business first, and this category may be refused |
| Stripe Checkout | The seller | Lowest fee, best tooling | The seller registers for tax per country; restricted business rules apply |
| App store billing | The store | Needed for a mobile app | 15 to 30 percent; not applicable to a browser extension |
| Alipay or WeChat Pay | The seller | What the audience already uses | Needs a company and a merchant account in China |

Fees and approval rules in this table are from memory and unverified. The interface above fits the first two without change; both are "create a checkout, receive a signed webhook".

### 16.7 Not built

Refunds, renewals and cancelling, receipts, the yearly plan in the popup, an event pass, and outage credit. The popup learns of the payment only when it is next opened.

| Aspect | Slice 8 | Slice 9 |
|---|---|---|
| Becoming a member | `guitu-api grant` on the command line | Checkout and a signed webhook, or the command line |
| Provider | None | One interface, one stand in |
| Tables | users, login_codes, sessions, usage_daily, probes | plus payments |
| Tests | 76 Go, 48 extension, browser test with 12 steps | 87 Go, 53 extension, browser test with 13 steps |

## 17. Slice 10: outage credit

This closes the loop of wedge A. The product claims it will show honestly when a service does not work; outage credit makes that claim cost us something when it happens.

```mermaid
flowchart TD
  R[Probe round, just after a UTC day ended] --> J{For each probed service:<br/>best node's share of unlocked probes that day}
  J -->|a node had 12 or more probes and the best share is under 90%| D[Service was down that day]
  J -->|best share 90% or more, or too few probes| N[No outage]
  D --> C{Row for that day in outage_credits?}
  C -->|exists| S[Nothing: already credited]
  C -->|inserted now| G[Every account that was a member that day: member_until + 1 day]
  G --> P[Listed on /v1/status and the status page]
```

| Rule | Why |
|---|---|
| The best node decides, not the average | A user is routed to a working node, so one bad node beside a good one costs them nothing |
| Under 90% unlocked is down | A service that fails one probe in ten is not working in any way a user would accept. The figure is a starting guess |
| At least 12 probes through a node to count it | A day with a handful of probes, such as the day of a restart, is not evidence |
| Only a complete day is judged | A bad morning may be a fine day |
| One row per day, inserted in the same transaction as the credit | Probe rounds repeat every few minutes; the primary key is what makes the credit happen once |
| Credit goes to those whose membership reached into that day | A lapsed membership is not revived by a credit |
| `blocked`, `unknown` and `error` all count against the share | Same as the uptime figure: if we cannot show it worked, we do not claim it did |

The `outage_credits` table holds the day, the services that were down, how many members were credited, and when. The public status shows the day and the services, not the member count.

| Aspect | Slice 9 | Slice 10 |
|---|---|---|
| A service is down for a day | Shown on the status page | Shown, and members get the day back without asking |
| Tables | plus payments | plus outage_credits |
| Tests | 87 Go | 94 Go |

Not built: credit in proportion to how long or how many services were down; judging days older than yesterday after downtime of the API itself; telling the member in the popup that a credit arrived.

## 18. Slice 11: inviting a friend

The first of the ways to earn membership time without paying. The business reasoning is in the notes repo (`earn-time-strategy-2026-12-04.md`); this section is how it is built.

```mermaid
sequenceDiagram
  participant A as Inviter's popup
  participant F as Friend's popup
  participant API
  participant N as Node
  A->>API: GET /v1/referral
  API-->>A: code 1-3FA9C2, invited 0, rewarded 0
  Note over A,F: the inviter passes the code on by hand
  F->>API: POST /v1/auth/verify (email, emailed code, invite 1-3FA9C2)
  API->>API: account is new and the check matches: row in referrals
  F->>N: browses a listed site
  N->>API: POST /v1/nodes/usage (friend: bytes)
  API->>API: friend's total use reached 20 MB and the row is not yet rewarded
  API->>API: one transaction: mark the row, two ledger rows, 7 days on both accounts
  A->>API: GET /v1/referral
  API-->>A: invited 1, rewarded 1
```

| Choice | Why |
|---|---|
| The reward waits for 20 MB of use | A sign up costs nothing to fake. 20 MB is about ten minutes of audio, close to the activation measure in the business plan. The figure is a starting guess |
| The code is the account number in base 36 plus six characters of an HMAC over it | No new column on `users`, no lookup, and a made up code fails the check. It does reveal the account number, which gives nothing away |
| The code is taken at sign in and only used when that sign in created the account | "Only a new account can be invited" then needs no separate rule or endpoint |
| A wrong code never blocks sign in | Signing in matters more than the invite |
| The friend is always rewarded; the inviter at most 10 times in 30 days | The limit bounds what one account can farm without punishing the honest eleventh friend |
| Rewards are settled where usage arrives | That is the moment the threshold is crossed; no timer or job is needed |
| A `time_ledger` table with a unique reference per reward | The unique reference makes a repeat impossible even if the rule above it has a fault, and gives the next ways of earning one place to write |

Tables added: `referrals` (invited account as the key, inviter, when it was rewarded, whether the inviter was rewarded) and `time_ledger` (account, seconds, reason, unique reference).

| Aspect | Slice 10 | Slice 11 |
|---|---|---|
| Ways to become a member | Pay, or be credited for an outage | Also: invite a friend, or be invited |
| Tables | plus outage_credits | plus referrals, time_ledger |
| Tests | 94 Go, 53 extension, browser test with 13 steps | 105 Go, 60 extension, browser test with 14 steps |

Not built: an invite link that fills the code in; the picture of a self test result to share; a check on the network address at sign up; a list of time earned in the popup; ledger rows for payments and outage credit.

## 19. Slice 12: earning time by watching an ad

The second way to earn. It has the same shape as payments in section 16: the popup asks the API to start something, the API hands back a page run by an outside company, and only that company's signed word changes the account.

```mermaid
sequenceDiagram
  participant P as Popup
  participant API
  participant Ad as Ad provider's page
  P->>API: GET /v1/ads
  API-->>P: available, 4 left today, 30 minutes
  P->>API: POST /v1/ads/start
  API->>API: offered to this account? under the day's limit?
  API-->>P: page address carrying a signed view token
  P->>Ad: opens the page in a tab
  Ad->>Ad: the ad plays to the end
  Ad->>API: POST /v1/ads/callback (view, completed) under the provider's signature
  API->>API: signature, token check, expiry, day's limit, not already rewarded
  API->>API: one transaction: ledger row and 30 minutes on the account
  P->>API: GET /v1/me
  API-->>P: member, 30 minutes left
```

| Choice | Why |
|---|---|
| The reward follows the provider's signed callback, never a call from the user's browser | Anything the browser can send, the user can send without watching. This is also the open question about real ad networks on the web |
| Reward for a completed view only | The ad platforms forbid rewarding a click (sources in the strategy note) |
| The page lives outside the extension | Google forbids its ads inside software such as extensions |
| Offered to free accounts and members with under 24 hours left | "Members see none" has to hold for people who paid, yet someone on 30 earned minutes must be able to add more. The same rule now decides who sees the upgrade button |
| A view is a signed token (account, expiry, random part), not a row | Starting costs nothing and stores nothing; the random part becomes the unique ledger reference, which is what makes a repeated callback harmless |
| The day's limit is checked at start and again at the reward | Five views started before any finishes would otherwise get around it |
| 4 a day, 30 minutes each | Starting values from the strategy's cost estimate, which rests on weak evidence |

Statuses: start answers 503 `ads_unavailable`, 409 `ads_not_offered`, 429 `ad_limit_reached`. The callback answers 204 when rewarded or already rewarded, 204 for a view that was not completed, 401 for a wrong signature, 404 for a token that is made up, altered or older than 10 minutes, and 409 when the day's limit was reached in the meantime.

The popup shows the time left once a membership is inside its last day, such as 会员 · 还剩 28 分钟, since earned minutes mean nothing unless the user can see them run down.

| Aspect | Slice 11 | Slice 12 |
|---|---|---|
| Ways to become a member | Pay, outage credit, invite or be invited | Also: choose to watch an ad |
| Tables | plus referrals, time_ledger | No change |
| Tests | 105 Go, 60 extension, browser test with 14 steps | 119 Go, 74 extension, browser test with 15 steps |

Not built: a real ad network; a minimum watch time checked by the server (the provider is trusted for that); a "report this ad" link; blocking of ad categories.

## 20. Slice 13: the invite link and the share picture

Two things that make an invite easy to pass on. Neither changes who is rewarded or when; section 18 still holds.

### 20.1 The invite link

```mermaid
sequenceDiagram
  participant A as Inviter's popup
  participant F as Friend's browser
  participant X as Friend's extension
  participant API
  A->>API: GET /v1/referral
  API-->>A: code and link (public address + /i/ + code)
  Note over A,F: the link is sent in a chat
  F->>API: GET /i/1-3FA9C2
  API-->>F: page with the code, the offer, three steps
  alt extension already installed
    X->>X: tab address changed to an invite page: keep the code
  else installed afterwards
    X->>X: on install, look for open invite pages: keep the code
  end
  F->>X: opens the popup
  X-->>F: sign in form with the code filled in
```

| Choice | Why |
|---|---|
| The extension reads the code from the tab's address, not from the page | No script is injected into any page and no new permission is asked for. The extension already holds host permission for the API's own address, which is what lets it see those addresses |
| Only an address on the API's own origin with a well formed code counts | A page elsewhere cannot plant a code |
| The code is kept only while signed out | A signed in account can no longer be invited, so keeping it would mean nothing |
| The page does not say who invited | The link will be posted in groups; the inviter's email is not ours to show |
| The server still decides | A planted or stale code that fails the check is ignored at sign in, as before |

### 20.2 The share picture

`shareCard` in `extension/src/sharecard.ts` turns a self test and the account's invite into a small model: a title that says whether the test went through our line or the direct connection, the date, one row per service with its wording and a tone, and footer lines. The popup draws that model on a canvas and offers it as a PNG. The model is a pure function with tests; the drawing is not tested beyond "a PNG appears".

A failed service is drawn as failed, in red, next to the ones that worked. The picture is only worth sharing because it is the same result the user saw.

The wording per result now lives in one place, `extension/src/labels.ts`, used by the popup list and the picture, so the two cannot drift apart.

| Aspect | Slice 12 | Slice 13 |
|---|---|---|
| Passing on an invite | Read the code out and have the friend type it | Copy a link; the friend's sign in form fills itself in |
| A test result | Seen only in the popup | Can be saved as a picture carrying the invite |
| Tables, permissions | | No change to either |
| Tests | 119 Go, 74 extension, browser test with 15 steps | 122 Go, 90 extension, browser test with 17 steps |

Not built: the user's city on the picture; copying the picture straight to the clipboard; a link from the invite page to a store listing; a list of time earned in the popup.

## 21. Slice 14: earning time by adding a test result to the public totals

The third way to earn, and the only one that gives the product something no competitor's status could show: results from real home connections, not from our own servers.

```mermaid
flowchart TD
  T[User runs the self test] --> O{Signed in, and no report yet today?}
  O -->|no| N[No offer shown]
  O -->|yes| B[Popup offers: add to the public totals, 10 minutes, once a day]
  B -->|user presses the button| S[POST /v1/reports: via_node, one result per service]
  S --> V{Anything usable?<br/>known service, real outcome}
  V -->|nothing| R[400 invalid_report, no reward]
  V -->|yes| D{Report already stored for this account today?}
  D -->|yes| K[200 stored false, no reward]
  D -->|no| W[One transaction: rows in user_reports, ledger row, 10 minutes]
  W --> P[Status endpoint and page: totals per service over 7 days]
```

| Choice | Why |
|---|---|
| Sent only on a button press | A test result says which Chinese services someone uses and whether they are abroad. It is theirs to give |
| Totals only, never rows | The public needs "how often does it work", not who said so |
| One report a day per account, reward tied to storing it | Bounds both the cost of the reward and how far one account can push the totals |
| Direct and through the line are counted apart | They answer different questions: "do I need this" and "does it work" |
| The page says the figures cannot be checked | They cannot. A client can send anything. Showing them beside our own probes, clearly labeled, is honest; mixing them in would not be |
| The server drops what it does not recognise and takes the first result per service | The totals stay within the rule list whatever a client sends |
| The reward is small, 10 minutes | It should thank, not pay. A larger reward would buy made up reports |

Table added: `user_reports` (account, day, service, via node or not, status, time taken, when), keyed by account, day and service.

| Aspect | Slice 13 | Slice 14 |
|---|---|---|
| Ways to earn time | Invite, watch an ad | Also: add a test result to the public totals |
| What the status page shows | Our probes, outage credits | Also: totals of user reports, labeled as unverified |
| Tables | | plus user_reports |
| Tests | 122 Go, 90 extension, browser test with 17 steps | 132 Go, 95 extension, browser test with 18 steps |

Not built: a country on each report, without which all locations are mixed together; any check that a report is true; pruning of old reports; telling the user in the popup how their result compares with others.

## 22. Slice 15: one place for the ways to get more time

A look at the screens showed that three slices had each put their offer where it was built, so the popup was tall and the paid option sat above the free ones.

| Choice | Why |
|---|---|
| One folded block, opened by one line that counts the free ways on offer | The popup opens short, and the three ways read as one idea |
| Order inside: invite, report, ad, then upgrade | Invites lead in the strategy; paying is offered after the ways to earn, as decided |
| The line says "不用付钱" only when a free way is on offer | With none, it would be a false promise |
| The status endpoint names nodes by position (线路 1) | A host name on a public page is a target and tells a user nothing. Position is stable while the node list is |
| No invite on a share picture where nothing was unlocked | The picture stays honest, but a failed result should not double as an advertisement with the user's own code on it |

| Aspect | Slice 14 | Slice 15 |
|---|---|---|
| Popup height with a test result | About 930 px | 702 px, block folded |
| Public name of a node | Host name | 线路 and its position |
| Tests | 132 Go, 95 extension, browser test with 18 steps | 132 Go, 101 extension, browser test with 19 steps |

Slice 16 added one rule: while a self test result is on screen, the list of services is hidden, because the results carry the same names. The popup is then 588 px with three services. The height still grows with the rule list.

## 23. Slice 17: a list of time earned

Every reward was already a row in `time_ledger`, but the user could only see the membership end move. `GET /v1/earned` reads the ledger back: the total in seconds and the 20 newest entries.

| Choice | Why |
|---|---|
| A read over the existing table | The ledger was built for this; nothing new is stored |
| The total counts every entry, the list only the newest 20 | The answer stays small whatever the account's age; the total stays true |
| The reason travels as a code (`ad`, `report`, `referral_inviter`, `referral_friend`) and the popup words it | Wording belongs to the client; an unknown code reads 其他 |
| Shown after the upgrade line, folded | It is a record, not a way to earn |
| Only what the ledger holds | Paid time and outage credit are not in the ledger, so the line says 已获得 for earned time only |

Tests after this slice: 136 Go, 112 extension, browser test with 19 steps.

## 24. Slice 18: receipts and refunds

```mermaid
flowchart TD
  U[User presses 申请退款, then 确认退款] --> R[POST /v1/payments/refund with the payment's reference]
  R --> O{The account's own payment?}
  O -->|no| N[404 not_found]
  O -->|yes| A{Paid, inside 7 days, and the account never refunded before?}
  A -->|no| C[409 not_refundable]
  A -->|yes| P[Reserve refunding status and request refund once]
  P -->|confirmed rejection| F[502 refund_failed, paid state restored]
  P -->|uncertain or local commit fails| Q[202 refunding, retain membership]
  Q -->|signed confirmation for same payment| M
  P -->|done| M[One transaction: status refunded, the payment's days come off member_until]
  M --> E[Earned time stays; the popup reads the account and the receipt again]
```

| Choice | Why |
|---|---|
| 7 days, the whole payment | A promise a user can check without reading terms |
| One refund per account | Stops paying and refunding in a loop while keeping the promise simple |
| The paid days come off; earned time stays | Earned time was never paid for, so a refund has no claim on it |
| Money first, then the mark | If the two disagree, the user should be the one who is ahead |
| No automatic renewal | With nothing renewing, there is nothing to cancel; paying again extends from the end, as built in slice 9 |
| A new status value, not new columns | No schema change. The cost is that the time of the refund is not stored |
| The button asks twice | A refund ends the membership at once; one stray press should not |

| Aspect | Slice 17 | Slice 18 |
|---|---|---|
| What a payer can see | The plan and when it ends | Also the last payment, its price and whether it can be refunded |
| Getting money back | Not possible | Inside 7 days, once per account |
| Tests | 136 Go, 112 extension, browser test with 19 steps | 145 Go, 124 extension, browser test with 20 steps |

## 25. Two hops: an entry node and exit nodes

Both modes are on `main`. Without `-exit`, the node connects directly. With `-exit`, the entry forwards tunnels to a separate exit that connects to the site. See [milestones](build-log.md#two-hops) and [background](how-accelerators-are-built.md) section 4.3.

### 25.1 Architecture

```mermaid
flowchart LR
  subgraph Browser["Chrome or Edge"]
    Ext["Extension<br/>PAC script, credential"]
  end

  subgraph UK["Entry node, near the user"]
    Handler["Handler<br/>credential, caps, speed, idle and expiry limits, usage"]
    Pool["ExitPool<br/>exit in use, failover, minute check"]
    D1["ExitDialer: exit 1"]
    D2["ExitDialer: exit 2"]
    Handler -- "Dial hook" --> Pool
    Pool --> D1
    Pool -.-> D2
  end

  subgraph CN["Exit nodes, mainland address"]
    E1["guitu-exit 1<br/>ExitHandler: certificate, allowlist, port 443"]
    E2["guitu-exit 2"]
  end

  API["guitu-api<br/>node list, usage, probes, exit health"]

  Ext -- "listed sites only (CONNECT)" --> Handler
  D1 == "one TLS 1.3 connection, a certificate on both ends,<br/>one HTTP/2 stream per tunnel" ==> E1
  D2 -.-> E2
  E1 --> Sites["Listed site, port 443"]
  E2 -.-> Sites
  Handler -- "usage" --> API
  Pool -- "POST /v1/nodes/exits each minute" --> API
  API -- "probes, as an ordinary proxy client" --> Handler
```

| Part | Where | What it does |
|---|---|---|
| `Handler` | `proxy/handler.go`, entry | Unchanged from one hop. Users, limits and usage stay at the entry; only its `Dial` hook now goes to `ExitPool` instead of the site |
| `ExitPool` | `proxy/exitdialer.go`, entry | Holds the exits in order of preference, sends each tunnel to the exit in use, fails over to the next, and returns to an earlier exit once it answers |
| `ExitDialer` | `proxy/exitdialer.go`, entry | One per exit. Opens each tunnel as an HTTP/2 CONNECT stream on a shared connection, so the handshake across the long leg is paid once |
| `ExitHandler` | `proxy/exit.go`, `cmd/guitu-exit` | Refuses a caller without a certificate from our authority, checks the allowlist and port 443 again, dials the site, and knows nothing about users |
| Exit health | `proxy/api/exits.go` | `POST /v1/nodes/exits` stores each entry's latest report in memory; `GET /v1/nodes/exits` shows it to an operator. Both behind the node token |

### 25.2 Opening a tunnel

```mermaid
sequenceDiagram
  participant B as Browser
  participant H as Entry: Handler
  participant P as Entry: ExitPool
  participant X1 as Exit 1
  participant X2 as Exit 2
  participant S as Site

  B->>H: CONNECT site:443 with credential
  H->>H: credential, allowlist, caps
  H->>P: Dial site:443
  P->>X1: stream: CONNECT site:443
  alt exit 1 cannot be reached within OpenTimeout, or gives no answer within AnswerTimeout
    P->>X2: same tunnel, next exit
    X2->>S: dial within SiteDialTimeout
    S-->>X2: connected
    X2-->>P: 200
    P->>P: exit 2 is now in use
  else exit 1 answers
    X1->>S: dial within SiteDialTimeout
    alt site reached
      S-->>X1: connected
      X1-->>P: 200
    else unlisted, wrong port, unreachable or too slow
      X1-->>P: 403 or 502, ErrExitRefused
      P-->>H: refusal, no other exit is tried
      H-->>B: 502
    end
  end
  H-->>B: 200, then bytes both ways
```

A refusal is final because every exit holds the same rules, so another would give the same answer. A slow site is a refusal too: the exit gives up at `SiteDialTimeout` and answers well before the entry's `AnswerTimeout`, so a slow site never moves traffic off a healthy exit.

### 25.3 Timeouts and failures

| Limit | Value | Bounds | When it runs out |
|---|---|---|---|
| `OpenTimeout` | 10 seconds | The TCP connection and TLS handshake to an exit | The exit counts as unreachable; the next exit is tried |
| `AnswerTimeout` | 20 seconds | The exit's answer to a tunnel, including its dial to the site | The exit counts as hung; the next exit is tried |
| `SiteDialTimeout` | 10 seconds | The exit's dial to the site | The exit refuses with 502; the tunnel fails |
| HTTP/2 pings | 15 plus 10 seconds | A shared connection that has gone silent | Every stream on it fails; the browser retries and the next tunnel opens a new connection |
| `RecheckEvery`, `-exit-check-every` | 1 minute | How often earlier exits are checked, and every exit reported | The first exit that answers becomes the exit in use |

When the entry ends a tunnel, or the connection between the nodes dies, the exit's request context is cancelled and the exit closes its connection to the site. That is why the exit has no idle or expiry limit of its own.

### 25.4 Choices

| Choice | Why | What it costs |
|---|---|---|
| HTTP/2 over TCP, not QUIC | Standard library only, and on the wire it is ordinary HTTPS | One lost packet stalls every stream on the connection. The transport sits behind `Handler.Dial`, so it can be replaced |
| Certificates on both ends, not a shared token | A caller without one fails the handshake and learns nothing | An authority, and a certificate per node to issue and renew. One kind of certificate serves both roles |
| Users stay at the entry | The exit stays small and holds no account data | A faulty entry could hold destinations open |
| Stay on the exit that last worked | A dead exit is paid for once, not on every tunnel | Up to a minute on a later exit after the first recovers |
| Exit health in the API's memory | A table is a schema change | Lost on restart, back within a minute; no history per exit |
| A site's half close ends the tunnel | Go's HTTP/2 server resets a stream still uploading once the handler returns | An upload after the site half closes is lost. One hop keeps it; HTTPS sides normally close together |

### 25.5 One hop and two hops compared

| Aspect | One hop (default) | Two hops (`-exit`) |
|---|---|---|
| Who dials the site | The node | The exit, for the entry |
| Where users and limits live | The node | The entry; the exit knows no users |
| Handshakes across the long leg | One per tunnel, from the browser | One per exit, shared by every tunnel |
| A node that is down | The extension turns the node chain | The extension turns entries; each entry fails over between its exits |
| What the probes see | The node's view | The exit's view, because probes go through the entry as a proxy client |
| Binaries | `guitu-proxy`, `guitu-api` | Also `guitu-exit` |
| Tunnel tests | None | 26 in `exit_test.go`, 5 in `api/exits_test.go`; `scripts/smoke-tunnel.sh` 14 steps |

### 25.6 Still open

- Nothing measured across a real border: speed against one hop, behaviour under loss, and whether a long lived TLS connection into China is left alone.
- "Reachable" means only that the exit answered; an exit whose outbound is broken still counts as back.
- Probes test only the exit in use, and results are stored under the entry's name.
- The low findings of the tunnel review, listed in the review notes, other than the half close above.
