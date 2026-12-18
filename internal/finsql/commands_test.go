package finsql

import (
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestBuildCommandLineImportCompileExport(t *testing.T) {
	cfg := config.DefaultFinsql()
	cfg.ServerName = "."
	cfg.Database = "Demo Database NAV (10-0)"
	cfg.DateFormat = "dd.MM.yy"

	imp, err := BuildCommandLine(cfg, "importobjects", `C:\tmp\import file.txt`, "", `C:\tmp\import.log`)
	if err != nil {
		t.Fatalf("import command: %v", err)
	}
	for _, want := range []string{
		"command=importobjects",
		`file="C:\tmp\import file.txt"`,
		"servername=.",
		`database="Demo Database NAV (10-0)"`,
		"importaction=overwrite",
		"ntauthentication=yes",
		"synchronizeschemachanges=yes",
		`logfile=C:\tmp\import.log`,
	} {
		if !strings.Contains(imp, want) {
			t.Fatalf("import command missing %q: %s", want, imp)
		}
	}
	if strings.Contains(imp, "password=") || strings.Contains(imp, "username=") {
		t.Fatalf("NT auth must not include username/password: %s", imp)
	}

	comp, err := BuildCommandLine(cfg, "compileobjects", "", "Type=Codeunit;ID=50100", `C:\tmp\compile.log`)
	if err != nil {
		t.Fatalf("compile command: %v", err)
	}
	for _, want := range []string{"command=compileobjects", "filter=Type=Codeunit;ID=50100", "logfile="} {
		if !strings.Contains(comp, want) {
			t.Fatalf("compile command missing %q: %s", want, comp)
		}
	}
	if strings.Contains(comp, "importaction=") {
		t.Fatalf("compileobjects must not include importaction: %s", comp)
	}

	exp, err := BuildCommandLine(cfg, "exportobjects", `C:\tmp\export.txt`, "Type=Codeunit;ID=50100", `C:\tmp\export.log`)
	if err != nil {
		t.Fatalf("export command: %v", err)
	}
	for _, want := range []string{"command=exportobjects", "file=", "filter=Type=Codeunit;ID=50100"} {
		if !strings.Contains(exp, want) {
			t.Fatalf("export command missing %q: %s", want, exp)
		}
	}
	if strings.Contains(exp, "synchronizeschemachanges=") {
		t.Fatalf("exportobjects must not include synchronizeschemachanges: %s", exp)
	}
}

func TestBuildCommandLineSQLAuthUsesPasswordEnv(t *testing.T) {
	f := false
	cfg := config.DefaultFinsql()
	cfg.NTAuthentication = &f
	cfg.Username = "dbadmin"

	t.Setenv(config.FinsqlPasswordEnv, "")
	if _, err := BuildCommandLine(cfg, "compileobjects", "", "Type=Codeunit;ID=1", "log.txt"); err == nil || !strings.Contains(err.Error(), config.FinsqlPasswordEnv) {
		t.Fatalf("missing password env must fail with clear error, got %v", err)
	}

	t.Setenv(config.FinsqlPasswordEnv, "p@ss word")
	line, err := BuildCommandLine(cfg, "compileobjects", "", "Type=Codeunit;ID=1", "log.txt")
	if err != nil {
		t.Fatalf("BuildCommandLine: %v", err)
	}
	for _, want := range []string{"ntauthentication=no", "username=dbadmin", `password="p@ss word"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("SQL auth command missing %q: %s", want, line)
		}
	}
}
