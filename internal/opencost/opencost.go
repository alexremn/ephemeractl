// Package opencost queries the OpenCost Allocation API and reduces it to a
// single PR's cost, summed from components so the breakdown always adds up to
// the total. See docs/SPEC-cost-attribution.md.
package opencost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// pvCost is one entry of an allocation's "pvs" map.
type pvCost struct {
	Cost float64 `json:"cost"`
}

// Allocation mirrors the cost-bearing fields of an OpenCost allocation.
type Allocation struct {
	Name             string            `json:"name"`
	CPUCost          float64           `json:"cpuCost"`
	RAMCost          float64           `json:"ramCost"`
	GPUCost          float64           `json:"gpuCost"`
	NetworkCost      float64           `json:"networkCost"`
	LoadBalancerCost float64           `json:"loadBalancerCost"`
	SharedCost       float64           `json:"sharedCost"`
	PVs              map[string]pvCost `json:"pvs"`
}

// Total sums every cost component, including persistent-volume costs.
func (a Allocation) Total() float64 {
	t := a.CPUCost + a.RAMCost + a.GPUCost + a.NetworkCost + a.LoadBalancerCost + a.SharedCost
	for _, pv := range a.PVs {
		t += pv.Cost
	}
	return t
}

// Components is the per-resource cost breakdown for a whole query result.
type Components struct {
	CPU          float64
	RAM          float64
	GPU          float64
	Network      float64
	LoadBalancer float64
	Shared       float64
	PV           float64
}

// Group is one bucket of the PR's cost: a team-label value, or the whole PR
// when no team label is set.
type Group struct {
	Name string
	Cost float64
}

// Result is the reduced cost for a single PR.
type Result struct {
	Total      float64
	Components Components
	Groups     []Group
}

// Query describes one allocation request.
type Query struct {
	Window      string
	Resolution  string
	LabelKey    string // selector: PR label key (label mode)
	LabelValue  string // selector: PR number as string (label mode)
	Namespace   string // selector: resolved namespace (namespace mode)
	TeamLabel   string // also break the PR's cost down by this label
	IncludeIdle bool
}

// allocationPath is the OpenCost Allocation API endpoint path.
const allocationPath = "/allocation"

// Client talks to one OpenCost Allocation API.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// New returns a Client for the given OpenCost base URL (e.g.
// http://opencost.opencost.svc.cluster.local:9003). It sets no timeout of its
// own: a long window can take OpenCost minutes, so the caller's context decides.
func New(baseURL string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{},
	}
}

// maxResponseBytes caps how much of the OpenCost response body is read into
// memory, guarding against an unexpectedly large payload.
const maxResponseBytes = 16 << 20 // 16 MiB

// maxErrorBytes caps how much of an OpenCost error body is quoted in our error.
const maxErrorBytes = 512

type apiResponse struct {
	Code    int                     `json:"code"`
	Message string                  `json:"message"`
	Data    []map[string]Allocation `json:"data"`
}

// Fetch queries /allocation and returns the cost of the selected PR.
//
// It aggregates by the selector and picks the PR's group out of the response
// instead of asking OpenCost to filter: OpenCost silently ignores parameters it
// does not know (filterLabels and filterNamespaces are Kubecost's, filter only
// exists since v1.115) and would return the whole cluster's cost, and a filter
// also drops the idle cost that shareIdle is meant to distribute.
func (c *Client) Fetch(ctx context.Context, q Query) (Result, error) {
	qs := url.Values{}
	qs.Set("window", q.Window)
	qs.Set("accumulate", "true")
	if q.Resolution != "" {
		qs.Set("resolution", q.Resolution)
	}
	aggregate, selected := "label:"+q.LabelKey, q.LabelValue
	if q.Namespace != "" {
		aggregate, selected = "namespace", q.Namespace
	}
	if q.TeamLabel != "" {
		aggregate += ",label:" + q.TeamLabel
	}
	qs.Set("aggregate", aggregate)
	if q.IncludeIdle {
		qs.Set("includeIdle", "true")
		qs.Set("shareIdle", "true")
	}

	endpoint := c.baseURL + allocationPath + "?" + qs.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Result{}, fmt.Errorf("build request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("reach OpenCost: %w", err) // err names the URL, with any password redacted
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes)) // best effort: the status alone is already an error
		return Result{}, fmt.Errorf("OpenCost returned HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(reason))
	}

	var ar apiResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&ar); err != nil {
		return Result{}, fmt.Errorf("decode OpenCost response: %w", err)
	}
	// OpenCost wraps errors in an HTTP 200 with a non-200 body-level code; an
	// absent code (0) means the field was omitted on a successful response.
	if ar.Code != 0 && ar.Code != http.StatusOK {
		return Result{}, fmt.Errorf("OpenCost returned body code %d: %s", ar.Code, ar.Message)
	}
	return reduce(ar, selected), nil
}

// reduce collapses the selected PR's groups of the (accumulated) allocation set
// into a Result. OpenCost names a group "<selector value>" or, with a team
// label, "<selector value>/<team>"; neither a label value nor a namespace can
// contain a slash.
func reduce(ar apiResponse, selected string) Result {
	var res Result
	if len(ar.Data) == 0 {
		return res
	}
	for name, a := range ar.Data[0] {
		value, team, _ := strings.Cut(name, "/")
		if value != selected {
			continue // another PR, unlabelled workloads, or unshared idle capacity
		}
		cost := a.Total()
		if cost < 0 {
			continue // a pod younger than OpenCost's query resolution: no data yet
		}
		res.Total += cost
		res.Components.CPU += a.CPUCost
		res.Components.RAM += a.RAMCost
		res.Components.GPU += a.GPUCost
		res.Components.Network += a.NetworkCost
		res.Components.LoadBalancer += a.LoadBalancerCost
		res.Components.Shared += a.SharedCost
		for _, pv := range a.PVs {
			res.Components.PV += pv.Cost
		}
		res.Groups = append(res.Groups, Group{Name: team, Cost: cost})
	}
	sort.Slice(res.Groups, func(i, j int) bool {
		if res.Groups[i].Cost == res.Groups[j].Cost {
			return res.Groups[i].Name < res.Groups[j].Name
		}
		return res.Groups[i].Cost > res.Groups[j].Cost
	})
	return res
}
