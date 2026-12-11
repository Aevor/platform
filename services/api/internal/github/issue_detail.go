package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// IssueDetail is fetched on demand; body and labels are never synthesized.
type IssueDetail struct {
	Issue
	Body *string `json:"body"`
	Labels []struct { Name string `json:"name"` } `json:"labels"`
}

func (c *Client) GetIssue(ctx context.Context, token, owner, repository string, number int) (*IssueDetail, error) {
	if number < 1 { return nil, ErrInvalidResponse }
	endpoint := fmt.Sprintf("%s/repos/%s/%s/issues/%d", c.baseURL, url.PathEscape(owner), url.PathEscape(repository), number)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil { return nil, ErrUnavailable }
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil { return nil, ErrUnavailable }
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound { return nil, ErrRepositoryNotFound }
	if resp.StatusCode != http.StatusOK { return nil, classifyError(resp) }
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil || len(data) > maxResponseSize { return nil, ErrInvalidResponse }
	var issue IssueDetail
	if err := json.Unmarshal(data, &issue); err != nil { return nil, ErrInvalidResponse }
	if issue.PullRequest != nil { return nil, ErrRepositoryNotFound }
	if issue.ID <= 0 || issue.Number != number || strings.TrimSpace(issue.Title) == "" || (issue.State != "open" && issue.State != "closed") { return nil, ErrInvalidResponse }
	return &issue, nil
}
