# Cost attribution spec

> How ephemeractl decides which workloads belong to a PR, how it asks OpenCost for
> their cost, how it adds that cost up, and exactly how far you can trust the number.
>
> This is the document to read before you put the figure in front of an engineer or a
> FinOps owner. It is deliberately precise about what the number *is* and what it is
> *not*. ephemeractl reports an **approximation of actual running spend** — a trustworthy
> relative signal and trend, not an invoice you can reconcile.

ephemeractl: actual running cost of every PR's preview environment, posted on the PR.

---

## 1. The selector — finding "this PR's" workloads

A PR's preview environment is some set of Kubernetes workloads. ephemeractl has to
translate "PR #123" into a grouping OpenCost understands. There is no universal industry
convention for how preview envs are tagged, so the Action exposes **one selector**,
resolved from whichever input is set. Both modes compile down to one OpenCost
`aggregate` key plus the group name that belongs to the PR.

### 1.1 Label selector (default, recommended)

Workloads carry a label whose **value is the PR number**. The key is configurable via
the `pr-label-key` input; the default is `ephemeractl.dev/pr`.

```yaml
# spec.template.metadata.labels — NOT just the Deployment's own labels
ephemeractl.dev/pr: "123"
```

This compiles to:

```
&aggregate=label:ephemeractl.dev/pr      → keep the group named "123"
```

**The label MUST sit on the pod template** (`spec.template.metadata.labels`), not only
on the Deployment / ReplicaSet metadata. OpenCost attributes cost at the **pod** level,
from pod metrics and pod labels stored in Prometheus. A label that exists on the Deployment
but is not propagated to the pods it creates is invisible to the allocation query — those
pods land in OpenCost's `__unallocated__` bucket and ephemeractl reports `0` for the PR. This is the single most common reason for a
"why is my PR showing no cost?" report. See [§7.1](#71-label-sanitization-and-export)
for how the key itself is transformed before you can match on it.

Why the label is the default:

- **Immutable across the PR's life.** The PR number does not change; the label does not
  need to be rewritten as the env evolves.
- **Robust across multiple namespaces.** A PR env that spans several namespaces (app +
  dependencies + jobs) is still one label value, so it sums correctly.
- **Survives namespace reuse.** Combined with a time-bounded window ([§4](#4-window-resolution)),
  it does not conflate the current PR with a previous tenant of the same namespace.

### 1.2 Namespace selector (alternative)

If you set `namespace-pattern`, ephemeractl maps PR → namespace by substituting the PR
number into the pattern. For example `preview-pr-{pr}` with PR #123 resolves to the
namespace `preview-pr-123`, which compiles to:

```
&aggregate=namespace                     → keep the group named "preview-pr-123"
```

Setting `namespace-pattern` **overrides** label mode. This matches the dominant
one-namespace-per-PR convention and needs no pod-template labeling. Its limitations:

- **Breaks on multi-namespace envs.** Only the matched namespace is counted; cost in
  sibling namespaces is silently dropped.
- **Vulnerable to namespace reuse.** If `preview-pr-123` is torn down and the name is
  later recycled, an un-bounded window mixes both tenants' cost. Always time-bound the
  window ([§4](#4-window-resolution)); prefer the label selector if reuse is possible.

Because of these failure modes the namespace selector is the fallback, not the default.

### 1.3 Exactly one selector is used

1. `namespace-pattern` set → namespace mode.
2. Otherwise → label mode using `pr-label-key`.

### 1.4 Why the Action selects the group itself instead of filtering

OpenCost **silently ignores query parameters it does not know**. `filterLabels` and
`filterNamespaces` belong to Kubecost's API; no OpenCost release reads them, so a query
that relies on them returns the cost of the **whole cluster**. (ephemeractl v1.0.0 to
v1.0.2 had exactly this bug.) OpenCost's own `filter` parameter exists only since v1.115,
and it runs before idle cost is distributed, so it drops the idle share that
`idle-mode: include-idle` asks for.

Aggregating by the selector and keeping one group works the same on every OpenCost release
since v1.100, and a PR without a matching group gets "no cost data" rather than someone
else's cost.

PR numbers are unique per repository only. If several repositories deploy previews to one
cluster, give each its own `pr-label-key` or `namespace-pattern`.

---

## 2. The OpenCost query

ephemeractl issues a single HTTP `GET` against the OpenCost Allocation API. The default
base URL is the in-cluster Service:

```
http://opencost.opencost.svc.cluster.local:9003
```

Port **9003** is the OpenCost API. It is **not** 9090 (that is the OpenCost UI, a different
service). OpenCost has **no authentication by default**, so no credentials are sent. The
runner must be able to reach this URL — typically a self-hosted runner in or near the
cluster (see USAGE.md for the network prerequisite).

### 2.1 The request

```
GET {opencost-url}/allocation
  ?window={resolved-window}              # see §4
  &accumulate=true                       # collapse the whole window into ONE set
  &resolution={opencost-resolution}      # default 1m; ignored since OpenCost v1.116

  # selector — exactly one of (see §1):
  &aggregate=label:{pr-label-key}        # label mode (default)
  &aggregate=namespace                   # namespace mode
  # with team-label set, ",label:{team-label}" is appended to either

  # only for idle-mode=include-idle (see §5):
  &includeIdle=true
  &shareIdle=true
```

### 2.2 Parameter reference

| Param | Source | Value | Why |
|-------|--------|-------|-----|
| `window` | `window` input | resolved per [§4](#4-window-resolution) | The time range to bill. `pr-open` → `created_at,now`. |
| `accumulate` | fixed | `true` | Collapses every per-resolution slice in the window into a single accumulated allocation set, so one PR yields one number (per group) instead of a time series. |
| `resolution` | `opencost-resolution` input | `1m` (default) | Sampling granularity OpenCost uses when computing allocations. Finer = more accurate for short-lived pods, more load on OpenCost/Prometheus. OpenCost v1.116 and newer ignore it; there it is the server setting `PROMETHEUS_QUERY_RESOLUTION_SECONDS` (default 300). |
| `aggregate` | selector, `team-label` | `label:{pr-label-key}` or `namespace`, then `,label:{team-label}` if set | Groups the returned allocations by PR, and within the PR by team. |
| `includeIdle` | `idle-mode` input | `true` for `include-idle`, else not sent | Whether idle node capacity is computed. |
| `shareIdle` | `idle-mode` input | `true` for `include-idle`, else not sent | Whether that idle cost is distributed across all workloads in proportion to their cost. Needs OpenCost v1.112 or newer. |

### 2.3 The response shape

OpenCost returns a JSON envelope. The relevant part is `data`, an array of **allocation
sets**. With `accumulate=true` there is exactly one set. Each set is a map keyed by the
aggregation key: `<pr>` or `<namespace>`, with `/<team>` appended when `team-label` is set,
and `__unallocated__` in place of a label the pod does not carry. The map covers the whole
cluster; ephemeractl keeps the entries whose first part is this PR's. The values are
allocation objects carrying the cost components ephemeractl sums in
[§3](#3-summing-the-cost).

```jsonc
{
  "code": 200,
  "data": [
    {
      "<group-key>": {
        "name": "<group-key>",
        "cpuCost": 0.0,
        "ramCost": 0.0,
        "gpuCost": 0.0,
        "networkCost": 0.0,
        "loadBalancerCost": 0.0,
        "sharedCost": 0.0,
        "pvs": {
          "cluster=<cluster>:name=<pv-name>": { "cost": 0.0 }
        }
      }
    }
  ]
}
```

> A worked, realistic response is in [§8](#8-worked-example).

---

## 3. Summing the cost

ephemeractl computes the cost of each allocation by summing its components explicitly, so
the breakdown table always adds up to the total:

```
cost(allocation) =
      cpuCost
    + ramCost
    + gpuCost
    + networkCost
    + loadBalancerCost
    + sharedCost
    + Σ pvs[*].cost          # one entry per volume
```

- This equals OpenCost's own `totalCost` field. That field also adds reconciliation
  adjustments and `externalCost`, which open-source OpenCost never fills in.
- Any component absent from the JSON, or `null`, is treated as `0`.

Then:

```
total      = Σ cost(allocation)  over the PR's groups
per-team   = cost(group)         for each of them, when team-label is set
```

Without `team-label` the PR is a single group and `total` is its cost. With it, each group is
a team, the per-team table is the per-group costs, and `total` is their sum. Pods of the PR
that carry no team label show up in the table as `untagged`.

Pods that carry no **PR** label land in OpenCost's `__unallocated__` group, which is not
counted: it holds every other workload in the cluster. If the PR's cost looks too low, check
that every workload of the environment carries the label on its pod template
([§1.1](#11-label-selector-default-recommended)).

---

## 4. Window resolution

The `window` input decides the time range billed.

### 4.1 `pr-open` (default) — lifetime spend of the env

`pr-open` resolves to the **RFC3339 pair** `{pull_request.created_at},{now}`:

```
window=2026-06-12T09:14:03Z,2026-06-15T21:24:00Z
```

- `pull_request.created_at` comes from the GitHub event payload (`$GITHUB_EVENT_PATH`).
- `now` is the Action's wall-clock time at execution, formatted RFC3339 (UTC).

This bills the **entire life of the preview environment so far** — the headline "what has
this PR cost to date" number.

### 4.2 Native OpenCost windows

`window` also accepts any window OpenCost understands, passed through verbatim:

- Duration: `7d`, `24h`, `30m`
- Named: `today`, `yesterday`, `week`, `lastweek`, `month`, `lastmonth`
- RFC3339 pair: `2026-06-12T00:00:00Z,2026-06-15T00:00:00Z`
- Unix timestamp pair: `1749718800,1750022640`

### 4.3 Bounded by Prometheus retention

The window cannot reach further back than OpenCost's backing **Prometheus retention**,
commonly **~15 days** unless extended. A `pr-open` window for a PR older than retention
silently starts at the edge of available data — the figure then covers "since retention
began," not "since the PR opened." For long-lived PRs, extend Prometheus retention or
treat the number as a trailing-window cost. This is a property of the data source, not a
bug in ephemeractl.

---

## 5. Idle cost policy

Whether to count **idle** capacity (node CPU/RAM no pod has requested or used) is a policy
choice, not a fact. ephemeractl exposes it as `idle-mode`:

| `idle-mode` | `includeIdle` | `shareIdle` | Meaning |
|-------------|---------------|-------------|---------|
| `used-only` (default) | not sent | not sent | Bill what the PR's pods hold: for CPU and memory the **larger of request and usage**, which is how OpenCost prices a workload. |
| `include-idle` | `true` | `true` | Also distribute the cluster's idle node cost across all workloads in proportion to their cost, and count the PR's share. |

The default is **`used-only`** because it depends only on the PR itself; with `include-idle`
the same PR gets more expensive when the rest of the cluster scales down. An over-requested
environment is expensive in both modes, since requests count even when unused.

Open-source OpenCost has no Kubecost-style `shareNamespaces` / `shareCost`, so ephemeractl
does not attempt to spread shared overhead (ingress controllers, monitoring) over PRs.

---

## 6. The honesty model

The number is **approximate**, and every PR comment says so. It can be off in both directions:

**Reads high**

- **List rates.** OpenCost prices resources at list rates. It does **not** reconcile
  reserved instances, savings plans, committed-use or negotiated discounts, so what you are
  billed is typically lower. Spot nodes are priced as well as your OpenCost pricing setup
  allows.

**Reads low**

- **Network egress is `0` by default.** `networkCost` is `0` unless OpenCost's network-costs
  DaemonSet is enabled.
- **Unmounted PVs and some load-balancer cost.** OpenCost books volumes that no pod mounts,
  and load balancers without a backing pod, under `__unmounted__` with no pod labels, so
  label mode misses them. Volumes claimed in the PR's namespace keep their namespace, so
  namespace mode counts them.
- **GPU needs explicit pricing config.** `gpuCost` is only populated when GPU pricing is
  configured in OpenCost; otherwise GPU spend reads as `0`.
- **Short-lived pods can be under-sampled.** Pods that live for less than the OpenCost query
  resolution may fall between samples ([§2.2](#22-parameter-reference)).

The honest framing, stated plainly in the comment and the README:

> Trustworthy **relative signal and trend** — compare PRs, watch a PR's cost climb — **not
> invoice reconciliation.**

This honesty is the point. It is what earns the number a place in front of engineers and
FinOps owners.

---

## 7. Sharp edges

Document these; do not hide them. Each one can make the number wrong if ignored.

### 7.1 Label sanitization and export

Kubernetes label keys are **sanitized** before they reach Prometheus. A key like `ephemeractl.dev/pr` becomes a metric label
`label_ephemeractl_dev_pr` — dots and slashes are replaced with underscores and a `label_`
prefix is added. OpenCost applies the same rule to the key in the query, so configure the
original key.

The label also has to be **exported** to Prometheus as `kube_pod_labels`. OpenCost's own
`/metrics` does that for all pod labels unless `EMIT_KSM_V1_METRICS` is off. If you rely on a
separate kube-state-metrics (KSM) instead, it exports a custom label only when allow-listed:

```
--metric-labels-allowlist=pods=[ephemeractl.dev/pr]
```

(or the equivalent for your KSM deployment). If the label is not exported, OpenCost never
sees it, and every matched pod falls into `__unallocated__` — the query returns `0` for the
PR.

**Verify before trusting numbers.** Run one sample aggregate query against your OpenCost
and confirm your label appears as a group key:

```bash
curl -s "http://opencost.opencost.svc.cluster.local:9003/allocation\
?window=24h&aggregate=label:ephemeractl.dev/pr&accumulate=true" \
  | jq '.data[0] | keys'
```

If you see your PR values (e.g. `"123"`) as keys, the pipeline is wired correctly. If you
see only `"__unallocated__"`, the label is not on the pod template, not exported, or
named differently than configured. This one-line check is in USAGE.md as a required setup
step.

### 7.2 Namespace reuse / recycled PR numbers

PR numbers and namespace names get recycled. An un-bounded window over a recycled namespace
mixes the cost of the current PR with a previous tenant. Two defenses, both used by default:

- **Always time-bound the window.** `pr-open` starts at *this* PR's `created_at`, so cost
  before the PR existed is excluded.
- **Prefer the immutable label selector.** The `ephemeractl.dev/pr` value is tied to the PR
  number, not to a reusable namespace name, so it does not conflate distinct PRs sharing a
  namespace name over time.

### 7.3 Fork-PR token model

On a `pull_request` event from a **fork**, GitHub gives the workflow a **read-only
`GITHUB_TOKEN` with no access to secrets**. The Action therefore **cannot post or update the
PR comment** for fork PRs. This is a GitHub platform constraint, not an ephemeractl bug.

A workflow on `pull_request_target` can comment on fork PRs, and is safe as long as the job
never runs code from the PR. See [USAGE.md](./USAGE.md#step-4-fork-prs).

---

## 8. Worked example

A concrete end-to-end run, so the math is unambiguous. (Numbers here are an independent
illustration — a different PR and scenario from the sample comment in the README.)

**Scenario:** PR **#123** opened a preview environment. Its pods are labeled
`ephemeractl.dev/pr: "123"` on the pod template. No `team-label` is set, so we want one
total. Window is the default `pr-open`. Idle mode is the
default `used-only`.

### 8.1 Resolved window

The PR was created at `2026-06-12T09:14:03Z`; the Action runs at `2026-06-15T21:24:00Z`:

```
window=2026-06-12T09:14:03Z,2026-06-15T21:24:00Z
```

### 8.2 The request

```bash
curl -s "http://opencost.opencost.svc.cluster.local:9003/allocation\
?window=2026-06-12T09:14:03Z,2026-06-15T21:24:00Z\
&accumulate=true\
&resolution=1m\
&aggregate=label:ephemeractl.dev/pr"
```

### 8.3 A representative response

```jsonc
{
  "code": 200,
  "data": [
    {
      "__unallocated__": { "cpuCost": 96.120 /* … everything else in the cluster: ignored */ },
      "118": { "cpuCost": 4.310 /* … another PR: ignored */ },
      "123": {
        "name": "123",
        "cpuCost": 1.842,
        "ramCost": 0.913,
        "gpuCost": 0.0,
        "networkCost": 0.0,          // egress DaemonSet not enabled → 0 (see §6)
        "loadBalancerCost": 0.220,
        "sharedCost": 0.0,           // used-only mode
        "pvs": {
          "cluster=cluster-1:name=pvc-app-data": { "cost": 0.310 },
          "cluster=cluster-1:name=pvc-postgres": { "cost": 0.475 }
        }
      }
    }
  ]
}
```

### 8.4 The computed total

Apply the formula from [§3](#3-summing-the-cost) to the group `123`:

```
cpuCost            =  1.842
ramCost            =  0.913
gpuCost            =  0.000
networkCost        =  0.000
loadBalancerCost   =  0.220
sharedCost         =  0.000
Σ pvs[*].cost      =  0.310 + 0.475  =  0.785
                      -------------------------
cost(group)        =  3.760
```

It is the PR's only group, so:

```
total = 3.760
```

ephemeractl reports `total-cost = 3.76`, formats it with the `currency` input (`USD`), and
upserts the sticky PR comment (first line `<!-- ephemeractl:cost-report -->`) with the
total, the breakdown, the resolved window + idle line, and the honesty note. The figure is
presented as approximate — note the `networkCost: 0` above is exactly the kind of undercount
the honesty model warns about.

---

## See also

- `docs/USAGE.md` — prerequisites, the verify-your-label step, the consuming workflow.
- `docs/ARCHITECTURE.md` — the components that build this query and render the comment.
- `action.yml` — the canonical input/output contract referenced throughout this spec.
