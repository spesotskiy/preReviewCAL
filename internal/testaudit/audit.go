// Package testaudit analyzes differences between two Git refs (typically
// origin/master and origin/TEST) using per-file commit history and Jira issue
// statuses.
package testaudit

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Bucket classifies a file according to the changes made in the test ref after
// its last blob match with the master ref.
type Bucket string

const (
	// BucketBehindMaster means the file has no commits in master..test after
	// the last blob match, i.e. it only changed in master.
	BucketBehindMaster Bucket = "behind_master"
	// BucketSafeToReset means every commit touching the file is attributed to
	// valid Jira issues and all of those issues are inactive.
	BucketSafeToReset Bucket = "safe_to_reset"
	// BucketInProgress means all issues are found in Jira and all are active.
	BucketInProgress Bucket = "in_progress"
	// BucketMixed means all issues are found in Jira and there is at least one
	// active and at least one inactive issue.
	BucketMixed Bucket = "mixed"
	// BucketUnknown means there is an unattributed commit, a missing Jira
	// issue, or a found issue with an empty status.
	BucketUnknown Bucket = "unknown"
)

// Action is the recommended action for a file.
type Action string

const (
	// ActionResetToMaster restores the file from master.
	ActionResetToMaster Action = "reset_to_master"
	// ActionDeleteFromTest removes a file that does not exist in master.
	ActionDeleteFromTest Action = "delete_from_test"
	// ActionKeep keeps the file as is.
	ActionKeep Action = "keep"
	// ActionReview requires manual review.
	ActionReview Action = "review"
)

// IssueInfo describes a Jira issue status returned by an IssueFetcher.
type IssueInfo struct {
	Key            string `json:"key"`
	Summary        string `json:"summary,omitempty"`
	Status         string `json:"status,omitempty"`
	StatusCategory string `json:"statusCategory,omitempty"`
	Resolution     string `json:"resolution,omitempty"`
	Found          bool   `json:"found"`
}

// IssueFetcher resolves Jira issue statuses by key.
type IssueFetcher interface {
	GetIssueStatuses(ctx context.Context, keys []string) (map[string]IssueInfo, error)
}

// KeyExtractor extracts Jira issue keys from arbitrary commit message text.
type KeyExtractor func(text string) []string

// Options configures an audit run.
type Options struct {
	RepoDir          string
	MasterRef        string       // default "origin/master"
	TestRef          string       // default "origin/TEST"
	Paths            []string     // optional pathspec filters, e.g. []string{"objects"}
	IssueFilter      string       // optional single Jira key, e.g. "NAV-12345" (case-insensitive)
	InactiveStatuses []string     // optional override of default inactive status names
	Fetcher          IssueFetcher // required unless no issue keys found
	ExtractKeys      KeyExtractor // optional; built-in regex is used when nil
}

// CommitInfo describes one commit in a file's history.
type CommitInfo struct {
	Hash      string   `json:"hash"`
	ShortHash string   `json:"shortHash"`
	Author    string   `json:"author"`
	Date      string   `json:"date"`
	Subject   string   `json:"subject"`
	IsMerge   bool     `json:"isMerge"`
	IssueKeys []string `json:"issueKeys"`
}

// FileReport describes the classification of one file.
type FileReport struct {
	Path                string       `json:"path"`
	DiffStatus          string       `json:"diffStatus"`
	Bucket              Bucket       `json:"bucket"`
	Action              Action       `json:"action"`
	MasterBlob          string       `json:"masterBlob"`
	TestBlob            string       `json:"testBlob"`
	MatchedMasterCommit string       `json:"matchedMasterCommit,omitempty"`
	Commits             []CommitInfo `json:"commits"`
	ActiveIssues        []string     `json:"activeIssues"`
	InactiveIssues      []string     `json:"inactiveIssues"`
	MissingIssues       []string     `json:"missingIssues"`
	UnattributedCommits []CommitInfo `json:"unattributedCommits"`
	IssueRole           string       `json:"issueRole,omitempty"`
	IssueCommits        []CommitInfo `json:"issueCommits,omitempty"`
}

// SummaryCounts holds the number of files in each bucket.
type SummaryCounts struct {
	BehindMaster int `json:"behindMaster"`
	SafeToReset  int `json:"safeToReset"`
	InProgress   int `json:"inProgress"`
	Mixed        int `json:"mixed"`
	Unknown      int `json:"unknown"`
}

// Report is the result of an audit run.
type Report struct {
	MasterRef    string               `json:"masterRef"`
	TestRef      string               `json:"testRef"`
	MasterCommit string               `json:"masterCommit"`
	TestCommit   string               `json:"testCommit"`
	IssueFilter  string               `json:"issueFilter,omitempty"`
	TotalFiles   int                  `json:"totalFiles"`
	Counts       SummaryCounts        `json:"counts"`
	Files        []FileReport         `json:"files"`
	Issues       map[string]IssueInfo `json:"issues"`
	Branch       *BranchResult        `json:"branch,omitempty"`
}

// DefaultInactiveStatuses returns the default case-insensitive list of Jira
// status names treated as inactive.
func DefaultInactiveStatuses() []string {
	return []string{
		"Closed",
		"Done",
		"Cancelled",
		"Canceled",
		"Rejected",
		"Закрыта",
		"Закрыт",
		"Готово",
		"Выполнена",
		"Выполнен",
		"Отменена",
		"Отменён",
		"Отклонена",
		"Отклонён",
	}
}

var defaultIssueKeyRE = regexp.MustCompile(`\b([A-Z][A-Z0-9_]*-\d+)\b`)

func defaultExtractKeys(text string) []string {
	matches := defaultIssueKeyRE.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	keys := make([]string, 0, len(matches))
	for _, m := range matches {
		keys = append(keys, m[1])
	}
	return keys
}

func normalizeKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(keys))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		k = strings.ToUpper(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func appendKeys(dst, src []string) []string {
	if len(src) == 0 {
		return dst
	}
	seen := make(map[string]struct{}, len(dst)+len(src))
	for _, k := range dst {
		seen[k] = struct{}{}
	}
	for _, k := range src {
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		dst = append(dst, k)
	}
	return dst
}

func normalizeStatusName(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func inactiveStatusSet(override []string) map[string]struct{} {
	names := override
	if len(names) == 0 {
		names = DefaultInactiveStatuses()
	}
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		n := normalizeStatusName(name)
		if n == "" {
			continue
		}
		set[n] = struct{}{}
	}
	return set
}

// Audit compares opts.MasterRef and opts.TestRef and returns a report.
func Audit(ctx context.Context, opts Options) (*Report, error) {
	if strings.TrimSpace(opts.MasterRef) == "" {
		opts.MasterRef = "origin/master"
	}
	if strings.TrimSpace(opts.TestRef) == "" {
		opts.TestRef = "origin/TEST"
	}

	masterCommit, err := resolveCommit(ctx, opts.RepoDir, opts.MasterRef)
	if err != nil {
		return nil, err
	}
	testCommit, err := resolveCommit(ctx, opts.RepoDir, opts.TestRef)
	if err != nil {
		return nil, err
	}

	paths := make([]string, 0, len(opts.Paths))
	for _, p := range opts.Paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		paths = append(paths, filepath.ToSlash(p))
	}

	diffs, err := diffFiles(ctx, opts.RepoDir, opts.MasterRef, opts.TestRef, paths)
	if err != nil {
		return nil, err
	}
	masterBlobs, err := treeBlobs(ctx, opts.RepoDir, opts.MasterRef, paths)
	if err != nil {
		return nil, err
	}
	testBlobs, err := treeBlobs(ctx, opts.RepoDir, opts.TestRef, paths)
	if err != nil {
		return nil, err
	}

	extract := opts.ExtractKeys
	if extract == nil {
		extract = defaultExtractKeys
	}

	sort.Slice(diffs, func(i, j int) bool { return diffs[i].Path < diffs[j].Path })

	files := make([]FileReport, 0, len(diffs))
	allKeys := make(map[string]struct{})
	for _, d := range diffs {
		masterBlob := masterBlobs[d.Path]
		testBlob := testBlobs[d.Path]
		commits, matched, err := pathHistory(ctx, opts.RepoDir, opts.MasterRef, opts.TestRef, d.Path, masterBlob, extract)
		if err != nil {
			return nil, err
		}
		for _, c := range commits {
			for _, k := range c.IssueKeys {
				allKeys[k] = struct{}{}
			}
		}
		if commits == nil {
			commits = []CommitInfo{}
		}
		files = append(files, FileReport{
			Path:                d.Path,
			DiffStatus:          d.Status,
			MasterBlob:          masterBlob,
			TestBlob:            testBlob,
			MatchedMasterCommit: matched,
			Commits:             commits,
		})
	}

	issues := make(map[string]IssueInfo)
	if len(allKeys) > 0 {
		if opts.Fetcher == nil {
			return nil, fmt.Errorf("testaudit: issue fetcher is required when commits reference Jira issues")
		}
		keys := make([]string, 0, len(allKeys))
		for k := range allKeys {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		raw, err := opts.Fetcher.GetIssueStatuses(ctx, keys)
		if err != nil {
			return nil, fmt.Errorf("testaudit: fetch Jira statuses: %w", err)
		}
		normalized := make(map[string]IssueInfo, len(raw))
		for k, info := range raw {
			key := strings.ToUpper(strings.TrimSpace(k))
			if key == "" {
				key = strings.ToUpper(strings.TrimSpace(info.Key))
			}
			if key == "" {
				continue
			}
			normalized[key] = info
		}
		for _, key := range keys {
			info, ok := normalized[key]
			if !ok {
				info = IssueInfo{Key: key, Found: false}
			}
			if info.Key == "" {
				info.Key = key
			}
			issues[key] = info
		}
	}

	inactive := inactiveStatusSet(opts.InactiveStatuses)
	for i := range files {
		classifyFile(&files[i], issues, inactive)
	}

	filterKey := strings.ToUpper(strings.TrimSpace(opts.IssueFilter))
	if filterKey != "" {
		filtered := make([]FileReport, 0, len(files))
		for i := range files {
			fr := files[i]
			var issueCommits []CommitInfo
			for _, c := range fr.Commits {
				if containsKey(c.IssueKeys, filterKey) {
					issueCommits = append(issueCommits, c)
				}
			}
			if len(issueCommits) == 0 {
				continue
			}
			fr.IssueCommits = issueCommits
			fr.IssueRole = computeIssueRole(&fr, filterKey)
			filtered = append(filtered, fr)
		}
		files = filtered
	}

	report := &Report{
		MasterRef:    opts.MasterRef,
		TestRef:      opts.TestRef,
		MasterCommit: masterCommit,
		TestCommit:   testCommit,
		IssueFilter:  filterKey,
		Files:        files,
		Issues:       issues,
	}
	report.computeSummary()
	return report, nil
}

func containsKey(keys []string, target string) bool {
	for _, k := range keys {
		if strings.EqualFold(k, target) {
			return true
		}
	}
	return false
}

func computeIssueRole(fr *FileReport, filterKey string) string {
	for _, k := range fr.ActiveIssues {
		if !strings.EqualFold(k, filterKey) {
			return "shared"
		}
	}
	for _, k := range fr.MissingIssues {
		if !strings.EqualFold(k, filterKey) {
			return "shared"
		}
	}
	if len(fr.UnattributedCommits) > 0 {
		return "shared"
	}
	return "clean"
}

func classifyFile(fr *FileReport, issues map[string]IssueInfo, inactive map[string]struct{}) {
	activeSet := make(map[string]struct{})
	inactiveSet := make(map[string]struct{})
	missingSet := make(map[string]struct{})
	var unattributed []CommitInfo

	for _, c := range fr.Commits {
		if len(c.IssueKeys) == 0 {
			unattributed = append(unattributed, c)
			continue
		}
		for _, key := range c.IssueKeys {
			info, ok := issues[key]
			if !ok || !info.Found || strings.TrimSpace(info.Status) == "" {
				missingSet[key] = struct{}{}
				continue
			}
			if _, isInactive := inactive[normalizeStatusName(info.Status)]; isInactive {
				inactiveSet[key] = struct{}{}
			} else {
				activeSet[key] = struct{}{}
			}
		}
	}

	fr.ActiveIssues = sortedKeySet(activeSet)
	fr.InactiveIssues = sortedKeySet(inactiveSet)
	fr.MissingIssues = sortedKeySet(missingSet)
	fr.UnattributedCommits = unattributed
	if fr.UnattributedCommits == nil {
		fr.UnattributedCommits = []CommitInfo{}
	}

	switch {
	case len(fr.Commits) == 0:
		fr.Bucket = BucketBehindMaster
	case len(fr.UnattributedCommits) > 0 || len(fr.MissingIssues) > 0:
		fr.Bucket = BucketUnknown
	case len(fr.ActiveIssues) > 0 && len(fr.InactiveIssues) > 0:
		fr.Bucket = BucketMixed
	case len(fr.ActiveIssues) > 0:
		fr.Bucket = BucketInProgress
	default:
		fr.Bucket = BucketSafeToReset
	}

	switch fr.Bucket {
	case BucketBehindMaster, BucketSafeToReset:
		if fr.DiffStatus == "A" {
			fr.Action = ActionDeleteFromTest
		} else {
			fr.Action = ActionResetToMaster
		}
	case BucketInProgress, BucketMixed:
		fr.Action = ActionKeep
	default:
		fr.Action = ActionReview
	}
}

func sortedKeySet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *Report) computeSummary() {
	var counts SummaryCounts
	for _, f := range r.Files {
		switch f.Bucket {
		case BucketBehindMaster:
			counts.BehindMaster++
		case BucketSafeToReset:
			counts.SafeToReset++
		case BucketInProgress:
			counts.InProgress++
		case BucketMixed:
			counts.Mixed++
		case BucketUnknown:
			counts.Unknown++
		}
	}
	r.Counts = counts
	r.TotalFiles = len(r.Files)
}
