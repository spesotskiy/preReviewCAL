package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// CreateMergeRequestRequest is the payload for POST /projects/:id/merge_requests.
type CreateMergeRequestRequest struct {
	SourceBranch       string `json:"source_branch"`
	TargetBranch       string `json:"target_branch"`
	Title              string `json:"title"`
	Description        string `json:"description,omitempty"`
	RemoveSourceBranch bool   `json:"remove_source_branch,omitempty"`
}

// UpdateMergeRequestRequest is the payload for PUT /projects/:id/merge_requests/:iid.
type UpdateMergeRequestRequest struct {
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
}

func (c *Client) projectMRsPath(projectID string) string {
	return fmt.Sprintf("%s/projects/%s/merge_requests", c.apiBaseURL, url.PathEscape(projectID))
}

// FindOpenMergeRequest returns the first open MR matching sourceBranch and
// targetBranch, or nil when none exists.
func (c *Client) FindOpenMergeRequest(ctx context.Context, projectID, sourceBranch, targetBranch string) (*MergeRequest, error) {
	q := url.Values{}
	q.Set("state", "opened")
	q.Set("source_branch", sourceBranch)
	if strings.TrimSpace(targetBranch) != "" {
		q.Set("target_branch", targetBranch)
	}
	q.Set("per_page", "5")
	endpoint := c.projectMRsPath(projectID) + "?" + q.Encode()
	var list []MergeRequest
	if _, err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	mr := list[0]
	return &mr, nil
}

// CreateMergeRequest creates a new GitLab Merge Request.
func (c *Client) CreateMergeRequest(ctx context.Context, projectID string, req CreateMergeRequestRequest) (*MergeRequest, error) {
	var mr MergeRequest
	if _, err := c.doJSON(ctx, http.MethodPost, c.projectMRsPath(projectID), req, &mr); err != nil {
		return nil, err
	}
	return &mr, nil
}

// UpdateMergeRequest updates an existing GitLab Merge Request by IID.
func (c *Client) UpdateMergeRequest(ctx context.Context, projectID string, mrIID int, req UpdateMergeRequestRequest) (*MergeRequest, error) {
	var mr MergeRequest
	if _, err := c.doJSON(ctx, http.MethodPut, c.mrPath(projectID, mrIID, ""), req, &mr); err != nil {
		return nil, err
	}
	return &mr, nil
}

// ParseRemoteURL extracts the GitLab server base URL and project path
// (namespace/project) from an HTTP(S) or SSH Git remote URL.
// Credentials embedded in HTTP URLs are stripped. For SSH remotes, baseURL
// defaults to https://<host> (without the SSH port).
func ParseRemoteURL(remoteURL string) (baseURL, projectPath string, ok bool) {
	raw := strings.TrimSpace(remoteURL)
	if raw == "" {
		return "", "", false
	}

	// SCP-like SSH syntax: git@gitlab.example.com:group/sub/repo.git
	if !strings.Contains(raw, "://") {
		at := strings.IndexByte(raw, '@')
		colon := strings.IndexByte(raw, ':')
		if at > 0 && colon > at+1 {
			host := strings.TrimSpace(raw[at+1 : colon])
			pathPart := strings.Trim(strings.TrimSuffix(strings.TrimSpace(raw[colon+1:]), ".git"), "/")
			if host != "" && pathPart != "" && strings.Contains(pathPart, "/") {
				return "https://" + host, pathPart, true
			}
		}
		return "", "", false
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	pathPart := strings.Trim(strings.TrimSuffix(u.Path, ".git"), "/")
	if pathPart == "" || !strings.Contains(pathPart, "/") {
		return "", "", false
	}

	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return strings.ToLower(u.Scheme) + "://" + u.Host, pathPart, true
	case "ssh", "git+ssh":
		host := u.Hostname()
		if host == "" {
			return "", "", false
		}
		return "https://" + host, pathPart, true
	default:
		return "", "", false
	}
}
