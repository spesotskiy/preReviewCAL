package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"prereviewcal/internal/gitlab"
)

const (
	// RequestGitLabMRPreview generates the MR title (from Jira + databaseAlias)
	// and Variant A C/AL change summary without calling GitLab.
	RequestGitLabMRPreview = "prereviewcal/gitlabMrPreview"
	// RequestGitLabMRCreate creates (or updates) a GitLab Merge Request via API.
	RequestGitLabMRCreate = "prereviewcal/gitlabMrCreate"
)

// GitLabMRPreviewParams are the parameters of RequestGitLabMRPreview.
type GitLabMRPreviewParams struct {
	WorkspaceURI string `json:"workspaceUri,omitempty"`
	BaseRef      string `json:"baseRef,omitempty"`
	AutoBase     bool   `json:"autoBase,omitempty"`
	TargetBranch string `json:"targetBranch,omitempty"`
	Draft        bool   `json:"draft,omitempty"`
}

// GitLabMRCreateParams are the parameters of RequestGitLabMRCreate.
type GitLabMRCreateParams struct {
	WorkspaceURI       string `json:"workspaceUri,omitempty"`
	BaseRef            string `json:"baseRef,omitempty"`
	AutoBase           bool   `json:"autoBase,omitempty"`
	TargetBranch       string `json:"targetBranch,omitempty"`
	Title              string `json:"title,omitempty"`
	Description        string `json:"description,omitempty"`
	Draft              bool   `json:"draft,omitempty"`
	UpdateExisting     bool   `json:"updateExisting,omitempty"`
	Push               bool   `json:"push,omitempty"`
	RemoveSourceBranch bool   `json:"removeSourceBranch,omitempty"`
}

// GitLabMRCreateResult is returned by RequestGitLabMRCreate.
type GitLabMRCreateResult struct {
	IID     int    `json:"iid"`
	Title   string `json:"title"`
	WebURL  string `json:"webUrl"`
	Updated bool   `json:"updated"`
}

func (s *Server) registerGitLabMR() {
	s.HandleRequest(RequestGitLabMRPreview, s.handleGitLabMRPreview)
	s.HandleRequest(RequestGitLabMRCreate, s.handleGitLabMRCreate)
}

func (s *Server) handleGitLabMRPreview(ctx context.Context, params json.RawMessage) (any, error) {
	var p GitLabMRPreviewParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}
	prep, err := gitlab.PrepareMR(ctx, gitlab.PrepareMRParams{
		RepoDir:      root,
		Config:       cfg,
		BaseRef:      p.BaseRef,
		AutoBase:     p.AutoBase,
		TargetBranch: p.TargetBranch,
		Draft:        p.Draft,
		Language:     cfg.LanguageValue(),
	})
	if err != nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}
	return prep, nil
}

func (s *Server) handleGitLabMRCreate(ctx context.Context, params json.RawMessage) (any, error) {
	var p GitLabMRCreateParams
	if err := decodeNavSyncParams(params, &p); err != nil {
		return nil, err
	}
	root, cfg, err := s.navSyncWorkspace(p.WorkspaceURI)
	if err != nil {
		return nil, err
	}
	prepParams := gitlab.PrepareMRParams{
		RepoDir:      root,
		Config:       cfg,
		BaseRef:      p.BaseRef,
		AutoBase:     p.AutoBase,
		TargetBranch: p.TargetBranch,
		Title:        strings.TrimSpace(p.Title),
		Draft:        p.Draft,
		Language:     cfg.LanguageValue(),
	}
	prep, err := gitlab.PrepareMR(ctx, prepParams)
	if err != nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}
	res, err := gitlab.PublishMR(ctx, prepParams, prep, gitlab.PublishMROptions{
		UpdateExisting:      p.UpdateExisting,
		Push:                p.Push,
		RemoveSourceBranch:  p.RemoveSourceBranch,
		TitleOverride:       strings.TrimSpace(p.Title),
		DescriptionOverride: p.Description,
		Draft:               p.Draft,
	})
	if err != nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: err.Error()}
	}
	if res == nil || res.MR == nil {
		return nil, &ResponseError{Code: CodeInternalError, Message: fmt.Sprintf("gitlab returned empty merge request response")}
	}
	return GitLabMRCreateResult{
		IID:     res.MR.IID,
		Title:   res.MR.Title,
		WebURL:  res.MR.WebURL,
		Updated: res.Updated,
	}, nil
}
