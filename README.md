# Koryphos

Koryphos lets a coding agent supervise local workers in visible cmux terminals on macOS. A replacement manager can recover the run, check the worktrees and continue without launching duplicate workers.

## Install without cloning

Use Go 1.24 or newer, Git with `git show-ref --exists`, a running cmux Nightly with local automation access and a signed-in Codex CLI on PATH. The ordinary cmux 0.65 CLI uses a different protocol. Set `CMUX_TUI_CLI` to the absolute Nightly CLI path if it differs from the bundled location.

Once [PR #1](https://github.com/curedbylethe/koryphos/pull/1) merges into `main`, install the latest version from any directory.

```sh
go install github.com/curedbylethe/koryphos/cmd/koryphos@latest
```

While the PR is open, install the tested preview instead.

```sh
go install github.com/curedbylethe/koryphos/cmd/koryphos@5a422d4b115c
```

To build from a local checkout, run `go install ./cmd/koryphos` at the repository root.

Add Go's binary directory to your shell path, then check the installation and install the companion skill.

```sh
gobin=$(go env GOBIN)
export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
koryphos version
koryphos doctor
koryphos skill install "$HOME/.agents/skills/koryphos"
```

The skill destination must be new. Use another skill root if your manager requires it. This candidate has no verified public version tag.

## Start a worker

In a trusted Git checkout with a commit, run these commands from a local cmux terminal. Check the target pane before launch. The default profile uses Codex with workspace writes and automatic approval review. Read [profiles and permissions](docs/operations.md) before using a project's configuration.

```sh
brief=$(mktemp)
printf '%s\n' 'Read README.md and summarize the first setup step. Do not edit files.' > "$brief"
koryphos run create demo -limit 1
koryphos worker start demo reader -brief "$brief" -dry-run
koryphos worker start demo reader -brief "$brief"
koryphos worker inspect demo reader
koryphos resume demo
```

Use a new run ID for a separate run. A timeout means work may still be pending. Inspect before sending anything. See the [runbook](cmd/koryphos/skill/references/runbook.md), [architecture and compatibility](docs/operations.md) and [verification](docs/verification.md).

## License

Koryphos uses the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) and [dependency notices](docs/LICENSES-AND-ATTRIBUTION.md).
