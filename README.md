# Koryphos

Koryphos lets a coding agent supervise local workers in visible cmux terminals on macOS. It saves briefs, delivery state, reports and review decisions so another manager can take over a run.

## Install from source

Use Go 1.24 or newer, Git with `git show-ref --exists`, and cmux Nightly running with local automation access. The ordinary cmux 0.65 CLI uses a different protocol. Set `CMUX_TUI_CLI` to the absolute Nightly CLI path if it differs from the bundled path. Install and sign in to your worker harness. The default profile uses Codex.

Set `revision` to a commit SHA or branch that contains the version you want, then install from that revision.

```sh
go install "github.com/curedbylethe/koryphos/cmd/koryphos@$revision"
gobin=$(go env GOBIN)
export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
koryphos version
koryphos doctor
```

From a local checkout, you can also run `go install ./cmd/koryphos` at the repository root.

## Install the manager skill

Run the line for your manager's harness. The destination directory must be new.

**Codex**

```sh
koryphos skill install "$HOME/.agents/skills/koryphos"
```

**Claude Code**

```sh
koryphos skill install "$HOME/.claude/skills/koryphos"
```

**OpenCode** ([skill discovery](https://opencode.ai/docs/skills/#discovery))

```sh
koryphos skill install "$HOME/.agents/skills/koryphos"
```

Codex and OpenCode share this skill directory. A running manager session finds the new skill only after you restart it.

## Start a worker

In a trusted Git checkout with a commit, run these commands from a local cmux terminal. The default profile gives Codex workspace write access.

```sh
brief=$(mktemp)
printf '%s\n' 'Read README.md and summarize the setup. Leave all files unchanged.' > "$brief"
koryphos run create demo -limit 1
koryphos worker start demo reader -brief "$brief"
koryphos worker wait demo reader
koryphos worker result demo reader
```

Use a new run ID for a separate run. If a command needs attention or times out, check the [state guide](docs/operations.md#read-the-state) before sending anything. Run `koryphos --help` for the command list or `koryphos worker start --help` for launch flags.

See the [operations guide](docs/operations.md) for profiles and recovery, the [skill runbook](cmd/koryphos/skill/references/runbook.md) for a supervision example, and the [verification guide](docs/verification.md) for checks before release.

## License

Koryphos uses the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) and [dependency notices](docs/LICENSES-AND-ATTRIBUTION.md).
