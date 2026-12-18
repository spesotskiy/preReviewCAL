package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

func cal069TestConfig() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleRelationLength, true)
	return cfg
}

func cal069TargetTable(id int, name string, fields []string, key string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OBJECT Table %d %s\n{\n  FIELDS\n  {\n", id, name)
	for _, f := range fields {
		b.WriteString("    " + f + "\n")
	}
	b.WriteString("  }\n")
	if key != "" {
		fmt.Fprintf(&b, "  KEYS\n  {\n    {    ;%-40s ;Clustered=Yes }\n  }\n", key)
	}
	b.WriteString("  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func cal069TestWS(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	cfg := cal069TestConfig()
	ws := objectfile.NewWorkspaceIndex("", cfg.FileNaming)
	tables := []string{
		cal069TargetTable(50101, "CAL069 Target", []string{
			"{ 1   ;   ;Code                ;Code20         }",
		}, "Code"),
		cal069TargetTable(50102, "CAL069 Named Target", []string{
			"{ 1   ;   ;Code                ;Code20         }",
			"{ 2   ;   ;Long Text           ;Text30         }",
		}, "Code"),
		cal069TargetTable(50103, "CAL069 Composite Target", []string{
			"{ 1   ;   ;Document Type       ;Option         }",
			"{ 2   ;   ;No.                 ;Code20         }",
			"{ 3   ;   ;Long Text           ;Text30         }",
		}, "Document Type,No."),
		cal069TargetTable(50104, "CAL069 Empty Key", []string{
			"{ 1   ;   ;Value               ;Text20         }",
		}, ""),
		cal069TargetTable(50105, "CAL069 Int Target", []string{
			"{ 1   ;   ;Qty                 ;Integer        }",
		}, "Qty"),
		cal069TargetTable(50106, "CAL069 Dup Name", []string{
			"{ 1   ;   ;Code                ;Code30         }",
		}, "Code"),
		cal069TargetTable(50107, "CAL069 Dup Name", []string{
			"{ 1   ;   ;Code                ;Code30         }",
		}, "Code"),
	}
	for _, src := range tables {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("parse helper table: %v", err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

func cal069Source(fields string) string {
	return fmt.Sprintf(`OBJECT Table 50100 CAL069 Source
{
  FIELDS
  {
%s
  }
  CODE
  {
    BEGIN
    END.
  }
}
`, fields)
}

func cal069Parse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return obj
}

func cal069LineOf(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found", needle)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func cal069Msg(sourceField string, sourceLen int, targetTable, targetField string, targetLen int) string {
	return fmt.Sprintf("TableRelation source field '%s' with length %d is shorter than target field '%s.%s' with length %d (LC0076)",
		sourceField, sourceLen, targetTable, targetField, targetLen)
}

func cal069AssertDiag(t *testing.T, diags []Diagnostic, line int, want string) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL069 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != config.RuleRelationLength {
		t.Errorf("Rule = %q, want %q", d.Rule, config.RuleRelationLength)
	}
	if d.Line != line {
		t.Errorf("Line = %d, want %d", d.Line, line)
	}
	if d.Severity != SeverityWarning || d.Fixed {
		t.Errorf("want unfixed SeverityWarning, got %+v", d)
	}
	if d.Message != want {
		t.Errorf("Message = %q, want %q", d.Message, want)
	}
	if d.MessageKey != i18n.MsgCAL069RelationLength {
		t.Errorf("MessageKey = %q, want %q", d.MessageKey, i18n.MsgCAL069RelationLength)
	}
	if ru := d.LocalizedMessage(i18n.LangRUS); ru == "" || ru == d.Message {
		t.Errorf("LocalizedMessage(rus) = %q must be non-empty and differ from English", ru)
	}
}

func cal069Run(t *testing.T, obj *objectfile.ObjectFile, cfg *config.Config, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) []Diagnostic {
	t.Helper()
	before := obj.Raw
	diags := runRelationLengthCheck(obj, cfg, ws, fs)
	if obj.Raw != before {
		t.Errorf("runRelationLengthCheck must not modify obj.Raw")
	}
	return diags
}

func TestCAL069RelationLengthNumericAndNamedTargets(t *testing.T) {
	ws := cal069TestWS(t)
	cfg := cal069TestConfig()

	t.Run("numeric table id single PK", func(t *testing.T) {
		src := cal069Source(`    { 1   ;   ;Customer No.        ;Code10         ;TableRelation=50101 }`)
		obj := cal069Parse(t, src)
		diags := cal069Run(t, obj, cfg, ws, diffscope.FullFileScope())
		cal069AssertDiag(t, diags, cal069LineOf(t, src, "TableRelation=50101"),
			cal069Msg("Customer No.", 10, "CAL069 Target", "Code", 20))
	})

	t.Run("named table single PK", func(t *testing.T) {
		src := cal069Source(`    { 1   ;   ;Named Ref           ;Text10         ;TableRelation="CAL069 Named Target" }`)
		obj := cal069Parse(t, src)
		diags := cal069Run(t, obj, cfg, ws, diffscope.FullFileScope())
		cal069AssertDiag(t, diags, cal069LineOf(t, src, `TableRelation="CAL069 Named Target"`),
			cal069Msg("Named Ref", 10, "CAL069 Named Target", "Code", 20))
	})

	t.Run("numeric table id explicit field on composite PK table", func(t *testing.T) {
		src := cal069Source(`    { 1   ;   ;Long Ref            ;Code10         ;TableRelation=50103."Long Text" }`)
		obj := cal069Parse(t, src)
		diags := cal069Run(t, obj, cfg, ws, diffscope.FullFileScope())
		cal069AssertDiag(t, diags, cal069LineOf(t, src, `TableRelation=50103."Long Text"`),
			cal069Msg("Long Ref", 10, "CAL069 Composite Target", "Long Text", 30))
	})

	t.Run("named explicit field on its own property line", func(t *testing.T) {
		src := cal069Source("    { 1   ;   ;Long Ref            ;Code10         ;CaptionML=ENU=Long Ref;\n" +
			"                                                   TableRelation=\"CAL069 Named Target\".\"Long Text\" }")
		obj := cal069Parse(t, src)
		diags := cal069Run(t, obj, cfg, ws, diffscope.FullFileScope())
		cal069AssertDiag(t, diags, cal069LineOf(t, src, `TableRelation="CAL069 Named Target"."Long Text"`),
			cal069Msg("Long Ref", 10, "CAL069 Named Target", "Long Text", 30))
	})
}

func TestCAL069RelationLengthSelfTableNameWithoutWorkspace(t *testing.T) {
	src := `OBJECT Table 50100 CAL069 Self Relation
{
  FIELDS
  {
    { 1   ;   ;Code                ;Code20         }
    { 2   ;   ;Parent Code         ;Code10         ;TableRelation="CAL069 Self Relation" }
  }
  KEYS
  {
    {    ;Code                                    ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	obj := cal069Parse(t, src)
	diags := cal069Run(t, obj, cal069TestConfig(), nil, diffscope.FullFileScope())
	cal069AssertDiag(t, diags, cal069LineOf(t, src, `TableRelation="CAL069 Self Relation"`),
		cal069Msg("Parent Code", 10, "CAL069 Self Relation", "Code", 20))
}

func TestCAL069RelationLengthSkipsUnknownAndNonViolatingRelations(t *testing.T) {
	src := cal069Source(`    { 1   ;   ;Equal Ref           ;Code20         ;TableRelation=50102 }
    { 2   ;   ;Longer Ref          ;Text40         ;TableRelation=50101 }
    { 3   ;   ;Integer Ref         ;Integer        ;TableRelation=50101 }
    { 4   ;   ;Unlimited Text      ;Text           ;TableRelation=50101 }
    { 5   ;   ;NonString Target    ;Code10         ;TableRelation=50105.Qty }
    { 6   ;   ;Composite NoField   ;Code10         ;TableRelation=50103 }
    { 7   ;   ;Empty PK            ;Code10         ;TableRelation=50104 }
    { 8   ;   ;Unknown ID          ;Code10         ;TableRelation=59999 }
    { 9   ;   ;Unknown Name        ;Code10         ;TableRelation="Missing Table" }
    { 10  ;   ;Unknown Field       ;Code10         ;TableRelation=50101.Missing }
    { 11  ;   ;Conditional         ;Code10         ;TableRelation=IF (Code=CONST('A')) 50101 ELSE 50102 }
    { 12  ;   ;Where Filter        ;Code10         ;TableRelation=50102 WHERE (Code=CONST('A')) }
    { 13  ;No ;Disabled Field      ;Code10         ;TableRelation=50101 }
    { 14  ;   ;Duplicate Relation  ;Code10         ;TableRelation=50101;TableRelation=50101 }
    { 15  ;   ;Ambiguous Name      ;Code10         ;TableRelation="CAL069 Dup Name" }
    { 16  ;   ;Malformed           ;Code10         ;TableRelation= }`)
	obj := cal069Parse(t, src)
	diags := cal069Run(t, obj, cal069TestConfig(), cal069TestWS(t), diffscope.FullFileScope())
	if len(diags) != 0 {
		t.Fatalf("expected no CAL069 diagnostics for skipped/non-violating relations, got %+v", diags)
	}
	if got := string(obj.ApplyEdits(nil)); got != src {
		t.Errorf("source bytes changed after check")
	}
}

func TestCAL069RelationLengthDisabledAndEmpty(t *testing.T) {
	ws := cal069TestWS(t)
	src := cal069Source(`    { 1   ;   ;Customer No.        ;Code10         ;TableRelation=50101 }`)

	disabled := cal069TestConfig()
	disabled.SetRuleEnabled(config.RuleRelationLength, false)
	obj := cal069Parse(t, src)
	if diags := cal069Run(t, obj, disabled, ws, diffscope.FullFileScope()); len(diags) != 0 {
		t.Fatalf("disabled rule must be a no-op, got %+v", diags)
	}

	noFields := cal069Parse(t, `OBJECT Table 50100 Empty Source
{
  FIELDS
  {
  }
  CODE
  {
    BEGIN
    END.
  }
}
`)
	if diags := cal069Run(t, noFields, cal069TestConfig(), ws, diffscope.FullFileScope()); len(diags) != 0 {
		t.Fatalf("object without fields must produce no diagnostics, got %+v", diags)
	}
	if diags := cal069Run(t, noFields, cal069TestConfig(), ws, nil); len(diags) != 0 {
		t.Fatalf("nil diff scope must still be safe, got %+v", diags)
	}
	if diags := runRelationLengthCheck(nil, cal069TestConfig(), ws, nil); len(diags) != 0 {
		t.Fatalf("nil object must be a no-op, got %+v", diags)
	}

	noRelation := cal069Parse(t, cal069Source(`    { 1   ;   ;Customer No.        ;Code10         }`))
	if diags := cal069Run(t, noRelation, cal069TestConfig(), ws, diffscope.FullFileScope()); len(diags) != 0 {
		t.Fatalf("field without TableRelation must produce no diagnostics, got %+v", diags)
	}
}

func TestCAL069RelationLengthDiffScoping(t *testing.T) {
	ws := cal069TestWS(t)
	cfg := cal069TestConfig()
	base := cal069Source(`    { 1   ;   ;Customer No.        ;Code10         ;TableRelation=50101 }`)

	// The relation line is unchanged and only shifted down by an inserted field:
	// diff mode must not report it.
	unchanged := cal069Source(`    { 2   ;   ;Other               ;Code10         }
    { 1   ;   ;Customer No.        ;Code10         ;TableRelation=50101 }`)
	objUnchanged := cal069Parse(t, unchanged)
	fsUnchanged, err := diffscope.Build([]byte(base), []byte(unchanged), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	if diags := cal069Run(t, objUnchanged, cfg, ws, fsUnchanged); len(diags) != 0 {
		t.Fatalf("unchanged diff line must be skipped, got %+v", diags)
	}
	// Full-file scope on the same object still reports the shifted line.
	diags := cal069Run(t, objUnchanged, cfg, ws, diffscope.FullFileScope())
	cal069AssertDiag(t, diags, cal069LineOf(t, unchanged, "TableRelation=50101"),
		cal069Msg("Customer No.", 10, "CAL069 Target", "Code", 20))

	// Changing the property line makes it reportable in diff mode at its new line.
	changed := cal069Source(`    { 1   ;   ;Customer No.        ;Code10         ;CaptionML=ENU=Customer No.;TableRelation=50101 }`)
	objChanged := cal069Parse(t, changed)
	fsChanged, err := diffscope.Build([]byte(base), []byte(changed), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	diags = cal069Run(t, objChanged, cfg, ws, fsChanged)
	cal069AssertDiag(t, diags, cal069LineOf(t, changed, "TableRelation=50101"),
		cal069Msg("Customer No.", 10, "CAL069 Target", "Code", 20))
}

func TestCAL069RelationLengthPreservesWorkspaceImmutability(t *testing.T) {
	cfg := cal069TestConfig()
	target := cal069TargetTable(50101, "CAL069 Target", []string{
		"{ 1   ;   ;Code                ;Code20         }",
	}, "Code")
	ws, err := objectfile.PrepareWorkspaceIndex(cfg.FileNaming, [][]byte{[]byte(target)}, nil)
	if err != nil {
		t.Fatalf("PrepareWorkspaceIndex: %v", err)
	}
	before := ws.LookupTable(50101)
	if before == nil {
		t.Fatal("prepared target table missing")
	}
	src := cal069Source(`    { 1   ;   ;Customer No.        ;Code10         ;TableRelation=50101 }`)
	obj := cal069Parse(t, src)
	diags := cal069Run(t, obj, cfg, ws, diffscope.FullFileScope())
	cal069AssertDiag(t, diags, cal069LineOf(t, src, "TableRelation=50101"),
		cal069Msg("Customer No.", 10, "CAL069 Target", "Code", 20))
	if after := ws.LookupTable(50101); after != before {
		t.Errorf("shared workspace schema was replaced: before=%p after=%p", before, after)
	}
	if got := ws.LookupTable(50100); got != nil {
		t.Errorf("processed source table must not be registered into workspace, got %+v", got)
	}
	if f := before.Field("Code"); f == nil || f.Length != 20 {
		t.Errorf("target schema was mutated: %+v", f)
	}
}

func TestCAL069RelationLengthConcurrentSharedWorkspace(t *testing.T) {
	cfg := cal069TestConfig()
	dir := t.TempDir()
	target := cal069TargetTable(50101, "CAL069 Target", []string{
		"{ 1   ;   ;Code                ;Code20         }",
	}, "Code")
	if err := os.WriteFile(filepath.Join(dir, "t50101 - CAL069 Target.txt"), []byte(target), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := objectfile.NewWorkspaceIndex(dir, cfg.FileNaming)
	src := cal069Source("    { 1   ;   ;Numeric Ref         ;Code10         ;TableRelation=50101 }\n" +
		"    { 2   ;   ;Named Ref           ;Code10         ;TableRelation=\"CAL069 Target\" }")
	lineNumeric := cal069LineOf(t, src, "TableRelation=50101")
	lineNamed := cal069LineOf(t, src, `TableRelation="CAL069 Target"`)
	wantNumeric := cal069Msg("Numeric Ref", 10, "CAL069 Target", "Code", 20)
	wantNamed := cal069Msg("Named Ref", 10, "CAL069 Target", "Code", 20)

	const workers = 8
	const iterations = 20
	var wg sync.WaitGroup
	errs := make(chan string, workers*iterations)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				obj, err := objectfile.Parse([]byte(src))
				if err != nil {
					errs <- fmt.Sprintf("Parse: %v", err)
					return
				}
				diags := runRelationLengthCheck(obj, cfg, ws, diffscope.FullFileScope())
				if len(diags) != 2 {
					errs <- fmt.Sprintf("got %d diagnostics, want 2: %+v", len(diags), diags)
					return
				}
				for _, d := range diags {
					ok := (d.Line == lineNumeric && d.Message == wantNumeric) ||
						(d.Line == lineNamed && d.Message == wantNamed)
					if !ok || d.Rule != config.RuleRelationLength || d.Fixed || d.Severity != SeverityWarning {
						errs <- fmt.Sprintf("unexpected diagnostic: %+v", d)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
}

func TestCAL069RejectStaleName(t *testing.T) {
	cfg := cal069TestConfig()
	target := cal069TargetTable(50101, "Vendor", []string{"{ 1 ; ;Code ;Code20 }"}, "Code")
	ws, err := objectfile.PrepareWorkspaceIndex(cfg.FileNaming, nil, []objectfile.SchemaSource{
		{ObjectType: "Table", ID: 50101, Path: "t50101 - Customer.txt", Read: func() ([]byte, error) { return []byte(target), nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	src := cal069Source("    { 1 ; ;Customer No. ;Code10 ;TableRelation=Customer }")
	obj := cal069Parse(t, src)
	if d := cal069Run(t, obj, cfg, ws, diffscope.FullFileScope()); len(d) != 0 {
		t.Fatalf("file name disagrees with OBJECT header: %+v", d)
	}
}
