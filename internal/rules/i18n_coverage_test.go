package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// Wave 3 coverage guard: every diagnostic emitted by the golden testdata cases
// must carry a registered i18n catalog key, render byte-identically in English
// to the canonical Message, and have a distinct Russian rendering. This ensures
// no rule still composes a bare English-only message that would leak into
// Russian terminal reports or GitLab comments.
func TestDiagnosticI18nCoverage(t *testing.T) {
	root := repoRoot(t)
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(filepath.Join(root, "testdata", "symbols"), cfg.FileNaming)

	casesDir := filepath.Join(root, "testdata", "cases")
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatalf("read testdata/cases: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("no golden test cases found")
	}

	total := 0
	rulesSeen := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		inputDir := filepath.Join(casesDir, entry.Name(), "input")
		inFiles, err := os.ReadDir(inputDir)
		if err != nil {
			continue // cases without an input dir (none expected) are skipped
		}
		for _, f := range inFiles {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".txt") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(inputDir, f.Name()))
			if err != nil {
				t.Fatalf("read %s/%s: %v", entry.Name(), f.Name(), err)
			}
			res, err := Process(data, cfg, ws)
			if err != nil {
				t.Fatalf("Process(%s/%s): %v", entry.Name(), f.Name(), err)
			}
			for _, d := range res.Diagnostics {
				total++
				rulesSeen[d.Rule] = true
				where := entry.Name() + "/" + f.Name() + " " + d.Rule
				if d.MessageKey == "" {
					t.Errorf("%s: diagnostic has no i18n MessageKey (message=%q)", where, d.Message)
					continue
				}
				if _, ok := i18n.Lookup(d.MessageKey); !ok {
					t.Errorf("%s: MessageKey %q is not registered in the i18n catalog", where, d.MessageKey)
					continue
				}
				enu := d.LocalizedMessage(i18n.LangENU)
				if enu != d.Message {
					t.Errorf("%s: LocalizedMessage(enu) = %q, want canonical Message %q", where, enu, d.Message)
				}
				rus := d.LocalizedMessage(i18n.LangRUS)
				if rus == "" || rus == enu {
					t.Errorf("%s: LocalizedMessage(rus) = %q must be non-empty and differ from English %q", where, rus, enu)
				}
				if d.ProblemKey != "" {
					if _, ok := i18n.Lookup(d.ProblemKey); !ok {
						t.Errorf("%s: ProblemKey %q is not registered in the i18n catalog", where, d.ProblemKey)
						continue
					}
				}
				if d.Fixed {
					probENU := d.ProblemMessage(i18n.LangENU)
					probRUS := d.ProblemMessage(i18n.LangRUS)
					if probENU == "" || probENU == enu {
						t.Errorf("%s: fixed diagnostic ProblemMessage(enu) = %q must differ from applied fix %q", where, probENU, enu)
					}
					if probRUS == "" || probRUS == rus || probRUS == probENU {
						t.Errorf("%s: fixed diagnostic ProblemMessage(rus) = %q must be non-empty and differ from applied fix %q and English %q", where, probRUS, rus, probENU)
					}
				}
			}
		}
	}

	if total == 0 {
		t.Fatal("golden cases produced no diagnostics; coverage test would be vacuous")
	}
	// Sanity: the corpus must actually exercise a broad rule set (CAL001..CAL063
	// minus diff-only rules, which full-file Process never emits).
	if len(rulesSeen) < 15 {
		t.Errorf("expected broad rule coverage from golden cases, only saw %d rules: %v", len(rulesSeen), rulesSeen)
	}
}
