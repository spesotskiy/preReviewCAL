package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIWave9RuleSelection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p50074 - Example.txt")
	src := strings.ReplaceAll(`OBJECT Page 50074 Example
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
  }
  PROPERTIES
  {
    SourceTable=Table18;
    ActionList=ACTIONS
    {
      { 1;0;Action;Name=Empty; }
    }
  }
  CODE
  {
    VAR
      Text001@1000 : TextConst 'ENU=Bad date;RUS=Неверная дата';

    PROCEDURE CheckDate@1();
    BEGIN
      IF CALCDATE('1M',TODAY()) > TODAY() THEN
        ERROR(Text001);
    END;

    BEGIN
    END.
  }
}
`, "\n", "\r\n")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	ids := []string{"CAL014", "CAL051", "CAL074"}
	for _, id := range ids {
		for _, filter := range []string{"--only", "--skip"} {
			var out, stderr bytes.Buffer
			exit := Run([]string{"check", "--verbose", filter, id, "--symbols-dir", dir, path}, &out, &stderr)
			if exit != 1 {
				t.Fatalf("%s %s exit=%d: %s %s", filter, id, exit, out.String(), stderr.String())
			}
			for _, other := range ids {
				want := (other == id) == (filter == "--only")
				if strings.Contains(out.String(), other) != want {
					t.Errorf("%s %s expected %s=%t, got %s", filter, id, other, want, out.String())
				}
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != src {
				t.Fatalf("check modified the input: %v", err)
			}
		}
	}

	cfg := filepath.Join(dir, "verified.json")
	if err := os.WriteFile(cfg, []byte(`{"rules":{"CAL051":{"autoFix":true,"sourceLocale":"ENU","verifiedFormulas":["1M"]}}}`), 0644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"check", "fix", "fix"} {
		var out, stderr bytes.Buffer
		exit := Run([]string{cmd, "--config", cfg, "--only", "CAL051", path}, &out, &stderr)
		want, wantExit := src, 1
		if cmd == "fix" {
			want = strings.Replace(src, "'1M'", "'<1M>'", 1)
			wantExit = 0
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != want || exit != wantExit {
			t.Fatalf("%s exit=%d: %s %s, file=%q err=%v", cmd, exit, out.String(), stderr.String(), data, err)
		}
	}
}
