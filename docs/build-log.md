# Engineering milestones

This is a record of shipped code in the local prototype, not a deployment log. For current behavior start with the [component map](README.md); for open work see the [review](review.md). Historical test runs are not current verification.

## Prototype

| Date | Slices | Outcome | Where to check |
|---|---|---|---|
| 2026-12-01 | 1 | One laptop, one node, selective browser routing and a stand-in API. | [Original design](as-built-design.md) |
| 2026-12-03 | 2–4 | Accounts, daily usage, service probes, self-test, status history and mail adapter. | [API](../proxy/api/server.go), [self-test](../extension/src/selftest.ts) |
| 2026-12-04 | 5–8 | Multiple nodes, health filtering and browser failover. A refused tunnel can still cost the first page load. | [Browser cases](../extension/e2e/failover.e2e.ts) |
| 2026-12-04 | 9–14 | Membership, outage credit, referrals, ad rewards, sharing and contributed results. Payment and ad flows use stand-ins. | [Payments](../proxy/api/payments.go), [credits](../proxy/api/credits.go), [reports](../proxy/api/reports.go) |
| 2026-12-04 | 15–18 | Popup changes, earned-time history, receipts and refunds. | [Popup](../extension/src/popup.ts), [refunds](../proxy/api/refunds.go) |

The domain observations covered page requests, not successful media playback. Do not treat the media list as validated. See [known gaps](../README.md#known-gaps).

## Reliability decisions

- Serialize extension state changes and check ownership of the browser setting. Discard measurements that outlive the observed route.
- Record usage batch identifiers in SQLite in the same transaction as the counts. Retain IDs across outages and split reports by UTC observation day. See [usage reporting](../README.md#usage-reporting).
- Separate provider refunds from local membership changes. An unknown provider outcome needs reconciliation before real payments.

## Two hops

The optional entry/exit path is included. The original single-node path remains available. Exit selection, health reporting and probe behavior are described in [design section 25](design.md#25-two-hops-an-entry-node-and-exit-nodes).

## Shutdown and recovery

The node supports graceful shutdown. Subsequent work added follow-up fixes for drain deadlines, deployment rollback and saving unsent usage at shutdown. A graceful stop is not a crash guarantee. See the [runbook](deploy.md) and [report persistence tests](../proxy/reporter_keep_test.go).

## Native toolchain

Use the [mise tasks](../mise.toml) to rebuild from lockfiles. Go 1.27.5 fixed the HTTP/2 CONNECT test failures seen on 1.27.1 without modifying the exit checks.

## Maintaining this log

Add one entry per meaningful change: date or revision, outcome, decision, verification link and remaining limitation. Keep investigation notes in the work item.
