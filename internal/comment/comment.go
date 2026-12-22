// Package comment upserts ephemeractl's single sticky cost comment on a PR.
package comment

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v66/github"
)

// Poster manages the sticky comment for one PR.
type Poster struct {
	gh     *github.Client
	owner  string
	repo   string
	number int
}

// NewPoster builds a Poster authenticated with token for owner/repo#number.
//
// It honors $GITHUB_API_URL, which GitHub Actions always sets: on github.com it
// is https://api.github.com (the client default), and on GitHub Enterprise
// Server it is https://<host>/api/v3 — so the same Action works on GHES.
func NewPoster(token, owner, repo string, number int) *Poster {
	gh := github.NewClient(&http.Client{Timeout: 30 * time.Second}).WithAuthToken(token)
	if api := os.Getenv("GITHUB_API_URL"); api != "" {
		if u, err := url.Parse(ensureTrailingSlash(api)); err == nil {
			gh.BaseURL = u
		}
	}
	return &Poster{
		gh:     gh,
		owner:  owner,
		repo:   repo,
		number: number,
	}
}

// ensureTrailingSlash returns s with a single trailing slash; go-github requires
// BaseURL to end in "/" so request paths resolve correctly.
func ensureTrailingSlash(s string) string {
	if strings.HasSuffix(s, "/") {
		return s
	}
	return s + "/"
}

// setBaseURL points the client at an alternate API root (used in tests).
func (p *Poster) setBaseURL(base string) error {
	u, err := url.Parse(ensureTrailingSlash(base))
	if err != nil {
		return err
	}
	p.gh.BaseURL = u
	return nil
}

// Upsert finds the comment that this token's account wrote and whose body begins
// with marker, and edits it; if none exists it creates one. Anyone can post the
// marker, so other people's comments are left alone. It returns the comment's
// HTML URL.
func (p *Poster) Upsert(ctx context.Context, marker, body string) (string, error) {
	opt := &github.IssueListCommentsOptions{ListOptions: github.ListOptions{PerPage: 100}}
	for {
		comments, resp, err := p.gh.Issues.ListComments(ctx, p.owner, p.repo, p.number, opt)
		if err != nil {
			return "", fmt.Errorf("list PR comments: %w", err)
		}
		marked := slices.DeleteFunc(comments, func(c *github.IssueComment) bool {
			return !strings.HasPrefix(c.GetBody(), marker)
		})
		own, err := p.firstOwn(ctx, marked)
		if err != nil {
			return "", fmt.Errorf("check who wrote the cost comment: %w", err)
		}
		if own != nil {
			edited, _, err := p.gh.Issues.EditComment(ctx, p.owner, p.repo, own.GetID(),
				&github.IssueComment{Body: github.String(body)})
			if err != nil {
				return "", fmt.Errorf("edit sticky comment: %w", err)
			}
			return edited.GetHTMLURL(), nil
		}
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}

	created, _, err := p.gh.Issues.CreateComment(ctx, p.owner, p.repo, p.number,
		&github.IssueComment{Body: github.String(body)})
	if err != nil {
		return "", fmt.Errorf("create sticky comment: %w", err)
	}
	return created.GetHTMLURL(), nil
}

// firstOwn returns the first of comments that this token's account wrote, or nil.
// It asks GraphQL because REST cannot tell a workflow's GITHUB_TOKEN who it is.
func (p *Poster) firstOwn(ctx context.Context, comments []*github.IssueComment) (*github.IssueComment, error) {
	if len(comments) == 0 {
		return nil, nil
	}
	ids := make([]string, len(comments))
	for i, c := range comments {
		ids[i] = c.GetNodeID()
	}
	// "../graphql" is /graphql on github.com and /api/graphql beside GHES's /api/v3/.
	req, err := p.gh.NewRequest(http.MethodPost, "../graphql", map[string]any{
		"query":     `query($ids:[ID!]!){nodes(ids:$ids){... on IssueComment{viewerDidAuthor}}}`,
		"variables": map[string]any{"ids": ids},
	})
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data struct {
			Nodes []struct {
				ViewerDidAuthor bool `json:"viewerDidAuthor"`
			} `json:"nodes"` // in the order of ids
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := p.gh.Do(ctx, req, &answer); err != nil {
		return nil, err
	}
	if len(answer.Errors) > 0 {
		return nil, fmt.Errorf("GitHub GraphQL: %s", answer.Errors[0].Message)
	}
	if len(answer.Data.Nodes) != len(comments) {
		return nil, fmt.Errorf("GitHub GraphQL returned %d of %d comments", len(answer.Data.Nodes), len(comments))
	}
	for i, n := range answer.Data.Nodes {
		if n.ViewerDidAuthor {
			return comments[i], nil
		}
	}
	return nil, nil
}
