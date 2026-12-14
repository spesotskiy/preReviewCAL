package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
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

func TestReportSnapshotJSONAndLegacyCompatibility(t *testing.T) {
	b := NewBuilder(config.Default(), "origin/main", "HEAD")
	b.SetSnapshot("0123456789abcdef0123456789abcdef01234567", "89abcdef0123456789abcdef0123456789abcdef")
	rep := b.Build()
	var buf bytes.Buffer
	if err := WriteJSON(&buf, rep); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	if !strings.Contains(raw, `"baseSha": "0123456789abcdef0123456789abcdef01234567"`) ||
		!strings.Contains(raw, `"headSha": "89abcdef0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("snapshot SHA fields missing from report JSON: %s", raw)
	}
	parsed, err := ParseJSON(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.BaseSHA != rep.BaseSHA || parsed.HeadSHA != rep.HeadSHA ||
		parsed.BaseRef != "origin/main" || parsed.HeadRef != "HEAD" || parsed.Version != SchemaVersion {
		t.Fatalf("round-tripped report metadata = %+v", parsed)
	}

	legacy, err := ParseJSON([]byte(`{"version":"1","baseRef":"main","headRef":"HEAD","summary":{},"files":[],"findings":[]}`))
	if err != nil {
		t.Fatalf("legacy report JSON no longer parses: %v", err)
	}
	if legacy.BaseSHA != "" || legacy.HeadSHA != "" || legacy.BaseRef != "main" || legacy.Version != "1" {
		t.Fatalf("legacy report metadata changed: %+v", legacy)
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
	if HasNonIgnoredFindings(repIgnoredErr) {
		t.Fatal("HasNonIgnoredFindings must be false when all findings are ignored")
	}
	if !HasNonIgnoredFindings(repInlineWarn) {
		t.Fatal("HasNonIgnoredFindings must be true when a non-ignored finding exists")
	}

	// Verify per-rule severity override promotes warning -> error for FailOnError.
	cfg, err := config.Parse([]byte(`{ "rules": { "CAL053": { "severity": "error" } } }`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	b := NewBuilder(cfg, "main", "HEAD")
	b.AddFile("objects/c50001.txt", []byte("line1\r\n"), &rules.Result{
		Diagnostics: []rules.Diagnostic{{
			Rule:     config.RuleSetRangeFilter,
			Severity: rules.SeverityWarning,
			Line:     1,
			Message:  "bad setrange",
		}},
	}, nil)
	overridden := b.Build()
	if overridden.Findings[0].Severity != string(rules.SeverityError) {
		t.Fatalf("expected overridden severity=error, got %q", overridden.Findings[0].Severity)
	}
	if !ShouldFail(overridden, config.FailOnError) {
		t.Fatal("FailOnError must fail when CAL053 is promoted to severity=error")
	}
}

func TestShouldFailFilteredPolicies(t *testing.T) {
	rep := &Report{Findings: []Finding{
		{Severity: "warning", Placement: config.PlacementInline, Fingerprint: "ABC"},
		{Severity: "error", Placement: config.PlacementInline, Fingerprint: "ERR"},
		{Severity: "warning", Placement: config.PlacementSummary, Fingerprint: "SUM"},
		{Severity: "error", Placement: config.PlacementIgnore, Fingerprint: "IGN"},
	}}
	suppressed := map[string]bool{"abc": true, "sum": true}
	tests := []struct {
		policy string
		want   bool
	}{
		{config.FailOnError, true},
		{config.FailOnInline, true}, // the error remains active
		{config.FailOnAny, true},    // the error remains active
		{config.FailOnNever, false},
	}
	for _, tc := range tests {
		if got := ShouldFailFiltered(rep, tc.policy, suppressed); got != tc.want {
			t.Errorf("ShouldFailFiltered(%q) = %v, want %v", tc.policy, got, tc.want)
		}
	}
	warningsOnly := &Report{Findings: []Finding{
		{Severity: "warning", Placement: config.PlacementInline, Fingerprint: "ABC"},
		{Severity: "warning", Placement: config.PlacementSummary, Fingerprint: "SUM"},
	}}
	if ShouldFailFiltered(warningsOnly, config.FailOnInline, suppressed) ||
		ShouldFailFiltered(warningsOnly, config.FailOnAny, suppressed) ||
		ShouldFailFiltered(warningsOnly, config.FailOnError, suppressed) {
		t.Fatal("suppressed warnings should not fail inline/any/error policies")
	}
}

func TestReportLanguageAndFingerprintStability(t *testing.T) {
	args := []any{"codeunit", 50002, "objects/c50002 - Dup.txt", 1, "objects/c50001 - Demo.txt"}
	enuMsg := i18n.FormatENU(i18n.MsgCAL040ConflictClaimed, args...)
	rusMsg := i18n.FormatRUS(i18n.MsgCAL040ConflictClaimed, args...)
	if rusMsg == enuMsg {
		t.Fatal("localized RUS rendering must differ from ENU")
	}
	src := []byte("OBJECT Codeunit 50002 Dup\r\nCODEUNIT 50002 Dup\r\n  x := 1;\r\n")

	build := func(lang string) *Report {
		cfg := config.Default()
		cfg.Language = lang
		b := NewBuilder(cfg, "origin/main", "HEAD")
		res := &rules.Result{Diagnostics: []rules.Diagnostic{{
			Rule:        config.RuleNumericIDUniqueness,
			Severity:    rules.SeverityError,
			Line:        1,
			Message:     enuMsg, // canonical English
			MessageKey:  i18n.MsgCAL040ConflictClaimed,
			MessageArgs: args,
		}}}
		b.AddFile("objects/c50002 - Dup.txt", src, res, nil)
		b.AddConflict(uniqueness.Conflict{
			RelPath:     "objects/c50002 - Dup.txt",
			Line:        1,
			Message:     enuMsg,
			MessageKey:  i18n.MsgCAL040ConflictClaimed,
			MessageArgs: args,
		}, src)
		return b.Build()
	}

	rus := build("rus")
	enu := build("enu")
	if len(rus.Findings) != 2 || len(enu.Findings) != 2 {
		t.Fatalf("findings = %d/%d, want 2/2", len(rus.Findings), len(enu.Findings))
	}

	// CRITICAL invariant: fingerprints are language-independent, while the
	// displayed Message and Report.Language follow the configured language.
	for i := range rus.Findings {
		if rus.Findings[i].Fingerprint != enu.Findings[i].Fingerprint {
			t.Fatalf("fingerprint[%d] differs across languages: %q vs %q",
				i, rus.Findings[i].Fingerprint, enu.Findings[i].Fingerprint)
		}
		if got := rus.Findings[i].Message; got != rusMsg {
			t.Fatalf("rus finding[%d].Message = %q, want Russian %q", i, got, rusMsg)
		}
		if got := enu.Findings[i].Message; got != enuMsg {
			t.Fatalf("enu finding[%d].Message = %q, want English %q", i, got, enuMsg)
		}
		if len(rus.Findings[i].Messages) != 2 {
			t.Fatalf("rus finding[%d].Messages = %+v, want 2 localized variants", i, rus.Findings[i].Messages)
		}
	}
	if rus.Language != i18n.LangRUS || enu.Language != i18n.LangENU {
		t.Fatalf("Report.Language = %q/%q, want rus/enu", rus.Language, enu.Language)
	}

	// JSON round-trip: Language and MessageFor(lang) survive encode/decode,
	// and the messages map contains only plain strings (never []any args).
	for _, tc := range []struct {
		rep      *Report
		wantLang string
	}{
		{rus, i18n.LangRUS},
		{enu, i18n.LangENU},
	} {
		var buf bytes.Buffer
		if err := WriteJSON(&buf, tc.rep); err != nil {
			t.Fatalf("WriteJSON(%s): %v", tc.wantLang, err)
		}
		if raw := buf.String(); !strings.Contains(raw, `"language": "`+tc.wantLang+`"`) || !strings.Contains(raw, `"messages"`) {
			t.Fatalf("JSON must carry language and messages fields, got: %s", raw)
		}
		parsed, err := ParseJSON(buf.Bytes())
		if err != nil {
			t.Fatalf("ParseJSON(%s): %v", tc.wantLang, err)
		}
		if parsed.Language != tc.wantLang {
			t.Fatalf("round-tripped Language = %q, want %q", parsed.Language, tc.wantLang)
		}
		for i, f := range parsed.Findings {
			if got := f.MessageFor("enu"); got != enuMsg {
				t.Fatalf("finding[%d].MessageFor(enu) = %q, want %q", i, got, enuMsg)
			}
			if got := f.MessageFor("RUS"); got != rusMsg {
				t.Fatalf("finding[%d].MessageFor(RUS) = %q, want %q", i, got, rusMsg)
			}
			if got := f.MessageFor("deu"); got != rusMsg {
				t.Fatalf("unknown language must fall back to default rus, got %q", got)
			}
		}
		var generic map[string]any
		if err := json.Unmarshal(buf.Bytes(), &generic); err != nil {
			t.Fatalf("unmarshal generic: %v", err)
		}
		findings, _ := generic["findings"].([]any)
		for _, fd := range findings {
			msgs, _ := fd.(map[string]any)["messages"].(map[string]any)
			if len(msgs) != 2 {
				t.Fatalf("JSON messages map = %+v, want 2 entries", msgs)
			}
			for k, v := range msgs {
				if _, ok := v.(string); !ok {
					t.Fatalf("JSON messages[%q] = %T, want plain string (no []any in JSON!)", k, v)
				}
			}
		}
	}

	// Code Quality output is localized on demand, independently of the
	// report's own Language.
	cqENU := ToCodeQualityForLanguage(rus, i18n.LangENU)
	cqRUS := ToCodeQualityForLanguage(rus, i18n.LangRUS)
	if len(cqENU) != 2 || len(cqRUS) != 2 {
		t.Fatalf("codequality issues = %d/%d, want 2/2", len(cqENU), len(cqRUS))
	}
	for i := range cqENU {
		if want := "[CAL040] " + enuMsg; cqENU[i].Description != want {
			t.Fatalf("enu description[%d] = %q, want %q", i, cqENU[i].Description, want)
		}
		if want := "[CAL040] " + rusMsg; cqRUS[i].Description != want {
			t.Fatalf("rus description[%d] = %q, want %q", i, cqRUS[i].Description, want)
		}
		if cqENU[i].Fingerprint != cqRUS[i].Fingerprint {
			t.Fatalf("codequality fingerprint[%d] differs across languages", i)
		}
	}
	// ToCodeQuality follows r.Language, and manually constructed findings
	// without Messages fall back to the canonical Message.
	for i, issue := range ToCodeQuality(rus) {
		if issue.Description != cqRUS[i].Description {
			t.Fatalf("ToCodeQuality(rus)[%d] = %q, want %q", i, issue.Description, cqRUS[i].Description)
		}
	}
	legacy := &Report{Findings: []Finding{{
		File: "a.txt", Line: 1, Rule: "CAL053", Severity: "warning",
		Placement: config.PlacementSummary, Message: "legacy message", Fingerprint: "ffffffffffffffff",
	}}}
	legacyIssues := ToCodeQuality(legacy)
	if len(legacyIssues) != 1 || legacyIssues[0].Description != "[CAL053] legacy message" {
		t.Fatalf("legacy finding must fall back to Message: %+v", legacyIssues)
	}

	// WriteCodeQualityJSONForLanguage renders the requested language.
	var cqBuf bytes.Buffer
	if err := WriteCodeQualityJSONForLanguage(&cqBuf, enu, i18n.LangRUS); err != nil {
		t.Fatalf("WriteCodeQualityJSONForLanguage failed: %v", err)
	}
	var written []CodeQualityIssue
	if err := json.Unmarshal(cqBuf.Bytes(), &written); err != nil {
		t.Fatalf("unmarshal codequality: %v", err)
	}
	if len(written) != 2 || written[0].Description != "[CAL040] "+rusMsg {
		t.Fatalf("WriteCodeQualityJSONForLanguage rus output = %+v", written)
	}
}

func TestReportUsesProblemWordingAndPreservesFixableFingerprint(t *testing.T) {
	src := []byte("OBJECT Codeunit 50940 Demo\r\n{\r\n  CODE\r\n  {\r\n    VAR\r\n      UnusedVar@1000 : Integer;\r\n  }\r\n}\r\n")
	appliedENU := i18n.FormatENU(i18n.MsgCAL001UnusedVarRemoved, "UnusedVar")
	probENU := i18n.FormatProblemENU(i18n.MsgCAL001UnusedVarRemoved, "UnusedVar")
	probRUS := i18n.FormatProblemRUS(i18n.MsgCAL001UnusedVarRemoved, "UnusedVar")
	if probENU == appliedENU {
		t.Fatalf("expected distinct problem ENU, got %q", probENU)
	}

	// Also exercise a diagnostic with an explicit ProblemKey/ProblemArgs (CAL010).
	cal010Applied := i18n.FormatENU(i18n.MsgCAL010Renamed, "Count", "CountL")
	cal010ProbENU := i18n.FormatENU(i18n.MsgCAL010MissingSuffix, "Count", "L", "CountL")
	cal010ProbRUS := i18n.FormatRUS(i18n.MsgCAL010MissingSuffix, "Count", "L", "CountL")

	cfg := config.Default()
	cfg.Language = i18n.LangRUS
	b := NewBuilder(cfg, "origin/main", "HEAD")
	res := &rules.Result{
		Changed: true,
		Diagnostics: []rules.Diagnostic{
			{
				Rule:        config.RuleUnusedLocalVar,
				Severity:    rules.SeverityInfo,
				Line:        6,
				Message:     appliedENU,
				Fixed:       true,
				MessageKey:  i18n.MsgCAL001UnusedVarRemoved,
				MessageArgs: []any{"UnusedVar"},
			},
			{
				Rule:        config.RuleLocalVarSuffix,
				Severity:    rules.SeverityInfo,
				Line:        6,
				Message:     cal010Applied,
				Fixed:       true,
				MessageKey:  i18n.MsgCAL010Renamed,
				MessageArgs: []any{"Count", "CountL"},
				ProblemKey:  i18n.MsgCAL010MissingSuffix,
				ProblemArgs: []any{"Count", "L", "CountL"},
			},
		},
	}
	b.AddFile("objects/c50940 - Demo.txt", src, res, nil)
	rep := b.Build()

	if len(rep.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(rep.Findings))
	}
	byRule := map[string]Finding{}
	for _, f := range rep.Findings {
		byRule[f.Rule] = f
	}

	cal001 := byRule[config.RuleUnusedLocalVar]
	if cal001.Message != probRUS {
		t.Fatalf("CAL001 Message = %q, want problem RUS %q", cal001.Message, probRUS)
	}
	if cal001.MessageFor(i18n.LangENU) != probENU {
		t.Fatalf("CAL001 MessageFor(enu) = %q, want problem ENU %q", cal001.MessageFor(i18n.LangENU), probENU)
	}
	// Fingerprint MUST stay keyed on canonical appliedENU for GitLab thread stability.
	wantFP001 := ComputeFingerprint("objects/c50940 - Demo.txt", config.RuleUnusedLocalVar, "UnusedVar@1000 : Integer;", appliedENU, 0)
	if cal001.Fingerprint != wantFP001 {
		t.Fatalf("CAL001 Fingerprint = %q, want legacy-stable %q", cal001.Fingerprint, wantFP001)
	}

	cal010 := byRule[config.RuleLocalVarSuffix]
	if cal010.Message != cal010ProbRUS {
		t.Fatalf("CAL010 Message = %q, want problem RUS %q", cal010.Message, cal010ProbRUS)
	}
	if cal010.MessageFor(i18n.LangENU) != cal010ProbENU {
		t.Fatalf("CAL010 MessageFor(enu) = %q, want problem ENU %q", cal010.MessageFor(i18n.LangENU), cal010ProbENU)
	}
	wantFP010 := ComputeFingerprint("objects/c50940 - Demo.txt", config.RuleLocalVarSuffix, "UnusedVar@1000 : Integer;", cal010Applied, 0)
	if cal010.Fingerprint != wantFP010 {
		t.Fatalf("CAL010 Fingerprint = %q, want legacy-stable %q", cal010.Fingerprint, wantFP010)
	}

	cq := ToCodeQuality(rep)
	if len(cq) != 2 {
		t.Fatalf("codequality issues = %d, want 2", len(cq))
	}
	if cq[0].Description != "[CAL001] "+probRUS && cq[1].Description != "[CAL001] "+probRUS {
		t.Fatalf("expected CAL001 problem RUS in CodeQuality output: %+v", cq)
	}
}
