package rules

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

func TestWithSourceLines(t *testing.T) {
	ws := cal059Workspace(t, true)
	const locals = "RowL@1000 : Record 50960;\nOtherL@1001 : Record 50960;\nMissingL@1002 : Record 99999;"
	for _, tc := range []struct {
		name string
		body []string
	}{
		{"block", []string{
			"WITH RowL DO BEGIN",
			"  Code10 := Text80;",
			"END;",
			"RowL.Code10 := '123456789012';",
		}},
		{"single and inline", []string{
			"WITH RowL DO",
			"  Code10 := Text80;",
			"WITH OtherL DO Code10 := Text80;",
			"WITH RowL DO BEGIN Code10 := Text80; END;",
		}},
		{"nested and skipped", []string{
			"WITH RowL DO BEGIN",
			"  Code10 := Text80;",
			"  WITH OtherL DO BEGIN",
			"    Code10 := Text80;",
			"  END;",
			"  Code10 := Text80;",
			"END; // trailing comment",
			"WITH MissingL DO RowL.Code10 := RowL.Text80;",
		}},
		{"preserved BEGIN", []string{
			"IF TRUE THEN",
			"  WITH RowL DO",
			"    BEGIN",
			"      Code10 := Text80;",
			"    END",
			"ELSE",
			"  WITH OtherL DO",
			"    Code10 := Text80;",
		}},
		{"same line suffix", []string{
			"WITH RowL DO BEGIN",
			"  Code10 := Text80;",
			"END; OtherL.Code10 := OtherL.Text80;",
		}},
		{"large body", []string{
			"WITH RowL DO BEGIN",
			"  Code10 := Text80;",
			strings.Repeat("        Number := 1;\n", 600),
			"  Code10 := Text80;",
			"END;",
			"RowL.Code10 := RowL.Text80;",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := cal061Fixture("", locals, tc.body)
			checkWithPositions(t, src, ws)
		})
	}
}

func TestWithSourceLinesAcrossTriggerAndProcedures(t *testing.T) {
	const src = `OBJECT Codeunit 50777 Positions
{
  PROPERTIES
  {
    OnRun=VAR
            RowL@1000 : Record 50960;
          BEGIN
            WITH RowL DO BEGIN
              Code10 := Text80;
            END;
          END;
  }
  CODE
  {
    VAR
      RowG@1001 : Record 50960;

    PROCEDURE First@1();
    BEGIN
      WITH RowG DO
        Code10 := Text80;
    END;

    PROCEDURE Second@2();
    BEGIN
      WITH RowG DO BEGIN
        Code10 := Text80;
      END;
      RowG.Code10 := RowG.Text80;
    END;

    BEGIN
    END.
  }
}
`
	checkWithPositions(t, strings.ReplaceAll(src, "\n", "\r\n"), cal059Workspace(t, true))
}

// Each fixture has one CAL059 violation per assignment to Code10. Compare
// against both input and output text, including repeated identical statements.
func checkWithPositions(t *testing.T, src string, ws *objectfile.WorkspaceIndex) {
	t.Helper()
	assignments := func(text string) []int {
		var lines []int
		for i, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "Code10 :=") {
				lines = append(lines, i+1)
			}
		}
		return lines
	}
	want := assignments(src)
	for _, expand := range []bool{false, true} {
		cfg := cal059Config()
		cfg.SetRuleEnabled(config.RuleNoWith, expand)
		res := cal061Run(t, src, cfg, ws)
		out := string(res.Output)
		output := assignments(out)
		got := cal059Diags(res.Diagnostics)
		if len(got) != len(want) || len(output) != len(want) {
			t.Fatalf("CAL005=%t: want CAL059 at %v, got %+v; output lines %v", expand, want, got, output)
		}
		for i, d := range got {
			if d.SourceLine() != want[i] || d.Line != output[i] {
				t.Errorf("CAL005=%t: CAL059 source/output = %d/%d, want %d/%d", expand, d.SourceLine(), d.Line, want[i], output[i])
			}
		}
		if !expand {
			continue
		}
		headers := make(map[int]bool)
		for i, line := range strings.Split(src, "\n") {
			if strings.Contains(line, "WITH ") {
				headers[i+1] = !strings.Contains(line, "WITH MissingL")
			}
		}
		for _, d := range res.Diagnostics {
			if d.Rule == config.RuleNoWith {
				if fixed, ok := headers[d.SourceLine()]; !ok || d.Fixed != fixed {
					t.Errorf("unexpected CAL005 at %d: %+v", d.SourceLine(), d)
				}
				delete(headers, d.SourceLine())
			}
		}
		if len(headers) != 0 || strings.Count(out, "WITH ") != strings.Count(src, "WITH MissingL") {
			t.Fatalf("unreported headers: %v; output WITH count: %d", headers, strings.Count(out, "WITH "))
		}
		if again := cal061Run(t, out, cfg, ws); again.Changed {
			t.Error("second pass changed expanded output")
		}
	}
}
