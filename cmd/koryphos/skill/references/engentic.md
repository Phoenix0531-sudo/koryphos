# Optional Engentic workflow

Check that the worker has the named skills. Use the harness's invocation syntax. For a Codex engineering task put this first in the brief, without a second automatic prefix.

```text
$engentic-engineer Engineer the local parser task.
Work only on feat/parser in your assigned worktree. Start at the recorded base.
Reject malformed input. Include a regression test. Run go test ./...
No live systems. Do not merge. Return revision, PR, verification and review limits.
```

Record plan identity and review scope outside the worktree. Use a fresh authorized reviewer with `$engentic-review` on the exact commit. Send confirmed blockers to the writer with `$engentic-remediate`, finding numbers and reproductions. Recheck the new commit. Stop after two unsuccessful rounds or repeated failures. Use `$engentic-release` for read-only assessment.

For research, ask for sources, evidence status and a saved report. For review, request reproducible findings against a fixed SHA. For custom work, define the output path and an independent acceptance command. Do not grant a broader permission set to satisfy a workflow.
