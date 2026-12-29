---
name: koryphos
description: Supervise local coding workers in cmux. Use to start workers, verify work, manage reviews or recover a Koryphos run.
---

# Manage a run

1. Confirm the outcome, evidence, budget and permissions. Run `koryphos doctor`, check the profile and inspect a dry run before launch.
2. Give each task a stable ID and each writer a separate worktree. Record dependencies, base commits and who holds each shared resource.
3. Start ready tasks within capacity. Wait and inspect state changes. A person answers trust and permission dialogs in the terminal.
4. Verify the artifact, full diff, Git revision and checks. Read the stored response and record a report. Review the exact commit before accepting it.
5. Give each objective one full review and up to two targeted reviews. Decide findings before remediation. Change the rule when a second finding has the same root cause. A used budget never approves work.
6. Report the evidence, remaining blockers, run ID and worktrees. Leave publishing and merging to explicit authorization.

Exit 0 means the command completed. Exit 1 means a command failed. Exit 3 means the worker needs attention. Exit 124 means the deadline passed. With exit 3 or 124, read the saved task and diagnostic. Retry the original brief only when delivery is verified as pending. Never send a brief again if it was submitted or submission remains uncertain. Parallel commands never make a second send safe. Keep briefs, responses and terminal text private.

Use the [runbook](references/runbook.md), [implementation brief](references/implementation-brief.md), [review brief](references/review-brief.md) and [handoff](references/handoff.md). For Engentic, see the [workflow reference](references/engentic.md).
