package testaudit

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func sampleReport() *Report {
	unknownCommit := CommitInfo{
		Hash:      "cccccccccccccccccccccccccccccccccccccccc",
		ShortHash: "ccccccc",
		Author:    "Test Author",
		Date:      "2026-12-30T10:00:00+03:00",
		Subject:   "dirty hack",
		IsMerge:   false,
		IssueKeys: []string{},
	}
	files := []FileReport{
		{
			Path:                "behind.txt",
			DiffStatus:          "M",
			Bucket:              BucketBehindMaster,
			Action:              ActionResetToMaster,
			Commits:             []CommitInfo{},
			ActiveIssues:        []string{},
			InactiveIssues:      []string{},
			MissingIssues:       []string{},
			UnattributedCommits: []CommitInfo{},
		},
		{
			Path:                "safe.txt",
			DiffStatus:          "M",
			Bucket:              BucketSafeToReset,
			Action:              ActionResetToMaster,
			MatchedMasterCommit: "bbbbbbb1234567890123456789012345678901234",
			Commits: []CommitInfo{{
				Hash:      "bbbbbbb1234567890123456789012345678901234",
				ShortHash: "bbbbbbb",
				Author:    "Test Author",
				Date:      "2026-12-29T10:00:00+03:00",
				Subject:   "NAV-10: safe work",
				IssueKeys: []string{"NAV-10"},
			}},
			ActiveIssues:        []string{},
			InactiveIssues:      []string{"NAV-10"},
			MissingIssues:       []string{},
			UnattributedCommits: []CommitInfo{},
		},
		{
			Path:       "active.txt",
			DiffStatus: "M",
			Bucket:     BucketInProgress,
			Action:     ActionKeep,
			Commits: []CommitInfo{{
				Hash:      "ddddddd1234567890123456789012345678901234",
				ShortHash: "ddddddd",
				Author:    "Test Author",
				Date:      "2026-12-28T10:00:00+03:00",
				Subject:   "NAV-20: active work",
				IssueKeys: []string{"NAV-20"},
			}},
			ActiveIssues:        []string{"NAV-20"},
			InactiveIssues:      []string{},
			MissingIssues:       []string{},
			UnattributedCommits: []CommitInfo{},
		},
		{
			Path:       "mixed.txt",
			DiffStatus: "M",
			Bucket:     BucketMixed,
			Action:     ActionKeep,
			Commits: []CommitInfo{
				{
					Hash:      "eeeeeee1234567890123456789012345678901234",
					ShortHash: "eeeeeee",
					Author:    "Test Author",
					Date:      "2026-12-27T10:00:00+03:00",
					Subject:   "NAV-30: open work",
					IssueKeys: []string{"NAV-30"},
				},
				{
					Hash:      "eeeeeee2234567890123456789012345678901234",
					ShortHash: "eeeeeee",
					Author:    "Test Author",
					Date:      "2026-12-26T10:00:00+03:00",
					Subject:   "NAV-31: done work",
					IssueKeys: []string{"NAV-31"},
				},
			},
			ActiveIssues:        []string{"NAV-30"},
			InactiveIssues:      []string{"NAV-31"},
			MissingIssues:       []string{},
			UnattributedCommits: []CommitInfo{},
		},
		{
			Path:                "unknown file.txt",
			DiffStatus:          "A",
			Bucket:              BucketUnknown,
			Action:              ActionReview,
			MatchedMasterCommit: "fffffff1234567890123456789012345678901234",
			Commits: []CommitInfo{
				unknownCommit,
				{
					Hash:      "aaaaaaa1234567890123456789012345678901234",
					ShortHash: "aaaaaaa",
					Author:    "Test Author",
					Date:      "2026-12-25T10:00:00+03:00",
					Subject:   "NAV-40: active work",
					IssueKeys: []string{"NAV-40"},
				},
			},
			ActiveIssues:        []string{"NAV-40"},
			InactiveIssues:      []string{},
			MissingIssues:       []string{"NAV-99"},
			UnattributedCommits: []CommitInfo{unknownCommit},
		},
	}
	r := &Report{
		MasterRef:    "origin/master",
		TestRef:      "origin/TEST",
		MasterCommit: "1111111111111111111111111111111111111111",
		TestCommit:   "2222222222222222222222222222222222222222",
		Files:        files,
		Issues: map[string]IssueInfo{
			"NAV-10": foundIssue("NAV-10", "Closed", "Safe work"),
			"NAV-20": foundIssue("NAV-20", "In Progress", "Active work"),
			"NAV-30": foundIssue("NAV-30", "Open", "Open work"),
			"NAV-31": foundIssue("NAV-31", "Done", "Done work"),
			"NAV-40": foundIssue("NAV-40", "In Progress", "Other active"),
			"NAV-99": {Key: "NAV-99", Found: false},
		},
	}
	r.computeSummary()
	return r
}

func mustContainAll(t *testing.T, name, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s output missing %q\n--- output ---\n%s", name, part, text)
		}
	}
}

func mustAppearInOrder(t *testing.T, name, text string, parts ...string) {
	t.Helper()
	pos := -1
	for _, part := range parts {
		idx := strings.Index(text, part)
		if idx < 0 {
			t.Fatalf("%s output missing %q", name, part)
		}
		if idx <= pos {
			t.Errorf("%s: %q appears out of order", name, part)
		}
		pos = idx
	}
}

func TestRenderText(t *testing.T) {
	r := sampleReport()

	var rus bytes.Buffer
	if err := Render(&rus, r, "text", "rus"); err != nil {
		t.Fatalf("Render text rus failed: %v", err)
	}
	out := rus.String()
	mustContainAll(t, "text rus", out,
		"Аудит различий",
		"origin/master @ 1111111",
		"origin/TEST @ 2222222",
		"Сводка:",
		"behind_master: 1",
		"safe_to_reset: 1",
		"in_progress: 1",
		"mixed: 1",
		"unknown: 1",
		"=== BEHIND_MASTER (1)",
		"=== SAFE_TO_RESET (1)",
		"=== UNKNOWN (1)",
		"=== MIXED (1)",
		"=== IN_PROGRESS (1)",
		"behind.txt [M]",
		"reset_to_master",
		"safe.txt [M]",
		"bbbbbbb",
		"NAV-10 (Closed, неактивна)",
		"active.txt [M]",
		"keep",
		"NAV-20 (In Progress, активна)",
		"mixed.txt [M]",
		"NAV-30 (Open, активна)",
		"NAV-31 (Done, неактивна)",
		"unknown file.txt [A]",
		"review",
		"NAV-40 (In Progress, активна)",
		"NAV-99 (не найдена в Jira, не найдена)",
		"Неатрибутированные коммиты:",
		"cccccccccccccccccccccccccccccccccccccccc",
		"Test Author",
		"dirty hack",
		"2026-12-30T10:00:00+03:00",
		"fffffff",
	)
	mustAppearInOrder(t, "text rus", out,
		"=== BEHIND_MASTER (1)",
		"=== SAFE_TO_RESET (1)",
		"=== UNKNOWN (1)",
		"=== MIXED (1)",
		"=== IN_PROGRESS (1)",
	)

	var enu bytes.Buffer
	if err := Render(&enu, r, "text", "enu"); err != nil {
		t.Fatalf("Render text enu failed: %v", err)
	}
	out = enu.String()
	mustContainAll(t, "text enu", out,
		"Test audit report",
		"Summary:",
		"Total files: 5",
		"=== BEHIND_MASTER (1)",
		"=== SAFE_TO_RESET (1)",
		"=== UNKNOWN (1)",
		"=== MIXED (1)",
		"=== IN_PROGRESS (1)",
		"NAV-10 (Closed, inactive)",
		"NAV-20 (In Progress, active)",
		"NAV-99 (not found, missing)",
		"Unattributed commits:",
		"dirty hack",
	)

	var defaultLang bytes.Buffer
	if err := Render(&defaultLang, r, "text", ""); err != nil {
		t.Fatalf("Render text default lang failed: %v", err)
	}
	if !strings.Contains(defaultLang.String(), "Сводка:") {
		t.Errorf("default language should be rus, got:\n%s", defaultLang.String())
	}
}

func TestRenderMarkdown(t *testing.T) {
	r := sampleReport()

	var rus bytes.Buffer
	if err := Render(&rus, r, "markdown", "rus"); err != nil {
		t.Fatalf("Render markdown rus failed: %v", err)
	}
	out := rus.String()
	mustContainAll(t, "markdown rus", out,
		"# Аудит различий",
		"`origin/master` @ `1111111`",
		"`origin/TEST` @ `2222222`",
		"## Сводка",
		"| `behind_master` | 1 |",
		"| `safe_to_reset` | 1 |",
		"| `in_progress` | 1 |",
		"| `mixed` | 1 |",
		"| `unknown` | 1 |",
		"## BEHIND_MASTER (1)",
		"## SAFE_TO_RESET (1)",
		"## UNKNOWN (1)",
		"## MIXED (1)",
		"## IN_PROGRESS (1)",
		"### `safe.txt` [M] — `reset_to_master`",
		"### `active.txt` [M] — `keep`",
		"### `unknown file.txt` [A] — `review`",
		"- **Совпадение с master на коммите:** `bbbbbbb`",
		"- **Задачи:** NAV-10 (Closed, неактивна)",
		"- **Неатрибутированные коммиты:**",
		"dirty hack",
	)
	mustAppearInOrder(t, "markdown rus", out,
		"## BEHIND_MASTER (1)",
		"## SAFE_TO_RESET (1)",
		"## UNKNOWN (1)",
		"## MIXED (1)",
		"## IN_PROGRESS (1)",
	)

	var mdAlias bytes.Buffer
	if err := Render(&mdAlias, r, "md", "rus"); err != nil {
		t.Fatalf("Render md alias failed: %v", err)
	}
	if mdAlias.String() != out {
		t.Errorf("md alias output differs from markdown output")
	}

	var enu bytes.Buffer
	if err := Render(&enu, r, "markdown", "enu"); err != nil {
		t.Fatalf("Render markdown enu failed: %v", err)
	}
	out = enu.String()
	mustContainAll(t, "markdown enu", out,
		"# Test audit report",
		"## Summary",
		"| `unknown` | 1 |",
		"## BEHIND_MASTER (1)",
		"- **Matches master at:** `bbbbbbb`",
		"- **Issues:** NAV-10 (Closed, inactive)",
		"- **Unattributed commits:**",
	)
}

func TestRenderJSON(t *testing.T) {
	r := sampleReport()
	for _, lang := range []string{"rus", "enu"} {
		var buf bytes.Buffer
		if err := Render(&buf, r, "json", lang); err != nil {
			t.Fatalf("Render json %s failed: %v", lang, err)
		}
		var decoded Report
		if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
			t.Fatalf("json (%s) is invalid: %v\n%s", lang, err, buf.String())
		}
		if decoded.MasterRef != r.MasterRef || decoded.TestRef != r.TestRef {
			t.Errorf("json %s refs = %q/%q, want %q/%q", lang, decoded.MasterRef, decoded.TestRef, r.MasterRef, r.TestRef)
		}
		if decoded.MasterCommit != r.MasterCommit || decoded.TestCommit != r.TestCommit {
			t.Errorf("json %s commit hashes changed", lang)
		}
		if decoded.TotalFiles != 5 || len(decoded.Files) != 5 {
			t.Errorf("json %s total/files = %d/%d, want 5/5", lang, decoded.TotalFiles, len(decoded.Files))
		}
		if decoded.Counts.BehindMaster != 1 || decoded.Counts.SafeToReset != 1 || decoded.Counts.InProgress != 1 || decoded.Counts.Mixed != 1 || decoded.Counts.Unknown != 1 {
			t.Errorf("json %s counts = %+v", lang, decoded.Counts)
		}
		if decoded.Issues["NAV-10"].Status != "Closed" || !decoded.Issues["NAV-10"].Found {
			t.Errorf("json %s Issues[NAV-10] = %+v", lang, decoded.Issues["NAV-10"])
		}
		if decoded.Issues["NAV-99"].Found {
			t.Errorf("json %s Issues[NAV-99] should not be found", lang)
		}
		f := decoded.Files[4]
		if f.Path != "unknown file.txt" || f.Bucket != BucketUnknown || len(f.UnattributedCommits) != 1 || f.UnattributedCommits[0].Subject != "dirty hack" {
			t.Errorf("json %s unknown file mismatch: %+v", lang, f)
		}
	}
}

func sampleFilterReport() *Report {
	issueCommit := CommitInfo{
		Hash:      "dddddddddddddddddddddddddddddddddddddddd",
		ShortHash: "ddddddd",
		Author:    "Test Author",
		Date:      "2026-12-30T11:00:00+03:00",
		Subject:   "NAV-123: clean change",
		IssueKeys: []string{"NAV-123"},
	}
	sharedCommit := CommitInfo{
		Hash:      "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		ShortHash: "eeeeeee",
		Author:    "Test Author",
		Date:      "2026-12-30T12:00:00+03:00",
		Subject:   "NAV-123: shared change",
		IssueKeys: []string{"NAV-123"},
	}
	files := []FileReport{
		{
			Path:                "clean.txt",
			DiffStatus:          "M",
			Bucket:              BucketInProgress,
			Action:              ActionResetToMaster,
			MatchedMasterCommit: "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Commits:             []CommitInfo{issueCommit},
			IssueRole:           "clean",
			IssueCommits:        []CommitInfo{issueCommit},
			ActiveIssues:        []string{"NAV-123"},
			InactiveIssues:      []string{},
			MissingIssues:       []string{},
			UnattributedCommits: []CommitInfo{},
		},
		{
			Path:                "shared.txt",
			DiffStatus:          "M",
			Bucket:              BucketInProgress,
			Action:              ActionKeep,
			MatchedMasterCommit: "2222222aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Commits:             []CommitInfo{sharedCommit},
			IssueRole:           "shared",
			IssueCommits:        []CommitInfo{sharedCommit},
			ActiveIssues:        []string{"NAV-123", "NAV-124"},
			InactiveIssues:      []string{},
			MissingIssues:       []string{},
			UnattributedCommits: []CommitInfo{},
		},
	}
	r := &Report{
		MasterRef:    "origin/master",
		TestRef:      "origin/TEST",
		MasterCommit: "1111111111111111111111111111111111111111",
		TestCommit:   "2222222222222222222222222222222222222222",
		IssueFilter:  "NAV-123",
		Files:        files,
		Issues: map[string]IssueInfo{
			"NAV-123": foundIssue("NAV-123", "In Progress", "Filtered task"),
			"NAV-124": foundIssue("NAV-124", "Open", "Other active"),
		},
	}
	r.computeSummary()
	return r
}

func TestRenderIssueFilter(t *testing.T) {
	r := sampleFilterReport()

	var rus bytes.Buffer
	if err := Render(&rus, r, "text", "rus"); err != nil {
		t.Fatalf("Render filter text rus failed: %v", err)
	}
	out := rus.String()
	mustContainAll(t, "filter text rus", out,
		"Фильтр по задаче: NAV-123 [In Progress] — Filtered task",
		"Чистые файлы (можно сбросить из master / удалить) (1)",
		"Пересекающиеся файлы (есть другие активные/неизвестные правки — ручной revert) (1)",
		"clean.txt",
		"shared.txt",
		"dddddddddddddddddddddddddddddddddddddddd",
		"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
	)
	mustAppearInOrder(t, "filter text rus", out,
		"Чистые файлы (можно сбросить из master / удалить) (1)",
		"dddddddddddddddddddddddddddddddddddddddd",
		"Пересекающиеся файлы (есть другие активные/неизвестные правки — ручной revert) (1)",
		"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
	)

	var enu bytes.Buffer
	if err := Render(&enu, r, "markdown", "enu"); err != nil {
		t.Fatalf("Render filter markdown enu failed: %v", err)
	}
	out = enu.String()
	mustContainAll(t, "filter markdown enu", out,
		"## Issue filter: `NAV-123` [In Progress] — Filtered task",
		"## Clean files (safe to reset from master / delete) (1)",
		"## Shared files (other active/unknown changes — manual revert) (1)",
		"dddddddddddddddddddddddddddddddddddddddd",
		"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
	)

	var jsonBuf bytes.Buffer
	if err := Render(&jsonBuf, r, "json", "rus"); err != nil {
		t.Fatalf("Render filter json failed: %v", err)
	}
	var decoded Report
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("filter json invalid: %v", err)
	}
	if decoded.IssueFilter != "NAV-123" {
		t.Errorf("decoded IssueFilter = %q, want NAV-123", decoded.IssueFilter)
	}
	if len(decoded.Files) != 2 || decoded.Files[0].IssueRole != "clean" || decoded.Files[1].IssueRole != "shared" {
		t.Errorf("decoded filter files = %+v", decoded.Files)
	}
	if len(decoded.Files[0].IssueCommits) != 1 || decoded.Files[0].IssueCommits[0].Hash != "dddddddddddddddddddddddddddddddddddddddd" {
		t.Errorf("decoded clean IssueCommits = %+v", decoded.Files[0].IssueCommits)
	}
}

func TestRenderErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := Render(&buf, nil, "text", "rus"); err == nil {
		t.Errorf("expected error for nil report")
	}
	if err := Render(&buf, sampleReport(), "xml", "rus"); err == nil {
		t.Errorf("expected error for unsupported format")
	}
}
