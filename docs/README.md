# Guitu component map

Start with the [agent workflow](../AGENTS.md) for a task or the [quick start](../README.md#run-it-locally) to run the prototype. Use [review items](review.md) for proposed work and [milestones](build-log.md) for decisions already made. Neither is proof of current runtime state.

## Follow the change

| User outcome | Trace these boundaries | First check |
|---|---|---|
| Only selected sites use the node | [Rules](../rules/rules.json) → [PAC](../extension/src/pac.ts) and [Go rules](../proxy/rules.go) → [handler](../proxy/handler.go) | `pac.test.ts` and `rules_test.go`; include an unrelated site |
| On/off, failover and self-test agree | [Background](../extension/src/background.ts) → [controller](../extension/src/controller.ts) → [popup](../extension/src/popup.ts) | [Controller tests](../extension/test/controller.test.ts), then [browser failover](../extension/e2e/failover.e2e.ts) |
| Usage and daily allowance agree | [Counters](../proxy/usage.go) → [reporter](../proxy/reporter.go) → [API](../proxy/api/server.go) → [SQLite](../proxy/api/store.go) | [Store failures](../proxy/api/store_failure_test.go) and [restart cases](../proxy/reporter_keep_test.go) |
| Refunds and receipts agree | [Refund handler](../proxy/api/refunds.go) → [payment store](../proxy/api/store_payments.go) → [receipt view](../extension/src/receipts.ts) | [Refund tests](../proxy/api/refunds_test.go) plus `receipts.test.ts` |
| Nodes stop without losing work | [Entry](../proxy/cmd/guitu-proxy/main.go) → [drain](../proxy/drain.go) and [exit](../proxy/cmd/guitu-exit/main.go) | [Entry stop](../proxy/cmd/guitu-proxy/stop_test.go) and [exit stop](../proxy/exit_stop_test.go) |

## Read only what the task needs

- [Design history](design.md): evolving diagrams by slice. Later sections supersede earlier ones. [Operations](deploy.md): runbook, not permission to deploy.
- [Slice 1](as-built-design.md) and [initial specification](technical-spec.md): historical baseline and original proposal, not current contracts.
- [UX proposal](prototype-design.md) and [mockup](prototype-mockup.html): compare with the actual extension before promising a behavior.
- [Background](how-accelerators-are-built.md): category research. Numbered references to a private README and research notes are not repo files or required inputs.
