# Operate a local run

Use an absolute path for each brief and worktree. Keep briefs private. Include objective, exact output, allowed files, prohibited actions, relevant dependencies, base, test command, live approval scope and escalation path. Ask for a final status of DONE, BLOCKED, NEEDS-DECISION, NEEDS-LIVE-SLOT, HANDOFF or FAILED with evidence. A status message starts verification.

## Dispatch

From a repository with a commit, check out an isolated writer and create the run once.

```sh
git worktree add -b feat/parser ../parser HEAD
koryphos run create parser-run -limit 2
koryphos worker start parser-run parser -brief "$HOME/briefs/parser.md" -tree ../parser -dry-run
koryphos worker start parser-run parser -brief "$HOME/briefs/parser.md" -tree ../parser
```

Choose a named profile with `-profile`. Set an explicit pane when the manager has no caller context. Run independent starts as separate processes. Inspect a launch failure before taking further action. Never start the same work under a new ID to resolve a timeout.

## Supervise

```sh
koryphos worker wait parser-run parser -timeout 60s
koryphos worker inspect parser-run parser
koryphos status parser-run
```

A worker may be idle without delivering anything. Check the terminal, Git diff and tests. When blocked, inspect the prompt. After human approval check whether the original brief was submitted. For a pending dispatch, use the original file with no attempt flag. For a new instruction after confirmed submission, wait for idle and pass the next attempt number.

```sh
koryphos worker send parser-run parser -next 2 -brief "$HOME/briefs/fix.md"
```

Record what changed and which checks passed in a private report. Bind approval to the exact SHA you inspected. Verify it has not moved.

```sh
koryphos worker report parser-run parser -file "$HOME/briefs/result.md"
koryphos worker review parser-run parser -revision "$reviewed_sha"
koryphos worker start parser-run audit -after parser -tree ../parser -brief "$HOME/briefs/audit.md"
```

Keep audit read-only. Recheck the base before assigning another writer.

## Replace the manager

Run `koryphos resume parser-run` with the original state home and cmux instance. Compare saved worktrees, task IDs and terminal IDs. Locate unresolved launches by name and cwd, then verify the exact terminal, worker and Git state manually. Never assume a lost response means a lost worker. Preserve unresolved records and the last report. Before replacing a stopped worker, save its revision, uncommitted changes, last instruction, remaining tests and review status. Release exclusive resources only after verifying the previous owner stopped using them.

Prefer keeping the stopped worker's original worktree. If replacement requires a new checkout, save `git diff --binary HEAD` outside the tree, inventory untracked files with `git ls-files --others --exclude-standard`, and record the index separately when staging matters. Start from the identical commit. Run `git apply --check` before applying the patch. Copy only verified untracked deliverables. Compare the resulting diff and file contents to the original. Keep both trees until review passes.
