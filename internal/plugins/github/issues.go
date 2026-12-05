// Issues as documents: the mapping and the paged listing behind it.

// Package github implements the plugins.SourceConnector seam against the GitHub
// REST API (#238): it reads a repository's issues and pull requests (title +
// body) so a team's decisions and discussions become searchable memory. It is a
// blind connector — unit-tested against a fake GitHub API, not a live token.
//
// Auth is a GitHub token (classic or fine-grained PAT) with `repo` read scope;
// pass it via GITHUB_TOKEN. Read-only. Issue/PR pages are followed via the
// Link: rel="next" header (#381). Beyond issues + PRs it can (opt-in) also ingest a
// repo's tracked files matching path globs (WithFiles / GITHUB_FILES, #354) and its
// GitHub Discussions via GraphQL (WithDiscussions / GITHUB_DISCUSSIONS, #381).
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/programmism/brainiac/internal/plugins"
)

// issueDoc converts an issue/PR to a RawDoc, or ok=false to skip an empty one.
func issueDoc(repo string, it issue) (plugins.RawDoc, bool) {
	title := strings.TrimSpace(it.Title)
	body := strings.TrimSpace(it.Body)
	if title == "" && body == "" {
		return plugins.RawDoc{}, false
	}
	text := title
	if body != "" {
		text = strings.TrimSpace(title + "\n\n" + body)
	}
	kind := "issue"
	if it.PullRequest != nil {
		kind = "pr"
	}
	uri := it.HTMLURL
	if uri == "" {
		uri = fmt.Sprintf("github://%s/%s/%d", repo, kind, it.Number)
	}
	return plugins.RawDoc{
		Text:          text,
		SourceURI:     uri,
		SourceLocator: map[string]any{"repo": repo, "number": it.Number, "kind": kind},
		Metadata:      map[string]any{"source": "github", "kind": kind, "author": it.User.Login, "repo": repo},
		ModifiedAt:    parseTime(it.UpdatedAt),
	}, true
}

func parseTime(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}

// issuesPage fetches one page of a repo's issues (which the REST API returns
// together with pull requests) from url, and returns the next page's URL parsed
// from the Link header ("" when there is no next page).
func (c *Connector) issuesPage(ctx context.Context, repo, url string) ([]issue, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("github issues request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<12))
		return nil, "", fmt.Errorf("github %s issues: status %d: %s", repo, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out []issue
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, "", fmt.Errorf("decode github response: %w", err)
	}
	return out, nextLink(resp.Header.Get("Link")), nil
}

// nextLink extracts the rel="next" URL from a GitHub Link header (#381), or "" if
// there is none. The header looks like:
//
//	<https://api.github.com/…&page=2>; rel="next", <…&page=9>; rel="last"
func nextLink(header string) string {
	if header == "" {
		return ""
	}
	for _, part := range strings.Split(header, ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		isNext := false
		for _, s := range segs[1:] {
			if strings.TrimSpace(s) == `rel="next"` {
				isNext = true
				break
			}
		}
		if !isNext {
			continue
		}
		u := strings.TrimSpace(segs[0])
		u = strings.TrimPrefix(u, "<")
		u = strings.TrimSuffix(u, ">")
		return u
	}
	return ""
}
