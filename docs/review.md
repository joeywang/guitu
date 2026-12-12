# System review and proposed work

Keep the Go API, SQLite and two node roles. These findings concern the local prototype, not production readiness.

## G0 — Two-hop baseline · fixed locally

Go 1.27.1 exposed no request TLS state for a local HTTP/2 CONNECT even with the correct destination. The same `TestManyTunnelsShareOneConnectionToTheExit` passed with Go 1.27.5, as did certificate and destination refusal tests. The module minimum and mise pin reflect the tested version. No exit guard changed.

## G1 — Delayed usage · fixed locally

The 24-hour deduplication policy conflicted with uncapped offline duration. The permanent [API regressions](../proxy/api/api_test.go) exercise distinct and repeated batches, restart, database reopen, delayed first delivery and the allowance visible in `/v1/me`. The [node regressions](../proxy/reporter_keep_test.go) cover midnight, retry identity, old checkpoints and a second restart before acknowledgment.

See [compatibility and limits](../README.md#usage-reporting). Revisit storage growth before scaling. Do not prune IDs unless a bounded acceptance window is enforced across all clients and saved reports. Require independent review before release.

## G2 — Ignore stale self-tests

The [controller](../extension/src/controller.ts) records a route revision before asynchronous work and verifies it inside the serialized state update. The off switch does not wait for the probe. [Tests](../extension/test/controller.test.ts) cover enable, disable and re-enable, sign-out, contribution and late errors.

## G3 — Reconcile pending refunds

[Refund handling](../proxy/api/refunds.go) distinguishes a confirmed refusal from a lost reply. A pending payment blocks another payout. A signed confirmation for the same reference finishes it transactionally. [Regression tests](../proxy/api/refunds_test.go) simulate a lost response, failed database write, restart and repeated confirmation, including preserved earned time. The fake provider is not proof of real settlement. Confirm the live provider’s reconciliation and retry contract before enabling payments.

## Verification boundary

Neither an isolated test nor a design review verifies real traffic, live providers, browser behavior or deployment. Use the [handoff record](../AGENTS.md#hermes-handoff) for evidence on each new candidate.
