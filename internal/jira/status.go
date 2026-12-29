package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const (
	// statusBatchSize is the maximum number of issue keys sent in one search request.
	statusBatchSize = 50
	// statusSearchMaxResults is the maxResults value requested from the search endpoint.
	statusSearchMaxResults = 100
	// statusFallbackWorkers bounds concurrent per-issue requests in the search fallback.
	statusFallbackWorkers = 4
	// statusMaxResponseBytes caps the size of a single Jira response body.
	statusMaxResponseBytes = 4 << 20
)

// issueStatusFields are the fields requested for every issue.
var issueStatusFields = []string{"summary", "status", "resolution"}

// IssueStatus describes the current workflow state of a Jira issue.
type IssueStatus struct {
	Key            string `json:"key"`
	Summary        string `json:"summary,omitempty"`
	Status         string `json:"status,omitempty"`
	StatusCategory string `json:"statusCategory,omitempty"` // e.g. "done", "indeterminate", "new"
	Resolution     string `json:"resolution,omitempty"`
	Found          bool   `json:"found"`
}

// issuePayload is the subset of a Jira issue JSON object used for status checks.
type issuePayload struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  struct {
			Name           string `json:"name"`
			StatusCategory struct {
				Key string `json:"key"`
			} `json:"statusCategory"`
		} `json:"status"`
		Resolution *struct {
			Name string `json:"name"`
		} `json:"resolution"`
	} `json:"fields"`
}

// toStatus converts a Jira issue payload into an IssueStatus. fallbackKey is used
// when the payload does not carry a key.
func (p issuePayload) toStatus(fallbackKey string) IssueStatus {
	key := strings.ToUpper(strings.TrimSpace(p.Key))
	if key == "" {
		key = fallbackKey
	}
	st := IssueStatus{
		Key:            key,
		Summary:        strings.TrimSpace(p.Fields.Summary),
		Status:         strings.TrimSpace(p.Fields.Status.Name),
		StatusCategory: strings.TrimSpace(p.Fields.Status.StatusCategory.Key),
		Found:          true,
	}
	if p.Fields.Resolution != nil {
		st.Resolution = strings.TrimSpace(p.Fields.Resolution.Name)
	}
	return st
}

// doJSON performs an authenticated request and decodes a 2xx JSON body into out.
// Non-2xx responses are returned as *APIError.
func (c *Client) doJSON(ctx context.Context, method, endpoint string, body, out any) error {
	var reqBody io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode jira request: %w", err)
		}
		reqBody = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("jira request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, statusMaxResponseBytes))
	if err != nil {
		return fmt.Errorf("read jira response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{
			Method:     method,
			URL:        endpoint,
			StatusCode: resp.StatusCode,
			Body:       string(raw),
		}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode jira response from %s: %w", endpoint, err)
	}
	return nil
}

// GetIssueStatus fetches one issue via GET /rest/api/2/issue/{key}. A 404 is a
// normal outcome (typo or deleted issue), so it returns Found: false without an error.
func (c *Client) GetIssueStatus(ctx context.Context, key string) (IssueStatus, error) {
	key = strings.ToUpper(strings.TrimSpace(key))
	if key == "" {
		return IssueStatus{}, fmt.Errorf("jira issue key is required")
	}
	endpoint := c.baseURL + "/rest/api/2/issue/" + url.PathEscape(key) +
		"?fields=" + strings.Join(issueStatusFields, ",")

	var payload issuePayload
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &payload); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return IssueStatus{Key: key, Found: false}, nil
		}
		return IssueStatus{}, err
	}
	return payload.toStatus(key), nil
}

// GetIssueStatuses fetches statuses for many issues in batches of statusBatchSize
// via POST /rest/api/2/search. The result has one entry per unique normalized key;
// keys that Jira does not return are marked Found: false. If the search endpoint
// rejects a batch with 400, 404 or 405, that batch is resolved key by key instead.
func (c *Client) GetIssueStatuses(ctx context.Context, keys []string) (map[string]IssueStatus, error) {
	unique := normalizeIssueKeys(keys)
	result := make(map[string]IssueStatus, len(unique))
	for start := 0; start < len(unique); start += statusBatchSize {
		batch := unique[start:min(start+statusBatchSize, len(unique))]
		if err := c.fetchStatusBatch(ctx, batch, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// normalizeIssueKeys trims and uppercases keys, drops empty values, removes
// duplicates and returns the result sorted.
func normalizeIssueKeys(keys []string) []string {
	seen := make(map[string]bool, len(keys))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		normalized := strings.ToUpper(strings.TrimSpace(k))
		if normalized == "" || seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	slices.Sort(out)
	return out
}

// fetchStatusBatch resolves one batch of keys into out.
func (c *Client) fetchStatusBatch(ctx context.Context, batch []string, out map[string]IssueStatus) error {
	issues, err := c.searchIssues(ctx, batch)
	if err != nil {
		if !isSearchFallbackError(err) {
			return err
		}
		return c.fetchStatusesIndividually(ctx, batch, out)
	}
	wanted := make(map[string]bool, len(batch))
	for _, k := range batch {
		wanted[k] = true
		out[k] = IssueStatus{Key: k, Found: false}
	}
	for _, issue := range issues {
		st := issue.toStatus("")
		if wanted[st.Key] {
			out[st.Key] = st
		}
	}
	return nil
}

// searchRequest is the JSON body of POST /rest/api/2/search.
type searchRequest struct {
	JQL           string   `json:"jql"`
	Fields        []string `json:"fields"`
	MaxResults    int      `json:"maxResults"`
	StartAt       int      `json:"startAt"`
	ValidateQuery bool     `json:"validateQuery"`
}

// searchResponse is the JSON body returned by POST /rest/api/2/search.
type searchResponse struct {
	StartAt    int            `json:"startAt"`
	MaxResults int            `json:"maxResults"`
	Total      int            `json:"total"`
	Issues     []issuePayload `json:"issues"`
}

// searchIssues runs the key lookup for one batch and follows pagination until
// every page reported by Jira has been read.
func (c *Client) searchIssues(ctx context.Context, keys []string) ([]issuePayload, error) {
	endpoint := c.baseURL + "/rest/api/2/search"
	jql := buildKeyJQL(keys)
	var all []issuePayload
	startAt := 0
	for {
		var page searchResponse
		req := searchRequest{
			JQL:           jql,
			Fields:        issueStatusFields,
			MaxResults:    statusSearchMaxResults,
			StartAt:       startAt,
			ValidateQuery: false,
		}
		if err := c.doJSON(ctx, http.MethodPost, endpoint, req, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Issues...)
		startAt += len(page.Issues)
		if len(page.Issues) == 0 || startAt >= page.Total {
			return all, nil
		}
	}
}

// plainIssueKeyRE matches keys that can be written in JQL without quotes.
var plainIssueKeyRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[0-9]+$`)

// jqlStringEscaper escapes characters that are special inside a quoted JQL string.
var jqlStringEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// buildKeyJQL builds a "key in (...)" clause. Keys that are not plain issue keys
// are quoted and escaped so that they cannot change the structure of the query.
func buildKeyJQL(keys []string) string {
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if plainIssueKeyRE.MatchString(k) {
			parts = append(parts, k)
			continue
		}
		parts = append(parts, `"`+jqlStringEscaper.Replace(k)+`"`)
	}
	return "key in (" + strings.Join(parts, ",") + ")"
}

// isSearchFallbackError reports whether a search failure should switch to
// per-issue requests. 400, 404 and 405 mean the search endpoint rejected the
// query or is unavailable. Authentication and server errors are not fallback cases.
func isSearchFallbackError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed:
		return true
	}
	return false
}

// fetchStatusesIndividually resolves keys with GET requests, running at most
// statusFallbackWorkers requests at a time. The first error cancels the remaining work.
func (c *Client) fetchStatusesIndividually(ctx context.Context, keys []string, out map[string]IssueStatus) error {
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make([]IssueStatus, len(keys))
	sem := make(chan struct{}, statusFallbackWorkers)
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for i, key := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-workCtx.Done():
				return
			}
			defer func() { <-sem }()

			status, err := c.GetIssueStatus(workCtx, key)
			if err != nil {
				errOnce.Do(func() {
					firstErr = err
					cancel()
				})
				return
			}
			results[i] = status
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, key := range keys {
		out[key] = results[i]
	}
	return nil
}

// defaultIssueKeyRE matches Jira-style keys such as NAV-12345 in free text.
var defaultIssueKeyRE = regexp.MustCompile(`(?i)\b([A-Z][A-Z0-9]{1,9}-\d+)\b`)

// nonIssuePrefixes are technical identifiers (encodings, hashes, protocols,
// code pages) that match defaultIssueKeyRE but are not Jira project keys.
var nonIssuePrefixes = map[string]bool{
	"UTF":   true,
	"SHA":   true,
	"MD":    true,
	"ISO":   true,
	"CP":    true,
	"WIN":   true,
	"RFC":   true,
	"HTTP":  true,
	"HTTPS": true,
	"TLS":   true,
	"SSL":   true,
	"AES":   true,
	"RSA":   true,
	"SQL":   true,
	"NAV10": true,
	"CU":    true,
}

// ExtractIssueKeys returns the unique upper-cased issue keys found in text, in
// order of first appearance. When customPattern is nil, the built-in pattern is
// used and technical prefixes such as UTF-8 or SHA-256 are skipped. When
// customPattern is set, the first capturing group is used if it matched,
// otherwise the whole match. No denylist is applied to custom patterns.
func ExtractIssueKeys(text string, customPattern *regexp.Regexp) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	add := func(candidate string) {
		key := strings.ToUpper(candidate)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, key)
	}

	if customPattern != nil {
		for _, m := range customPattern.FindAllStringSubmatch(text, -1) {
			candidate := m[0]
			if len(m) > 1 && m[1] != "" {
				candidate = m[1]
			}
			add(candidate)
		}
		return out
	}

	for _, m := range defaultIssueKeyRE.FindAllStringSubmatch(text, -1) {
		key := m[1]
		prefix := key[:strings.IndexByte(key, '-')]
		if nonIssuePrefixes[strings.ToUpper(prefix)] {
			continue
		}
		add(key)
	}
	return out
}
