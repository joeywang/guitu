# Guitu (归途) prototype

Working name. A browser extension plus a small exit proxy that routes a short, published list of Chinese video and music sites through our own servers, for people outside mainland China. Everything else in the browser goes direct.

**Start here:** [Run locally](#run-it-locally) · [Component map](docs/README.md) · [Agent workflow](AGENTS.md) · [Open design findings](docs/review.md)

**Status: local prototype.** The extension supports accounts, daily allowances, node failover, self-tests, service status, membership rewards and receipts. A node can connect directly or forward to a separate exit. Payments, refunds and ads use stand-ins. A passing local test does not establish media playback, provider approval or production readiness.

## Layout

| Path | What |
|---|---|
| `proxy/` | Go module. `Handler` is the exit node: CONNECT only, port 443 only, allowlisted domains only, signed credentials that expire, tunnel caps, speed limit per plan, bytes counted per user |
| `proxy/api/` | The control plane: sign in by emailed code, sessions, accounts, node credentials, daily allowance, usage from nodes. SQLite |
| `proxy/cmd/guitu-proxy` | Single node or entry when `-exit` is set |
| `proxy/cmd/guitu-exit` | Separate exit for two-hop mode |
| `proxy/cmd/guitu-api` | The API binary. Also `grant <email> <days>` to make someone a member |
| `rules/rules.json` | Services and their domains. `gate` hosts always go through the node; `media` hosts only when `route_media` is true |
| `extension/` | Chrome and Edge extension (Manifest V3, TypeScript) |
| `scripts/smoke.sh` | End to end check of both binaries |
| `scripts/e2e.sh` | Loads the built extension in Chromium and drives it against both binaries |

## Run it locally

Use [mise](https://mise.jdx.dev/) for the pinned Go, Node and pnpm versions in [mise.toml](mise.toml). Install Make and a C compiler for Go race tests. Smoke tests also need `jq` and `curl`. Copy source and lockfiles between machines, never `bin/`, `build/`, `extension/dist/` or `node_modules/`.

```sh
# Review mise.toml before trusting this checkout.
mise trust mise.toml
mise install
mise run doctor
mise run setup  # Go module verification and frozen pnpm install
mise run test   # vet, race suite, Vitest, TypeScript
mise run build  # native bin/ and extension/dist/; make build targets Linux amd64 by default

# Optional end-to-end checks (internet access, before starting local servers)
mise exec -- bash scripts/smoke.sh
mise exec -- pnpm -C extension exec playwright install chromium
mise exec -- bash scripts/e2e.sh
mise exec -- bash scripts/e2e-failover.sh

# Run the API and node in separate terminals.
# Set the following local-only variables in both terminals.
export GUITU_SECRET=dev-secret GUITU_NODE_TOKEN=dev-node-token
bin/guitu-api   -listen 127.0.0.1:8787 -db guitu.db -rules rules/rules.json -nodes http://127.0.0.1:8080
bin/guitu-proxy -listen 127.0.0.1:8080 -rules rules/rules.json \
    -report-url http://127.0.0.1:8787/v1/nodes/usage
```

Then open `chrome://extensions`, switch on Developer mode, choose "Load unpacked" and pick `extension/dist`. Click the extension icon, enter an email, and read the 6 digit code from the `guitu-api` terminal (no mail is sent yet). Switch it on and visit `https://www.bilibili.com`; the popup shows today's usage growing.

To make an account a member: `bin/guitu-api -db guitu.db grant you@example.com 30`.

## API

| Endpoint | Auth | Purpose |
|---|---|---|
| `GET /v1/rules` | none | The rule list |
| `POST /v1/auth/code` | none | Send a 6 digit code to an email. Valid 10 minutes, 5 guesses |
| `POST /v1/auth/verify` | none | Exchange email and code for a session (30 days). An optional `invite` code links a new account to the friend who invited it |
| `POST /v1/auth/signout` | session | End the session |
| `GET /v1/me` | session | Email, plan, bytes used today, daily allowance |
| `POST /v1/credentials` | session | A 15 minute node credential. 429 `daily_cap_reached` for a free account over its allowance |
| `POST /v1/nodes/usage` | node token | Bytes per user from a node. Also rewards an invite once the invited account has used enough |
| `GET /v1/ads` | session | Whether an ad is on offer to this account, how many are left today, the reward in minutes |
| `POST /v1/ads/start` | session | Starts one view and returns the address of the page that shows the ad. 409 `ads_not_offered` for a member with more than a day left, 429 `ad_limit_reached` |
| `POST /v1/ads/callback` | provider signature | The ad provider's word that a view was watched to the end; adds the reward, once |
| `GET /v1/reports` | session | Whether the account may still add a test result to the public totals today, and the reward in minutes |
| `POST /v1/reports` | session | Adds one self test (`via_node`, `results`) to the totals and gives the reward. A second one the same day is answered `stored: false`. 400 `invalid_report` when nothing usable was sent |
| `GET /v1/referral` | session | The account's invite code and link, friends invited, rewards received, membership time earned |
| `GET /v1/payments` | session | The account's paid and refunded payments, newest first, each with `refundable`; `refund_days` is the length of the refund window |
| `POST /v1/payments/refund` | session | Refunds the payment named by `ref` and takes its days off the membership. 404 `not_found` for a payment that is not the account's, 409 `not_refundable` outside the rule, 202 `refunding` while confirmation is outstanding, 502 `refund_failed` only for a confirmed rejection |
| `GET /v1/earned` | session | Membership time earned: `total_seconds`, and the 20 newest `entries` (`reason`, `seconds`, `at`), newest first |
| `GET /i/<code>` | none | The page an invite link opens: the code, the offer, and how to start. 404 for a code that fails its check |
| `GET /v1/status` | none | Latest probe result per service and node, with the share of unlocked probes over 7 days; outage credits; totals of user reports over 7 days |
| `GET /status` | none | The status page |
| `GET /v1/plans` | none | Membership plans with price and length |
| `POST /v1/checkout` | session | Records a pending payment for a plan and returns the address of the pay page |
| `POST /v1/payments/webhook` | provider signature | Marks a payment paid and adds the plan's days to the membership, once |
| `GET /fake-pay`, `POST /fake-pay/confirm` | none | The stand in pay page, served only with `-fake-payments` |

A second code request for the same email within a minute answers 429 `too_many_requests`. So does a sixth request from one network address within 10 minutes, whatever the emails.

Sign in codes are mailed through Resend when `RESEND_API_KEY` is set (with `-mail-from "Guitu <login@your-domain>"`, a sender on a domain verified at Resend). Without the key they are printed to the API log.

## Continuous integration

[GitHub Actions](.github/workflows/ci.yml) runs on pushes, pull requests and manual dispatch. One job checks the toolchain, lockfiles, history, workflow syntax, race tests, extension and builds. Separate jobs run each smoke and browser suite on clean runners. The `e2e-popup` job uses the unpacked extension in Chromium with synthetic HTTP responses and clipboard behavior. It exercises sign-in recovery, code validation, quota reset, refund confirmation, error guidance and invite copying without a running server. After setup and installing Chromium, run `mise exec -- bash scripts/e2e-popup.sh` locally. The other integration suites contact external sites; investigate those failures separately from local unit results. No deployment or real payment credentials are needed.

Popup self-tests can be shared or contributed manually for **15 minutes** after measurement. Starting another test immediately retires the previous observation, even if the retry fails. Missing or future timestamps are not eligible. This is a client freshness rule, not a change to server aggregation.

## Usage reporting

Nodes send one `batch` ID per UTC `day` (`YYYY-MM-DD`) with a `usage` map of bytes per account. Retries reuse the ID and day. The API stores IDs transactionally without a time limit; the table grows with distinct batches. Existing undated reports use receipt day. Reports without IDs cannot be deduplicated. Future or malformed dates are rejected. Keep node clocks synchronized.

Update the API before nodes. Older APIs ignore the date and expire IDs; reverting to them loses replay protection. Expired IDs from before the change cannot be reconstructed. Checkpoint recovery requires `-unsent-usage`; it does not protect unflushed memory against sudden power loss.

### Usage recovery (node operator)

Give each node one private checkpoint path on a local filesystem supporting hard links, atomic rename and directory sync. Use one writer. After a failed restore, shutdown links the original to `.recovery-<random>` beside the checkpoint before replacing or removing it. If preservation fails, the original stays put: fix storage before shutdown or new in-memory usage may be lost. A cleanup warning after acknowledgement does not prevent new delivery. Investigate changed contents rather than deleting a newer file.

A malformed date rejected with HTTP 400 `invalid_usage_day` is isolated immediately. A valid day may be ahead of the API near UTC midnight: check clock skew. Valid dates and other errors use the normal retry budget (60 attempts by default). Rejected or exhausted batches go to `.rejected-<random>` beside the checkpoint. If saving fails, the queue retains the batch and retries the same ID on the next flush. It advances only on acknowledgement or successful isolation. Without a checkpoint, up to 60 isolated batches remain in memory. Fresh usage gets priority, then one parked batch is retried per flush in rotation after a one-flush grace period. At capacity the head remains retryable and parked retries continue without the grace period. A persistent outage can delay further collection; exit loses memory-only usage. Use a checkpoint for durable accounting.

Monitor storage and keep recovery files private until reconciled. Stop the writer, preserve originals, and compare IDs, dates and totals with the authoritative API ledger. A timeout may already have committed. After correcting the underlying problem, replay a validated copy as a separate checkpoint on the same node against the same current API, never over pending work. Keep the original batch ID, usage and observation day; do not guess missing values or blindly replay against older APIs. Verify totals and acknowledgement before retiring files under the operator retention policy. Unreadable files need manual reconciliation. Downgrading a node does not process these sidecars.

## Probes and the self test

A service in `rules/rules.json` may carry a `probe`: a URL plus two regular expressions, `unlocked` and `blocked`, tried in that order against the response body. A response that matches neither is `unknown`; a failed request is `error`; a service with no probe is `untested`.

| Service | Probe | Evidence |
|---|---|---|
| Bilibili | Its zone endpoint; unlocked when `country_code` is 86 | Observed from the UK on 2026-12-03: `country_code: 44` |
| NetEase Cloud Music | A song address request; unlocked when `url` is an address, blocked when it is `null` | Blocked side observed from the UK. The unlocked side is expected, not yet seen from inside China |
| QQ Music | None | The song address request succeeds from the UK but returns an empty address. Whether that means region, a missing sign in or a paid song could not be verified from outside China, so the service is reported as untested |

The same probes run in two places. The popup's 一键检测 runs them from the browser: on the direct connection when switched off (no account needed), and through the node when switched on. The API runs them through every node on a timer (`guitu-api -probe-every`, default 5 minutes) and serves the results at `/v1/status` and `/status`. Every result is stored in the `probes` table, so the status survives a restart and each service shows `uptime_7d`: the share of its probes in the last 7 days that came back unlocked. The popup shows how long each probe took in milliseconds. That is response time, not download speed.

## Payments and membership

Run the API with `-fake-payments` to try it. The popup shows 升级会员 to a free account; the button opens a pay page with one button, and pressing it makes the account a member for 30 days. No money moves: the page is a stand in served by the API itself.

The server knows a payment company only through the `PaymentProvider` interface in `proxy/api/payments.go`: one method returns the pay page address for a checkout, the other checks and reads a webhook. `FakeProvider` is the only implementation. Its pay page sends the same signed webhook a real provider would, so the path that grants membership is the real one.

Plans are `monthly` ($3.99, 30 days) and `yearly` ($34.99, 365 days). Paying while already a member adds the days to the end of the current membership. A webhook delivered twice extends once.

If a refund reply is lost, the receipt stays `refunding`. A signed `refunded` event for that payment completes the pending refund once. If no confirmation arrives, the provider must be consulted; do not submit a second payout.

A payment can be refunded within 7 days of paying, once per account, from the popup. The whole payment goes back, its days come off the membership, and time the account earned stays. Nothing renews by itself, so there is nothing to cancel.

## Outage credit

After each UTC day ends, the API judges that day from its own probe history. A service counts as down for the day when even its best node came back unlocked in under 90% of the day's probes, with at least 12 probes through that node to judge by. On such a day every account that was a member during it gets one more day, once. The credited days are listed in `/v1/status` under `credits` and on the status page.

With the node outside China every probed service is "blocked" all day, so a deployment as it stands would credit members every day. That is the rule working, not a fault in it.

## Inviting a friend

Every account has an invite code, shown in the popup. A friend types it when signing in for the first time. Once the friend has used 20 MB through a node, both accounts get 7 days of membership, added to the end of whatever they already have.

- The reward waits for real use, not for the sign up, so throwaway addresses earn nothing.
- An account can be invited once, and only when it is new.
- An inviter is rewarded for at most 10 friends in 30 days. The eleventh friend still gets their own 7 days.
- The code is the account number plus a keyed check, so it needs no storage and cannot be made up.
- Every reward is a row in `time_ledger`, which is where later ways of earning time will also write.
- The popup copies an invite link (`<public-url>/i/<code>`). When that page is open in a browser with the extension, signed out, the extension reads the code from the address and the sign in form comes up with it filled in. This also works when the friend opened the link first and installed afterwards.
- After a self test, 生成分享图 draws a picture of the results in the popup, with the date and, when signed in, the invite code and link. Results that failed are drawn as failed. 保存图片 downloads it.

## Earning time by watching an ad

Run the API with `-fake-ads` to try it. The popup shows a line such as 自愿看一个广告，得 30 分钟会员（今天还可 4 次）. The button opens a page; watching to the end adds 30 minutes of membership. No real ad is shown: the page is a stand in served by the API itself.

- An ad appears only when the user presses the button. Nothing else in the product shows one.
- The offer goes to free accounts and to members with less than a day left, so someone on earned minutes can add more and a paying member never sees it.
- At most 4 rewards a day, counted by UTC day.
- The reward is for a view watched to the end, reported by the provider under its signature. A click earns nothing, and the user's own browser cannot claim the reward.
- The server knows an ad network only through the `AdProvider` interface in `proxy/api/ads.go`. `FakeAdProvider` is the only implementation; its page sends the same signed callback a real one would.
- A started view is a signed token holding the account and a 10 minute expiry, so nothing is stored until the reward, which is a row in `time_ledger`.

## Earning time by adding a test result to the public totals

Our own probes only see what our nodes see. A user's self test sees what a home connection in another country sees, which is the thing a new visitor wants to know. After a self test, a signed in user is offered a button: add this result to the totals on the status page, for 10 minutes of membership, once a day.

- Nothing is sent unless the user presses the button.
- The status page shows totals only, per service: how many reports on the direct connection and how many of those were blocked, how many through our line and how many of those were unlocked. Over the last 7 days.
- The account is stored with the report, to hold the limit of one a day. It is never shown.
- The page says plainly that these figures come from users' own networks and cannot be checked one by one.
- Services not in the rule list, results with no real outcome, and a second result for the same service are dropped.

## More than one node

`guitu-api -nodes` takes a comma separated list, such as `https://sh1.example.net:443,https://gz1.example.net:443`. Each host may appear once, because status and probe history identify a node by its host name. Every node needs the same `GUITU_SECRET`.

The API hands the list out with each credential, leaving out any node whose probes in the last 15 minutes all failed to connect. If that would leave no node, it hands out the full list. A node that answers but is refused by a service ("blocked") is not left out. The extension times a plain request to each node, puts the fastest first and writes them into the routing script as a chain, so the browser moves to the next node by itself when one stops answering. A node that did not answer stays in the chain, last. The order is measured again at every credential renewal, about every 13 minutes. When a listed site fails because a node refused the tunnel, the extension moves that node to the back of the chain, at most once every 10 seconds. The popup names the first node as the preferred route and counts the spares. There is still no fallback to a direct connection.

## How a credential works

The API issues `username = <user>.<plan>.<expiry unix seconds>` and `password = HMAC-SHA256(secret, username)`, valid for 15 minutes. The node checks it with the shared secret alone, so it needs no database and keeps working if the API is briefly down. The extension renews two minutes before expiry and switches itself off if renewal fails after expiry, so a dead node never breaks other browsing.

## Limits

| Limit | Default | Where |
|---|---|---|
| Free daily allowance | 2048 MB | `guitu-api -free-daily-mb` |
| Use before an invite is rewarded | 20 MB | `guitu-api -referral-activation-mb` |
| Speed, free and member | 4000 and 8000 kbit/s | `guitu-proxy -free-rate-kbps`, `-member-rate-kbps` |
| Open tunnels per node and per user | 200 and 32 | `guitu-proxy -max-tunnels`, `-max-tunnels-per-user` |

The allowance is enforced when a credential is issued, so a user over the limit can keep going for up to 15 minutes.

## Known gaps

- The `gate` domains in `rules/rules.json` were checked against the live sites from the UK on 2026-12-04 with `extension/tools/observe-domains.mjs`: every page host the three services requested is covered. The `media` domains are still from memory, because nothing played during the check. The probe URLs were checked on 2026-12-03.
- `akamaized.net` in Bilibili's media list is a CDN shared by many sites. It has no effect while `route_media` is false; turning that on would route unrelated sites' traffic too, so it needs narrowing first.
- No probe for QQ Music; the NetEase probe's unlocked side is unconfirmed.
- The self test measures response time only. Download speed needs a known media file per service.
- Probe rows are kept for 30 days.
- The Resend mailer is tested against a stand in server only; no real mail has been sent.
- The code request limits are in memory, and the network address is the direct peer. Behind a reverse proxy every caller would share one address, so the limit would need the forwarded address.
- A node that refuses a tunnel (full, over the user's limit, or unable to reach the site) costs one failed page. The browser never skips such a node by itself, so the extension moves it to the back of the chain after the failure and the reload works. Nothing steers users away from a full node before that first failure.
- A node that accepts a connection and then hangs up is not handled; the page fails until the next credential renewal measures the nodes again.
- The popup shows the preferred node, not the one the browser is using after a failover.
- Payments run against a stand in provider only, refunds included, so no money has moved either way. There is no automatic renewal by design: paying again extends from the end. The popup offers the monthly plan only and shows the newest payment only. The time of a refund is not stored, only confirmations for locally pending refunds are handled (not unsolicited reversals or chargebacks), and no receipt is mailed.
- Invites: one person with two email addresses can invite themselves, held back only by the 20 MB of use and the limit of 10 a month. There is no check on the network address at sign up. The share picture carries no city, since the extension does not know where the user is, and the invite page does not link to a store listing because there is none yet. Payments and outage credit do not write to `time_ledger` yet.
- User reports can be made up: a client can send any result. One a day per account and totals only limit the harm; nothing detects it. Reports carry no country, so the totals mix every location together, and they are never pruned.
- Ads run against a stand in only. Unknown until a real network is tried: whether it accepts this product, whether it gives the server a signed word that a view finished (without one the reward can be faked), and whether scam categories can be blocked. There is no "report this ad" link.
- Outage credit is one day per outage day whatever the number of services down, is judged only for the day before, and is not shown to the member in the popup. If the API is off for a whole day, that day is never judged.
- `API_BASE` in `extension/src/api.ts` points at the local API.

## Before this goes beyond a laptop

The four gate tests in the private notes: legal advice on licensing, whether the services accept cloud IPs, whether media can go direct, and payment provider approval.
