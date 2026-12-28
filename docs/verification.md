# Verify a candidate

From a clean checkout with Git and Go on macOS, run the following checks.

```sh
test -z "$(gofmt -l .)"
go mod verify
go vet ./...
go test ./...
go test -race ./...
go build ./...
dest=$(mktemp -d)
GOBIN="$dest" go install ./cmd/koryphos
"$dest/koryphos" version
"$dest/koryphos" skill install "$dest/koryphos-skill"
```

Unit tests use fake cmux and harness executables. Temporary Git repositories exercise concurrent reservations, interrupted writes, stale checkouts and reviewed dependencies. No test needs an inference subscription. Run the live procedure only with authorized local sessions.

## Maintainer release checklist

1. Confirm repository ownership, public license, default branch and review status. Recheck the integrated commit after any change. Verify the release version in VERSION, CLI output and the changelog.
2. Review and merge the candidate only with maintainer authorization. Confirm the [macOS gate](../.github/workflows/check.yml) on the exact release commit.
3. With separate approval, tag that commit with the v-prefixed version and push the tag. A public Go module tag makes source available for installation. The [tag workflow](../.github/workflows/release.yml) checks metadata, tests, cross-builds, hashes and local installation. It does not publish binaries.
4. Verify `go install github.com/curedbylethe/koryphos/cmd/koryphos@v0.1.0` from outside the checkout with a clean module cache and GOBIN. Confirm version, skill extraction and the live run before announcing availability.
5. For a bad release, retain all tags, advise users to reinstall a known good revision and prepare a reviewed patch. Preserve old run directories and use their matching CLI for recovery.

## Local evidence

On macOS arm64 with Go 1.27.5, the integrated preview ran a live trial through cmux Nightly. The fixture used a disposable Git repository with an initial commit, a private user profile, two slots and three interactive Codex 0.180.0 sessions. The manager installed the CLI and extracted the skill into new temporary paths. A first worker also reviewed the runbook and identified a missing handoff check.

Two concurrent starts wrote separate files in the same disposable checkout. A third start at capacity failed. A fresh CLI invocation ran `resume trial`, recovered the same two terminal IDs and issued no new prompts. The manager compared each file to the expected line using `cmp`, recorded a report and reviewed the starting SHA. The third task started with `-after alpha,beta`. Its concatenated file matched exactly `alpha\nbeta\n`. The final ledger contained three reviewed tasks at attempt one. This tested replacement between CLI calls. The subprocess interruption and stale identity cases run separately in fixtures.

A separate live one-second send returned a matching terminal, `sent=true`, `status=working` and `timed_out=true`. The integrated adapter distinguishes this receipt from a timeout with no evidence of submission. The latter remains uncertain. No secondary harness used live inference.
