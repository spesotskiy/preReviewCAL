package rules

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// formatPerfRuleConfig enables exactly the formatting/comment-cleanup rules
// whose implementation shares the lexed token stream in formatCodeBody.
func formatPerfRuleConfig() *config.Config {
	return onlyRuleConfig(
		config.RuleCommentedCode,
		config.RuleBlankLinesAndSemicols,
		config.RuleKeywordCasing,
		config.RuleSpacing,
		config.RuleBeginPlacement,
		config.RuleIndentation,
	)
}

type procBodyFixture struct {
	obj        *objectfile.ObjectFile
	proc       *cal.ProcDecl
	body       string
	bodyOffset int
	scope      *localScope
	osym       *objectSymbols
}

func extractFirstProcBody(t *testing.T, src string) procBodyFixture {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if obj.Code == nil {
		t.Fatal("fixture has no CODE section")
	}
	cs := obj.CodeSection()
	if len(cs.Procedures) == 0 {
		t.Fatal("fixture has no procedures")
	}
	proc := cs.Procedures[0]
	if proc.BodyStart < 0 || proc.BodyEnd <= proc.BodyStart {
		t.Fatal("fixture procedure has no body")
	}
	bodyLineStart := lineStartPos(obj.Code.Raw, proc.BodyStart)
	osym := buildObjectSymbols(obj, cs)
	scope := buildLocalScope(proc.Params, proc.ReturnVar, proc.LocalVars, osym)
	return procBodyFixture{
		obj:        obj,
		proc:       proc,
		body:       obj.Code.Raw[bodyLineStart:proc.BodyEnd],
		bodyOffset: obj.Code.StartOffset + bodyLineStart,
		scope:      scope,
		osym:       osym,
	}
}

const tokenPerfCleanCodeunit = `OBJECT Codeunit 50993 Token Reuse Clean
{
  OBJECT-PROPERTIES
  {
    Date=20.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE CleanProc@1(ValueP@1000 : Integer) : Integer;
    VAR
      TotalL@1001 : Integer;
    BEGIN
      TotalL := ValueP + 1;
      IF TotalL > 0 THEN
        TotalL := TotalL - 1;
      MESSAGE('%1', TotalL);
      EXIT(TotalL);
    END;

    BEGIN
    END.
  }
}
`

const tokenPerfDirtyCodeunit = `OBJECT Codeunit 50993 Token Reuse Dirty
{
  OBJECT-PROPERTIES
  {
    Date=20.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UsedGlobal@1000 : Integer;

    PROCEDURE DirtyProc@1(CodeP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      { standalone block comment }
      // Deprecated := 1;
      // LCG PSY NAV-46641 23.11.2026 <<
      // RemovedInside := 2;
      // LCG PSY NAV-46641 23.11.2026 >>
      // - keep this explanatory comment
      CASE CodeP OF
        1: ;
      END;
      if codeP > 0 then begin
        TotalL:=CodeP;;
      END;
      if codeP > 0
      then
      totalL:=totalL+1;
      if codeP > 0 then
      begin
        totalL:=totalL+2;
      end;
      MESSAGE('%1',TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP,TotalL,CodeP);
      IF CodeP IN [1000,1001,1002,1003,1004,1005,1006,1007,1008,1009,1010,1011,1012,1013,1014,1015,1016,1017,1018,1019,1020,1021,1022,1023,1024,1025] THEN
        TotalL := CodeP;
    END;

    BEGIN
    END.
  }
}
`

// TestFormatTokensCleanBodyParity verifies that the shared lazy token stream
// and all fast-paths leave clean bodies untouched through formatCodeBody,
// Process and ModeAnalyze, with zero diagnostics and full idempotency.
func TestFormatTokensCleanBodyParity(t *testing.T) {
	src := tokenPerfCleanCodeunit
	srcBytes := []byte(src)
	cfg := formatPerfRuleConfig()
	ws := testWorkspace(t)

	fx := extractFirstProcBody(t, src)
	direct, diags := formatCodeBody(fx.body, 4, false, cfg, fx.obj, ws, nil, fx.bodyOffset, fx.scope, fx.osym)
	if direct != fx.body {
		t.Fatalf("formatCodeBody changed clean body:\n--- GOT ---\n%s\n--- WANT ---\n%s", direct, fx.body)
	}
	if len(diags) != 0 {
		t.Fatalf("formatCodeBody emitted diagnostics on clean body: %+v", diags)
	}

	res, err := Process(srcBytes, cfg, ws)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed || !bytes.Equal(res.Output, srcBytes) {
		t.Fatalf("Process changed clean body:\n%s", res.Output)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("Process emitted diagnostics on clean body: %+v", res.Diagnostics)
	}

	analysis, err := ProcessWithOptions(srcBytes, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze: %v", err)
	}
	if analysis.Changed || !bytes.Equal(analysis.Output, srcBytes) {
		t.Fatalf("ModeAnalyze changed clean body:\n%s", analysis.Output)
	}
	if len(analysis.Diagnostics) != 0 {
		t.Fatalf("ModeAnalyze emitted diagnostics on clean body: %+v", analysis.Diagnostics)
	}

	// Idempotency: a second formatCodeBody and Process run are no-ops.
	direct2, diags2 := formatCodeBody(direct, 4, false, cfg, fx.obj, ws, nil, fx.bodyOffset, fx.scope, fx.osym)
	if direct2 != direct || len(diags2) != 0 {
		t.Fatalf("formatCodeBody not idempotent on clean body: changed=%v diags=%+v", direct2 != direct, diags2)
	}
	res2, err := Process(res.Output, cfg, ws)
	if err != nil {
		t.Fatalf("Process second run: %v", err)
	}
	if res2.Changed || !bytes.Equal(res2.Output, res.Output) {
		t.Fatalf("Process not idempotent on clean body:\n%s", res2.Output)
	}
}

// TestFormatTokensDirtyBodyParity exercises all formatting sub-passes in one
// procedure (standalone block comment, commented-out code, empty marker pair,
// empty CASE, unnecessary BEGIN..END, keyword casing, duplicate semicolons,
// BEGIN placement, operator spacing, indentation, line wrapping and IN [...]).
// It checks formatCodeBody vs Process vs ModeAnalyze parity and idempotency.
func TestFormatTokensDirtyBodyParity(t *testing.T) {
	src := tokenPerfDirtyCodeunit
	srcBytes := []byte(src)
	cfg := formatPerfRuleConfig()
	ws := testWorkspace(t)

	fx := extractFirstProcBody(t, src)
	direct, directDiags := formatCodeBody(fx.body, 4, false, cfg, fx.obj, ws, nil, fx.bodyOffset, fx.scope, fx.osym)
	if direct == fx.body {
		t.Fatal("formatCodeBody made no changes to dirty body")
	}
	if len(directDiags) == 0 {
		t.Fatal("formatCodeBody emitted no diagnostics on dirty body")
	}

	// Every cleanup/formatting sub-pass must have fired on the direct result.
	for _, forbidden := range []string{
		"standalone block comment",
		"Deprecated",
		"NAV-46641",
		"RemovedInside",
		"RemovedDeprecated",
		"CASE CodeP OF",
		";;",
		"if codeP > 0 then begin",
	} {
		if strings.Contains(direct, forbidden) {
			t.Errorf("formatCodeBody result still contains %q:\n%s", forbidden, direct)
		}
	}
	if !strings.Contains(direct, "// - keep this explanatory comment") {
		t.Errorf("protected explanatory comment was removed:\n%s", direct)
	}
	if !strings.Contains(direct, "IF codeP > 0 THEN") {
		t.Errorf("keyword casing/BEGIN placement did not fire:\n%s", direct)
	}
	if !strings.Contains(direct, "TotalL := CodeP;") {
		t.Errorf("operator spacing did not fire:\n%s", direct)
	}
	if !strings.Contains(direct, "totalL := totalL + 1;") || !strings.Contains(direct, "totalL := totalL + 2;") {
		t.Errorf("operator spacing/indentation did not fire:\n%s", direct)
	}
	if strings.Count(direct, "IF codeP > 0 THEN") != 3 {
		t.Errorf("expected three formatted IF statements, got:\n%s", direct)
	}
	if !strings.Contains(direct, "MESSAGE(\n") || !strings.Contains(direct, "IF CodeP IN\n") {
		t.Errorf("overlong line/IN-list formatting did not fire:\n%s", direct)
	}

	res, err := Process(srcBytes, cfg, ws)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if !res.Changed {
		t.Fatal("Process reported no change for dirty body")
	}
	// formatCodeBody direct output must match the procedure body produced by
	// Process (only body changes are expected with the format-only config).
	outFx := extractFirstProcBody(t, string(res.Output))
	if outFx.body != direct {
		t.Fatalf("formatCodeBody vs Process parity mismatch:\n--- formatCodeBody ---\n%s\n--- Process ---\n%s", direct, outFx.body)
	}

	// Idempotency of Process output.
	res2, err := Process(res.Output, cfg, ws)
	if err != nil {
		t.Fatalf("Process second run: %v", err)
	}
	if res2.Changed || !bytes.Equal(res2.Output, res.Output) {
		t.Fatalf("Process output not idempotent:\n--- FIRST ---\n%s\n--- SECOND ---\n%s", res.Output, res2.Output)
	}

	// Analyze is read-only, preserves the input buffer, and reports the same
	// formatting diagnostics as Process on this fixture. Final overlong-line
	// warnings are intentionally mode-specific (Analyze inspects the immutable
	// original lines; Process inspects the wrapped output), so compare the
	// actionable cleanup/formatting diagnostics separately.
	analysis, err := ProcessWithOptions(srcBytes, cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ModeAnalyze: %v", err)
	}
	if analysis.Changed || !bytes.Equal(analysis.Output, srcBytes) {
		t.Fatalf("ModeAnalyze mutated input:\n%s", analysis.Output)
	}
	if len(analysis.Diagnostics) == 0 {
		t.Fatal("ModeAnalyze emitted no diagnostics for dirty body")
	}
	if got, want := formatDiagSignaturesForParity(analysis.Diagnostics), formatDiagSignaturesForParity(res.Diagnostics); !reflect.DeepEqual(got, want) {
		t.Fatalf("Analyze vs Process diagnostic parity mismatch:\n--- Analyze ---\n%v\n--- Process ---\n%v", got, want)
	}
	foundOverlong := false
	for _, d := range analysis.Diagnostics {
		if strings.Contains(d.ProblemMessage(i18n.LangENU), "132-character limit") {
			foundOverlong = true
			break
		}
	}
	if !foundOverlong {
		t.Errorf("Analyze should warn about overlong original lines: %+v", analysis.Diagnostics)
	}
}

// formatDiagSignaturesForParity drops final read-only overlong-line warnings,
// whose line numbers/messages legitimately differ between Analyze (immutable
// input) and Process (wrapped output).
func formatDiagSignaturesForParity(ds []Diagnostic) []string {
	filtered := make([]Diagnostic, 0, len(ds))
	for _, d := range ds {
		if strings.Contains(d.ProblemMessage(i18n.LangENU), "132-character limit") {
			continue
		}
		filtered = append(filtered, d)
	}
	return diagSignatures(filtered)
}

// TestFormatWithTokensHelpersParity compares every *WithTokens helper against
// its legacy wrapper on dirty input, and verifies none of them mutate the
// shared token slice.
func TestFormatWithTokensHelpersParity(t *testing.T) {
	fx := extractFirstProcBody(t, tokenPerfDirtyCodeunit)
	// Include a multi-line inline block comment so blockCommentLineSetFromTokens
	// is exercised for spacing and indentation as well.
	sample := fx.body
	extra := "BEGIN\n  X := 1 { inline\n    messy:=2;\n    };\n  Do(A,B);\nEND;\n"
	cfg := config.Default()
	ws := testWorkspace(t)
	obj := &objectfile.ObjectFile{Raw: sample}

	run := func(name string, tokens, snapshot []cal.Token, legacy, withTokens func() (string, bool)) {
		t.Helper()
		gotLegacy, changedLegacy := legacy()
		gotTokens, changedTokens := withTokens()
		if gotLegacy != gotTokens || changedLegacy != changedTokens {
			t.Errorf("%s parity mismatch: legacy=(%q,%v) tokens=(%q,%v)", name, gotLegacy, changedLegacy, gotTokens, changedTokens)
		}
		if !reflect.DeepEqual(tokens, snapshot) {
			t.Errorf("%s mutated the shared token slice", name)
		}
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "dirty-object", body: sample},
		{name: "inline-block-comment", body: extra},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			tokens := cal.Lex(body)
			obj.Raw = body
			tokensFor := func() ([]cal.Token, []cal.Token) {
				return tokens, append([]cal.Token(nil), tokens...)
			}

			{
				toks, snap := tokensFor()
				run("applyKeywordCasingForObject",
					toks, snap,
					func() (string, bool) { return applyKeywordCasing(body, nil, nil, nil, ws) },
					func() (string, bool) {
						return applyKeywordCasingForObjectWithTokens(body, toks, nil, nil, nil, obj, ws)
					})
			}
			{
				toks, snap := tokensFor()
				run("applyBlankLinesAndSemicolons",
					toks, snap,
					func() (string, bool) { return applyBlankLinesAndSemicolons(body, nil) },
					func() (string, bool) {
						return applyBlankLinesAndSemicolonsWithTokens(body, toks, nil)
					})
			}
			{
				toks, snap := tokensFor()
				run("applyBeginPlacement",
					toks, snap,
					func() (string, bool) { return applyBeginPlacement(body, "\n", nil, 132, 4, 2) },
					func() (string, bool) {
						return applyBeginPlacementWithTokens(body, toks, "\n", nil, 132, 4, 2)
					})
			}
			{
				toks, snap := tokensFor()
				run("applySpacing",
					toks, snap,
					func() (string, bool) { return applySpacing(body, nil) },
					func() (string, bool) {
						return applySpacingWithTokens(body, toks, nil)
					})
			}
			{
				toks, snap := tokensFor()
				run("indentCodeBody",
					toks, snap,
					func() (string, bool) {
						return indentCodeBody(body, 4, 2, false, nil, defaultCodeMarkerRE)
					},
					func() (string, bool) {
						return indentCodeBodyWithTokens(body, toks, 4, 2, false, nil, defaultCodeMarkerRE)
					})
			}
			{
				toks, snap := tokensFor()
				gotLegacy, removedLegacy, diagsLegacy := removeCommentedCode(body, nil, cfg, obj, 0)
				gotTokens, removedTokens, diagsTokens := removeCommentedCodeWithTokens(body, toks, nil, cfg, obj, 0)
				if gotLegacy != gotTokens || !reflect.DeepEqual(removedLegacy, removedTokens) || !reflect.DeepEqual(diagsLegacy, diagsTokens) {
					t.Errorf("removeCommentedCode parity mismatch: legacy=%q tokens=%q", gotLegacy, gotTokens)
				}
				if !reflect.DeepEqual(toks, snap) {
					t.Errorf("removeCommentedCodeWithTokens mutated the shared token slice")
				}
			}
			{
				toks, snap := tokensFor()
				gotLegacy, diagsLegacy := removeUnnecessaryBeginEnd(body, nil, obj, 0)
				gotTokens, diagsTokens := removeUnnecessaryBeginEndWithTokens(body, toks, nil, obj, 0)
				if gotLegacy != gotTokens || !reflect.DeepEqual(diagsLegacy, diagsTokens) {
					t.Errorf("removeUnnecessaryBeginEnd parity mismatch: legacy=%q tokens=%q", gotLegacy, gotTokens)
				}
				if !reflect.DeepEqual(toks, snap) {
					t.Errorf("removeUnnecessaryBeginEndWithTokens mutated the shared token slice")
				}
			}
		})
	}
}

// TestRemoveCommentedCodeDetailedFastPath verifies the zero-allocation early
// return when a body contains neither '{' nor "//".
func TestRemoveCommentedCodeDetailedFastPath(t *testing.T) {
	body := "BEGIN\r\n  X := 1;\r\nEND;\r\n"
	cfg := config.Default()
	obj := &objectfile.ObjectFile{Raw: body}

	allocs := testing.AllocsPerRun(100, func() {
		out, removed, removals, diags := removeCommentedCodeDetailed(body, nil, cfg, obj, 0)
		if out != body || removed != nil || removals != nil || diags != nil {
			t.Fatalf("fast-path returned unexpected result: out=%q removed=%v removals=%v diags=%v", out, removed, removals, diags)
		}
	})
	if allocs != 0 {
		t.Errorf("removeCommentedCodeDetailed fast-path allocated %.2f times/run, want 0", allocs)
	}
}

// TestRemoveEmptyMarkerPairsDetailedFastPath verifies the zero-allocation early
// return when there is no "//", and when "//" exists but neither "<<" nor ">>".
func TestRemoveEmptyMarkerPairsDetailedFastPath(t *testing.T) {
	cfg := config.Default()
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "no-slash", body: "BEGIN\r\n  X := 1;\r\nEND;\r\n"},
		{name: "slash-without-marker", body: "BEGIN\r\n  // explanatory comment\r\n  X := 1;\r\nEND;\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			obj := &objectfile.ObjectFile{Raw: body}
			allocs := testing.AllocsPerRun(100, func() {
				out, edits, diags := removeEmptyMarkerPairsDetailed(body, nil, cfg, obj, 0)
				if out != body || edits != nil || diags != nil {
					t.Fatalf("fast-path returned unexpected result: out=%q edits=%v diags=%v", out, edits, diags)
				}
			})
			if allocs != 0 {
				t.Errorf("removeEmptyMarkerPairsDetailed fast-path allocated %.2f times/run, want 0", allocs)
			}
		})
	}
}

// TestRemoveUnnecessaryBeginEndWithTokens covers both a full procedure body
// (outermost BEGIN is skipped) and a single-BEGIN standalone fragment (eligible
// because its BEGIN follows THEN), while reusing caller-provided tokens.
func TestRemoveUnnecessaryBeginEndWithTokens(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		want       string
		wantChange bool
	}{
		{
			name:       "full-body-only-outer-begin",
			body:       "BEGIN\r\n  DoA();\r\nEND;\r\n",
			want:       "BEGIN\r\n  DoA();\r\nEND;\r\n",
			wantChange: false,
		},
		{
			name:       "full-body-nested-unwrapped",
			body:       "BEGIN\r\n  IF X THEN BEGIN Y := 1; END;\r\nEND;\r\n",
			want:       "BEGIN\r\n  IF X THEN Y := 1;\r\nEND;\r\n",
			wantChange: true,
		},
		{
			name:       "single-begin-fragment",
			body:       "IF X THEN BEGIN Y := 1; END;",
			want:       "IF X THEN Y := 1;",
			wantChange: true,
		},
		{
			name:       "no-begin",
			body:       "DoA();",
			want:       "DoA();",
			wantChange: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obj := &objectfile.ObjectFile{Raw: tc.body}
			tokens := cal.Lex(tc.body)
			snapshot := append([]cal.Token(nil), tokens...)
			got, diags := removeUnnecessaryBeginEndWithTokens(tc.body, tokens, nil, obj, 0)
			if got != tc.want {
				t.Fatalf("removeUnnecessaryBeginEndWithTokens:\n got: %q\nwant: %q", got, tc.want)
			}
			if !reflect.DeepEqual(tokens, snapshot) {
				t.Fatal("removeUnnecessaryBeginEndWithTokens mutated initTokens")
			}
			legacy, legacyDiags := removeUnnecessaryBeginEnd(tc.body, nil, obj, 0)
			if legacy != got || !reflect.DeepEqual(legacyDiags, diags) {
				t.Fatalf("legacy parity mismatch: legacy=(%q,%+v) tokens=(%q,%+v)", legacy, legacyDiags, got, diags)
			}
			if tc.wantChange {
				if !hasDiag(diags, SeverityInfo, "removed unnecessary BEGIN") {
					t.Fatalf("expected removal diagnostic, got %+v", diags)
				}
			} else if len(diags) != 0 {
				t.Fatalf("unexpected diagnostics on clean body: %+v", diags)
			}
			for _, d := range diags {
				if d.Rule != config.RuleBeginPlacement {
					t.Fatalf("unexpected diagnostic rule %q in %+v", d.Rule, d)
				}
			}
		})
	}
}

const tokenPerfPartialBase = `OBJECT Codeunit 50993 Token Reuse Partial
{
  OBJECT-PROPERTIES
  {
    Date=20.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE BigProc@1(CodeP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      // explanatory old comment stays
      X := 1;
      Y := 2;
      Z := X + Y;
      TotalL := Z;
      MESSAGE('%1', TotalL);
    END;

    BEGIN
    END.
  }
}
`

const tokenPerfPartialCurrent = `OBJECT Codeunit 50993 Token Reuse Partial
{
  OBJECT-PROPERTIES
  {
    Date=20.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE BigProc@1(CodeP@1000 : Integer);
    VAR
      TotalL@1001 : Integer;
    BEGIN
      // explanatory old comment stays
      // RemovedDeprecated := 3;
      X:=1;;
      IF CodeP>0 THEN BEGIN TotalL:=CodeP; END;
      Y := 2;
      Z := X + Y;
      TotalL := Z;
      MESSAGE('%1', TotalL);
    END;

    BEGIN
    END.
  }
}
`

// TestPartialFormatTokenInvalidation drives ModePartial through formatCodeBody
// so that `cur` mutates in several sub-passes (comment removal, BEGIN..END
// unwrap, duplicate semicolons, spacing, BEGIN placement and indentation).
// Stale tokens after any advanceBody() would corrupt offsets/output.
func TestPartialFormatTokenInvalidation(t *testing.T) {
	base := tokenPerfPartialBase
	current := tokenPerfPartialCurrent
	cfg := formatPerfRuleConfig()
	cfg.Diff.MaxOldFunctionLines = 4 // old body (10 lines) -> ModePartial
	ws := testWorkspace(t)

	baseFx := extractFirstProcBody(t, base)
	currFx := extractFirstProcBody(t, current)
	oldBody := baseFx.obj.Code.Raw[baseFx.proc.BodyStart:baseFx.proc.BodyEnd]
	us := &diffscope.UnitScope{
		Mode:       diffscope.ModePartial,
		OldBodyRaw: oldBody,
	}

	direct, directDiags := formatCodeBody(currFx.body, 4, false, cfg, currFx.obj, ws, us, currFx.bodyOffset, currFx.scope, currFx.osym)
	if direct == currFx.body {
		t.Fatal("partial formatCodeBody made no changes")
	}
	if len(directDiags) == 0 {
		t.Fatal("partial formatCodeBody emitted no diagnostics")
	}
	for _, forbidden := range []string{"RemovedDeprecated", ";;", "BEGIN TotalL", "IF CodeP>0"} {
		if strings.Contains(direct, forbidden) {
			t.Errorf("partial result still contains %q:\n%s", forbidden, direct)
		}
	}
	for _, want := range []string{
		"// explanatory old comment stays",
		"Y := 2;",
		"Z := X + Y;",
		"TotalL := Z;",
		"MESSAGE('%1', TotalL);",
		"IF CodeP > 0 THEN",
	} {
		if !strings.Contains(direct, want) {
			t.Errorf("partial result missing %q:\n%s", want, direct)
		}
	}
	// Unchanged old lines must remain byte-for-byte verbatim in ModePartial.
	for _, untouched := range []string{
		"      // explanatory old comment stays\n",
		"      Y := 2;\n",
		"      Z := X + Y;\n",
		"      TotalL := Z;\n",
		"      MESSAGE('%1', TotalL);\n",
	} {
		if !strings.Contains(direct, untouched) {
			t.Errorf("partial result modified untouched line %q:\n%s", untouched, direct)
		}
	}

	res, err := ProcessDiff([]byte(base), []byte(current), cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff: %v", err)
	}
	if !res.Changed {
		t.Fatal("ProcessDiff reported no change")
	}
	outFx := extractFirstProcBody(t, string(res.Output))
	if outFx.body != direct {
		t.Fatalf("partial formatCodeBody vs ProcessDiff parity mismatch:\n--- formatCodeBody ---\n%s\n--- ProcessDiff ---\n%s", direct, outFx.body)
	}

	// Diff-mode idempotency: rerunning ProcessDiff(base, output) is a no-op.
	res2, err := ProcessDiff([]byte(base), res.Output, cfg, ws)
	if err != nil {
		t.Fatalf("ProcessDiff second run: %v", err)
	}
	if res2.Changed || !bytes.Equal(res2.Output, res.Output) {
		t.Fatalf("partial output not idempotent:\n--- FIRST ---\n%s\n--- SECOND ---\n%s", res.Output, res2.Output)
	}

	// Read-only diff analyze preserves the current buffer.
	analysis, err := ProcessDiffWithOptions([]byte(base), []byte(current), cfg, ws, ProcessOptions{Mode: ModeAnalyze})
	if err != nil {
		t.Fatalf("ProcessDiff ModeAnalyze: %v", err)
	}
	if analysis.Changed || !bytes.Equal(analysis.Output, []byte(current)) {
		t.Fatalf("ProcessDiff ModeAnalyze mutated input:\n%s", analysis.Output)
	}
	assertAnalyzeDiagnosticsValid(t, []byte(current), analysis.Diagnostics)
}
