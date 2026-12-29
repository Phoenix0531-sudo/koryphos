# Run operations

## Profiles and permissions

Use `koryphos init` in a Git checkout to create `.koryphos.toml` without replacing a file. See [example.toml](../example.toml). Run `koryphos profiles list` for names. The user file is `$XDG_CONFIG_HOME/koryphos/config.toml`, normally `~/.config/koryphos/config.toml`. Settings merge by field. In descending priority the sources are worker flags such as `-worker-effort`, invocation flags such as `-effort`, project settings, user settings and defaults. Flags follow positional arguments. Use `-profile engineer` to select a profile. A profile overrides top-level placement and concurrency in the same file.

The default profile starts interactive Codex in a tab. Choose `-placement right` or `-placement down` for a split and `-pane pane_ID` for a specific local pane. Use the full ID returned by the Nightly CLI's `--json pane current show`. Do not assume the focused pane belongs to the manager. Use explicit panes outside cmux. No command requests focus. A run defaults to four slots. Use `run create NAME -limit N` to set the ceiling. A lower profile concurrency can further restrict admission.

In the user file only, map account aliases to absolute Codex home directories under `[accounts]`. Set `account` to the alias in a user profile, or pass `-account`. Shell aliases are unavailable to direct process launch. Use `native_profile` to select a Codex profile. Never enter credentials in profiles, command arguments, briefs or reports. Treat model IDs as public metadata. The preview excludes the account path and brief. Inspect the resolved model and effort before launch. The installed model catalog and subscription determine availability.

No project command strings or arbitrary environment assignments are supported. Review local files, harness settings, selected executable paths and requested skills before launching in unfamiliar repositories. A harness may load its own project settings. Koryphos is not a sandbox. Use `sandbox = "read-only"` for read-only Codex work. The default `workspace-write` uses `--approve-for-me`. Claude uses its own permission modes. Skill and workflow identifiers add instructions to the brief. For native skill syntax put the invocation directly at the start of the brief.

## Architecture and recovery

The Go CLI resolves TOML, builds argv and invokes the Nightly CLI directly. There is no daemon. The manager owns the queue, isolated branches, shared-resource leases, worktree setup and review decisions. Use [the runbook](../cmd/koryphos/skill/references/runbook.md) for a dependency example. Use a separate worktree for each concurrent writer. Koryphos checks Git identity and the reviewed parent SHA. The manager verifies the parent changes are present in the child base.

Worktree reservations cover all runs in the state directory. A writer needs the worktree to itself. Codex workers with sandbox `read-only` and Claude workers in `plan` mode can share a worktree with each other. Koryphos uses the configured sandbox to decide access. It cannot detect files written by worker tools outside Git's view.

Use `worker start -replaces TASK` to record a handoff from a task in the current run, or `-replaces RUN/TASK` to name another run in the same repository. The predecessor must have released its slot. The ledger records the predecessor worktree's HEAD and all changed and untracked paths, including both names of a rename.

Use `worker start -reviews TASK` to link a reviewer to a task in the same run. The review budget follows the objective across replacements and runs. It covers one full review and two targeted rounds. Each reviewer start and `worker send -next` uses a round. A reviewer that fails or retires without reporting frees its latest round. Further rounds require `-over-budget REASON`. The manager accepts a revision explicitly with `worker review`.

Each run lives in `$XDG_STATE_HOME/koryphos/ID` or `~/.local/state/koryphos/ID`. Keep this private local directory outside the checkout. The ledger stores the canonical common Git directory, task metadata, resolved settings, brief paths, terminal identity, report and reviewed commit. Writers take a per-run file lock, sync a temporary snapshot and replace `run.json` atomically. A crash can leave private orphan files. Keep them until reconciliation. Do not edit the ledger by hand. Keep the directory of an old run while its objective is open because the review round count reads the ledgers of all runs.

`status` loads a snapshot and shows each objective's current task, review rounds, override reasons and accepted revision. It checks Git and dependencies without updating the ledger. If Git cannot verify whether acceptance is current, the status includes the cause. `resume` checks Git and cmux and never launches or sends. A launch reservation precedes process creation. The terminal must be recorded before submission. A crash between an external operation and its receipt leaves uncertainty. Match workspace, pane, tab, terminal, name, harness and checkout before continuing. A missing terminal cannot prove the work stopped. Check for moved tabs, changed repository identity and socket access. If no identity was saved, locate the worker manually. Use a separate worktree for any replacement while the old reservation still holds its tree, even across runs.

| Exit code | Meaning | Safe next step |
| --- | --- | --- |
| 0 | Command completed. For `wait`, the turn is `finished`. | Inspect or verify the result before reporting. |
| 1 | Command error. | Check the diagnostic and correct the error. |
| 3 | Worker is `blocked`, `failed` or `uncertain`, or the turn is `error` or `ended`. | Resolve a named dialog manually. Otherwise inspect the worker and verify its work. |
| 124 | Deadline passed with a pending brief or a submitted turn still `not_started` or `running`. | Run `worker send` for a pending brief. If a submitted turn is `not_started`, check the input box with `worker inspect` and do not resend. Run `worker wait` to keep checking a running turn. |

Exit codes 3 and 124 print the task as JSON. The stderr diagnostic and the ledger blocker give the same reason and next action. Start and send check readiness for up to 60 seconds and return after delivery. Only the pre-typing refusal `agent.waiting_for_input` permits a retry. If cmux reports `send.not_submitted`, the brief may still be in the input box. Inspect the terminal and do not send the brief again. A live harness without a root record or dialog is `starting`. It is `idle` when its prompt accepts input, `working` while it processes, `blocked` at a dialog, and `exited` when its process has ended. `unknown` means the state could not be verified.

A turn is `not_started` at the send baseline or after a typing acknowledgement alone, `running` while it works or asks for input, and `finished` on a later `done` record or a completion receipt for the current attempt. `error` means the harness reported a failure. `ended` means it stopped without verified completion. Inspect before reporting or sending a follow-up. Keep the raw screen text from `worker inspect` private.

Run `worker review` with the full verified SHA. Validate uncommitted work separately. A moved reviewed branch invalidates dependent evidence. Preserve the affected run and re-plan on verified revisions.

If the socket is denied, use an authorized local terminal with automation access. If an account reaches its limit, retain the worktree and brief, capture outstanding work and wait for quota or obtain explicit permission to switch accounts. Koryphos never rotates accounts or dismisses dialogs.

## Compatibility

| Environment | Evidence | Limits |
| --- | --- | --- |
| macOS arm64, cmux Nightly 2.0.0, app build 5207851683901 | Local interactive Codex, process waits, splits, tabs, no-focus launch, JSON inspection | No cloud or ordinary socket fallback |
| Codex CLI 0.180.0 | Live profile with model, medium effort, fast tier and account alias | No provider-side tier guarantee or automatic session restart |
| Claude Code 2.1.358 | Local help and mock argv for model, effort and permission mode | No live inference, hooks or account switching verified |
| OpenCode 2.6.4 | Local help and mock directory launch | No live inference or hook verification. Interactive model flag unavailable |

Secondary harness control depends on Nightly recognizing the selected harness and reporting an exact identity. Unsupported settings fail. Never infer successful delivery from launch alone.

## Confirming interrupted work

Run `worker wait RUN TASK` before reporting a long job. After a verified exit or a closed tab, a plain report requires a finished turn. After a verified exit, verify the work manually and use `worker report RUN TASK -file FILE -confirm-stopped` to report any turn. Use `worker retire RUN TASK -reason TEXT` to release the worker without a report.

After an interrupted submission, never replay the brief. If the worker is still alive, close its tab and wait for the process to end before retiring it. Retirement frees the slot and worktree after a verified exit or when the recorded process is gone. At a verified prompt or startup dialog, retirement is also allowed with a pending brief or a submitted turn that is over. If the terminal is missing and there is no recorded process identity, or no terminal was recorded, verify the worker stopped and pass `-confirm-stopped` to `worker retire` to record your confirmation. A worker process may stay alive after its tab closes. Koryphos leaves terminals and processes running and tracks only the recorded process.

`worker result RUN TASK [-attempt N]` reads the stored final response, including after the terminal closes. `worker report RUN TASK` uses the current attempt's response when no `-file` is given. Response files are private and live in the run directory.

The launch replaces the user's Codex `notify` for that worker. A response near 1 MiB cannot pass through Codex's argument list. Claude's Stop receiver runs alongside the user's hooks. OpenCode only exposes the screen through `worker inspect`, and the screen may be cut.

Use Git with `git show-ref --exists` support to distinguish deleted branch refs from inconclusive Git failures. On an inconclusive probe, restore Git and repository access and repeat resume.
