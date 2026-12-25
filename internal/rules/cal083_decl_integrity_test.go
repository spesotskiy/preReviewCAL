package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

const cal083Props = `  OBJECT-PROPERTIES
  {
    Date=18.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
`

// cal083Codeunit builds a Codeunit object whose CODE section holds code.
func cal083Codeunit(objName, code string) string {
	return "OBJECT Codeunit 50083 " + objName + "\n{\n" + cal083Props +
		"  PROPERTIES\n  {\n  }\n  CODE\n  {\n" + code + "    BEGIN\n    END.\n  }\n}\n"
}

// cal083Table builds a Table object with the given FIELDS entries and CODE body.
func cal083Table(fields, code string) string {
	return "OBJECT Table 50083 CAL083 Fields\n{\n" + cal083Props +
		"  PROPERTIES\n  {\n  }\n  FIELDS\n  {\n" + fields +
		"  }\n  CODE\n  {\n" + code + "    BEGIN\n    END.\n  }\n}\n"
}

func cal083Run(t *testing.T, src string, cfg *config.Config, fs *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if cfg == nil {
		cfg = config.Default()
	}
	if fs == nil {
		fs = diffscope.FullFileScope()
	}
	return runDeclIntegrityCheck(obj, cfg, fs)
}

// cal083Want describes one expected CAL083 diagnostic: its catalog key, the
// line containing needle (which must be unique in src), the exact text under
// the span, and the ENU / RUS messages.
type cal083Want struct {
	key    string
	needle string
	span   string
	enu    string
	rus    string
}

func expectCAL083(t *testing.T, src string, diags []Diagnostic, wants ...cal083Want) {
	t.Helper()
	if len(diags) != len(wants) {
		t.Fatalf("expected %d CAL083 diagnostics, got %d: %+v", len(wants), len(diags), diags)
	}
	for i, w := range wants {
		d := diags[i]
		if d.Rule != "CAL083" || d.Severity != SeverityError || d.Fixed {
			t.Errorf("[%d] got rule=%s severity=%s fixed=%v, want CAL083/error/false", i, d.Rule, d.Severity, d.Fixed)
		}
		if d.MessageKey != w.key {
			t.Errorf("[%d] MessageKey = %q, want %q", i, d.MessageKey, w.key)
		}
		if want := mustLineOf(t, src, w.needle); d.Line != want {
			t.Errorf("[%d] Line = %d, want %d (line of %q)", i, d.Line, want, w.needle)
		}
		if !d.HasRange() || d.End > len(src) {
			t.Errorf("[%d] span [%d,%d) is not a valid range", i, d.Start, d.End)
		} else if got := src[d.Start:d.End]; got != w.span {
			t.Errorf("[%d] span text = %q, want %q", i, got, w.span)
		}
		if d.Message != w.enu {
			t.Errorf("[%d] message = %q, want %q", i, d.Message, w.enu)
		}
		if rus := d.LocalizedMessage("rus"); rus != w.rus {
			t.Errorf("[%d] RUS message = %q, want %q", i, rus, w.rus)
		}
	}
}

func expectNoCAL083(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Errorf("expected 0 CAL083 diagnostics, got %+v", diags)
	}
}

func TestCAL083DupGlobalVarName(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    VAR\n      Dup@1000 : Integer;\n      dup@1001 : Decimal;\n\n")
	first := mustLineOf(t, src, "Dup@1000")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupVarName,
		needle: "dup@1001",
		span:   "dup",
		enu:    fmt.Sprintf("duplicate variable/parameter name 'dup' (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторяющееся имя переменной/параметра 'dup' (впервые объявлено в строке %d)", first),
	})
}

func TestCAL083DupLocalVarName(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    PROCEDURE Calc@1();\n    VAR\n      Tmp@1000 : Integer;\n      TMP@1001 : Integer;\n    BEGIN\n    END;\n\n")
	first := mustLineOf(t, src, "Tmp@1000")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupVarName,
		needle: "TMP@1001",
		span:   "TMP",
		enu:    fmt.Sprintf("duplicate variable/parameter name 'TMP' (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторяющееся имя переменной/параметра 'TMP' (впервые объявлено в строке %d)", first),
	})
}

func TestCAL083DupParamAndLocalName(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    PROCEDURE Conflict@2(Amount@1000 : Integer);\n    VAR\n      amount@1001 : Decimal;\n    BEGIN\n    END;\n\n")
	first := mustLineOf(t, src, "Amount@1000")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupVarName,
		needle: "amount@1001",
		span:   "amount",
		enu:    fmt.Sprintf("duplicate variable/parameter name 'amount' (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторяющееся имя переменной/параметра 'amount' (впервые объявлено в строке %d)", first),
	})
}

func TestCAL083DupTriggerLocalVarName(t *testing.T) {
	src := `OBJECT Codeunit 50084 CAL083 Trigger
{
` + cal083Props + `  PROPERTIES
  {
    OnRun=VAR
            Tmp@1000 : Integer;
            tmp@1001 : Integer;
          BEGIN
          END;

  }
  CODE
  {
    BEGIN
    END.
  }
}
`
	first := mustLineOf(t, src, "Tmp@1000")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupVarName,
		needle: "tmp@1001",
		span:   "tmp",
		enu:    fmt.Sprintf("duplicate variable/parameter name 'tmp' (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторяющееся имя переменной/параметра 'tmp' (впервые объявлено в строке %d)", first),
	})
}

func TestCAL083DupProcName(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    PROCEDURE Same@3();\n    BEGIN\n    END;\n\n    LOCAL PROCEDURE same@4();\n    BEGIN\n    END;\n\n")
	first := mustLineOf(t, src, "PROCEDURE Same@3")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupProcName,
		needle: "LOCAL PROCEDURE same@4",
		span:   "same",
		enu:    fmt.Sprintf("duplicate procedure name 'same' (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторяющееся имя процедуры 'same' (впервые объявлено в строке %d)", first),
	})
}

func TestCAL083DupIDParamAndLocal(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    PROCEDURE IdClash@5(P@1002 : Integer);\n    VAR\n      L@1002 : Integer;\n    BEGIN\n    END;\n\n")
	first := mustLineOf(t, src, "P@1002")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupDeclID,
		needle: "L@1002",
		span:   "L",
		enu:    fmt.Sprintf("duplicate @1002 declaration ID on 'L' (first used by 'P' at line %d)", first),
		rus:    fmt.Sprintf("повторный ID объявления @1002 у 'L' (впервые использован у 'P' в строке %d)", first),
	})
}

func TestCAL083DupIDGlobalVar(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    VAR\n      A@1000 : Integer;\n      B@1000 : Integer;\n\n")
	first := mustLineOf(t, src, "A@1000")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupDeclID,
		needle: "B@1000",
		span:   "B",
		enu:    fmt.Sprintf("duplicate @1000 declaration ID on 'B' (first used by 'A' at line %d)", first),
		rus:    fmt.Sprintf("повторный ID объявления @1000 у 'B' (впервые использован у 'A' в строке %d)", first),
	})
}

func TestCAL083DupIDTwoProcedures(t *testing.T) {
	src := cal083Codeunit("CAL083 Decl Integrity", "    PROCEDURE First@5();\n    BEGIN\n    END;\n\n    PROCEDURE Second@5();\n    BEGIN\n    END;\n\n")
	first := mustLineOf(t, src, "First@5")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupDeclID,
		needle: "Second@5",
		span:   "Second",
		enu:    fmt.Sprintf("duplicate @5 declaration ID on 'Second' (first used by 'First' at line %d)", first),
		rus:    fmt.Sprintf("повторный ID объявления @5 у 'Second' (впервые использован у 'First' в строке %d)", first),
	})
}

func TestCAL083DupFieldID(t *testing.T) {
	src := cal083Table(
		"    { 1   ;   ;PK                  ;Code20         }\n"+
			"    { 1   ;   ;Other               ;Code20         }\n",
		"")
	first := mustLineOf(t, src, "{ 1   ;   ;PK")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupFieldID,
		needle: "{ 1   ;   ;Other",
		span:   "Other",
		enu:    fmt.Sprintf("duplicate field ID 1 in FIELDS (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторный ID поля 1 в FIELDS (впервые объявлен в строке %d)", first),
	})
}

func TestCAL083DupFieldName(t *testing.T) {
	src := cal083Table(
		"    { 2   ;   ;Amount              ;Decimal        }\n"+
			"    { 3   ;   ;amount              ;Decimal        }\n",
		"")
	first := mustLineOf(t, src, "{ 2   ;   ;Amount")
	expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
		key:    i18n.MsgCAL083DupFieldName,
		needle: "{ 3   ;   ;amount",
		span:   "amount",
		enu:    fmt.Sprintf("duplicate field name 'amount' in FIELDS (first declared at line %d)", first),
		rus:    fmt.Sprintf("повторное имя поля 'amount' в FIELDS (впервые объявлено в строке %d)", first),
	})
}

func TestCAL083FieldTextLengthOutOfRange(t *testing.T) {
	src := cal083Table(
		"    { 4   ;   ;Big Code            ;Code251        }\n"+
			"    { 5   ;   ;Wide Text           ;Text300        }\n",
		"")
	expectCAL083(t, src, cal083Run(t, src, nil, nil),
		cal083Want{
			key:    i18n.MsgCAL083FieldLenInvalid,
			needle: "{ 4   ;   ;Big Code",
			span:   "Big Code",
			enu:    "field 'Big Code' has invalid Code length 251 (allowed 1..250 in NAV 2017 tables)",
			rus:    "поле 'Big Code' имеет недопустимую длину Code 251 (допустимо 1..250 в таблицах NAV 2017)",
		},
		cal083Want{
			key:    i18n.MsgCAL083FieldLenInvalid,
			needle: "{ 5   ;   ;Wide Text",
			span:   "Wide Text",
			enu:    "field 'Wide Text' has invalid Text length 300 (allowed 1..250 in NAV 2017 tables)",
			rus:    "поле 'Wide Text' имеет недопустимую длину Text 300 (допустимо 1..250 в таблицах NAV 2017)",
		},
	)
}

func TestCAL083NameTooLong(t *testing.T) {
	t.Run("object name 31 characters", func(t *testing.T) {
		name := "ABCDEFGHIJKLMNOPQRSTUVWXYZ12345"
		src := cal083Codeunit(name, "")
		expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
			key:    i18n.MsgCAL083NameTooLong,
			needle: "OBJECT Codeunit 50083 " + name,
			span:   name,
			enu:    "object name '" + name + "' exceeds NAV 2017 limit of 30 characters (length 31)",
			rus:    "имя (object) '" + name + "' превышает лимит NAV 2017 в 30 символов (длина 31)",
		})
	})
	t.Run("field name 31 characters", func(t *testing.T) {
		name := "ABCDEFGHIJKLMNOPQRSTUVWXYZ12345"
		src := cal083Table("    { 6   ;   ;"+name+" ;Code20 }\n", "")
		expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
			key:    i18n.MsgCAL083NameTooLong,
			needle: "{ 6   ;   ;" + name,
			span:   name,
			enu:    "field name '" + name + "' exceeds NAV 2017 limit of 30 characters (length 31)",
			rus:    "имя (field) '" + name + "' превышает лимит NAV 2017 в 30 символов (длина 31)",
		})
	})
	t.Run("variable name 129 characters", func(t *testing.T) {
		name := strings.Repeat("V", 129)
		src := cal083Codeunit("CAL083 Decl Integrity", "    VAR\n      "+name+"@1000 : Integer;\n\n")
		expectCAL083(t, src, cal083Run(t, src, nil, nil), cal083Want{
			key:    i18n.MsgCAL083NameTooLong,
			needle: name + "@1000",
			span:   name,
			enu:    "variable name '" + name + "' exceeds NAV 2017 limit of 128 characters (length 129)",
			rus:    "имя (variable) '" + name + "' превышает лимит NAV 2017 в 128 символов (длина 129)",
		})
	})
}

func TestCAL083DiffDedupWithCAL041(t *testing.T) {
	base := cal083Codeunit("CAL083 Decl Integrity", "    VAR\n      Alpha@1000 : Integer;\n\n")
	cur := cal083Codeunit("CAL083 Decl Integrity",
		"    VAR\n      Alpha@1000 : Integer;\n      Beta@1001 : Integer;\n      alpha@1002 : Integer;\n      Gamma@1000 : Integer;\n\n")
	fs, err := diffscope.Build([]byte(base), []byte(cur), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	cfg := config.Default()
	if !cfg.IsRuleEnabled(config.RuleDuplicateName) {
		t.Fatalf("test precondition: %s must be enabled by default", config.RuleDuplicateName)
	}
	first := mustLineOf(t, cur, "Alpha@1000")

	t.Run("CAL041 enabled: name dup skipped, ID dup kept", func(t *testing.T) {
		expectCAL083(t, cur, cal083Run(t, cur, cfg, fs), cal083Want{
			key:    i18n.MsgCAL083DupDeclID,
			needle: "Gamma@1000",
			span:   "Gamma",
			enu:    fmt.Sprintf("duplicate @1000 declaration ID on 'Gamma' (first used by 'Alpha' at line %d)", first),
			rus:    fmt.Sprintf("повторный ID объявления @1000 у 'Gamma' (впервые использован у 'Alpha' в строке %d)", first),
		})
	})

	t.Run("CAL041 disabled: name dup reported too", func(t *testing.T) {
		off := config.Default()
		off.SetRuleEnabled(config.RuleDuplicateName, false)
		expectCAL083(t, cur, cal083Run(t, cur, off, fs),
			cal083Want{
				key:    i18n.MsgCAL083DupVarName,
				needle: "alpha@1002",
				span:   "alpha",
				enu:    fmt.Sprintf("duplicate variable/parameter name 'alpha' (first declared at line %d)", first),
				rus:    fmt.Sprintf("повторяющееся имя переменной/параметра 'alpha' (впервые объявлено в строке %d)", first),
			},
			cal083Want{
				key:    i18n.MsgCAL083DupDeclID,
				needle: "Gamma@1000",
				span:   "Gamma",
				enu:    fmt.Sprintf("duplicate @1000 declaration ID on 'Gamma' (first used by 'Alpha' at line %d)", first),
				rus:    fmt.Sprintf("повторный ID объявления @1000 у 'Gamma' (впервые использован у 'Alpha' в строке %d)", first),
			},
		)
	})
}

func TestCAL083DiffFiltersUnchangedLines(t *testing.T) {
	vars := "    VAR\n      Dup@1000 : Integer;\n      dup@1001 : Integer;\n\n"
	base := cal083Codeunit("CAL083 Decl Integrity", vars)
	cur := cal083Codeunit("CAL083 Decl Integrity", vars+"    PROCEDURE Extra@9();\n    BEGIN\n    END;\n\n")
	fs, err := diffscope.Build([]byte(base), []byte(cur), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	off := config.Default()
	off.SetRuleEnabled(config.RuleDuplicateName, false)
	expectNoCAL083(t, cal083Run(t, cur, off, fs))
}

func TestCAL083NoFalsePositives(t *testing.T) {
	t.Run("same local names and IDs in different procedures", func(t *testing.T) {
		src := cal083Codeunit("CAL083 Decl Integrity",
			"    PROCEDURE Alpha@1();\n    VAR\n      Tmp@1000 : Integer;\n    BEGIN\n    END;\n\n"+
				"    PROCEDURE Beta@2();\n    VAR\n      Tmp@1000 : Integer;\n    BEGIN\n    END;\n\n")
		expectNoCAL083(t, cal083Run(t, src, nil, nil))
	})

	t.Run("local shadows global variable", func(t *testing.T) {
		src := cal083Codeunit("CAL083 Decl Integrity",
			"    VAR\n      Shared@1000 : Integer;\n\n"+
				"    PROCEDURE Use@1();\n    VAR\n      Shared@1001 : Integer;\n    BEGIN\n    END;\n\n")
		expectNoCAL083(t, cal083Run(t, src, nil, nil))
	})

	t.Run("local shadows table field", func(t *testing.T) {
		src := cal083Table(
			"    { 1   ;   ;Amount              ;Decimal        }\n",
			"    PROCEDURE Use@1();\n    VAR\n      Amount@1000 : Integer;\n    BEGIN\n    END;\n\n")
		expectNoCAL083(t, cal083Run(t, src, nil, nil))
	})

	t.Run("Text without length in VAR", func(t *testing.T) {
		src := cal083Codeunit("CAL083 Decl Integrity", "    VAR\n      MyText@1000 : Text;\n\n")
		expectNoCAL083(t, cal083Run(t, src, nil, nil))
	})

	t.Run("45-character variable and procedure names", func(t *testing.T) {
		name := strings.Repeat("N", 45)
		src := cal083Codeunit("CAL083 Decl Integrity",
			"    VAR\n      "+name+"@1000 : Integer;\n\n"+
				"    PROCEDURE "+name+"@1();\n    BEGIN\n    END;\n\n")
		expectNoCAL083(t, cal083Run(t, src, nil, nil))
	})

	t.Run("DotNet events with the same name on different variables", func(t *testing.T) {
		src := cal083Codeunit("CAL083 Decl Integrity",
			"    VAR\n"+
				"      Timer1@1000 : DotNet \"'mscorlib'.System.Timers.Timer\";\n"+
				"      Timer2@1001 : DotNet \"'mscorlib'.System.Timers.Timer\";\n\n"+
				"    EVENT Timer1@1000::Elapsed@1002(sender@1003 : Variant);\n    BEGIN\n    END;\n\n"+
				"    EVENT Timer2@1001::Elapsed@1004(sender@1005 : Variant);\n    BEGIN\n    END;\n\n")
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("objectfile.Parse: %v", err)
		}
		if n := len(obj.CodeSection().Procedures); n != 2 {
			t.Fatalf("expected 2 parsed EVENT declarations, got %d", n)
		}
		expectNoCAL083(t, runDeclIntegrityCheck(obj, config.Default(), diffscope.FullFileScope()))
	})

	t.Run("Code250 and Text250 at the FIELDS boundary", func(t *testing.T) {
		src := cal083Table(
			"    { 1   ;   ;PK                  ;Code20         }\n"+
				"    { 2   ;   ;Long Code          ;Code250        }\n"+
				"    { 3   ;   ;Long Text          ;Text250        }\n",
			"")
		expectNoCAL083(t, cal083Run(t, src, nil, nil))
	})

	t.Run("declarations without @ID are not duplicates", func(t *testing.T) {
		src := cal083Codeunit("CAL083 Decl Integrity", "    VAR\n      NoIdA : Integer;\n      NoIdB : Integer;\n\n")
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("objectfile.Parse: %v", err)
		}
		if n := len(obj.CodeSection().GlobalVars.Decls); n != 2 {
			t.Fatalf("expected 2 parsed global variables, got %d", n)
		}
		expectNoCAL083(t, runDeclIntegrityCheck(obj, config.Default(), diffscope.FullFileScope()))
	})
}

func TestCAL083NilObject(t *testing.T) {
	if got := runDeclIntegrityCheck(nil, config.Default(), diffscope.FullFileScope()); got != nil {
		t.Errorf("nil object: got %+v, want nil", got)
	}
}
