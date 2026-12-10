package report

import (
	"bytes"
	"encoding/json"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/uniqueness"
)

func TestReportBuilderGradationAndFingerprints(t *testing.T) {
	cfg := config.Default()
	cfg.Rules[config.RuleCommitComment] = config.RuleConfig{
		Enabled:   cfg.Rules[config.RuleCommitComment].Enabled,
		Placement: config.PlacementIgnore,
	}

	b := NewBuilder(cfg, "origin/main", "HEAD")

	src := []byte("line1\r\nline2\r\n  ItemL.SETRANGE(\"No.\", 'A..Z');\r\n  COMMIT();\r\n  x := 1;\r\n")
	res := &rules.Result{
		Changed: true,
		Diagnostics: []rules.Diagnostic{
			{
				Rule:         config.RuleSetRangeFilter,
				Severity:     rules.SeverityWarning,
				Line:         2,
				OriginalLine: 3,
				Message:      "SETRANGE contains filter operator",
				Fixed:        false,
			},
			{
				Rule:         config.RuleCommitComment,
				Severity:     rules.SeverityWarning,
				Line:         4,
				OriginalLine: 4,
				Message:      "COMMIT() missing comment",
				Fixed:        false,
			},
			{
				Rule:         config.RuleIndentation,
				Severity:     rules.SeverityInfo,
				Line:         5,
				OriginalLine: 5,
				Message:      "reformatted indentation",
				Fixed:        true,
			},
		},
	}

	b.AddFile("objects/c50001 - Demo.txt", src, res, nil)
	b.AddConflict(uniqueness.Conflict{
		RelPath: "objects/c50002 - Dup.txt",
		Line:    1,
		Message: "duplicate object ID 50002",
	}, []byte("OBJECT Codeunit 50002 Dup\r\n"))

	rep := b.Build()

	if rep.Summary.FilesChecked != 1 || rep.Summary.FilesNeedFix != 1 {
		t.Fatalf("unexpected file counts: %+v", rep.Summary)
	}
	if rep.Summary.Total != 4 || rep.Summary.Errors != 1 || rep.Summary.Warnings != 2 || rep.Summary.Info != 1 {
		t.Fatalf("unexpected severity counts: %+v", rep.Summary)
	}
	if rep.Summary.Inline != 2 || rep.Summary.Summary != 1 || rep.Summary.Ignored != 1 || rep.Summary.Fixable != 1 {
		t.Fatalf("unexpected placement counts: %+v", rep.Summary)
	}

	// Verify OriginalLine was preferred and OutputLine recorded when shifted.
	var cal053 *Finding
	for i := range rep.Findings {
		if rep.Findings[i].Rule == config.RuleSetRangeFilter {
			cal053 = &rep.Findings[i]
		}
	}
	if cal053 == nil {
		t.Fatal("CAL053 finding missing")
	}
	if cal053.Line != 3 || cal053.OutputLine != 2 {
		t.Fatalf("CAL053 Line=%d OutputLine=%d, want Line=3 OutputLine=2", cal053.Line, cal053.OutputLine)
	}
	if cal053.CodeSnippet != `ItemL.SETRANGE("No.", 'A..Z');` {
		t.Fatalf("unexpected snippet: %q", cal053.CodeSnippet)
	}

	// Verify fingerprint stability when line shifts (only code snippet/rule/file/msg matter).
	fp1 := ComputeFingerprint("objects/c50001 - Demo.txt", "CAL053", `ItemL.SETRANGE("No.", 'A..Z');`, "SETRANGE contains filter operator", 0)
	fp2 := ComputeFingerprint("objects/c50001 - Demo.txt", "CAL053", `   ItemL.SETRANGE("No.",   'A..Z');  `, "SETRANGE   contains filter operator", 0)
	if fp1 != fp2 {
		t.Fatalf("fingerprint should normalize whitespace: %q vs %q", fp1, fp2)
	}
	if fp1 != cal053.Fingerprint {
		t.Fatalf("builder fingerprint %q != computed %q", cal053.Fingerprint, fp1)
	}

	// Round-trip JSON.
	var buf bytes.Buffer
	if err := WriteJSON(&buf, rep); err != nil {
		t.Fatalf("WriteJSON failed: %v", err)
	}
	parsed, err := ParseJSON(buf.Bytes())
	if err != nil {
		t.Fatalf("ParseJSON failed: %v", err)
	}
	if len(parsed.Findings) != len(rep.Findings) {
		t.Fatalf("round-trip findings count = %d, want %d", len(parsed.Findings), len(rep.Findings))
	}

	// Verify CodeQuality JSON omits ignored findings and maps severities.
	var cqBuf bytes.Buffer
	if err := WriteCodeQualityJSON(&cqBuf, rep); err != nil {
		t.Fatalf("WriteCodeQualityJSON failed: %v", err)
	}
	var cq []CodeQualityIssue
	if err := json.Unmarshal(cqBuf.Bytes(), &cq); err != nil {
		t.Fatalf("unmarshal codequality: %v", err)
	}
	if len(cq) != 3 {
		t.Fatalf("codequality issues = %d, want 3 (ignored CAL056 excluded)", len(cq))
	}
	sevByRule := map[string]string{}
	for _, issue := range cq {
		sevByRule[issue.CheckName] = issue.Severity
	}
	if sevByRule[config.RuleNumericIDUniqueness] != "blocker" {
		t.Fatalf("CAL040 codequality severity = %q, want blocker", sevByRule[config.RuleNumericIDUniqueness])
	}
	if sevByRule[config.RuleSetRangeFilter] != "major" {
		t.Fatalf("CAL053 codequality severity = %q, want major", sevByRule[config.RuleSetRangeFilter])
	}
	if sevByRule[config.RuleIndentation] != "info" {
		t.Fatalf("CAL030 codequality severity = %q, want info", sevByRule[config.RuleIndentation])
	}
}

func TestShouldFailPolicies(t *testing.T) {
	repInlineWarn := &Report{
		Findings: []Finding{
			{Rule: "CAL053", Severity: "warning", Placement: config.PlacementInline},
		},
	}
	if ShouldFail(repInlineWarn, config.FailOnError) {
		t.Fatal("FailOnError should not fail on warning")
	}
	if !ShouldFail(repInlineWarn, config.FailOnInline) {
		t.Fatal("FailOnInline must fail on inline warning")
	}
	if !ShouldFail(repInlineWarn, config.FailOnAny) {
		t.Fatal("FailOnAny must fail on inline warning")
	}
	if ShouldFail(repInlineWarn, config.FailOnNever) {
		t.Fatal("FailOnNever must never fail")
	}

	repIgnoredErr := &Report{
		Findings: []Finding{
			{Rule: "CAL040", Severity: "error", Placement: config.PlacementIgnore},
		},
	}
	if ShouldFail(repIgnoredErr, config.FailOnError) || ShouldFail(repIgnoredErr, config.FailOnAny) {
		t.Fatal("ignored findings must not trigger failure")
	}
}
