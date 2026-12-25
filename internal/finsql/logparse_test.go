package finsql

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/objectfile"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "finsql", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(data)
}

func sampleCodeunitText() string {
	return `OBJECT Codeunit 50100 Sales Helper
{
  OBJECT-PROPERTIES
  {
    Date=;
    Time=;
    Version List=;
  }
  PROPERTIES
  {
    OnRun=BEGIN
      MESSAGE('Hello');
    END;
  }
  CODE
  {
    PROCEDURE ProcessEntries@1(ItemNo@1000 : Code@20);
    BEGIN
      IF ItemNo = '' THEN
        EXIT;
    END;
  }
}
`
}

const (
	sampleTriggerLine = 11 // "    OnRun=BEGIN"
	sampleProcLine    = 17 // "    PROCEDURE ProcessEntries..."
	sampleCodeLine    = 19 // "      IF ItemNo = '' THEN"
)

func TestParseLogEnglishCompileErrorFixture(t *testing.T) {
	issues := ParseLog(readFixture(t, "enu_compile_error.log"))
	if len(issues) != 2 {
		t.Fatalf("ParseLog issues = %d, want 2: %+v", len(issues), issues)
	}
	first := issues[0]
	if first.ObjectType != "Codeunit" || first.ObjectID != 50100 {
		t.Fatalf("first object = %s %d", first.ObjectType, first.ObjectID)
	}
	if first.Procedure != "ProcessEntries" || first.Trigger != "" {
		t.Fatalf("first member = proc %q trigger %q", first.Procedure, first.Trigger)
	}
	if first.Line != 24 {
		t.Fatalf("first line = %d, want 24", first.Line)
	}
	if first.Severity != "error" || !strings.Contains(first.Message, "Undefined variable 'ItemNo'") {
		t.Fatalf("first issue = %+v", first)
	}
	if first.Raw == "" || !strings.Contains(first.Raw, "Error:") {
		t.Fatalf("first raw = %q", first.Raw)
	}

	second := issues[1]
	if second.ObjectType != "Codeunit" || second.ObjectID != 50100 {
		t.Fatalf("second object = %s %d", second.ObjectType, second.ObjectID)
	}
	if second.Trigger != "OnRun" || second.Procedure != "" {
		t.Fatalf("second member = proc %q trigger %q", second.Procedure, second.Trigger)
	}
	if second.Line != 0 {
		t.Fatalf("second line = %d, want 0 (should be bound by trigger name)", second.Line)
	}
	if !strings.Contains(second.Message, "missing semicolon") {
		t.Fatalf("second message = %q", second.Message)
	}
}

func TestParseLogRussianCompileErrorFixture(t *testing.T) {
	issues := ParseLog(readFixture(t, "rus_compile_error.log"))
	if len(issues) != 2 {
		t.Fatalf("ParseLog issues = %d, want 2: %+v", len(issues), issues)
	}
	first := issues[0]
	if first.ObjectType != "Codeunit" || first.ObjectID != 50100 {
		t.Fatalf("first object = %s %d", first.ObjectType, first.ObjectID)
	}
	if first.Procedure != "ProcessEntries" || first.Trigger != "" {
		t.Fatalf("first member = proc %q trigger %q", first.Procedure, first.Trigger)
	}
	if first.Line != 24 {
		t.Fatalf("first line = %d, want 24", first.Line)
	}
	if !strings.Contains(first.Message, "Неизвестная переменная 'ItemNo'") {
		t.Fatalf("first message = %q", first.Message)
	}
	second := issues[1]
	if second.Trigger != "OnRun" || second.Line != 0 {
		t.Fatalf("second issue = %+v, want trigger OnRun with no line", second)
	}
	if !strings.Contains(second.Message, "Синтаксическая ошибка") {
		t.Fatalf("second message = %q", second.Message)
	}
}

func TestParseLogImportErrorsAndSuccess(t *testing.T) {
	for _, name := range []string{"enu_import_error.log", "rus_import_error.log"} {
		issues := ParseLog(readFixture(t, name))
		if len(issues) != 1 {
			t.Fatalf("%s: issues = %d, want 1: %+v", name, len(issues), issues)
		}
		issue := issues[0]
		if issue.ObjectType != "Codeunit" || issue.ObjectID != 50100 {
			t.Fatalf("%s: object = %s %d", name, issue.ObjectType, issue.ObjectID)
		}
		if strings.TrimSpace(issue.Message) == "" {
			t.Fatalf("%s: empty import error message", name)
		}
	}

	for _, name := range []string{"enu_compile_success.log", "rus_compile_success.log"} {
		if issues := ParseLog(readFixture(t, name)); len(issues) != 0 {
			t.Fatalf("%s: success log must yield 0 issues, got %+v", name, issues)
		}
	}
	if issues := ParseLog(""); len(issues) != 0 {
		t.Fatalf("empty log must yield 0 issues, got %+v", issues)
	}
	if issues := ParseLog("\r\nMicrosoft Dynamics NAV 2017\r\n"); len(issues) != 0 {
		t.Fatalf("header-only log must yield 0 issues, got %+v", issues)
	}
}

func TestParseLogInlineVariants(t *testing.T) {
	log := `Codeunit 50100 "Sales Helper": ProcessEntries (Line 24) - The following error occurred: Bad thing.
Warning: Codeunit 50200 "Other": Old style construct.
Codeunit 50100 "Sales Helper"
  [Line 31] ProcessEntries: Bracketed failure.
`
	issues := ParseLog(log)
	if len(issues) != 3 {
		t.Fatalf("issues = %d, want 3: %+v", len(issues), issues)
	}
	if issues[0].Line != 24 || issues[0].Procedure != "ProcessEntries" || issues[0].Severity != "error" {
		t.Fatalf("first inline issue = %+v", issues[0])
	}
	if issues[1].ObjectID != 50200 || issues[1].Severity != "warning" || !strings.Contains(issues[1].Message, "Old style") {
		t.Fatalf("warning inline issue = %+v", issues[1])
	}
	if issues[2].Line != 31 || issues[2].Procedure != "ProcessEntries" || !strings.Contains(issues[2].Message, "Bracketed failure") {
		t.Fatalf("bracketed issue = %+v", issues[2])
	}
}

func TestParseCommandResult(t *testing.T) {
	successENU := ParseCommandResult(readFixture(t, "navcommandresult_success_enu.txt"))
	if !successENU.Present || !successENU.Success || !successENU.HasCode || successENU.Code != 0 {
		t.Fatalf("ENU success parsed incorrectly: %+v", successENU)
	}
	if !strings.Contains(successENU.Message, "completed successfully") {
		t.Fatalf("ENU success message = %q", successENU.Message)
	}
	successRUS := ParseCommandResult(readFixture(t, "navcommandresult_success_rus.txt"))
	if !successRUS.Success || successRUS.Code != 0 || !strings.Contains(successRUS.Message, "успешно") {
		t.Fatalf("RUS success parsed incorrectly: %+v", successRUS)
	}
	for _, name := range []string{"navcommandresult_failure_enu.txt", "navcommandresult_failure_rus.txt"} {
		fail := ParseCommandResult(readFixture(t, name))
		if !fail.Present || fail.Success || !fail.HasCode || fail.Code == 0 {
			t.Fatalf("%s: failure parsed incorrectly: %+v", name, fail)
		}
		if strings.TrimSpace(fail.Message) == "" {
			t.Fatalf("%s: empty failure message", name)
		}
	}
	if parsed := ParseCommandResult(""); parsed.Present || parsed.Success {
		t.Fatalf("empty navcommandresult must not be success: %+v", parsed)
	}
	plainFailure := ParseCommandResult("The command failed with error code 12")
	if plainFailure.Success {
		t.Fatalf("plain failure text must not be success: %+v", plainFailure)
	}
}

func TestBindDiagnosticsToObjectFile(t *testing.T) {
	obj, err := objectfile.Parse([]byte(sampleCodeunitText()))
	if err != nil {
		t.Fatalf("parse sample object: %v", err)
	}
	lines := strings.Split(sampleCodeunitText(), "\n")
	procLineStart := len(strings.Join(lines[:sampleProcLine-1], "\n")) + 1
	procLineEnd := procLineStart + len(lines[sampleProcLine-1])
	triggerLineStart := len(strings.Join(lines[:sampleTriggerLine-1], "\n")) + 1
	triggerLineEnd := triggerLineStart + len(lines[sampleTriggerLine-1])

	issues := []LogIssue{
		{ObjectType: "Codeunit", ObjectID: 50100, Message: "proc error", Severity: "error", Procedure: "ProcessEntries"},
		{ObjectType: "Codeunit", ObjectID: 50100, Message: "trigger error", Severity: "error", Trigger: "OnRun"},
		{ObjectType: "Codeunit", ObjectID: 50100, Message: "proc fallback trigger", Severity: "error", Procedure: "OnRun"},
		{ObjectType: "Codeunit", ObjectID: 50100, Message: "line error", Severity: "error", Line: sampleCodeLine},
	}
	diags := BindDiagnostics(obj, issues)
	if len(diags) != 4 {
		t.Fatalf("diags = %d, want 4", len(diags))
	}

	d0 := diags[0]
	if d0.Line != sampleProcLine {
		t.Fatalf("procedure binding line = %d, want %d", d0.Line, sampleProcLine)
	}
	if d0.Start != procLineStart || d0.End != procLineEnd {
		t.Fatalf("procedure binding range = [%d,%d), want [%d,%d)", d0.Start, d0.End, procLineStart, procLineEnd)
	}
	if d0.Procedure != "ProcessEntries" || d0.Start < 0 || d0.End <= d0.Start {
		t.Fatalf("procedure diagnostic = %+v", d0)
	}

	d1 := diags[1]
	if d1.Line != sampleTriggerLine {
		t.Fatalf("trigger binding line = %d, want %d", d1.Line, sampleTriggerLine)
	}
	if d1.Start != triggerLineStart || d1.End != triggerLineEnd {
		t.Fatalf("trigger binding range = [%d,%d), want [%d,%d)", d1.Start, d1.End, triggerLineStart, triggerLineEnd)
	}
	if d1.Trigger != "OnRun" {
		t.Fatalf("trigger diagnostic = %+v", d1)
	}

	d2 := diags[2]
	if d2.Line != sampleTriggerLine || d2.Trigger != "OnRun" || d2.Procedure != "" {
		t.Fatalf("procedure fallback binding = %+v, want trigger OnRun at line %d", d2, sampleTriggerLine)
	}

	d3 := diags[3]
	if d3.Line != sampleCodeLine {
		t.Fatalf("explicit line = %d, want %d", d3.Line, sampleCodeLine)
	}
	wantStart := len(strings.Join(lines[:sampleCodeLine-1], "\n")) + 1
	if d3.Start != wantStart || d3.End != wantStart+len(lines[sampleCodeLine-1]) {
		t.Fatalf("explicit line range = [%d,%d), want [%d,%d)", d3.Start, d3.End, wantStart, wantStart+len(lines[sampleCodeLine-1]))
	}

	// End-to-end binding of the enu fixture: procedure has explicit line 24
	// (clamped to the file length is NOT wanted here, so use a fixture issue
	// without line for the procedure too).
	bound := BindDiagnostics(obj, []LogIssue{{ObjectType: "Codeunit", ObjectID: 50100, Procedure: "ProcessEntries", Trigger: "OnRun", Message: "x"}})
	if len(bound) != 1 || bound[0].Line != sampleProcLine {
		t.Fatalf("bound issue = %+v, want procedure line %d", bound, sampleProcLine)
	}
}

func TestParseLogRealNAV2017Records(t *testing.T) {
	t.Run("compile_unknown_variable_with_cr_breaks_and_object_trailer", func(t *testing.T) {
		raw := "[23462397] You have specified an unknown variable.\r\rVariabl\r\rDefine the variable under 'Global C/AL symbols'. -- Object: Codeunit 10 Type Helper\r\n"
		issues := ParseLog(raw)
		if len(issues) != 1 {
			t.Fatalf("issues = %d, want 1: %+v", len(issues), issues)
		}
		got := issues[0]
		if got.ObjectType != "Codeunit" || got.ObjectID != 10 {
			t.Fatalf("object = %s %d, want Codeunit 10", got.ObjectType, got.ObjectID)
		}
		if got.Line != 0 || got.Severity != "error" {
			t.Fatalf("line=%d severity=%q, want line=0 severity=error", got.Line, got.Severity)
		}
		wantMsg := "[23462397] You have specified an unknown variable.\nVariabl\nDefine the variable under 'Global C/AL symbols'."
		if got.Message != wantMsg {
			t.Fatalf("message =\n%q\nwant:\n%q", got.Message, wantMsg)
		}
		if strings.Contains(got.Message, "-- Object:") {
			t.Fatalf("message must not keep object trailer: %q", got.Message)
		}
		if !strings.Contains(got.Raw, "-- Object: Codeunit 10 Type Helper") {
			t.Fatalf("raw should keep full record: %q", got.Raw)
		}
	})

	t.Run("import_syntax_error_drops_redundant_zero_stopped_line", func(t *testing.T) {
		raw := "[21364758] There is a syntax error in the import on line 8 in position 2 :   BADSECTION.\r\rA '}' (ListEnd) is expected here.\r\n[0] The import stopped at line 8.\r\n"
		issues := ParseLog(raw)
		if len(issues) != 1 {
			t.Fatalf("issues = %d, want 1: %+v", len(issues), issues)
		}
		got := issues[0]
		if got.ObjectType != "" || got.ObjectID != 0 {
			t.Fatalf("object = %s %d, want empty", got.ObjectType, got.ObjectID)
		}
		if got.Line != 8 || got.Severity != "error" {
			t.Fatalf("line=%d severity=%q, want line=8 severity=error", got.Line, got.Severity)
		}
		wantMsg := "[21364758] There is a syntax error in the import on line 8 in position 2 :   BADSECTION.\nA '}' (ListEnd) is expected here."
		if got.Message != wantMsg {
			t.Fatalf("message =\n%q\nwant:\n%q", got.Message, wantMsg)
		}
	})

	t.Run("standalone_zero_import_stopped_is_not_lost", func(t *testing.T) {
		raw := "[0] The import stopped at line 8.\r\n"
		issues := ParseLog(raw)
		if len(issues) != 1 {
			t.Fatalf("issues = %d, want 1: %+v", len(issues), issues)
		}
		if issues[0].Line != 8 || issues[0].Severity != "error" || !strings.Contains(issues[0].Message, "The import stopped at line 8.") {
			t.Fatalf("issue = %+v", issues[0])
		}
	})

	t.Run("permission_error_without_object_trailer", func(t *testing.T) {
		raw := "[18023703] You do not have permission to run the 'File, Import, Text' System.\r\rContact your system administrator to have your permissions changed.\r\n"
		issues := ParseLog(raw)
		if len(issues) != 1 {
			t.Fatalf("issues = %d, want 1: %+v", len(issues), issues)
		}
		got := issues[0]
		if got.ObjectType != "" || got.ObjectID != 0 || got.Line != 0 || got.Severity != "error" {
			t.Fatalf("issue metadata = %+v", got)
		}
		wantMsg := "[18023703] You do not have permission to run the 'File, Import, Text' System.\nContact your system administrator to have your permissions changed."
		if got.Message != wantMsg {
			t.Fatalf("message =\n%q\nwant:\n%q", got.Message, wantMsg)
		}
	})

	t.Run("russian_object_trailer_and_prepositional_line_case", func(t *testing.T) {
		raw := "[23462397] Ошибка синтаксиса в строке 14.\r\rПроверьте выражение. -- Объект: Кодюнит 50100 Тест\r\n"
		issues := ParseLog(raw)
		if len(issues) != 1 {
			t.Fatalf("issues = %d, want 1: %+v", len(issues), issues)
		}
		got := issues[0]
		if got.ObjectType != "Codeunit" || got.ObjectID != 50100 || got.Line != 14 || got.Severity != "error" {
			t.Fatalf("issue = %+v", got)
		}
		if strings.Contains(got.Message, "-- Объект:") {
			t.Fatalf("message must strip Russian object trailer: %q", got.Message)
		}
		if !strings.Contains(got.Message, "[23462397] Ошибка синтаксиса в строке 14.\nПроверьте выражение.") {
			t.Fatalf("message = %q", got.Message)
		}
	})

	t.Run("multiple_crlf_records_and_lf_only_input", func(t *testing.T) {
		raw := "[23462397] First error.\r\rDetail 1. -- Object: Codeunit 10 Type Helper\r\n[23462398] Second error. -- Object: Page 21 Customer Card\r\n"
		issues := ParseLog(raw)
		if len(issues) != 2 {
			t.Fatalf("issues = %d, want 2: %+v", len(issues), issues)
		}
		if issues[0].ObjectType != "Codeunit" || issues[0].ObjectID != 10 || issues[0].Message != "[23462397] First error.\nDetail 1." {
			t.Fatalf("first issue = %+v", issues[0])
		}
		if issues[1].ObjectType != "Page" || issues[1].ObjectID != 21 || issues[1].Message != "[23462398] Second error." {
			t.Fatalf("second issue = %+v", issues[1])
		}

		lfOnly := "[23462397] Single LF record. -- Object: Table 18 Customer\n"
		lfIssues := ParseLog(lfOnly)
		if len(lfIssues) != 1 || lfIssues[0].ObjectType != "Table" || lfIssues[0].ObjectID != 18 || lfIssues[0].Message != "[23462397] Single LF record." {
			t.Fatalf("LF-only issues = %+v", lfIssues)
		}
	})

	t.Run("negative_cases_success_and_existing_bracket_line", func(t *testing.T) {
		for _, okLog := range []string{
			"[0] [25.12.26 16:07:35] The command completed successfully.\r\n",
			"[0] Команда успешно выполнена.\r\n",
			"[0] [25.12.26 16:07:35] Команда успешно выполнена за '2' секунд.\r\n",
		} {
			if issues := ParseLog(okLog); len(issues) != 0 {
				t.Fatalf("success log %q must yield 0 issues, got %+v", okLog, issues)
			}
		}

		// Ensure [Line 31] is still parsed by bracketLineRe, not navCodeRecordRe.
		bracketLog := "Codeunit 50100 \"Sales Helper\"\r\n  [Line 31] ProcessEntries: Bracketed failure.\r\n"
		issues := ParseLog(bracketLog)
		if len(issues) != 1 || issues[0].Line != 31 || issues[0].Procedure != "ProcessEntries" || issues[0].Message != "Bracketed failure." {
			t.Fatalf("bracketed line regression: %+v", issues)
		}
	})
}
