package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
)

const cal050Fixture = `OBJECT Codeunit 50950 CAL050 Placeholders
{
  OBJECT-PROPERTIES
  {
    Date=10.12.26;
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
      GlobalMsg@1000 : TextConst '@@@Do not translate %1 %2;ENU=Document %1 was posted;RUS=Document %1 was posted';
      GlobalErr@1001 : TextConst 'ENU=Bad value %1;RUS=Bad value %1 %2';
      SomeTextL@1002 : Text[250];

    PROCEDURE Basics@1(ItemNo@1000 : Code[20]; Qty@1001 : Integer);
    VAR
      TextL@1000 : Text[100];
      LocalErrL@1003 : TextConst 'ENU=Local error %1;RUS=Local error %1';
      ResultL@1004 : Text[250];
    BEGIN
      ResultL := STRSUBSTNO('Item %1', ItemNo);
      ResultL := STRSUBSTNO('Item %1 %2', ItemNo);
      ResultL := STRSUBSTNO('Item', ItemNo);
      ERROR('%1 and %3', ItemNo);
      ERROR();
      ERROR('');
      MESSAGE('%1', ItemNo, Qty);
      IF CONFIRM('Proceed?') THEN;
      IF CONFIRM('Proceed with %1?', TRUE) THEN;
      IF CONFIRM('Proceed with %1?', TRUE, ItemNo) THEN;
      IF CONFIRM('Proceed with %1 %2?', TRUE, ItemNo) THEN;
      ERROR(STRSUBSTNO('Item %1', ItemNo));
      ERROR(STRSUBSTNO('Item %1 %2', ItemNo));
      Obj.ERROR('a %1');
      MESSAGE(SomeTextL, ItemNo);
      MESSAGE('%0 is fine', ItemNo);
      STRSUBSTNO('%1 and %12', ItemNo, Qty);
      ERROR('It''s %1 now', ItemNo);
      TextL := 'unused %1 %2';
      ERROR(GlobalMsg, ItemNo);
      ERROR(GlobalMsg);
      ERROR(GlobalErr, ItemNo);
      ERROR(LocalErrL, ItemNo);
    END;

    PROCEDURE Shadowed@4(A@1000 : Integer);
    VAR
      MESSAGE@1000 : Boolean;
      ERROR@1001 : Boolean;
      STRSUBSTNO@1002 : Boolean;
    BEGIN
      MESSAGE('%1 %2', A);
      ERROR('%1 %2', A);
      STRSUBSTNO('%1 %2 %3', A);
    END;

    BEGIN
    END.
  }
}
`

func cal050Run(t *testing.T, src string, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	if cfg == nil {
		cfg = config.Default()
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	return runStringPlaceholderCheck(obj, cfg, fscope)
}

func cal050LineOf(t *testing.T, src, substr string) int {
	t.Helper()
	for i, line := range strings.Split(src, "\n") {
		if strings.Contains(strings.TrimRight(line, "\r"), substr) {
			return i + 1
		}
	}
	t.Fatalf("fixture line containing %q not found", substr)
	return 0
}

func cal050At(diags []Diagnostic, line int) []Diagnostic {
	var res []Diagnostic
	for _, d := range diags {
		if d.Line == line {
			res = append(res, d)
		}
	}
	return res
}

func TestCAL050Basics(t *testing.T) {
	diags := cal050Run(t, cal050Fixture, nil, nil)

	cases := []struct {
		substr string
		want   int
		inMsg  string // must appear in the first warning message ("" = any)
	}{
		{"ResultL := STRSUBSTNO('Item %1', ItemNo)", 0, ""},
		{"ResultL := STRSUBSTNO('Item %1 %2', ItemNo)", 1, "up to %2"},
		{"ResultL := STRSUBSTNO('Item', ItemNo)", 1, "no placeholders"},
		{"ERROR('%1 and %3', ItemNo)", 1, "up to %3"},
		{"ERROR();", 0, ""},
		{"ERROR('');", 0, ""},
		{"MESSAGE('%1', ItemNo, Qty)", 1, "2 value argument(s)"},
		{"CONFIRM('Proceed?')", 0, ""},
		{"CONFIRM('Proceed with %1?', TRUE) THEN;", 1, "up to %1"},
		{"CONFIRM('Proceed with %1?', TRUE, ItemNo)", 0, ""},
		{"CONFIRM('Proceed with %1 %2?', TRUE, ItemNo)", 1, "up to %2"},
		{"ERROR(STRSUBSTNO('Item %1', ItemNo))", 0, ""},
		{"ERROR(STRSUBSTNO('Item %1 %2', ItemNo))", 1, "STRSUBSTNO"},
		{"Obj.ERROR('a %1')", 0, ""},
		{"MESSAGE(SomeTextL, ItemNo)", 0, ""},
		{"MESSAGE('%0 is fine', ItemNo)", 1, "no placeholders"},
		{"STRSUBSTNO('%1 and %12', ItemNo, Qty)", 1, "up to %12"},
		{"ERROR('It''s %1 now', ItemNo)", 0, ""},
		{"TextL := 'unused %1 %2'", 0, ""},
	}
	for _, c := range cases {
		line := cal050LineOf(t, cal050Fixture, c.substr)
		got := cal050At(diags, line)
		if len(got) != c.want {
			t.Errorf("%q at line %d: expected %d warning(s), got %+v", c.substr, line, c.want, got)
			continue
		}
		if c.inMsg != "" && !strings.Contains(got[0].Message, c.inMsg) {
			t.Errorf("%q: message %q must contain %q", c.substr, got[0].Message, c.inMsg)
		}
	}
}

func TestCAL050ShadowedBuiltinsIgnored(t *testing.T) {
	diags := cal050Run(t, cal050Fixture, nil, nil)
	// Local vars MESSAGE / ERROR / STRSUBSTNO shadow the builtins.
	for _, substr := range []string{
		"MESSAGE('%1 %2', A);",
		"ERROR('%1 %2', A);",
		"STRSUBSTNO('%1 %2 %3', A);",
	} {
		line := cal050LineOf(t, cal050Fixture, substr)
		if got := cal050At(diags, line); len(got) != 0 {
			t.Errorf("shadowed builtin %q must be ignored, got %+v", substr, got)
		}
	}

	// Global VAR of the same name shadows the builtin in every unit.
	globalShadow := strings.Replace(cal050Fixture,
		"      SomeTextL@1002 : Text[250];",
		"      SomeTextL@1002 : Text[250];\n      ERROR@1009 : Boolean;", 1)
	if globalShadow == cal050Fixture {
		t.Fatal("fixture replacement failed")
	}
	diags = cal050Run(t, globalShadow, nil, nil)
	line := cal050LineOf(t, globalShadow, "ERROR('%1 and %3', ItemNo);")
	if got := cal050At(diags, line); len(got) != 0 {
		t.Errorf("globally shadowed ERROR must be ignored, got %+v", got)
	}
}

func TestCAL050SeverityAndFixed(t *testing.T) {
	diags := cal050Run(t, cal050Fixture, nil, nil)
	if len(diags) == 0 {
		t.Fatal("expected CAL050 diagnostics")
	}
	for _, d := range diags {
		if d.Rule != config.RuleStringPlaceholders {
			t.Errorf("unexpected rule %q", d.Rule)
		}
		if d.Severity != SeverityWarning {
			t.Errorf("expected warning severity, got %q", d.Severity)
		}
		if d.Fixed {
			t.Errorf("CAL050 diagnostics must never be marked fixed: %+v", d)
		}
	}
}

func TestCAL050TextConstLanguages(t *testing.T) {
	diags := cal050Run(t, cal050Fixture, nil, nil)

	// GlobalMsg: ENU and RUS both have exactly %1, one arg supplied -> clean.
	line := cal050LineOf(t, cal050Fixture, "ERROR(GlobalMsg, ItemNo);")
	if got := cal050At(diags, line); len(got) != 0 {
		t.Errorf("matching TextConst must not warn: %+v", got)
	}

	// GlobalMsg with 0 value args: ENU and RUS both mismatch -> 2 warnings with lang codes.
	line = cal050LineOf(t, cal050Fixture, "ERROR(GlobalMsg);")
	got := cal050At(diags, line)
	if len(got) != 2 {
		t.Fatalf("expected ENU+RUS warnings for ERROR(GlobalMsg), got %+v", got)
	}
	langs := map[string]bool{}
	for _, d := range got {
		if !strings.Contains(d.Message, "TextConst GlobalMsg") {
			t.Errorf("message must name the TextConst variable: %q", d.Message)
		}
		for _, l := range []string{"(ENU)", "(RUS)"} {
			if strings.Contains(d.Message, l) {
				langs[l] = true
			}
		}
	}
	if !langs["(ENU)"] || !langs["(RUS)"] {
		t.Errorf("expected one ENU and one RUS warning, got %+v", got)
	}

	// GlobalErr: ENU=%1 matches 1 arg, RUS=%1 %2 mismatches -> only RUS warns.
	line = cal050LineOf(t, cal050Fixture, "ERROR(GlobalErr, ItemNo);")
	got = cal050At(diags, line)
	if len(got) != 1 || !strings.Contains(got[0].Message, "(RUS)") || strings.Contains(got[0].Message, "(ENU)") {
		t.Errorf("expected exactly one RUS-only warning for GlobalErr, got %+v", got)
	}

	// Local TextConst (local VAR wins over same-named global): matches -> clean.
	line = cal050LineOf(t, cal050Fixture, "ERROR(LocalErrL, ItemNo);")
	if got := cal050At(diags, line); len(got) != 0 {
		t.Errorf("matching local TextConst must not warn: %+v", got)
	}
}

func TestCAL050TextConstQuotedAndCommentSegments(t *testing.T) {
	src := strings.Replace(cal050Fixture,
		"GlobalMsg@1000 : TextConst '@@@Do not translate %1 %2;ENU=Document %1 was posted;RUS=Document %1 was posted';",
		"GlobalMsg@1000 : TextConst '@@@Do not translate %1 %2;ENU=\"; %1 weird = text\";RUS=Document %1 %2 was posted';", 1)
	if src == cal050Fixture {
		t.Fatal("fixture replacement failed")
	}
	line := cal050LineOf(t, src, "ERROR(GlobalMsg);")
	diags := cal050Run(t, src, nil, nil)
	got := cal050At(diags, line)
	// The @@@ comment segment (with %1 %2) is ignored; the quoted ENU value
	// ("; %1 weird = text" containing ';' and '=') and the RUS value both warn.
	if len(got) != 2 {
		t.Fatalf("expected exactly ENU+RUS warnings, comment segment ignored, got %+v", got)
	}
	langs := map[string]bool{}
	for _, d := range got {
		for _, l := range []string{"(ENU)", "(RUS)"} {
			if strings.Contains(d.Message, l) {
				langs[l] = true
			}
		}
	}
	if !langs["(ENU)"] || !langs["(RUS)"] {
		t.Errorf("expected one ENU and one RUS warning, got %+v", got)
	}
}

func TestCAL050EmbeddedTrigger(t *testing.T) {
	src := strings.Join([]string{
		"OBJECT Table 50951 CAL050 Trigger",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=10.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		"    { 1   ;   ;Flag              ;Boolean        ;OnValidate=BEGIN",
		"                                                    MESSAGE('Field %1 changed', 1);",
		"                                                    ERROR('%1 %2', 1);",
		"                                                  END;",
		"    }",
		"  }",
		"  CODE",
		"  {",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")

	diags := cal050Run(t, src, nil, nil)
	if len(diags) != 1 {
		t.Fatalf("expected exactly one trigger warning, got %+v", diags)
	}
	d := diags[0]
	lines := strings.Split(src, "\n")
	target := strings.TrimRight(lines[d.Line-1], "\r")
	if !strings.Contains(target, "ERROR('%1 %2', 1)") {
		t.Fatalf("warning must hit the mismatch line, got line %d: %q", d.Line, target)
	}
	if !strings.Contains(d.Message, "ERROR") || !strings.Contains(d.Message, "up to %2") {
		t.Fatalf("unexpected message %q", d.Message)
	}
}

func TestCAL050DiffModes(t *testing.T) {
	base := `OBJECT Codeunit 50952 CAL050 Diff
{
  OBJECT-PROPERTIES
  {
    Date=10.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE Untouched@1(A@1000 : Integer);
    BEGIN
      MESSAGE('skip me %1 %2', A);
    END;

    PROCEDURE Large@2(A@1000 : Integer);
    VAR
      X@1001 : Integer;
    BEGIN
      X := A;
      X := X + 1;
      X := X + 2;
      X := X + 3;
      X := X + 4;
      X := X + 5;
      ERROR('old stays silent %1 %2', A);
    END;

    BEGIN
    END.
  }
}
`
	modified := strings.Replace(base,
		"      X := X + 5;\n",
		"      X := X + 5;\n      MESSAGE('added warns %1 %2', A);\n", 1)
	modified = strings.Replace(modified,
		"    PROCEDURE Untouched@1(A@1000 : Integer);",
		"    PROCEDURE New@3(A@1000 : Integer);\n    BEGIN\n      MESSAGE('brand new %1 %2', A);\n    END;\n\n    PROCEDURE Untouched@1(A@1000 : Integer);", 1)
	if modified == base {
		t.Fatal("fixture modification failed")
	}

	fscope, err := diffscope.Build([]byte(base), []byte(modified), 5)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	diags := cal050Run(t, modified, nil, fscope)

	// ModeSkip: the untouched procedure stays silent.
	line := cal050LineOf(t, modified, "skip me")
	if got := cal050At(diags, line); len(got) != 0 {
		t.Errorf("ModeSkip unit must not warn: %+v", got)
	}
	// ModePartial: only the newly added mismatched line warns.
	line = cal050LineOf(t, modified, "added warns")
	if got := cal050At(diags, line); len(got) != 1 {
		t.Errorf("ModePartial changed line must warn once: %+v", got)
	}
	line = cal050LineOf(t, modified, "old stays silent")
	if got := cal050At(diags, line); len(got) != 0 {
		t.Errorf("ModePartial unchanged old line must not warn: %+v", got)
	}
	// ModeFull: the brand-new procedure warns.
	line = cal050LineOf(t, modified, "brand new")
	if got := cal050At(diags, line); len(got) != 1 {
		t.Errorf("ModeFull new procedure must warn: %+v", got)
	}

	// FullFileScope (ModeFull everywhere): all four mismatch lines warn.
	if full := cal050Run(t, modified, nil, diffscope.FullFileScope()); len(full) != 4 {
		t.Fatalf("full scope: expected 4 warnings, got %+v", full)
	}
}

func TestCAL050Disabled(t *testing.T) {
	cfg := config.Default()
	cfg.SetRuleEnabled(config.RuleStringPlaceholders, false)
	if diags := cal050Run(t, cal050Fixture, cfg, nil); len(diags) != 0 {
		t.Fatalf("disabled CAL050 must produce no diagnostics, got %+v", diags)
	}
}

func TestCAL050ProcessReadOnly(t *testing.T) {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleStringPlaceholders, true)
	ws := objectfile.NewWorkspaceIndex(t.TempDir(), cfg.FileNaming)

	res, err := Process([]byte(cal050Fixture), cfg, ws)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Changed {
		t.Fatalf("CAL050 is check-only, res.Changed must be false:\n%s", string(res.Output))
	}
	if string(res.Output) != cal050Fixture {
		t.Fatal("CAL050 must not modify file bytes")
	}
	var found int
	for _, d := range res.Diagnostics {
		if d.Rule == config.RuleStringPlaceholders && !d.Fixed && d.Severity == SeverityWarning {
			found++
		}
	}
	if found == 0 {
		t.Fatalf("expected CAL050 warnings end-to-end, got %+v", res.Diagnostics)
	}
}

func TestCAL050ProcessAfterCAL006UsesTextConst(t *testing.T) {
	src := strings.Replace(cal050Fixture,
		"      ERROR('%1 and %3', ItemNo);",
		"      ERROR('Please check entry %1 and step %3 before posting now', ItemNo);", 1)
	if src == cal050Fixture {
		t.Fatal("fixture replacement failed")
	}
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(t.TempDir(), cfg.FileNaming)

	res, err := Process([]byte(src), cfg, ws)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	out := string(res.Output)

	var warn *Diagnostic
	for i := range res.Diagnostics {
		d := &res.Diagnostics[i]
		if d.Rule == config.RuleStringPlaceholders && !d.Fixed &&
			strings.Contains(d.Message, "ERROR TextConst") && strings.Contains(d.Message, "up to %3") {
			warn = d
		}
	}
	if warn == nil {
		t.Fatalf("expected CAL050 warning resolved through a promoted TextConst, got %+v", res.Diagnostics)
	}
	name := ""
	// The message names the TextConst variable: extract it from "TextConst <name> (".
	if idx := strings.Index(warn.Message, "TextConst "); idx >= 0 {
		rest := warn.Message[idx+len("TextConst "):]
		if sp := strings.IndexByte(rest, ' '); sp > 0 {
			name = rest[:sp]
		}
	}
	if name == "" {
		t.Fatalf("cannot extract TextConst name from %q", warn.Message)
	}
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[warn.Line-1], "ERROR("+name) {
		t.Fatalf("warning line %d must be the promoted call: %q", warn.Line, lines[warn.Line-1])
	}
}
