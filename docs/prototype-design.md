# Guitu (归途) prototype design

Working name only. This describes the prototype for wedge A ("proof it works") with audio and Bilibili as the starting services. If another wedge is chosen, the popup and data model stay; the plans and landing copy change. Visual version: `prototype-mockup.html`.

## Design principles

1. **Show proof before asking for anything.** The self test runs without an account.
2. **Never say "Connected" unless a service really unlocked.** Status words describe the result, not the tunnel.
3. **Paid means no ads, ever.** The free tier has no ads either; it has limits.
4. **Leaving is as easy as joining.** Cancel and refund sit in the popup.
5. **Chinese first, English second.** Simplified and Traditional Chinese plus English.

## Surfaces

| Surface | Purpose |
|---|---|
| Extension popup (360 px wide) | Toggle, self test, plan, cancel |
| Status page (public web) | Live unlock and speed per service and node |
| Checker page (public web) | "Which Chinese apps work from where I am?" with waitlist capture |
| Landing page | Explain, show status, install button |

## Popup states

```
A. First open, not signed in            B. Self test running
+----------------------------------+    +----------------------------------+
| 归途 Guitu                    EN |    | 归途 Guitu                    EN |
|                                  |    |                                  |
|   先测一下，能用再说              |    |  正在检测…                        |
|   Test first. No account needed. |    |  B站          ✓ 可播放  6.2 Mbps  |
|                                  |    |  网易云音乐    ✓ 可播放            |
|   [   一键检测 Run test   ]      |    |  QQ音乐       … 检测中            |
|                                  |    |  爱奇艺       · 等待               |
|   已有账号？登录                  |    |  腾讯视频     · 等待               |
+----------------------------------+    +----------------------------------+

C. On, working                          D. Honest failure
+----------------------------------+    +----------------------------------+
| 归途 Guitu          [ ●━━ 开 ]   |    | 归途 Guitu          [ ●━━ 开 ]   |
|                                  |    |                                  |
|  5 / 6 个服务可用                 |    |  ⚠ 爱奇艺今天不可用               |
|  B站 ✓  网易云 ✓  QQ音乐 ✓       |    |  我们的节点被限制，正在修复。      |
|  腾讯视频 ✓  优酷 ✓  爱奇艺 ✗    |    |  预计恢复：今晚                   |
|                                  |    |                                  |
|  上海节点 · 延迟 182 ms           |    |  会员今天自动延长 1 天            |
|  今日视频 0:42 / 2:00 (免费)     |    |  [ 查看状态页 ]  [ 申请退款 ]     |
|  [ 重新检测 ]   [ 升级会员 ]      |    +----------------------------------+
+----------------------------------+

E. Account
+----------------------------------+
| 账号 you@example.com             |
| 方案：会员 · 2027-03-01 到期      |
| 设备 2 / 3                       |
|                                  |
| [ 取消订阅 ]   [ 申请退款 ]       |
| 取消后可用到到期日，不再扣费。     |
+----------------------------------+
```

State D is the differentiator in practice: when something is broken the product says so, extends the membership by a day, and offers the refund.

## Key flows

1. **Install to first play (target under 3 minutes).** Install, open popup, run test, see results, enter email, click the magic link, toggle on, open Bilibili, play. This flow is the activation metric.
2. **Free to paid.** Daily video limit reached, popup shows time used and the price, checkout opens in a tab, popup updates within 10 seconds of payment.
3. **Cancel or refund.** Account screen, one confirmation, done. Refund is automatic within 7 days of purchase, prorated after.
4. **Outage.** Probe marks a service red, status page and popup update, affected paid members get a day added automatically.

## Plans (prototype)

| Plan | Price | Includes |
|---|---|---|
| Free | $0, no ads | Audio services without limit, video 2 hours a day at 720p |
| Member | $3.99 a month or $34.99 a year | All services, 1080p, priority nodes, 3 devices |
| Event pass | $1.99 for 72 hours | Member access with reserved capacity, sold in capped numbers |

Prices are a starting guess set just under the $4.50 to $6 market band. Unit cost must be confirmed by gate test 2 in `README.md`.

## Landing page outline (draft copy, to be finalized after the wedge decision)

- **Hero:** 能用再付钱。Test it before you pay. Sub line: 海外看B站、听网易云，一键检测，零广告。Buttons: 添加到 Chrome, 先检测一下.
- **Live proof strip:** the six services with today's status and measured speed, pulled from the status table.
- **Three promises:** 先检测再付费 / 会员零广告 / 两步取消与退款.
- **How it works:** three steps with popup screenshots.
- **Plain comparison:** a table of what we do and do not support, including what we do not do (no mobile app yet, no games).
- **Pricing**, then **FAQ** (is it legal where I live, what data is kept, why no iPhone app yet).
- **Footer:** status page, terms, privacy, contact email that a person answers.

## Data model (D1, SQLite)

| Table | Columns |
|---|---|
| `users` | id, email, created_at, plan, plan_expires_at |
| `devices` | id, user_id, label, last_seen_at |
| `nodes` | id, provider, region, host, capacity_mbps, enabled |
| `credentials` | user_id, node_id, username, secret_hash, expires_at |
| `usage_daily` | user_id, day, video_seconds, bytes |
| `services` | id, name, rule_domains (json), kind (audio or video) |
| `probes` | id, service_id, node_id, checked_at, unlocked, mbps, latency_ms |
| `events` | id, user_id, name, at, properties (json) |

`events` carries the activation metric: `installed`, `test_run`, `signed_in`, `toggled_on`, `play_10min`.

## Privacy stance (also a selling point)

- No browsing history stored. Usage is kept as daily totals only.
- No phone number, no real name. Email only.
- The rule list is public, so users can see exactly which domains are routed.

## What the mockup does not cover

Checkout pages, email templates, the admin view for nodes, and Traditional Chinese copy.
