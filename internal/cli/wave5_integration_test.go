package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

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

	// Config Parse integration: finsql section loads into root Config.Finsql.
	cfgJSON := `{"language":"rus","finsql":{"servername":"SQL01","database":"NAV2017","dateFormat":"dd.MM.yy","timeoutSeconds":90}}`
	cfg, err := config.Parse([]byte(cfgJSON))
	if err != nil {
		t.Fatalf("config.Parse with finsql: %v", err)
	}
	if cfg.Finsql.ServerName != "SQL01" || cfg.Finsql.Database != "NAV2017" || cfg.Finsql.TimeoutSeconds != 90 {
		t.Errorf("unexpected parsed FinsqlConfig: %+v", cfg.Finsql)
	}
	if cfg.AutoFixEnabled(config.RuleLocalVarOrder) {
		t.Errorf("CAL015 AutoFixEnabled must default to false")
	}
}
