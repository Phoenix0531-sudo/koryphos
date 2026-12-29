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
