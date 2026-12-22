# Security Policy

ephemeractl is a self-hostable GitHub Action: it reads PR context, queries an
in-cluster OpenCost API, and posts a sticky cost comment on the PR. This document
covers supported versions, how to report a vulnerability privately, and the
project's security posture.

## Supported versions

ephemeractl is distributed as a versioned Docker action (`alexremn/ephemeractl@v1`,
image `ghcr.io/alexremn/ephemeractl`). Security fixes land on the latest minor of
the current major and are published as a new patch tag; the `v1` moving tag is
advanced to point at it.

| Version | Supported |
|---------|-----------|
| `v1.x` (latest minor) | Yes |
| Older `v1` minors | Upgrade to the latest `v1.x` |
| Pre-release / `main` | No |

Pin to a published tag (`@v1` or an immutable `@v1.2.3`) rather than `@main`.

## Reporting a vulnerability

**Report privately. Do not open a public issue, discussion, or PR for a suspected
vulnerability** — that discloses it before a fix is available.

Use either channel:

- **GitHub Security Advisories** (preferred) — open a private report via the
  repository's **Security → Report a vulnerability** tab. This keeps the discussion
  private and lets us coordinate a fix and advisory in one place.
- **Email** — `security@doneright.dev`. If you want to encrypt, say so in a
  first plaintext message and we will exchange keys.

Helpful details to include: affected version/tag, a description of the issue and its
impact, reproduction steps or a proof of concept, and any suggested remediation.
Please do not include live secrets (tokens, kubeconfigs) in the report.

### Disclosure timeline

- **Acknowledgement and initial assessment:** as early as possible, **within a week**
  of your report at the latest.
- **Fix target:** for confirmed issues, a patched release within **90 days** of
  acknowledgement; sooner for high-severity issues, and as fast as practical for any
  actively exploited vulnerability.
- **Disclosure:** coordinated. We publish a GitHub Security Advisory (and credit you,
  if you wish) once a fix is available. Please give us a reasonable window to ship
  before any public disclosure.

This is a small open-source project maintained on a best-effort basis; these are
targets, not contractual SLAs. We will keep you updated if a fix needs longer.

## Security posture

### Least-privilege GitHub token

The Action only needs to write the sticky PR comment, so the consuming workflow
should grant exactly that and nothing more:

```yaml
permissions:
  pull-requests: write
```

Do not grant broader scopes (`contents: write`, `id-token: write`, etc.) unless your
own workflow needs them for other steps. The default `github-token` input is
`${{ github.token }}` — the job-scoped `GITHUB_TOKEN` — which is preferable to a
long-lived personal access token. If you must supply a custom token, scope it to the
minimum required and store it as an encrypted repository/organization secret.

### Fork PRs are read-only by design

On `pull_request` events triggered **from a fork**, `GITHUB_TOKEN` is read-only and
has no access to secrets, so the Action cannot post or update a comment. This is a
GitHub security boundary, not a bug.

`docs/USAGE.md` shows the `pull_request_target` setup that can comment on fork PRs. It
is safe only while ephemeractl is the job's only step. **Never check out or run PR head
code in a `pull_request_target` job**: that runs fork-authored code with a privileged
token and is a well-known privilege-escalation foot-gun.

### Self-hosted runners and public repositories

The usual setup is a self-hosted runner with network access to your cluster. On a
**public** repository, a fork PR can change a `pull_request` workflow and run its own
code on that runner. GitHub recommends self-hosted runners only for private
repositories; if you use one on a public repository, turn on "Require approval for all
external contributors" and use ephemeral, network-restricted runners.

### OpenCost API has no auth by default

The OpenCost allocation API (`…:9003/allocation`) ships with **no authentication**.
Anyone who can reach it can read your cluster's cost and allocation data. ephemeractl
talks to it over plain HTTP using the default in-cluster Service URL
`http://opencost.opencost.svc.cluster.local:9003`.

Protect it accordingly:

- **Never expose the OpenCost API to the public internet.** Keep it in-cluster.
- The default URL resolves only from inside the cluster. The intended setup is a
  **self-hosted runner in or near the cluster** so the Action can reach OpenCost
  without exposing it.
- If a hosted runner must reach OpenCost, front it with an authenticated, TLS-
  terminated ingress or a private tunnel — not a bare public endpoint. Restrict
  access with a **`NetworkPolicy`** (or equivalent) so only the runner can reach the
  API, and add ingress-level authentication. Basic-auth credentials go into
  `opencost-url` (`https://user:password@host`); store that whole URL as a secret.
- Treat cost/allocation data as sensitive; it can leak namespace names, team labels,
  and infrastructure shape.

### Token and secret handling

- The Action does **not** log the GitHub token or any other secret. Treat any
  appearance of a token in logs as a vulnerability and report it.
- It does not persist tokens to disk and does not transmit them anywhere other than
  the GitHub API.
- It does not require, read, or store cluster credentials beyond the configured
  OpenCost URL.

### Pinning and supply chain

For stronger guarantees, pin the action to a full commit SHA or a specific `vX.Y.Z` tag
rather than the moving `v1` tag. From v1.0.3 on, each release's `action.yml` names its
own image tag, so pinning the action also fixes the image version; v1.0.0 to v1.0.2
always ran the moving `:v1` image. Released images are published to
`ghcr.io/alexremn/ephemeractl` with build provenance and an SBOM attached.

## Scope

ephemeractl v1 is the GitHub Action only. Reports about the Action's handling of
tokens, secrets, PR comments, OpenCost queries, inputs, and its published image are
in scope. Vulnerabilities in OpenCost, Kubernetes, GitHub Actions itself, or your
own workflow/cluster configuration are out of scope here and should be reported to
those projects.
