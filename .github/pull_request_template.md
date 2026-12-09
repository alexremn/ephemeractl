## What and why

<!-- One paragraph: what this changes and why. Link the issue. -->

## How it was tested

<!-- The test that fails without this change, and anything run by hand. -->

## Checklist

- [ ] `go test -race -cover ./...` and `golangci-lint run` pass, with coverage on `internal/*` at 80% or more
- [ ] Golden files under `internal/render/testdata/` updated, if the PR comment changed
- [ ] README, docs and the `Unreleased` section of CHANGELOG.md updated, if behaviour a user sees changed
