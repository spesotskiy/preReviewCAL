package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestCLIOnlySkipCAL025AndCAL073AndLSPConfig(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		"OBJECT Codeunit 50997 Wave6 CLI Check",
		"{",
		"  OBJECT-PROPERTIES",
		"  {",
		"    Date=19.12.26;",
		"    Time=12:00:00;",
		"    Modified=Yes;",
		"    Version List=TEST;",
		"  }",
		"  PROPERTIES",
		"  {",
		"  }",
		"  CODE",
		"  {",
		"    VAR",
		"      RequiredErr@1000 : TextConst 'ENU=Missing %1;RUS=Нет %1';",
		"",
		"    [EventSubscriber(Codeunit,50010,OnBeforePost)]",
		"    LOCAL PROCEDURE HandleBeforePost@1(VAR IsHandled@1000 : Boolean);",
		"    VAR",
		"      CustomerL@1001 : Record 18;",
		"    BEGIN",
		"      IsHandled := FALSE;",
		"      ERROR(RequiredErr, CustomerL.FIELDNAME(Name));",
		"    END;",
		"",
		"    BEGIN",
		"    END.",
		"  }",
		"}",
		"",
	}, "\r\n")
	objPath := filepath.Join(dir, "c50997 - Wave6 CLI Check.txt")
	if err := os.WriteFile(objPath, []byte(src), 0o644); err != nil {
		t.Fatalf("write obj: %v", err)
	}

	for _, rule := range []string{"CAL025", "CAL073"} {
		var out, errBuf bytes.Buffer
		code := Run([]string{"check", "--only", rule, objPath}, &out, &errBuf)
		if code != 1 {
			t.Errorf("check --only %s: exit = %d, want 1; stdout=%s stderr=%s", rule, code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), rule) {
			t.Errorf("check --only %s: stdout missing %s:\n%s", rule, rule, out.String())
		}
		// check must never write the file.
		after, _ := os.ReadFile(objPath)
		if string(after) != src {
			t.Fatalf("check --only %s modified file on disk", rule)
		}

		// --skip suppresses that specific rule.
		out.Reset()
		errBuf.Reset()
		_ = Run([]string{"check", "--skip", rule, "--symbols-dir", dir, objPath}, &out, &errBuf)
		if strings.Contains(out.String(), "["+rule+"]") {
			t.Errorf("check --skip %s still emitted %s:\n%s", rule, rule, out.String())
		}
	}

	// Config.LSP parsing and CAL025 opt-in default.
	cfg, err := config.Parse([]byte(`{"lsp":{"showFormatDiagnostics":true}}`))
	if err != nil {
		t.Fatalf("config.Parse with lsp: %v", err)
	}
	if !cfg.LSP.ShowFormatDiagnostics {
		t.Errorf("expected cfg.LSP.ShowFormatDiagnostics=true")
	}
	if cfg.AutoFixEnabled(config.RuleFieldCaption) {
		t.Errorf("CAL025 AutoFixEnabled must default to false")
	}
	if config.Default().LSP.ShowFormatDiagnostics {
		t.Errorf("Default().LSP.ShowFormatDiagnostics must be false")
	}
}
