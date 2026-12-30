package gitlab

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"

	"ripside/internal/config"
	"ripside/internal/gitdiff"
	"ripside/internal/jira"
	"ripside/internal/mrdesc"
)

// PrepareMRParams configures local MR preparation (branch resolution, diff
// analysis, Jira title lookup, and GitLab endpoint detection).
type PrepareMRParams struct {
	RepoDir          string
	Config           *config.Config
	SourceBranch     string
	TargetBranch     string
	BaseRef          string
	AutoBase         bool
	Title            string
	Draft            bool
	Language         string
	GitLabURL        string
	ProjectID        string
	GitLabToken      string
	GitLabInsecure   bool
	JiraURL          string
	JiraToken        string
	JiraInsecure     bool
	SkipJira         bool
	GitLabHTTPClient *http.Client
	JiraHTTPClient   *http.Client
}

// PreparedMR holds the generated MR title, Markdown description, branch refs,
// resolved GitLab target, and any non-fatal warnings.
type PreparedMR struct {
	SourceBranch      string   `json:"sourceBranch"`
	TargetBranch      string   `json:"targetBranch"`
	BaseRef           string   `json:"baseRef"`
	Title             string   `json:"title"`
	Description       string   `json:"description"`
	IssueKey          string   `json:"issueKey,omitempty"`
	TitleFromJira     bool     `json:"titleFromJira"`
	ObjectCount       int      `json:"objectCount"`
	OtherFileCount    int      `json:"otherFileCount"`
	PublicChangeCount int      `json:"publicChangeCount"`
	GitLabURL         string   `json:"gitlabUrl,omitempty"`
	ProjectID         string   `json:"projectId,omitempty"`
	Warnings          []string `json:"warnings,omitempty"`
}

// PublishMROptions controls MR creation or update via the GitLab REST API.
type PublishMROptions struct {
	UpdateExisting     bool
	Push               bool
	RemoveSourceBranch bool
	TitleOverride      string
	DescriptionOverride string
	Draft              bool
}

// PublishMRResult is returned after creating or updating an MR in GitLab.
type PublishMRResult struct {
	MR      *MergeRequest `json:"mr"`
	Updated bool          `json:"updated"`
}

// PrepareMR collects branch changes against the target branch, renders the
// Variant A C/AL description, resolves the MR title via Jira (with soft
// fallback to the branch name), and resolves GitLab connection metadata.
func PrepareMR(ctx context.Context, p PrepareMRParams) (*PreparedMR, error) {
	cfg := p.Config
	if cfg == nil {
		cfg = config.Default()
	}
	repoDir := strings.TrimSpace(p.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	root, err := gitdiff.RepoRoot(repoDir)
	if err != nil {
		return nil, err
	}

	sourceBranch := strings.TrimSpace(p.SourceBranch)
	if sourceBranch == "" {
		out, gitErr := runGitCmd(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
		if gitErr != nil {
			return nil, fmt.Errorf("resolve current branch: %w", gitErr)
		}
		sourceBranch = strings.TrimSpace(string(out))
		if sourceBranch == "" || sourceBranch == "HEAD" {
			return nil, fmt.Errorf("detached HEAD: checkout a branch or pass --source")
		}
	}
	sourceBranch = jira.NormalizeBranchName(sourceBranch)

	baseRef, targetBranch, err := resolveMRBaseAndTarget(ctx, root, cfg, p)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(sourceBranch, targetBranch) {
		return nil, fmt.Errorf("source branch %q matches target branch %q", sourceBranch, targetBranch)
	}

	var warnings []string
	if dirty, dirtyErr := hasDirtyWorktree(ctx, root); dirtyErr == nil && dirty {
		warnings = append(warnings, "working tree has uncommitted changes (MR description reflects committed HEAD)")
	}

	entries, err := mrdesc.CollectGitChanges(ctx, root, baseRef, "HEAD", cfg.FileNaming)
	if err != nil {
		return nil, err
	}
	summary := mrdesc.Build(entries)

	lang := strings.TrimSpace(p.Language)
	if lang == "" {
		lang = cfg.LanguageValue()
	}
	description := mrdesc.RenderMarkdown(summary, lang)

	pubCount := 0
	for _, o := range summary.Objects {
		pubCount += o.PublicCount
	}

	var title string
	var issueKey string
	var fromJira bool
	if explicitTitle := strings.TrimSpace(p.Title); explicitTitle != "" {
		title = explicitTitle
		issueKey = jira.ExtractIssueKey(sourceBranch)
	} else {
		jiraURL := firstNonEmptyStr(p.JiraURL, os.Getenv("JIRA_URL"), cfg.Jira.BaseURL)
		jiraToken := firstNonEmptyStr(p.JiraToken, os.Getenv("JIRA_TOKEN"))
		tr := jira.ResolveMRTitle(ctx, jira.TitleResolveOptions{
			Branch:        sourceBranch,
			DatabaseAlias: cfg.NavSync.DatabaseAlias,
			BaseURL:       jiraURL,
			Token:         jiraToken,
			Insecure:      p.JiraInsecure || cfg.Jira.Insecure,
			SkipJira:      p.SkipJira,
			HTTPClient:    p.JiraHTTPClient,
		})
		title = tr.Title
		issueKey = tr.IssueKey
		fromJira = tr.FromJira
		if tr.Warning != "" {
			warnings = append(warnings, tr.Warning)
		}
	}
	title = jira.ApplyDraftPrefix(title, p.Draft)

	glURL, glProject := resolveGitLabTarget(ctx, root, cfg, p)

	return &PreparedMR{
		SourceBranch:      sourceBranch,
		TargetBranch:      targetBranch,
		BaseRef:           baseRef,
		Title:             title,
		Description:       description,
		IssueKey:          issueKey,
		TitleFromJira:     fromJira,
		ObjectCount:       len(summary.Objects),
		OtherFileCount:    len(summary.OtherFiles),
		PublicChangeCount: pubCount,
		GitLabURL:         glURL,
		ProjectID:         glProject,
		Warnings:          warnings,
	}, nil
}

// PublishMR creates (or updates when UpdateExisting is true) a GitLab Merge
// Request using the REST API v4.
func PublishMR(ctx context.Context, p PrepareMRParams, prep *PreparedMR, opts PublishMROptions) (*PublishMRResult, error) {
	if prep == nil {
		return nil, fmt.Errorf("prepared MR is required")
	}
	cfg := p.Config
	if cfg == nil {
		cfg = config.Default()
	}

	if opts.Push {
		repoDir := strings.TrimSpace(p.RepoDir)
		if repoDir == "" {
			repoDir = "."
		}
		root, err := gitdiff.RepoRoot(repoDir)
		if err != nil {
			return nil, err
		}
		if _, err := runGitCmd(ctx, root, "push", "-u", "origin", prep.SourceBranch); err != nil {
			return nil, fmt.Errorf("git push origin %s failed: %w", prep.SourceBranch, err)
		}
	}

	glURL := firstNonEmptyStr(prep.GitLabURL, p.GitLabURL, config.Getenv("RIPSIDE_GITLAB_URL", "PREREVIEWCAL_GITLAB_URL"), os.Getenv("CI_API_V4_URL"), os.Getenv("CI_SERVER_URL"), cfg.GitLab.BaseURL)
	glProject := firstNonEmptyStr(prep.ProjectID, p.ProjectID, os.Getenv("CI_PROJECT_ID"), cfg.GitLab.ProjectID)
	glToken := firstNonEmptyStr(p.GitLabToken, os.Getenv("GITLAB_TOKEN"))

	if glURL == "" {
		return nil, fmt.Errorf("gitlab URL is required (configure gitlab.baseUrl, set origin remote, or pass --gitlab-url)")
	}
	if glProject == "" {
		return nil, fmt.Errorf("gitlab project ID or path is required (configure gitlab.projectId, set origin remote, or pass --project-id)")
	}
	if glToken == "" {
		return nil, fmt.Errorf("gitlab API token is required (set GITLAB_TOKEN or --token)")
	}
	client, err := NewClient(ClientOptions{
		BaseURL:            glURL,
		Token:              glToken,
		InsecureSkipVerify: p.GitLabInsecure || cfg.GitLab.Insecure,
		HTTPClient:         p.GitLabHTTPClient,
	})
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(opts.TitleOverride)
	if title == "" {
		title = prep.Title
	}
	title = jira.ApplyDraftPrefix(title, opts.Draft)

	desc := prep.Description
	if opts.DescriptionOverride != "" {
		desc = opts.DescriptionOverride
	}

	if opts.UpdateExisting {
		existing, err := client.FindOpenMergeRequest(ctx, glProject, prep.SourceBranch, prep.TargetBranch)
		if err != nil {
			return nil, fmt.Errorf("lookup existing MR: %w", err)
		}
		if existing != nil {
			updated, err := client.UpdateMergeRequest(ctx, glProject, existing.IID, UpdateMergeRequestRequest{
				Title:       title,
				Description: desc,
			})
			if err != nil {
				return nil, fmt.Errorf("update MR !%d: %w", existing.IID, err)
			}
			return &PublishMRResult{MR: updated, Updated: true}, nil
		}
	}

	created, err := client.CreateMergeRequest(ctx, glProject, CreateMergeRequestRequest{
		SourceBranch:       prep.SourceBranch,
		TargetBranch:       prep.TargetBranch,
		Title:              title,
		Description:        desc,
		RemoveSourceBranch: opts.RemoveSourceBranch,
	})
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
			return nil, fmt.Errorf("an open merge request for %s -> %s already exists (pass --update to update it): %w",
				prep.SourceBranch, prep.TargetBranch, err)
		}
		return nil, fmt.Errorf("create merge request: %w", err)
	}
	return &PublishMRResult{MR: created, Updated: false}, nil
}

func resolveMRBaseAndTarget(ctx context.Context, root string, cfg *config.Config, p PrepareMRParams) (baseRef, targetBranch string, err error) {
	chosen := strings.TrimSpace(p.BaseRef)
	explicitTarget := strings.TrimSpace(p.TargetBranch)
	if chosen == "" && explicitTarget != "" {
		chosen = explicitTarget
	}
	if chosen == "" && !p.AutoBase {
		chosen = strings.TrimSpace(cfg.NavSync.EffectiveBaseRef())
	}
	if chosen == "" {
		refs, listErr := gitdiff.ListNavBaseRefs(ctx, root)
		if listErr != nil {
			return "", "", fmt.Errorf("detect base branch: %w", listErr)
		}
		if refs.AutoRef == "" {
			return "", "", fmt.Errorf("cannot auto-detect target branch; pass --target <branch> or configure navSync.baseRef")
		}
		chosen = refs.AutoRef
	}

	// Verify the ref exists; if a bare branch name like "master" was passed and
	// only "origin/master" exists locally, use "origin/master" for git diff.
	baseRef = chosen
	if !gitRefExists(ctx, root, baseRef) {
		if !strings.HasPrefix(baseRef, "origin/") && gitRefExists(ctx, root, "origin/"+baseRef) {
			baseRef = "origin/" + baseRef
		} else {
			return "", "", fmt.Errorf("base git ref %q not found", chosen)
		}
	}

	targetBranch = explicitTarget
	if targetBranch == "" {
		targetBranch = stripRemotePrefix(chosen)
	} else {
		targetBranch = stripRemotePrefix(targetBranch)
	}
	return baseRef, targetBranch, nil
}

func stripRemotePrefix(ref string) string {
	r := strings.TrimSpace(ref)
	r = strings.TrimPrefix(r, "refs/heads/")
	if tail, ok := strings.CutPrefix(r, "refs/remotes/"); ok {
		if _, branch, ok := strings.Cut(tail, "/"); ok && branch != "" {
			return branch
		}
	}
	if tail, ok := strings.CutPrefix(r, "origin/"); ok && tail != "" {
		return tail
	}
	return r
}

// ResolveGitLabTarget resolves the GitLab base URL and project ID/path from
// explicit overrides, environment variables, config, and git remote origin.
func ResolveGitLabTarget(ctx context.Context, repoDir string, cfg *config.Config, gitlabURL, projectID string) (glURL, glProject string) {
	if cfg == nil {
		cfg = config.Default()
	}
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	root := dir
	if r, err := gitdiff.RepoRoot(dir); err == nil {
		root = r
	}
	return resolveGitLabTarget(ctx, root, cfg, PrepareMRParams{
		GitLabURL: gitlabURL,
		ProjectID: projectID,
	})
}

func resolveGitLabTarget(ctx context.Context, root string, cfg *config.Config, p PrepareMRParams) (glURL, glProject string) {
	var remoteURL, remoteProject string
	if out, err := runGitCmd(ctx, root, "remote", "get-url", "origin"); err == nil {
		if u, proj, ok := ParseRemoteURL(string(out)); ok {
			remoteURL = u
			remoteProject = proj
		}
	}
	glURL = firstNonEmptyStr(
		p.GitLabURL,
		config.Getenv("RIPSIDE_GITLAB_URL", "PREREVIEWCAL_GITLAB_URL"),
		os.Getenv("CI_API_V4_URL"),
		os.Getenv("CI_SERVER_URL"),
		cfg.GitLab.BaseURL,
		remoteURL,
	)
	glProject = firstNonEmptyStr(
		p.ProjectID,
		os.Getenv("CI_PROJECT_ID"),
		cfg.GitLab.ProjectID,
		remoteProject,
	)
	return glURL, glProject
}

func gitRefExists(ctx context.Context, root, ref string) bool {
	_, err := runGitCmd(ctx, root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return err == nil
}

func hasDirtyWorktree(ctx context.Context, root string) (bool, error) {
	out, err := runGitCmd(ctx, root, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return false, err
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}

func runGitCmd(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
