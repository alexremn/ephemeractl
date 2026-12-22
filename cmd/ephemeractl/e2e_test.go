package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestRealOpenCost compares the reported cost with OpenCost's own per-namespace
// figures. test/e2e/run.sh starts the cluster it needs; test/e2e/cluster.yaml
// gives every PR exactly one namespace, so the two must agree.
func TestRealOpenCost(t *testing.T) {
	base := os.Getenv("E2E_OPENCOST_URL")
	if base == "" {
		t.Skip("needs a real OpenCost; run test/e2e/run.sh")
	}
	window, truth := waitForCosts(t, base)
	t.Logf("window %s, OpenCost by namespace: %v", window, truth)

	plain, _ := report(t, base, window, 101, nil)
	wantCost(t, "PR 101 by label", plain, truth["preview-pr-101"])

	byNamespace, _ := report(t, base, window, 101, map[string]string{"NAMESPACE-PATTERN": "preview-pr-{pr}"})
	wantCost(t, "PR 101 by namespace", byNamespace, truth["preview-pr-101"])

	teams, body := report(t, base, window, 202, map[string]string{"TEAM-LABEL": "team"})
	wantCost(t, "PR 202 by team", teams, truth["preview-pr-202"])
	for _, row := range []string{"| checkout |", "| untagged |"} {
		if !strings.Contains(body, row) {
			t.Errorf("PR 202 comment lacks the row %q:\n%s", row, body)
		}
	}

	none, body := report(t, base, window, 303, nil)
	if none != 0 || !strings.Contains(body, "No cost data found") {
		t.Errorf("PR 303 has no environment, but got %.2f:\n%s", none, body)
	}

	withIdle, _ := report(t, base, window, 101, map[string]string{"IDLE-MODE": "include-idle"})
	if withIdle <= plain {
		t.Errorf("include-idle = %.2f, want more than used-only %.2f", withIdle, plain)
	}
}

func wantCost(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.011 { // outputs are rounded to cents
		t.Errorf("%s = %.2f, want %.2f", name, got, want)
	}
}

// waitForCosts polls until every workload and the node's idle capacity have a
// cost, and returns a closed window with OpenCost's cost per namespace in it.
func waitForCosts(t *testing.T, base string) (string, map[string]float64) {
	t.Helper()
	start := time.Now().UTC().Add(-time.Hour)
	for deadline := time.Now().Add(10 * time.Minute); ; time.Sleep(10 * time.Second) {
		window := start.Format(time.RFC3339) + "," + time.Now().UTC().Format(time.RFC3339)
		costs, err := costByNamespace(base, window)
		if err == nil && costs["preview-pr-101"] > 1 && costs["preview-pr-202"] > 1 &&
			costs["unrelated"] > 1 && costs["__idle__"] > 1 {
			return window, costs
		}
		if time.Now().After(deadline) {
			t.Fatalf("OpenCost has no complete cost data: %v, last error: %v", costs, err)
		}
	}
}

// costByNamespace asks OpenCost directly, without the code under test.
func costByNamespace(base, window string) (map[string]float64, error) {
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Get(base + "/allocation?accumulate=true&aggregate=namespace&includeIdle=true&window=" + url.QueryEscape(window)) // #nosec G704 -- base is the test cluster started by run.sh, not user input
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []map[string]struct {
			TotalCost float64 `json:"totalCost"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	costs := map[string]float64{}
	for _, set := range body.Data {
		for name, a := range set {
			costs[name] += a.TotalCost
		}
	}
	return costs, nil
}

var totalCostOutput = regexp.MustCompile(`(?m)^total-cost=(.+)$`)

// report runs the Action for one PR against a stub GitHub API and returns its
// total-cost output and the comment it posted.
func report(t *testing.T, base, window string, pr int, inputs map[string]string) (total float64, comment string) {
	t.Helper()
	t.Run(fmt.Sprintf("PR %d %v", pr, inputs), func(t *testing.T) {
		gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			var posted struct {
				Body string `json:"body"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &posted)
			comment = posted.Body
			_, _ = w.Write([]byte(`{"id":1,"html_url":"https://example.test/c1"}`))
		}))
		defer gh.Close()

		out := filepath.Join(t.TempDir(), "output")
		t.Setenv("GITHUB_EVENT_PATH", writeEvent(t, pr))
		t.Setenv("GITHUB_API_URL", gh.URL)
		t.Setenv("GITHUB_OUTPUT", out)
		t.Setenv("INPUT_GITHUB-TOKEN", "tok")
		t.Setenv("INPUT_OPENCOST-URL", base)
		t.Setenv("INPUT_WINDOW", window)
		for k, v := range inputs {
			t.Setenv("INPUT_"+k, v)
		}
		if code := run(); code != 0 {
			t.Fatalf("run() = %d, want 0", code)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		m := totalCostOutput.FindSubmatch(b)
		if m == nil {
			t.Fatalf("no total-cost in the outputs:\n%s", b)
		}
		if total, err = strconv.ParseFloat(string(m[1]), 64); err != nil {
			t.Fatal(err)
		}
	})
	return total, comment
}
