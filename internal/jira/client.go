// Package jira fetches issue titles from Jira Server / Data Center for MR titles.
package jira

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Client talks to the Jira Server / Data Center REST API v2 using a Bearer PAT.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// ClientOptions configures a Jira REST API client.
type ClientOptions struct {
	BaseURL            string
	Token              string
	InsecureSkipVerify bool
	Timeout            time.Duration
	HTTPClient         *http.Client // optional override for tests
}

// APIError represents a non-2xx HTTP response from Jira.
type APIError struct {
	Method     string
	URL        string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	method := strings.TrimSpace(e.Method)
	if method == "" {
		method = http.MethodGet
	}
	body := strings.TrimSpace(e.Body)
	if len(body) > 256 {
		body = body[:256] + "..."
	}
	if body == "" {
		return fmt.Sprintf("jira API %s %s returned HTTP %d", method, e.URL, e.StatusCode)
	}
	return fmt.Sprintf("jira API %s %s returned HTTP %d: %s", method, e.URL, e.StatusCode, body)
}

// NewClient constructs a Jira REST API v2 client.
func NewClient(opts ClientOptions) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("jira base URL is required")
	}
	token := strings.TrimSpace(opts.Token)
	if token == "" {
		return nil, fmt.Errorf("jira API token is required (set JIRA_TOKEN or --jira-token)")
	}
	hc := opts.HTTPClient
	if hc == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if opts.InsecureSkipVerify {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit opt-in flag
		}
		hc = &http.Client{
			Timeout:   timeout,
			Transport: tr,
		}
	}
	return &Client{
		baseURL:    base,
		token:      token,
		httpClient: hc,
	}, nil
}

// IssueSummary holds the key and summary returned by Jira.
type IssueSummary struct {
	Key     string
	Summary string
}

// GetIssueSummary fetches the issue summary via GET /rest/api/2/issue/{key}?fields=summary.
func (c *Client) GetIssueSummary(ctx context.Context, key string) (IssueSummary, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return IssueSummary{}, fmt.Errorf("jira issue key is required")
	}
	endpoint := c.baseURL + "/rest/api/2/issue/" + url.PathEscape(key) + "?fields=summary"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return IssueSummary{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return IssueSummary{}, fmt.Errorf("jira request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return IssueSummary{}, fmt.Errorf("read jira response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return IssueSummary{}, &APIError{
			URL:        endpoint,
			StatusCode: resp.StatusCode,
			Body:       string(raw),
		}
	}

	var payload struct {
		Key    string `json:"key"`
		Fields struct {
			Summary string `json:"summary"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return IssueSummary{}, fmt.Errorf("decode jira issue %q: %w", key, err)
	}
	summary := strings.TrimSpace(payload.Fields.Summary)
	if summary == "" {
		return IssueSummary{}, fmt.Errorf("jira issue %q has an empty summary", key)
	}
	resolvedKey := strings.TrimSpace(payload.Key)
	if resolvedKey == "" {
		resolvedKey = key
	}
	return IssueSummary{Key: resolvedKey, Summary: summary}, nil
}

// featureBranchIssueRE matches feature/<JiraTaskNo> branches (optionally followed
// by a separator and a short slug, e.g. feature/NAV-45678 or feature/NAV-45678-credit-limit).
var featureBranchIssueRE = regexp.MustCompile(`(?i)^feature/([A-Z][A-Z0-9_]*-\d+)(?:[-_/].*)?$`)

// NormalizeBranchName strips common ref prefixes such as refs/heads/ or origin/.
func NormalizeBranchName(branch string) string {
	b := strings.TrimSpace(branch)
	b = strings.TrimPrefix(b, "refs/heads/")
	b = strings.TrimPrefix(b, "refs/remotes/origin/")
	return b
}

// ExtractIssueKey returns the uppercase Jira issue key from a feature branch
// following the feature/<JiraTaskNo> convention, or "" if the branch does not match.
func ExtractIssueKey(branch string) string {
	b := NormalizeBranchName(branch)
	m := featureBranchIssueRE.FindStringSubmatch(b)
	if m == nil {
		return ""
	}
	return strings.ToUpper(m[1])
}

// FormatMRTitle formats an MR title using the agreed template:
//   - when databaseAlias is non-empty: "[<databaseAlias>] <issueKey> : <summary>"
//   - when databaseAlias is empty:     "<issueKey> : <summary>"
func FormatMRTitle(databaseAlias, issueKey, summary string) string {
	alias := strings.TrimSpace(databaseAlias)
	key := strings.TrimSpace(issueKey)
	name := strings.TrimSpace(summary)
	base := fmt.Sprintf("%s : %s", key, name)
	if alias != "" {
		return fmt.Sprintf("[%s] %s", alias, base)
	}
	return base
}

// FallbackTitle returns a soft fallback MR title derived from the branch name.
func FallbackTitle(branch string) string {
	return NormalizeBranchName(branch)
}

// ApplyDraftPrefix prepends "Draft: " unless the title already carries a GitLab
// draft marker (Draft: / WIP: / [Draft] / [WIP]).
func ApplyDraftPrefix(title string, draft bool) string {
	t := strings.TrimSpace(title)
	if !draft || t == "" {
		return t
	}
	lower := strings.ToLower(t)
	if strings.HasPrefix(lower, "draft:") ||
		strings.HasPrefix(lower, "[draft]") ||
		strings.HasPrefix(lower, "wip:") ||
		strings.HasPrefix(lower, "[wip]") {
		return t
	}
	return "Draft: " + t
}

// TitleResolveOptions controls automatic MR title resolution from Jira.
type TitleResolveOptions struct {
	Branch        string
	DatabaseAlias string
	BaseURL       string
	Token         string
	Insecure      bool
	SkipJira      bool
	HTTPClient    *http.Client
}

// TitleResult is the resolved MR title plus any non-fatal fallback warning.
type TitleResult struct {
	Title    string
	IssueKey string
	FromJira bool
	Warning  string
}

// ResolveMRTitle tries to fetch the Jira issue summary for a feature/<KEY>
// branch and format the MR title. Any missing config, non-matching branch, or
// Jira lookup error falls back softly to the branch name with a warning.
func ResolveMRTitle(ctx context.Context, opts TitleResolveOptions) TitleResult {
	branch := NormalizeBranchName(opts.Branch)
	key := ExtractIssueKey(branch)
	fallback := FallbackTitle(branch)

	if opts.SkipJira {
		return TitleResult{Title: fallback, IssueKey: key}
	}
	if key == "" {
		return TitleResult{
			Title:   fallback,
			Warning: fmt.Sprintf("branch %q does not match feature/<JiraTaskNo>; using branch name as MR title", branch),
		}
	}
	if strings.TrimSpace(opts.BaseURL) == "" {
		return TitleResult{
			Title:    fallback,
			IssueKey: key,
			Warning:  fmt.Sprintf("jira.baseUrl is not configured for %s; using branch name as MR title", key),
		}
	}
	if strings.TrimSpace(opts.Token) == "" {
		return TitleResult{
			Title:    fallback,
			IssueKey: key,
			Warning:  fmt.Sprintf("JIRA_TOKEN is not set for %s; using branch name as MR title", key),
		}
	}

	client, err := NewClient(ClientOptions{
		BaseURL:            opts.BaseURL,
		Token:              opts.Token,
		InsecureSkipVerify: opts.Insecure,
		HTTPClient:         opts.HTTPClient,
	})
	if err != nil {
		return TitleResult{
			Title:    fallback,
			IssueKey: key,
			Warning:  fmt.Sprintf("jira client error for %s (%v); using branch name as MR title", key, err),
		}
	}
	issue, err := client.GetIssueSummary(ctx, key)
	if err != nil {
		return TitleResult{
			Title:    fallback,
			IssueKey: key,
			Warning:  fmt.Sprintf("failed to load Jira issue %s (%v); using branch name as MR title", key, err),
		}
	}
	return TitleResult{
		Title:    FormatMRTitle(opts.DatabaseAlias, issue.Key, issue.Summary),
		IssueKey: issue.Key,
		FromJira: true,
	}
}
