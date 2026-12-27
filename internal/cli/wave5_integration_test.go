package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/report"
)

func TestCAL015InfoAndProjectAutoFix(t *testing.T) {
	dir := t.TempDir()
	obj := filepath.Join(dir, "c50140 - Order.txt")
	const scalar = "      IntL@1000 : Integer;\n"
	const record = "      CustL@1001 : Record 18;\n"
	const src = "OBJECT Codeunit 50140 Order\n{\n  CODE\n  {\n    PROCEDURE Demo@1();\n    VAR\n" +
		scalar + record + "    BEGIN\n    END;\n  }\n}\n"
	writeFile(t, obj, src)
	defaults := filepath.Join(dir, ".prereviewcal.json")
	writeFile(t, defaults, "{}")
	run := func(cmd, cfg string, wantExit int, flags ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		args := append([]string{cmd, "--only", "CAL015", "--config", cfg}, flags...)
		if code := Run(append(args, obj), &out, &stderr); code != wantExit {
			t.Fatalf("%v: exit %d, want %d; stdout=%s stderr=%s", args, code, wantExit, out.String(), stderr.String())
		}
		return out.String()
	}

	if got := run("check", defaults, 1, "--language", "enu"); !strings.Contains(got, "line 7: [CAL015] (info)") {
		t.Errorf("check must report CAL015 as info: %s", got)
	}
	if got := run("fix", defaults, 0, "--language", "rus"); !strings.Contains(got, "строка 7: [CAL015] (инфо)") {
		t.Errorf("fix without opt-in must report CAL015 as info: %s", got)
	}
	project := filepath.Join("..", "..", ".prereviewcal.json")
	for _, cfg := range []string{defaults, project} {
		var rep report.Report
		if err := json.Unmarshal([]byte(run("check", cfg, 1, "--format", "json")), &rep); err != nil {
			t.Fatal(err)
		}
		if len(rep.Findings) != 1 || rep.Findings[0].Rule != "CAL015" || rep.Findings[0].Severity != "info" ||
			rep.Findings[0].Fixable != (cfg == project) || rep.Summary.Info != 1 || rep.Summary.Warnings != 0 ||
			len(rep.Files) != 1 || rep.Files[0].WarnCount != 0 {
			t.Errorf("%s: unexpected CAL015 report: %+v", cfg, rep)
		}
	}
	if readFile(t, obj) != src {
		t.Fatal("check or fix without opt-in changed the input")
	}
	run("fix", project, 0)
	if got := readFile(t, obj); got != strings.Replace(src, scalar+record, record+scalar, 1) {
		t.Fatalf("unexpected project fix:\n%s", got)
	}
	run("check", project, 0)
}

func TestCLIDispatchLSPAndFinsqlHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := Run([]string{"lsp", "--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("Run(lsp --help) = %d, want 0; stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "prereviewcal lsp") {
		t.Errorf("lsp help missing usage, got %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"finsql", "--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("Run(finsql --help) = %d, want 0; stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "prereviewcal finsql import") {
		t.Errorf("finsql help missing usage, got %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("Run(--help) = %d, want 0", code)
	}
	for _, sub := range []string{"prereviewcal lsp", "prereviewcal finsql"} {
		if !strings.Contains(out.String(), sub) {
			t.Errorf("main help missing %q", sub)
		}
	}
}

func TestCLIOnlySkipCAL015CAL050CAL070(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		"OBJECT Table 50995 Wave5 CLI Check",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=18.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  FIELDS",
		"  {",
		"    { 1   ;   ;PK                  ;Code20         }",
		"    { 20  ;   ;Balance             ;Decimal        ;FieldClass=FlowField;SumByField=PK }",
		"  }",
		"  KEYS",
		"  {",
		"    {    ;PK                                      ;Clustered=Yes }",
		"  }",
		"  CODE",
		"  {",
		"    PROCEDURE Demo@1();",
		"    VAR",
		"      IntL@1000 : Integer;",
		"      CustL@1001 : Record 50995;",
		"    BEGIN",
		"      IntL := 1;",
		"      CustL.Balance := 0;",
		"      MESSAGE(STRSUBSTNO('Item %1 >#2##<', IntL));",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	objPath := filepath.Join(dir, "t50995 - Wave5 CLI Check.txt")
	if err := os.WriteFile(objPath, []byte(src), 0o644); err != nil {
		t.Fatalf("write obj: %v", err)
	}

	for _, tc := range []struct {
		rule string
	}{
		{"CAL015"},
		{"CAL050"},
		{"CAL070"},
	} {
		var out, errBuf bytes.Buffer
		code := Run([]string{"check", "--only", tc.rule, objPath}, &out, &errBuf)
		if code != 1 {
			t.Errorf("check --only %s: exit = %d, want 1; stdout=%s stderr=%s", tc.rule, code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), tc.rule) {
			t.Errorf("check --only %s: stdout missing %s:\n%s", tc.rule, tc.rule, out.String())
		}
		// check must never write the file.
		after, _ := os.ReadFile(objPath)
		if string(after) != src {
			t.Fatalf("check --only %s modified file on disk", tc.rule)
		}

		// --skip suppresses that specific rule.
		out.Reset()
		errBuf.Reset()
		_ = Run([]string{"check", "--skip", tc.rule, "--symbols-dir", dir, objPath}, &out, &errBuf)
		if strings.Contains(out.String(), "["+tc.rule+"]") {
			t.Errorf("check --skip %s still emitted %s:\n%s", tc.rule, tc.rule, out.String())
		}
	}

	// NAV commands combine the project configuration and the local connection.
	writeFile(t, filepath.Join(dir, ".prereviewcal.json"), `{"language":"rus"}`)
	writeFile(t, filepath.Join(dir, config.LocalFileName), `{"finsql":{"servername":"SQL01","database":"NAV2017","dateFormat":"dd.MM.yy","timeoutSeconds":90}}`)
	cfg, err := loadNavConfig(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Finsql.ServerName != "SQL01" || cfg.Finsql.Database != "NAV2017" || cfg.Finsql.TimeoutSeconds != 90 {
		t.Errorf("unexpected parsed FinsqlConfig: %+v", cfg.Finsql)
	}
	if cfg.AutoFixEnabled(config.RuleLocalVarOrder) {
		t.Errorf("CAL015 AutoFixEnabled must default to false")
	}
}
