package rules

import (
	"bytes"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

const selfSchemaTableObject = `OBJECT Table 50123 Self Schema Probe
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Code No             ;Code10         }
    { 2   ;   ;Name                ;Text30         }
    { 11  ;   ;Date Filter         ;Date           ;FieldClass=FlowFilter }
  }
  KEYS
  {
    {    ;Code No                                 ;Clustered=Yes }
  }
  CODE
  {
    VAR
      SelfRec@1000 : Record 50123;

    PROCEDURE Violations@1();
    VAR
      TextL@1001 : Text;
    BEGIN
      "Code No" := '0123456789ABC';
      "Code No" := TextL;
      "Date Filter" := TODAY();
      GET(1);
    END;

    PROCEDURE Valid@2();
    VAR
      TextL@1001 : Text;
    BEGIN
      SETRANGE("Date Filter", TODAY());
      IF GET('ABC') THEN
        "Name" := 'found';
      "Code No" := '0123456789';
      "Name" := COPYSTR(TextL, 1, 30);
    END;

    PROCEDURE WithUse@3();
    BEGIN
      WITH Rec DO BEGIN
        Name := 'X';
      END;
      WITH SelfRec DO BEGIN
        Name := 'Y';
      END;
    END;

    BEGIN
    END.
  }
}
`

const selfSchemaPreRegisteredTable = `OBJECT Table 50123 Pre Registered
{
  OBJECT-PROPERTIES
  {
    Date=09.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Pre Field           ;Code20         }
  }
  KEYS
  {
    {    ;Pre Field                               ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`

func selfSchemaConfig() *config.Config {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleStringTruncation, true)
	cfg.SetRuleEnabled(config.RuleFlowFilterAssign, true)
	cfg.SetRuleEnabled(config.RuleRecordGetArgs, true)
	return cfg
}

func selfSchemaDiags(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		switch d.Rule {
		case config.RuleStringTruncation, config.RuleFlowFilterAssign, config.RuleRecordGetArgs:
			out = append(out, d)
		}
	}
	return out
}

func selfSchemaWorkspaces(t *testing.T) map[string]*objectfile.WorkspaceIndex {
	t.Helper()
	return map[string]*objectfile.WorkspaceIndex{
		"empty": objectfile.NewWorkspaceIndex("", config.Default().FileNaming),
		"nil":   nil,
	}
}

func TestWorkspaceIndexUnchangedByTableProcessing(t *testing.T) {
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	if _, err := Process([]byte(selfSchemaTableObject), config.Default(), ws); err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if got := ws.LookupTable(50123); got != nil {
		t.Errorf("Process must not register the processed Table in the WorkspaceIndex, got %+v", got)
	}
	if got := ws.LookupObject("Record", 50123); got != nil {
		t.Errorf("Process must not register the processed Table as Record 50123, got %+v", got)
	}
}

func TestSelfTableSchemaResolvedLocally(t *testing.T) {
	violations := []struct {
		line int
		rule string
		want string
	}{
		{mustLineOf(t, selfSchemaTableObject, `"Code No" := '0123456789ABC';`), config.RuleStringTruncation, cal059LenMsg(13, 10, "Code No")},
		{mustLineOf(t, selfSchemaTableObject, `"Code No" := TextL;`), config.RuleStringTruncation, cal059UnlimMsg(10, "Code No")},
		{mustLineOf(t, selfSchemaTableObject, `"Date Filter" := TODAY();`), config.RuleFlowFilterAssign, cal062Message("Date Filter", "Self Schema Probe")},
		{mustLineOf(t, selfSchemaTableObject, `GET(1);`), config.RuleRecordGetArgs, typeMsg(1, "Code No", "Self Schema Probe", "Integer", "Code")},
	}
	for name, ws := range selfSchemaWorkspaces(t) {
		t.Run(name, func(t *testing.T) {
			res, err := Process([]byte(selfSchemaTableObject), selfSchemaConfig(), ws)
			if err != nil {
				t.Fatalf("Process failed: %v", err)
			}
			diags := selfSchemaDiags(res.Diagnostics)
			if len(diags) != len(violations) {
				t.Fatalf("expected %d CAL059/CAL062/CAL063 diagnostics, got %+v", len(violations), diags)
			}
			for _, v := range violations {
				found := false
				for _, d := range diags {
					if d.Rule == v.rule && d.Line == v.line && d.Message == v.want && d.Severity == SeverityWarning && !d.Fixed {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected %s warning %q at line %d, got %+v", v.rule, v.want, v.line, diags)
				}
			}
			if res.Changed {
				t.Errorf("CAL059/CAL062/CAL063 are check-only, output bytes must not change")
			}
		})
	}
}

func TestSelfTableWithResolvesOwnFieldsWithoutWorkspace(t *testing.T) {
	cfg := config.AllDisabled()
	cfg.SetRuleEnabled(config.RuleNoWith, true)
	for name, ws := range selfSchemaWorkspaces(t) {
		t.Run(name, func(t *testing.T) {
			res, err := Process([]byte(selfSchemaTableObject), cfg, ws)
			if err != nil {
				t.Fatalf("Process failed: %v", err)
			}
			if bytes.Contains(res.Output, []byte("WITH ")) {
				t.Errorf("CAL005 must eliminate WITH on the Table's own Rec/SelfRec, got:\n%s", res.Output)
			}
			for _, want := range []string{"Rec.Name := 'X';", "SelfRec.Name := 'Y';"} {
				if !bytes.Contains(res.Output, []byte(want)) {
					t.Errorf("CAL005 must qualify own fields as %q, got:\n%s", want, res.Output)
				}
			}
			for _, d := range res.Diagnostics {
				if d.Rule == config.RuleNoWith && !d.Fixed {
					t.Errorf("CAL005 must resolve own fields without warnings, got %+v", d)
				}
			}
		})
	}
}

func TestSelfTableValidOperationsNoFalsePositives(t *testing.T) {
	validStart := mustLineOf(t, selfSchemaTableObject, "PROCEDURE Valid@2();")
	validEnd := mustLineOf(t, selfSchemaTableObject, "PROCEDURE WithUse@3();")
	for name, ws := range selfSchemaWorkspaces(t) {
		t.Run(name, func(t *testing.T) {
			res, err := Process([]byte(selfSchemaTableObject), selfSchemaConfig(), ws)
			if err != nil {
				t.Fatalf("Process failed: %v", err)
			}
			for _, d := range selfSchemaDiags(res.Diagnostics) {
				if d.Line > validStart && d.Line < validEnd {
					t.Errorf("valid operations must not produce %s diagnostics, got %+v", d.Rule, d)
				}
			}
		})
	}
}

func TestPreRegisteredTableNotOverwrittenByProcessing(t *testing.T) {
	pre, err := objectfile.Parse([]byte(selfSchemaPreRegisteredTable))
	if err != nil {
		t.Fatalf("parse pre-registered table: %v", err)
	}
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	ws.RegisterObject(pre)
	before := ws.LookupTable(50123)
	if before == nil || !before.HasField("Pre Field") {
		t.Fatalf("pre-registered Table 50123 must be visible before Process, got %+v", before)
	}

	res, err := Process([]byte(selfSchemaTableObject), selfSchemaConfig(), ws)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	after := ws.LookupTable(50123)
	if after != before || !after.HasField("Pre Field") || after.HasField("Code No") {
		t.Errorf("Process must not overwrite the pre-registered Table 50123 schema, got %+v", after)
	}
	if got := selfSchemaDiags(res.Diagnostics); len(got) != 4 {
		t.Errorf("the processed Table must keep resolving its own schema, got %+v", got)
	}
}

func TestExistingWorkspaceTableNotDisturbed(t *testing.T) {
	symbols := filepath.Join(repoRoot(t), "testdata", "symbols")
	ws := objectfile.NewWorkspaceIndex(symbols, config.Default().FileNaming)
	before := ws.LookupTable(32)
	if before == nil {
		t.Fatal("testdata/symbols must provide Table 32")
	}
	if _, err := Process([]byte(selfSchemaTableObject), selfSchemaConfig(), ws); err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if after := ws.LookupTable(32); after != before {
		t.Errorf("Table 32 schema must stay identical after processing Table 50123")
	}
	if got := ws.LookupTable(50123); got != nil {
		t.Errorf("Table 50123 must not enter the shared WorkspaceIndex, got %+v", got)
	}
}

func TestConcurrentProcessSharedWorkspaceDeterministic(t *testing.T) {
	symbols := filepath.Join(repoRoot(t), "testdata", "symbols")
	ws := objectfile.NewWorkspaceIndex(symbols, config.Default().FileNaming)
	inputs := []string{selfSchemaTableObject, cal062TableObject, cal063TableObject}
	cfg := config.Default()

	type outcome struct {
		output []byte
		diags  []Diagnostic
	}
	reference := make([]outcome, len(inputs))
	for i, src := range inputs {
		res, err := Process([]byte(src), cfg, ws)
		if err != nil {
			t.Fatalf("reference Process %d failed: %v", i, err)
		}
		reference[i] = outcome{res.Output, res.Diagnostics}
	}
	before := ws.LookupTable(32)

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan string, workers*len(inputs)*2)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range inputs {
				idx := (i + w) % len(inputs)
				res, err := Process([]byte(inputs[idx]), cfg, ws)
				if err != nil {
					errs <- "concurrent Process failed: " + err.Error()
					continue
				}
				if !bytes.Equal(res.Output, reference[idx].output) || !reflect.DeepEqual(res.Diagnostics, reference[idx].diags) {
					errs <- "concurrent Process diverged from the sequential result"
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	if ws.LookupTable(32) != before {
		t.Errorf("shared WorkspaceIndex entries must not change during concurrent processing")
	}
	if got := ws.LookupTable(50123); got != nil {
		t.Errorf("concurrent processing must not register Table 50123, got %+v", got)
	}
}
