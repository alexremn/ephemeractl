# Changelog

All notable changes to this project are documented in this file. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Released versions are also available as auto-generated notes on the
[GitHub Releases](https://github.com/alexremn/ephemeractl/releases) page.

## [Unreleased]

### Changed
- The image's base images are pinned by digest, so a release is built only from
  bases reviewed in a pull request. Dependabot keeps them current.

## [1.0.4] - 2026-12-22

### Security
- ephemeractl now edits only a comment written by its own token's account. Before,
  anyone who could comment on the PR could post one starting with the hidden
  marker, have the cost written into it, and then change the figure.

### Changed
- If you change `github-token` to a different account, the next run posts a new
  comment instead of trying to edit the old account's one.

## [1.0.3] - 2026-12-22

### Fixed
- **The comment reported the cost of the whole cluster instead of the PR's.** The
  Action selected the PR with `filterLabels` / `filterNamespaces`, which OpenCost
  has never supported and silently ignores. It now aggregates by the selector and
  counts only the PR's own group. **Disregard figures posted by v1.0.0 to v1.0.2.**
- `idle-mode: include-idle` now adds the PR's share of idle capacity (needs
  OpenCost v1.112 or newer).
- An unknown `idle-mode` value is an error instead of silently meaning `used-only`.
- A comment that only quotes the report is no longer overwritten; ephemeractl
  edits only a comment that begins with its marker.
- Errors from OpenCost include its own message, and slow queries get up to 5
  minutes instead of 30 seconds.

### Changed
- Each release's `action.yml` runs its own image tag instead of the moving `:v1`,
  so pinning the action pins the image.
- Releasing an older version no longer moves `v1` and `latest` backwards.
- The comment no longer calls the figure a "lower bound": OpenCost's list rates
  ignore commitment discounts, so it can also read high.
- The "no cost data" comment links to the troubleshooting guide and covers
  `namespace-pattern`.
- Docs: supported OpenCost versions, a fork PR setup that works
  (`pull_request_target`), several repositories sharing a cluster, and the risk of
  self-hosted runners on public repositories.

## [1.0.2] - 2026-12-16

### Security
- The action image is rebuilt with Go 1.27.5, which fixes denial-of-service
  advisories in the Go standard library's `net/http` and `encoding/json`
  (GO-2026-6859, GO-2026-7038, GO-2026-7049, GO-2026-7051, GO-2026-7052).

## [1.0.1] - 2026-10-26

### Fixed
- The action image now runs as root, as GitHub requires for Docker actions.
  Under the previous distroless `nonroot` user the step could not write the
  runner-owned `$GITHUB_OUTPUT` file and failed with `permission denied` right
  after posting the comment.
- Pre-release tags (e.g. `v1.2.0-rc1`) no longer move the `:v1` image tag that
  `@v1` users run, and their GitHub release is marked as a pre-release.

### Security
- Runtime image moved to `gcr.io/distroless/static-debian13`; distroless no
  longer updates the `debian12` images (CA certificates, tzdata).
- `go.mod` now targets Go 1.27, so the binary uses current runtime/TLS defaults
  (SHA-1 TLS signatures and sub-1024-bit RSA keys rejected, post-quantum key
  exchange enabled) instead of Go 1.22 compatibility settings.

### Changed
- Build the action image on `golang:1.27-alpine`.
- Bump pinned CI/release actions to their latest majors (Node 24 runtimes):
  checkout v7, setup-go v7, upload-artifact v7, golangci-lint-action v9,
  docker login v4, buildx v4, build-push v7, action-gh-release v3.
- CI tests with the Go version from the `Dockerfile`, uses golangci-lint
  v2.15.0 (Go 1.27 support), and builds the image and checks it runs as root.
- Release notes are now sourced from the matching `CHANGELOG.md` section, with
  the auto-generated commit list appended below.

## [1.0.0] - 2026-06-18

### Added
- Initial release: the ephemeractl GitHub Action. On a pull request it
  queries OpenCost for the actual running cost so far of that PR's Kubernetes
  preview environment and upserts a sticky cost comment, with an optional
  per-team breakdown.
- Label or namespace selector for mapping a PR to its workloads.
- GitHub Enterprise Server support via `GITHUB_API_URL`.
- Distroless Docker action image published to `ghcr.io/alexremn/ephemeractl`.

### Security
- All CI/release GitHub Actions pinned to full commit SHAs; Dependabot enabled
  to keep them current.
- Distroless nonroot runtime image; multi-arch (amd64/arm64) with SLSA build
  provenance and SBOM attestations published on each release.

[Unreleased]: https://github.com/alexremn/ephemeractl/compare/v1.0.4...HEAD
[1.0.4]: https://github.com/alexremn/ephemeractl/compare/v1.0.3...v1.0.4
[1.0.3]: https://github.com/alexremn/ephemeractl/compare/v1.0.2...v1.0.3
[1.0.2]: https://github.com/alexremn/ephemeractl/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/alexremn/ephemeractl/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/alexremn/ephemeractl/releases/tag/v1.0.0
