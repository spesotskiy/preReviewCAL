package gitlab

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to the GitLab REST API v4 using a Project or Personal Access Token.
type Client struct {
	apiBaseURL string
	token      string
	httpClient *http.Client
	maxRetries int
	retryDelay time.Duration
	sleep      func(context.Context, time.Duration) error
}

// ClientOptions configures a GitLab API client.
type ClientOptions struct {
	BaseURL            string // e.g. "https://gitlab.example.com" or "https://gitlab.example.com/api/v4"
	Token              string // Project Access Token or Personal Access Token with `api` scope
	InsecureSkipVerify bool
	Timeout            time.Duration
	HTTPClient         *http.Client // optional override for tests
	MaxRetries         int
	RetryBaseDelay     time.Duration
	Sleep              func(context.Context, time.Duration) error
}

// APIError represents a non-2xx HTTP response from GitLab.
type APIError struct {
	Method     string
	URL        string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gitlab API %s %s returned HTTP %d: %s", e.Method, e.URL, e.StatusCode, strings.TrimSpace(e.Body))
}

// NewClient constructs a GitLab API v4 client.
func NewClient(opts ClientOptions) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("gitlab base URL is required")
	}
	if !strings.HasSuffix(base, "/api/v4") {
		base += "/api/v4"
	}
	if strings.TrimSpace(opts.Token) == "" {
		return nil, fmt.Errorf("gitlab API token is required (set GITLAB_TOKEN / PREREVIEWCAL_GITLAB_TOKEN or --token)")
	}
	hc := opts.HTTPClient
	if hc == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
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
	maxRetries := opts.MaxRetries
	if maxRetries == 0 {
		maxRetries = 3
	} else if maxRetries < 0 {
		maxRetries = 0
	}
	retryDelay := opts.RetryBaseDelay
	if retryDelay <= 0 {
		retryDelay = 500 * time.Millisecond
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = contextSleep
	}
	return &Client{
		apiBaseURL: base,
		token:      strings.TrimSpace(opts.Token),
		httpClient: hc,
		maxRetries: maxRetries,
		retryDelay: retryDelay,
		sleep:      sleep,
	}, nil
}

// DiffRefs identifies the three SHAs GitLab requires for inline MR diff positions.
type DiffRefs struct {
	BaseSHA  string `json:"base_sha"`
	HeadSHA  string `json:"head_sha"`
	StartSHA string `json:"start_sha"`
}

// MergeRequest holds the subset of MR metadata needed for review publishing.
type MergeRequest struct {
	IID          int      `json:"iid"`
	Title        string   `json:"title"`
	TargetBranch string   `json:"target_branch"`
	SourceBranch string   `json:"source_branch"`
	SHA          string   `json:"sha"`
	WebURL       string   `json:"web_url"`
	DiffRefs     DiffRefs `json:"diff_refs"`
}

// MRDiff represents a single file diff returned by GET /merge_requests/:iid/diffs.
type MRDiff struct {
	OldPath     string `json:"old_path"`
	NewPath     string `json:"new_path"`
	NewFile     bool   `json:"new_file"`
	RenamedFile bool   `json:"renamed_file"`
	DeletedFile bool   `json:"deleted_file"`
	Diff        string `json:"diff"`
}

// Note represents a GitLab MR note or discussion note.
type Note struct {
	ID         int           `json:"id"`
	Body       string        `json:"body"`
	System     bool          `json:"system"`
	Resolvable bool          `json:"resolvable"`
	Resolved   bool          `json:"resolved"`
	Position   *NotePosition `json:"position,omitempty"`
}

// NotePosition describes a diff line position for inline MR discussions.
type NotePosition struct {
	BaseSHA      string `json:"base_sha"`
	StartSHA     string `json:"start_sha"`
	HeadSHA      string `json:"head_sha"`
	PositionType string `json:"position_type"`
	OldPath      string `json:"old_path,omitempty"`
	NewPath      string `json:"new_path"`
	OldLine      int    `json:"old_line,omitempty"`
	NewLine      int    `json:"new_line,omitempty"`
}

// DraftNote represents an unpublished MR draft note owned by the authenticated user.
type DraftNote struct {
	ID       int           `json:"id"`
	Note     string        `json:"note"`
	Position *NotePosition `json:"position,omitempty"`
}

// Discussion represents a thread on a Merge Request.
type Discussion struct {
	ID             string `json:"id"`
	IndividualNote bool   `json:"individual_note"`
	Notes          []Note `json:"notes"`
}

func (c *Client) mrPath(projectID string, mrIID int, suffix string) string {
	return fmt.Sprintf("%s/projects/%s/merge_requests/%d%s", c.apiBaseURL, url.PathEscape(projectID), mrIID, suffix)
}

func (c *Client) doJSON(ctx context.Context, method, rawURL string, reqBody any, out any) (http.Header, error) {
	var bodyBytes []byte
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return nil, fmt.Errorf("marshal request: %w", err)
		}
		bodyBytes = b
	}
	for attempt := 0; ; attempt++ {
		var reqBodyReader io.Reader
		if bodyBytes != nil {
			reqBodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, reqBodyReader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("PRIVATE-TOKEN", c.token)
		req.Header.Set("Accept", "application/json")
		if reqBody != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			if method == http.MethodGet && attempt < c.maxRetries && ctx.Err() == nil {
				if sleepErr := c.sleep(ctx, c.retryDelay*time.Duration(1<<attempt)); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, err
		}
		respBytes, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			if method == http.MethodGet && attempt < c.maxRetries && ctx.Err() == nil {
				if sleepErr := c.sleep(ctx, c.retryDelay*time.Duration(1<<attempt)); sleepErr != nil {
					return resp.Header, sleepErr
				}
				continue
			}
			return resp.Header, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			apiErr := &APIError{Method: method, URL: rawURL, StatusCode: resp.StatusCode, Body: string(respBytes)}
			if method == http.MethodGet && attempt < c.maxRetries && retryableStatus(resp.StatusCode) && ctx.Err() == nil {
				delay := c.retryDelay * time.Duration(1<<attempt)
				if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
					if seconds, parseErr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); parseErr == nil && seconds >= 0 {
						after := time.Duration(seconds) * time.Second
						if after > 10*time.Second {
							after = 10 * time.Second
						}
						if after > delay {
							delay = after
						}
					}
				}
				if sleepErr := c.sleep(ctx, delay); sleepErr != nil {
					return resp.Header, sleepErr
				}
				continue
			}
			return resp.Header, apiErr
		}
		if out != nil && len(respBytes) > 0 {
			if err := json.Unmarshal(respBytes, out); err != nil {
				return resp.Header, fmt.Errorf("decode response from %s %s: %w", method, rawURL, err)
			}
		}
		return resp.Header, nil
	}
}

func retryableStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func contextSleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// GetMergeRequest fetches MR metadata including diff_refs.
func (c *Client) GetMergeRequest(ctx context.Context, projectID string, mrIID int) (*MergeRequest, error) {
	var mr MergeRequest
	if _, err := c.doJSON(ctx, http.MethodGet, c.mrPath(projectID, mrIID, ""), nil, &mr); err != nil {
		return nil, err
	}
	return &mr, nil
}

// ListMergeRequestDiffs fetches all diff entries for the MR across all pages.
func (c *Client) ListMergeRequestDiffs(ctx context.Context, projectID string, mrIID int) ([]MRDiff, error) {
	var all []MRDiff
	page := 1
	for {
		u := fmt.Sprintf("%s?per_page=100&page=%d", c.mrPath(projectID, mrIID, "/diffs"), page)
		var batch []MRDiff
		hdr, err := c.doJSON(ctx, http.MethodGet, u, nil, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		nextPage := nextPageNumber(hdr, len(batch))
		if nextPage == 0 {
			break
		}
		page = nextPage
	}
	return all, nil
}

// ListDiscussions fetches all discussion threads on the MR across all pages.
func (c *Client) ListDiscussions(ctx context.Context, projectID string, mrIID int) ([]Discussion, error) {
	var all []Discussion
	page := 1
	for {
		u := fmt.Sprintf("%s?per_page=100&page=%d", c.mrPath(projectID, mrIID, "/discussions"), page)
		var batch []Discussion
		hdr, err := c.doJSON(ctx, http.MethodGet, u, nil, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		nextPage := nextPageNumber(hdr, len(batch))
		if nextPage == 0 {
			break
		}
		page = nextPage
	}
	return all, nil
}

// CreateInlineDiscussion creates a new diff-anchored discussion thread on the MR.
func (c *Client) CreateInlineDiscussion(ctx context.Context, projectID string, mrIID int, body string, pos NotePosition) (*Discussion, error) {
	payload := struct {
		Body     string       `json:"body"`
		Position NotePosition `json:"position"`
	}{
		Body:     body,
		Position: pos,
	}
	var disc Discussion
	if _, err := c.doJSON(ctx, http.MethodPost, c.mrPath(projectID, mrIID, "/discussions"), payload, &disc); err != nil {
		return nil, err
	}
	return &disc, nil
}

// ResolveDiscussion marks a discussion thread as resolved (or unresolved).
func (c *Client) ResolveDiscussion(ctx context.Context, projectID string, mrIID int, discussionID string, resolved bool) error {
	payload := struct {
		Resolved bool `json:"resolved"`
	}{Resolved: resolved}
	u := c.mrPath(projectID, mrIID, "/discussions/"+url.PathEscape(discussionID))
	_, err := c.doJSON(ctx, http.MethodPut, u, payload, nil)
	return err
}

// UpdateDiscussionNote updates the body of a single note inside a discussion thread.
func (c *Client) UpdateDiscussionNote(ctx context.Context, projectID string, mrIID int, discussionID string, noteID int, body string) (*Note, error) {
	payload := struct {
		Body string `json:"body"`
	}{Body: body}
	var note Note
	u := fmt.Sprintf("%s/discussions/%s/notes/%d", c.mrPath(projectID, mrIID, ""), url.PathEscape(discussionID), noteID)
	if _, err := c.doJSON(ctx, http.MethodPut, u, payload, &note); err != nil {
		return nil, err
	}
	return &note, nil
}

// DeleteDiscussionNote deletes a single note inside a discussion thread.
func (c *Client) DeleteDiscussionNote(ctx context.Context, projectID string, mrIID int, discussionID string, noteID int) error {
	u := fmt.Sprintf("%s/discussions/%s/notes/%d", c.mrPath(projectID, mrIID, ""), url.PathEscape(discussionID), noteID)
	_, err := c.doJSON(ctx, http.MethodDelete, u, nil, nil)
	return err
}

// ListNotes fetches all non-system comments on the MR across all pages.
func (c *Client) ListNotes(ctx context.Context, projectID string, mrIID int) ([]Note, error) {
	var all []Note
	page := 1
	for {
		u := fmt.Sprintf("%s?per_page=100&page=%d&activity_filter=only_comments", c.mrPath(projectID, mrIID, "/notes"), page)
		var batch []Note
		hdr, err := c.doJSON(ctx, http.MethodGet, u, nil, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		nextPage := nextPageNumber(hdr, len(batch))
		if nextPage == 0 {
			break
		}
		page = nextPage
	}
	return all, nil
}

// CreateNote creates a top-level comment on the MR.
func (c *Client) CreateNote(ctx context.Context, projectID string, mrIID int, body string) (*Note, error) {
	payload := struct {
		Body string `json:"body"`
	}{Body: body}
	var note Note
	if _, err := c.doJSON(ctx, http.MethodPost, c.mrPath(projectID, mrIID, "/notes"), payload, &note); err != nil {
		return nil, err
	}
	return &note, nil
}

// UpdateNote updates an existing top-level MR comment in place.
func (c *Client) UpdateNote(ctx context.Context, projectID string, mrIID int, noteID int, body string) (*Note, error) {
	payload := struct {
		Body string `json:"body"`
	}{Body: body}
	var note Note
	u := fmt.Sprintf("%s/notes/%d", c.mrPath(projectID, mrIID, ""), noteID)
	if _, err := c.doJSON(ctx, http.MethodPut, u, payload, &note); err != nil {
		return nil, err
	}
	return &note, nil
}

// ListDraftNotes fetches all draft notes pending for the MR across all pages.
func (c *Client) ListDraftNotes(ctx context.Context, projectID string, mrIID int) ([]DraftNote, error) {
	var all []DraftNote
	page := 1
	for {
		u := fmt.Sprintf("%s?per_page=100&page=%d", c.mrPath(projectID, mrIID, "/draft_notes"), page)
		var batch []DraftNote
		hdr, err := c.doJSON(ctx, http.MethodGet, u, nil, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		nextPage := nextPageNumber(hdr, len(batch))
		if nextPage == 0 {
			break
		}
		page = nextPage
	}
	return all, nil
}

// CreateDraftNote stages a new unpublished draft note on the MR. When pos is nil
// the draft note is created as a pending top-level comment without a diff anchor.
func (c *Client) CreateDraftNote(ctx context.Context, projectID string, mrIID int, body string, pos *NotePosition) (*DraftNote, error) {
	payload := struct {
		Note     string        `json:"note"`
		Position *NotePosition `json:"position,omitempty"`
	}{
		Note:     body,
		Position: pos,
	}
	var draft DraftNote
	if _, err := c.doJSON(ctx, http.MethodPost, c.mrPath(projectID, mrIID, "/draft_notes"), payload, &draft); err != nil {
		return nil, err
	}
	return &draft, nil
}

// DeleteDraftNote discards a single draft note owned by the authenticated user.
func (c *Client) DeleteDraftNote(ctx context.Context, projectID string, mrIID int, draftID int) error {
	u := fmt.Sprintf("%s/draft_notes/%d", c.mrPath(projectID, mrIID, ""), draftID)
	_, err := c.doJSON(ctx, http.MethodDelete, u, nil, nil)
	return err
}

// BulkPublishDraftNotes publishes all pending draft notes on the MR in one call,
// materializing them as regular notes and discussions (GitLab answers 204 No Content).
func (c *Client) BulkPublishDraftNotes(ctx context.Context, projectID string, mrIID int) error {
	_, err := c.doJSON(ctx, http.MethodPost, c.mrPath(projectID, mrIID, "/draft_notes/bulk_publish"), nil, nil)
	return err
}

// Publish only inline drafts. The "note" parameter creates a second MR comment.
func (c *Client) publishDraftIDs(ctx context.Context, projectID string, mrIID int, ids []int) error {
	payload := struct {
		IDs []int `json:"ids"`
	}{IDs: ids}
	_, err := c.doJSON(ctx, http.MethodPost, c.mrPath(projectID, mrIID, "/draft_notes/bulk_publish"), payload, nil)
	return err
}

// CreateDiscussion creates a new top-level resolvable discussion thread on the MR
// (no diff position, so GitLab renders it with a Resolve button).
func (c *Client) CreateDiscussion(ctx context.Context, projectID string, mrIID int, body string) (*Discussion, error) {
	payload := struct {
		Body string `json:"body"`
	}{Body: body}
	var disc Discussion
	if _, err := c.doJSON(ctx, http.MethodPost, c.mrPath(projectID, mrIID, "/discussions"), payload, &disc); err != nil {
		return nil, err
	}
	return &disc, nil
}

func nextPageNumber(hdr http.Header, batchLen int) int {
	if batchLen == 0 {
		return 0
	}
	raw := strings.TrimSpace(hdr.Get("X-Next-Page"))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
