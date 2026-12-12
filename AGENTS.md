# Guitu agent guide

Start with the user outcome, not a full read of the design history. This is a local prototype. A working demo is not evidence of live service access, real payments or deployment.

## Pick the smallest safe job

1. **Intake.** Classify the request: investigate, plan, implement, verify or review. Only implementation permits product edits. From the repo root run `git status --short --branch`, `git rev-parse HEAD` and `git worktree list`. Preserve unrelated edits. Record the base and the requested outcome in the task, not in a new session diary.
2. **Trace.** Use the [component map](docs/README.md). Follow one input to the user-visible result, including persistence and retries. Distinguish intended behavior from what this checkout does. If a business rule is missing, identify who decides it before changing behavior.
3. **Specify.** Pick one [work item](docs/review.md) or the explicit request. Name the files in scope, a failure case, a neighboring behavior to preserve, and a rollback. For wire or schema changes include old clients, mixed versions and restart behavior.
4. **Implement.** One writer per slice. Reproduce the failure with synthetic data first. Make the smallest coherent change and rerun the same check. Keep unrelated cleanup separate. For docs, check paths, links and commands instead of inventing a runtime test.
5. **Verify and review.** Run the focused check and relevant suite below. Read the actual assertions and result counts. A skipped check stays open. Recheck after edits. For accounting, shared contracts and release changes require independent review of the same candidate; label self-review honestly.
6. **Hand off.** Use the record below. If a check fails, return it to the owner with the smallest reproducer. Stop repeated attempts without new evidence. Update the [build log](docs/build-log.md) only for durable decisions or delivered milestones.

## Local checks from the repository root

- Review [mise.toml](mise.toml) before `mise trust mise.toml`. Run `mise install`, `mise run doctor`, then `mise run setup`. Do not reuse native dependencies or binaries across architectures.
- Accounting: `mise exec -- go -C proxy test -race -count=1 . ./api -run 'Usage|Reporter'`. Controller: `mise exec -- pnpm -C extension exec vitest run test/controller.test.ts`.
- Full gate: `mise run test` then `mise run build`. `git diff --check` and `git diff --cached --check` cover tracked whitespace; inspect new files too.
- Browser and network checks are separate. See [local setup](README.md#run-it-locally). Use an isolated browser profile and approved test endpoints only. Do not infer browser behavior from unit tests.

## Hermes handoff

When using Hermes, the coordinator owns one task record. The engineer writes; QA checks the observable result; the reviewer challenges assumptions. These are responsibilities, not permission to launch workers. Keep a small task in one session. For approved delegation, pass this same record between roles, with one writer and read-only verification. Do not copy private conversations into the repo.

```text
Mode / owner / outcome / exclusions:
Base SHA / candidate SHA (or base + named local diff):
Assumption → source → confidence / unresolved decision:
Criterion → input → expected → observed → command / evidence:
Regression control / skipped checks / blocker:
Review type and verdict / rollback / next action and owner:
```

Use synthetic accounts and local stand-ins. Keep credentials, traffic, personal data and raw operational logs out of handoffs. No live provider actions, deployments, remote writes, merges, history rewrites or destructive cleanup without explicit scoped approval. A green test is not release authorization.
