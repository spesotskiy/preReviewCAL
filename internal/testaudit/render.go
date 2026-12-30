package testaudit

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

type renderLabels struct {
	Title           string
	Master          string
	Test            string
	Total           string
	Summary         string
	Action          string
	Status          string
	Issues          string
	NoIssues        string
	Active          string
	Inactive        string
	Missing         string
	NotFound        string
	EmptyStatus     string
	Unattributed    string
	Boundary        string
	IssueFilter     string
	FilterNotFound  string
	CleanTitle      string
	SharedTitle     string
	IssueCommits    string
	NoFiles         string
	None            string
	BucketDesc      map[Bucket]string
	FileActionLabel string
	BranchTitle     string
	BranchName      string
	BranchState     string
	BranchCreated   string
	BranchUpdated   string
	BranchSkipped   string
	BranchPushed    string
	BranchCommit    string
	BranchReset     string
	BranchDeleted   string
	BranchBlocked   string
	BranchMR        string
}

func selectLabels(lang string) renderLabels {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "enu", "en":
		return renderLabels{
			Title:           "Test audit report",
			Master:          "Master",
			Test:            "Test",
			Total:           "Total files",
			Summary:         "Summary",
			Action:          "Action",
			Status:          "Status",
			Issues:          "Issues",
			NoIssues:        "none",
			Active:          "active",
			Inactive:        "inactive",
			Missing:         "missing",
			NotFound:        "not found",
			EmptyStatus:     "empty status",
			Unattributed:    "Unattributed commits",
			Boundary:        "Matches master at",
			IssueFilter:     "Issue filter",
			FilterNotFound:  "not found in Jira",
			CleanTitle:      "Clean files (safe to reset from master / delete)",
			SharedTitle:     "Shared files (other active/unknown changes — manual revert)",
			IssueCommits:    "Issue commits",
			NoFiles:         "no files",
			None:            "none",
			FileActionLabel: "action",
			BranchTitle:     "Cleanup branch",
			BranchName:      "Branch",
			BranchState:     "State",
			BranchCreated:   "created",
			BranchUpdated:   "updated",
			BranchSkipped:   "not created (no safe changes)",
			BranchPushed:    "pushed to origin",
			BranchCommit:    "Commit",
			BranchReset:     "Reset to master",
			BranchDeleted:   "Deleted from TEST",
			BranchBlocked:   "Blocked by C/AL dependencies (blocked_by_dep)",
			BranchMR:        "Merge Request",
			BucketDesc: map[Bucket]string{
				BucketBehindMaster: "changed only in master",
				BucketSafeToReset:  "safe to reset or delete",
				BucketUnknown:      "requires review",
				BucketMixed:        "active and closed issues",
				BucketInProgress:   "active issues",
			},
		}
	default:
		return renderLabels{
			Title:           "Аудит различий TEST относительно master",
			Master:          "Master",
			Test:            "Test",
			Total:           "Всего файлов",
			Summary:         "Сводка",
			Action:          "Действие",
			Status:          "Статус",
			Issues:          "Задачи",
			NoIssues:        "нет",
			Active:          "активна",
			Inactive:        "неактивна",
			Missing:         "не найдена",
			NotFound:        "не найдена в Jira",
			EmptyStatus:     "пустой статус",
			Unattributed:    "Неатрибутированные коммиты",
			Boundary:        "Совпадение с master на коммите",
			IssueFilter:     "Фильтр по задаче",
			FilterNotFound:  "не найдена в Jira",
			CleanTitle:      "Чистые файлы (можно сбросить из master / удалить)",
			SharedTitle:     "Пересекающиеся файлы (есть другие активные/неизвестные правки — ручной revert)",
			IssueCommits:    "Коммиты задачи",
			NoFiles:         "нет файлов",
			None:            "нет",
			FileActionLabel: "действие",
			BranchTitle:     "Ветка очистки",
			BranchName:      "Ветка",
			BranchState:     "Состояние",
			BranchCreated:   "создана",
			BranchUpdated:   "обновлена",
			BranchSkipped:   "не создана (нет безопасных изменений)",
			BranchPushed:    "отправлена в origin",
			BranchCommit:    "Коммит",
			BranchReset:     "Восстановлены из master",
			BranchDeleted:   "Удалены из TEST",
			BranchBlocked:   "Заблокированы C/AL-зависимостями (blocked_by_dep)",
			BranchMR:        "Merge Request",
			BucketDesc: map[Bucket]string{
				BucketBehindMaster: "файл менялся только в master",
				BucketSafeToReset:  "можно безопасно сбросить или удалить",
				BucketUnknown:      "требуется ручная проверка",
				BucketMixed:        "есть активные и неактивные задачи",
				BucketInProgress:   "есть активные задачи",
			},
		}
	}
}

// Render writes the report in the requested format ("text", "markdown"/"md",
// or "json") and language ("rus" by default, or "enu").
func Render(w io.Writer, r *Report, format string, lang string) error {
	if r == nil {
		return fmt.Errorf("testaudit: cannot render nil report")
	}
	f := strings.ToLower(strings.TrimSpace(format))
	switch f {
	case "", "text":
		return renderText(w, r, selectLabels(lang))
	case "markdown", "md":
		return renderMarkdown(w, r, selectLabels(lang))
	case "json":
		return renderJSON(w, r)
	default:
		return fmt.Errorf("testaudit: unsupported render format %q", format)
	}
}

func renderJSON(w io.Writer, r *Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("testaudit: encode JSON report: %w", err)
	}
	return nil
}

func bucketOrder() []Bucket {
	return []Bucket{
		BucketBehindMaster,
		BucketSafeToReset,
		BucketUnknown,
		BucketMixed,
		BucketInProgress,
	}
}

func shortSHA(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 7 {
		return s
	}
	return s[:7]
}

func issueSummary(fr *FileReport, r *Report, l renderLabels) string {
	active := make(map[string]struct{}, len(fr.ActiveIssues))
	for _, k := range fr.ActiveIssues {
		active[k] = struct{}{}
	}
	inactive := make(map[string]struct{}, len(fr.InactiveIssues))
	for _, k := range fr.InactiveIssues {
		inactive[k] = struct{}{}
	}
	missing := make(map[string]struct{}, len(fr.MissingIssues))
	for _, k := range fr.MissingIssues {
		missing[k] = struct{}{}
	}

	seen := make(map[string]struct{})
	keys := make([]string, 0, len(active)+len(inactive)+len(missing))
	for _, set := range []map[string]struct{}{active, inactive, missing} {
		for k := range set {
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	entries := make([]string, 0, len(keys))
	for _, key := range keys {
		info := r.Issues[key]
		if _, ok := missing[key]; ok {
			status := l.NotFound
			if info.Found {
				status = l.EmptyStatus
			}
			entries = append(entries, fmt.Sprintf("%s (%s, %s)", key, status, l.Missing))
			continue
		}
		status := strings.TrimSpace(info.Status)
		if status == "" {
			status = l.EmptyStatus
		}
		if _, ok := active[key]; ok {
			entries = append(entries, fmt.Sprintf("%s (%s, %s)", key, status, l.Active))
		} else {
			entries = append(entries, fmt.Sprintf("%s (%s, %s)", key, status, l.Inactive))
		}
	}
	if len(entries) == 0 {
		return l.NoIssues
	}
	return strings.Join(entries, ", ")
}

func writeTextCommit(w io.Writer, c CommitInfo, prefix string) {
	fmt.Fprintf(w, "%s%s %s %s: %s\n", prefix, c.Hash, c.Date, c.Author, c.Subject)
}

func writeTextFile(w io.Writer, fr FileReport, r *Report, l renderLabels) {
	fmt.Fprintf(w, "  - %s [%s] %s=%s\n", fr.Path, fr.DiffStatus, l.FileActionLabel, fr.Action)
	if fr.MatchedMasterCommit != "" {
		fmt.Fprintf(w, "    %s: %s\n", l.Boundary, shortSHA(fr.MatchedMasterCommit))
	}
	fmt.Fprintf(w, "    %s: %s\n", l.Issues, issueSummary(&fr, r, l))
	if len(fr.UnattributedCommits) > 0 {
		fmt.Fprintf(w, "    %s:\n", l.Unattributed)
		for _, c := range fr.UnattributedCommits {
			writeTextCommit(w, c, "      - ")
		}
	}
}

func writeTextIssueCommits(w io.Writer, fr FileReport, l renderLabels) {
	if len(fr.IssueCommits) == 0 {
		return
	}
	fmt.Fprintf(w, "    %s:\n", l.IssueCommits)
	for _, c := range fr.IssueCommits {
		writeTextCommit(w, c, "      - ")
	}
}

func renderText(w io.Writer, r *Report, l renderLabels) error {
	fmt.Fprintf(w, "%s\n", l.Title)
	fmt.Fprintf(w, "%s: %s @ %s\n", l.Master, r.MasterRef, shortSHA(r.MasterCommit))
	fmt.Fprintf(w, "%s: %s @ %s\n", l.Test, r.TestRef, shortSHA(r.TestCommit))
	fmt.Fprintf(w, "%s: %d\n\n", l.Total, r.TotalFiles)

	fmt.Fprintf(w, "%s:\n", l.Summary)
	fmt.Fprintf(w, "  %s: %d\n", BucketBehindMaster, r.Counts.BehindMaster)
	fmt.Fprintf(w, "  %s: %d\n", BucketSafeToReset, r.Counts.SafeToReset)
	fmt.Fprintf(w, "  %s: %d\n", BucketInProgress, r.Counts.InProgress)
	fmt.Fprintf(w, "  %s: %d\n", BucketMixed, r.Counts.Mixed)
	fmt.Fprintf(w, "  %s: %d\n", BucketUnknown, r.Counts.Unknown)

	if r.Branch != nil {
		writeTextBranch(w, r.Branch, l)
	}

	if r.IssueFilter != "" {
		fmt.Fprintf(w, "\n%s: %s", l.IssueFilter, r.IssueFilter)
		if info, ok := r.Issues[r.IssueFilter]; ok && info.Found {
			fmt.Fprintf(w, " [%s]", strings.TrimSpace(info.Status))
			if info.Summary != "" {
				fmt.Fprintf(w, " — %s", info.Summary)
			}
		} else {
			fmt.Fprintf(w, " (%s)", l.FilterNotFound)
		}
		fmt.Fprintln(w)
		renderTextFilterBlocks(w, r, l)
		return nil
	}

	byBucket := make(map[Bucket][]FileReport)
	for _, fr := range r.Files {
		byBucket[fr.Bucket] = append(byBucket[fr.Bucket], fr)
	}
	for _, b := range bucketOrder() {
		files := byBucket[b]
		if len(files) == 0 {
			continue
		}
		desc := l.BucketDesc[b]
		if desc != "" {
			fmt.Fprintf(w, "\n=== %s (%d) — %s ===\n", strings.ToUpper(string(b)), len(files), desc)
		} else {
			fmt.Fprintf(w, "\n=== %s (%d) ===\n", strings.ToUpper(string(b)), len(files))
		}
		for _, fr := range files {
			writeTextFile(w, fr, r, l)
		}
	}
	return nil
}

func renderTextFilterBlocks(w io.Writer, r *Report, l renderLabels) {
	var clean, shared []FileReport
	for _, fr := range r.Files {
		if fr.IssueRole == "clean" {
			clean = append(clean, fr)
		} else {
			shared = append(shared, fr)
		}
	}
	blocks := []struct {
		title string
		files []FileReport
	}{
		{l.CleanTitle, clean},
		{l.SharedTitle, shared},
	}
	for _, block := range blocks {
		fmt.Fprintf(w, "\n=== %s (%d) ===\n", block.title, len(block.files))
		if len(block.files) == 0 {
			fmt.Fprintf(w, "  %s\n", l.None)
			continue
		}
		for _, fr := range block.files {
			writeTextFile(w, fr, r, l)
			writeTextIssueCommits(w, fr, l)
		}
	}
}

func mdCommitLine(c CommitInfo) string {
	return fmt.Sprintf("- `%s` %s %s: %s", c.Hash, c.Date, c.Author, c.Subject)
}

func mdFileHeader(fr FileReport) string {
	return fmt.Sprintf("### `%s` [%s] — `%s`", fr.Path, fr.DiffStatus, fr.Action)
}

func writeMarkdownFileBody(w io.Writer, fr FileReport, r *Report, l renderLabels, includeIssueCommits bool) {
	fmt.Fprintln(w)
	if fr.MatchedMasterCommit != "" {
		fmt.Fprintf(w, "- **%s:** `%s`\n", l.Boundary, shortSHA(fr.MatchedMasterCommit))
	}
	fmt.Fprintf(w, "- **%s:** %s\n", l.Action, fr.Action)
	fmt.Fprintf(w, "- **%s:** %s\n", l.Issues, issueSummary(&fr, r, l))
	if len(fr.UnattributedCommits) > 0 {
		fmt.Fprintf(w, "- **%s:**\n", l.Unattributed)
		for _, c := range fr.UnattributedCommits {
			fmt.Fprintf(w, "  %s\n", mdCommitLine(c))
		}
	}
	if includeIssueCommits && len(fr.IssueCommits) > 0 {
		fmt.Fprintf(w, "- **%s:**\n", l.IssueCommits)
		for _, c := range fr.IssueCommits {
			fmt.Fprintf(w, "  %s\n", mdCommitLine(c))
		}
	}
}

func renderMarkdown(w io.Writer, r *Report, l renderLabels) error {
	fmt.Fprintf(w, "# %s\n\n", l.Title)
	fmt.Fprintf(w, "- **%s:** `%s` @ `%s`\n", l.Master, r.MasterRef, shortSHA(r.MasterCommit))
	fmt.Fprintf(w, "- **%s:** `%s` @ `%s`\n", l.Test, r.TestRef, shortSHA(r.TestCommit))
	fmt.Fprintf(w, "- **%s:** %d\n\n", l.Total, r.TotalFiles)

	fmt.Fprintf(w, "## %s\n\n", l.Summary)
	fmt.Fprintln(w, "| Bucket | Files |")
	fmt.Fprintln(w, "|---|---:|")
	fmt.Fprintf(w, "| `%s` | %d |\n", BucketBehindMaster, r.Counts.BehindMaster)
	fmt.Fprintf(w, "| `%s` | %d |\n", BucketSafeToReset, r.Counts.SafeToReset)
	fmt.Fprintf(w, "| `%s` | %d |\n", BucketInProgress, r.Counts.InProgress)
	fmt.Fprintf(w, "| `%s` | %d |\n", BucketMixed, r.Counts.Mixed)
	fmt.Fprintf(w, "| `%s` | %d |\n", BucketUnknown, r.Counts.Unknown)

	if r.Branch != nil {
		writeMarkdownBranch(w, r.Branch, l)
	}

	if r.IssueFilter != "" {
		fmt.Fprintf(w, "\n## %s: `%s`", l.IssueFilter, r.IssueFilter)
		if info, ok := r.Issues[r.IssueFilter]; ok && info.Found {
			fmt.Fprintf(w, " [%s]", strings.TrimSpace(info.Status))
			if info.Summary != "" {
				fmt.Fprintf(w, " — %s", info.Summary)
			}
		} else {
			fmt.Fprintf(w, " (%s)", l.FilterNotFound)
		}
		fmt.Fprintln(w)

		var clean, shared []FileReport
		for _, fr := range r.Files {
			if fr.IssueRole == "clean" {
				clean = append(clean, fr)
			} else {
				shared = append(shared, fr)
			}
		}
		blocks := []struct {
			title string
			files []FileReport
		}{
			{l.CleanTitle, clean},
			{l.SharedTitle, shared},
		}
		for _, block := range blocks {
			fmt.Fprintf(w, "\n## %s (%d)\n", block.title, len(block.files))
			if len(block.files) == 0 {
				fmt.Fprintf(w, "\n_%s_\n", l.None)
				continue
			}
			for _, fr := range block.files {
				fmt.Fprintf(w, "\n%s\n", mdFileHeader(fr))
				writeMarkdownFileBody(w, fr, r, l, true)
			}
		}
		return nil
	}

	byBucket := make(map[Bucket][]FileReport)
	for _, fr := range r.Files {
		byBucket[fr.Bucket] = append(byBucket[fr.Bucket], fr)
	}
	for _, b := range bucketOrder() {
		files := byBucket[b]
		if len(files) == 0 {
			continue
		}
		desc := l.BucketDesc[b]
		if desc != "" {
			fmt.Fprintf(w, "\n## %s (%d) — %s\n", strings.ToUpper(string(b)), len(files), desc)
		} else {
			fmt.Fprintf(w, "\n## %s (%d)\n", strings.ToUpper(string(b)), len(files))
		}
		for _, fr := range files {
			fmt.Fprintf(w, "\n%s\n", mdFileHeader(fr))
			writeMarkdownFileBody(w, fr, r, l, false)
		}
	}
	return nil
}

func branchStateText(br *BranchResult, l renderLabels) string {
	var state string
	switch {
	case br.Updated:
		state = l.BranchUpdated
	case br.Created:
		state = l.BranchCreated
	default:
		state = l.BranchSkipped
	}
	if br.Pushed {
		state += ", " + l.BranchPushed
	}
	return state
}

func writeTextBranch(w io.Writer, br *BranchResult, l renderLabels) {
	fmt.Fprintf(w, "\n=== %s ===\n", l.BranchTitle)
	fmt.Fprintf(w, "  %s: %s (%s)\n", l.BranchName, br.BranchName, branchStateText(br, l))
	if br.CommitHash != "" {
		fmt.Fprintf(w, "  %s: %s\n", l.BranchCommit, shortSHA(br.CommitHash))
	}
	if len(br.ResetFiles) > 0 {
		fmt.Fprintf(w, "  %s (%d):\n", l.BranchReset, len(br.ResetFiles))
		for _, p := range br.ResetFiles {
			fmt.Fprintf(w, "    - %s\n", p)
		}
	}
	if len(br.DeletedFiles) > 0 {
		fmt.Fprintf(w, "  %s (%d):\n", l.BranchDeleted, len(br.DeletedFiles))
		for _, p := range br.DeletedFiles {
			fmt.Fprintf(w, "    - %s\n", p)
		}
	}
	if len(br.BlockedFiles) > 0 {
		fmt.Fprintf(w, "  %s (%d):\n", l.BranchBlocked, len(br.BlockedFiles))
		for _, b := range br.BlockedFiles {
			fmt.Fprintf(w, "    - %s\n", b.Path)
			for _, reason := range b.Reasons {
				fmt.Fprintf(w, "      * %s\n", reason)
			}
		}
	}
	if br.MergeRequest != nil {
		fmt.Fprintf(w, "  %s: !%d -> %s (%s)", l.BranchMR, br.MergeRequest.IID, br.MergeRequest.TargetBranch, br.MergeRequest.Title)
		if br.MergeRequest.WebURL != "" {
			fmt.Fprintf(w, " %s", br.MergeRequest.WebURL)
		}
		fmt.Fprintln(w)
	}
}

func writeMarkdownBranch(w io.Writer, br *BranchResult, l renderLabels) {
	fmt.Fprintf(w, "\n## %s\n\n", l.BranchTitle)
	fmt.Fprintf(w, "- **%s:** `%s` (%s)\n", l.BranchName, br.BranchName, branchStateText(br, l))
	if br.CommitHash != "" {
		fmt.Fprintf(w, "- **%s:** `%s`\n", l.BranchCommit, shortSHA(br.CommitHash))
	}
	if len(br.ResetFiles) > 0 {
		fmt.Fprintf(w, "- **%s (%d):**\n", l.BranchReset, len(br.ResetFiles))
		for _, p := range br.ResetFiles {
			fmt.Fprintf(w, "  - `%s`\n", p)
		}
	}
	if len(br.DeletedFiles) > 0 {
		fmt.Fprintf(w, "- **%s (%d):**\n", l.BranchDeleted, len(br.DeletedFiles))
		for _, p := range br.DeletedFiles {
			fmt.Fprintf(w, "  - `%s`\n", p)
		}
	}
	if len(br.BlockedFiles) > 0 {
		fmt.Fprintf(w, "\n### %s (%d)\n", l.BranchBlocked, len(br.BlockedFiles))
		for _, b := range br.BlockedFiles {
			fmt.Fprintf(w, "\n- `%s`\n", b.Path)
			for _, reason := range b.Reasons {
				fmt.Fprintf(w, "  - %s\n", reason)
			}
		}
	}
	if br.MergeRequest != nil {
		fmt.Fprintf(w, "- **%s:** !%d → `%s` — %s", l.BranchMR, br.MergeRequest.IID, br.MergeRequest.TargetBranch, br.MergeRequest.Title)
		if br.MergeRequest.WebURL != "" {
			fmt.Fprintf(w, " ([link](%s))", br.MergeRequest.WebURL)
		}
		fmt.Fprintln(w)
	}
}
