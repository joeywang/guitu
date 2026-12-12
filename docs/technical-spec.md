# Guitu (归途) technical specification, v0.1

Date: 2026-12-01. Wedge locked: **A, proof it works**, starting with audio services and Bilibili. Scope: the 4 week prototype in `README.md` section 3. Nothing here is built yet.

Items marked **verify** rest on my memory of platform behavior or on unverified research, and must be checked against the official documentation or by experiment before they are relied on.

## 1. Goals and non goals

| Goals | Non goals |
|---|---|
| A stranger installs, tests, signs in and plays a blocked video in under 3 minutes | Mobile, desktop, TV or router clients |
| The product never reports success unless a service really unlocked | A general purpose VPN; arbitrary destinations |
| Infrastructure cost can never exceed a fixed monthly ceiling | Game acceleration, global mode, manual route choice |
| Cancel and refund need no human | WeChat Pay and Alipay |

## 2. Components

```
 Chrome extension (MV3)            Cloudflare                       Mainland China
+----------------------+     +---------------------+          +----------------------+
| popup (UI)           |     | API Worker (Hono)   |  config  | exit node x 2 to 4   |
| service worker       |<--->|  auth, creds, plans |<-------->| guitu-proxy (Go)     |
|  PAC generator       |     |  usage, events      |  usage   |  HTTPS CONNECT       |
|  proxy auth handler  |     | D1 database         |          |  HMAC auth           |
|  self test runner    |     | Probe Worker (cron) |--probe-->|  domain allowlist    |
+----------+-----------+     | Pages: landing,     |          |  byte counters       |
           |                 |  status, checker    |          +----------+-----------+
           |  rule domains only, via HTTPS proxy                         |
           +-------------------------------------------------------------+--> Bilibili, NetEase, ...
```

| Component | Tech | Responsibility |
|---|---|---|
| Extension | TypeScript, WXT, Manifest V3 | Toggle, routing, proxy auth, self test, account screens |
| API Worker | Cloudflare Workers, Hono, D1 | Accounts, plans, credential issue, usage, events, webhooks |
| Probe Worker | Cloudflare Workers cron, every 5 minutes | Tests each service through each node, writes `probes` |
| Exit node | Small Go binary `guitu-proxy` on Tencent Lighthouse mainland instances | Authenticated forward proxy limited to rule domains |
| Web | Astro on Cloudflare Pages | Landing, status page, checker, terms, privacy |

## 3. Extension

### 3.1 Permissions

| Permission | Why |
|---|---|
| `proxy` | Set the PAC script |
| `webRequest`, `webRequestAuthProvider` | Answer the proxy's auth challenge (**verify** the second name for current Chrome) |
| `storage` | Session token, rule list cache, settings |
| `alarms` | Refresh rules and credentials |
| Host permissions for the rule domains and the API origin only | Self test requests, playback detection. No `<all_urls>` |

Narrow host permissions matter for store review and for the privacy promise.

### 3.2 Routing

- On toggle, the service worker builds a PAC script locally from the cached rule list and calls `chrome.proxy.settings.set` with `mode: "pac_script"`.
- The PAC returns `HTTPS <node-host>:443` for hosts that match a rule and `DIRECT` for everything else. Two nodes are listed for failover.
- The rule list is fetched as JSON data from the API (allowed under Manifest V3; remote code is not). It is versioned and also published on the website.
- Each service has two domain sets: `gate` (API and authorization hosts that check location) and `media` (CDN hosts). Media goes direct when gate test 2 shows that works for the service, and through the node when it does not.
- Off means `chrome.proxy.settings.clear`. The extension also clears on uninstall and when credentials cannot be renewed, so a dead node never breaks the user's browsing.

### 3.3 Proxy authentication

- The API issues a credential that lasts 15 minutes: `username = <user_id>.<plan>.<expiry>`, `password = HMAC-SHA256(node_secret, username)`.
- The service worker answers `webRequest.onAuthRequired` for the node hosts only, and renews 2 minutes before expiry.
- The node validates the HMAC without calling home, so a node keeps working if the API is briefly down, and a leaked credential dies in 15 minutes.

### 3.4 Self test (the differentiator)

Two stages, so it is honest at each point:

| Stage | Needs account | What it does | What the popup may claim |
|---|---|---|---|
| 1. Direct check | No | Calls each service's region check from the user's own connection | "Blocked where you are" or "already works without us" |
| 1b. Our current status | No | Reads the latest `probes` rows | "Our nodes unlock this right now", with the time of the last probe |
| 2. Through node check | Yes | Repeats the region check through the assigned node and measures download speed with a 2 MB range request | "Works for you", with measured Mbps |

- Each service has a probe definition: a URL, the expected marker for "allowed" and for "region blocked". Defining these six probes is a week 0 task. **Verify** every one by experiment; none is confirmed yet.
- A result is one of `unlocked`, `blocked`, `error`. `error` is never shown as success.
- If stage 1 shows a service already works directly, the popup says so and does not route it. Selling nothing where nothing is needed is part of the trust promise.

### 3.5 Playback detection (for the activation metric)

The service worker watches tabs on rule domains while the toggle is on and counts seconds where the tab reports audible. At 600 seconds it sends one `play_10min` event with the service name. No URLs or titles leave the browser.

## 4. Exit node: `guitu-proxy`

A single Go binary, about 300 lines, chosen over Caddy or sing-box because three behaviors are required together:

1. **HMAC credential check** with expiry, no database.
2. **Destination allowlist.** `CONNECT` is accepted only for hosts in the rule list. The node cannot be used as an open proxy, which limits abuse, cost and legal exposure.
3. **Per user byte counters**, flushed to the API every 60 seconds, and a per user rate limit by plan (free 4 Mbps, member 8 Mbps).

Other details:

- TLS on 443 with a certificate for a neutral hostname. Whether a hostname pointing at a mainland IP on 443 triggers an ICP filing requirement is unresolved (**verify** with the provider; fallback is a non standard port, which the PAC supports).
- Nodes pull the rule list and their secret from the API on start and every 10 minutes.
- Provisioned by one shell script so a suspended node is replaced in minutes. Two providers or two regions from day one.
- Global concurrency cap per node (for example 3 video streams on a 12 Mbps node). When full, the API assigns another node or tells the user honestly that capacity is full.

## 5. API

Base: `https://api.<domain>/v1`. JSON. Session is a bearer token from the magic link.

| Method and path | Purpose |
|---|---|
| `POST /auth/link` | Send a magic link to an email |
| `POST /auth/verify` | Exchange the link token for a session |
| `GET /me` | Plan, expiry, devices, today's usage |
| `GET /rules` | Versioned service and domain list (public) |
| `GET /status` | Latest probe result per service and node (public) |
| `POST /credentials` | Issue a 15 minute node credential; refuses when the daily cap is used up or capacity is full |
| `POST /events` | Activation events from the extension |
| `POST /nodes/usage` | Byte counters from nodes (node secret) |
| `POST /billing/checkout` | Create a checkout session |
| `POST /billing/cancel` | Cancel at period end |
| `POST /billing/refund` | Automatic full refund within 7 days, prorated after |
| `POST /webhooks/payments` | Payment provider events |

Data model: as in `prototype-design.md`, plus `payments (id, user_id, provider_ref, amount, status, created_at)` and `credit_days (user_id, day, reason)` for outage credits.

### 5.1 Limits

| Plan | Video | Audio | Rate | Devices |
|---|---|---|---|---|
| Free | 2 hours a day, 720p intent | Unlimited | 4 Mbps | 1 |
| Member | Unlimited, fair use 150 GB a month | Unlimited | 8 Mbps | 3 |

Video time is counted from node bytes on video kind services (bytes divided by the plan rate is a floor; **the simpler prototype rule is a daily byte cap of 2 GB for free users**, shown to the user as about 2 hours).

### 5.2 Outage credit

When the Probe Worker records a service as `blocked` on all nodes for 30 minutes or more in a day, a job adds one `credit_days` row per member and extends `plan_expires_at` by a day. The popup shows state D from the design.

## 6. Payments

- Provider is undecided until gate test 3 returns. Order of preference: Paddle (merchant of record, handles tax; VPN is a restricted category that needs extra review), then Stripe.
- The billing code sits behind one small interface (`createCheckout`, `cancel`, `refund`, `parseWebhook`) so the provider can change.
- Fallback for the beta if approval is slow: invite codes that grant member days, no money taken.

## 7. Privacy and security

| Rule | Detail |
|---|---|
| No browsing history | Nodes log user id, byte counts and destination service id per minute. No URLs, no full hostnames beyond the service id |
| Minimal identity | Email only. No phone, no real name |
| Retention | Per minute usage rows are rolled up to daily totals after 7 days and deleted |
| Public rule list | Users can see every domain that is routed |
| Secrets | Node secrets rotate monthly; credentials last 15 minutes |
| Abuse | Allowlist plus rate limit plus device limit. Accounts that share credentials across more than 3 devices are throttled, not banned, in the prototype |

## 8. Cost ceiling

| Item | Monthly |
|---|---|
| 3 mainland nodes | about $15 to $30 (promo prices are first term only) |
| Cloudflare Workers, D1, Pages | $0 to $5 |
| Domain, mail (Resend free tier) | about $2 |
| **Ceiling** | **under $40** |

Bandwidth is bought as fixed or bundled capacity, never metered, so the bill cannot grow with usage. When capacity is full the product queues or declines instead of spending.

## 9. Observability

- `events` table drives one dashboard: installs, test runs, sign ins, toggles, `play_10min`, and the activation rate (first unlocked play within 24 hours of install, target 60%).
- Probe history drives the status page and a private alert (email) when any service is blocked on all nodes.

## 10. Testing

| Layer | Approach |
|---|---|
| PAC generator, credential signing, limit logic | Unit tests (Vitest for TypeScript, Go tests for the proxy) |
| API | Worker integration tests against a local D1 |
| End to end | Playwright with the extension loaded, against a staging node, for the install to play flow |
| Probes | Each probe definition has a recorded "allowed" and "blocked" response fixture |

## 11. Week 0 tasks that feed this spec

1. Gate tests 1 to 4 from `README.md`.
2. For each of the six services, record the `gate` and `media` domains and write the probe definition.
3. Confirm the Manifest V3 details marked **verify** against the Chrome extension documentation.
4. Read the Tencent Cloud and Alibaba Cloud acceptable use terms for proxying.

## 12. Open questions

1. Does an inbound service operated by a foreign individual need a PRC telecom license? Blocks any paid launch.
2. Will a card processor approve the business?
3. Do the target services block cloud IP ranges, and does media go direct?
4. Port 443 with a hostname on a mainland IP: is an ICP filing required?
5. Product name and domain.
