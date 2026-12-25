package finsql

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
)

func TestObjectTypeMapping(t *testing.T) {
	want := []struct {
		id   int
		name string
	}{
		{1, "Table"},
		{2, "Form"},
		{3, "Report"},
		{4, "Dataport"},
		{5, "Codeunit"},
		{6, "XMLport"},
		{7, "MenuSuite"},
		{8, "Page"},
		{9, "Query"},
	}
	for _, tc := range want {
		gotName, ok := ObjectTypeFromNAVInt(tc.id)
		if !ok || gotName != tc.name {
			t.Errorf("ObjectTypeFromNAVInt(%d) = (%q, %v), want (%q, true)", tc.id, gotName, ok, tc.name)
		}
		gotID, ok := NAVIntFromObjectType(tc.name)
		if !ok || gotID != tc.id {
			t.Errorf("NAVIntFromObjectType(%q) = (%d, %v), want (%d, true)", tc.name, gotID, ok, tc.id)
		}
		gotIDLower, ok := NAVIntFromObjectType("  " + strings.ToLower(tc.name) + "  ")
		if !ok || gotIDLower != tc.id {
			t.Errorf("NAVIntFromObjectType(lower %q) = (%d, %v), want (%d, true)", tc.name, gotIDLower, ok, tc.id)
		}
	}

	for _, bad := range []int{0, -1, 10, 99} {
		if name, ok := ObjectTypeFromNAVInt(bad); ok {
			t.Errorf("ObjectTypeFromNAVInt(%d) = (%q, true), want false", bad, name)
		}
	}
	for _, bad := range []string{"", "   ", "TableData", "tabledata", "Unknown", "Object"} {
		if id, ok := NAVIntFromObjectType(bad); ok {
			t.Errorf("NAVIntFromObjectType(%q) = (%d, true), want false", bad, id)
		}
	}
}

func TestNormalizedObjectHash(t *testing.T) {
	base := "OBJECT Codeunit 50100 Sales Helper\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=01.01.25;\r\n" +
		"    Time=01:02:03;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=NAVW17.00;\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    PROCEDURE Hello@1();\r\n" +
		"    BEGIN\r\n" +
		"      MESSAGE('Привет');\r\n" +
		"    END;\r\n" +
		"  }\r\n" +
		"}\r\n"

	hashBase, err := NormalizedObjectHash(base)
	if err != nil {
		t.Fatalf("NormalizedObjectHash(base): %v", err)
	}
	if len(hashBase) != 64 {
		t.Fatalf("expected 64-char hex SHA-256 hash, got len=%d (%q)", len(hashBase), hashBase)
	}
	if hashBase != strings.ToLower(hashBase) {
		t.Fatalf("expected lowercase hex hash, got %q", hashBase)
	}

	variants := []struct {
		name string
		text string
	}{
		{
			name: "different_date_time_no_modified_lf_bom",
			text: "\ufeff" + strings.ReplaceAll(
				strings.ReplaceAll(
					strings.ReplaceAll(
						strings.ReplaceAll(base, "Date=01.01.25;", "Date=25.12.26;"),
						"Time=01:02:03;", "Time=23:59:59;"),
					"    Modified=Yes;\r\n", ""),
				"\r\n", "\n"),
		},
		{
			name: "empty_date_time_modified_no",
			text: strings.ReplaceAll(
				strings.ReplaceAll(
					strings.ReplaceAll(base, "Date=01.01.25;", "Date=;"),
					"Time=01:02:03;", "Time=;"),
				"Modified=Yes;", "Modified=No;"),
		},
		{
			name: "finsql_extra_trailing_blank_line",
			text: base + "\r\n",
		},
		{
			name: "no_trailing_newline",
			text: strings.TrimRight(base, "\r\n"),
		},
	}
	for _, v := range variants {
		h, err := NormalizedObjectHash(v.text)
		if err != nil {
			t.Fatalf("NormalizedObjectHash(%s): %v", v.name, err)
		}
		if h != hashBase {
			t.Errorf("variant %s hash mismatch: got %s, want %s", v.name, h, hashBase)
		}
	}

	changed := []struct {
		name string
		text string
	}{
		{
			name: "version_list",
			text: strings.Replace(base, "Version List=NAVW17.00;", "Version List=NAVW17.01;", 1),
		},
		{
			name: "procedure_code",
			text: strings.Replace(base, "MESSAGE('Привет');", "MESSAGE('Пока');", 1),
		},
		{
			name: "property",
			text: strings.Replace(base, "  CODE\r\n", "  PROPERTIES\r\n  {\r\n    SingleInstance=Yes;\r\n  }\r\n  CODE\r\n", 1),
		},
	}
	for _, tc := range changed {
		h, err := NormalizedObjectHash(tc.text)
		if err != nil {
			t.Fatalf("NormalizedObjectHash(%s): %v", tc.name, err)
		}
		if h == hashBase {
			t.Errorf("variant %s unexpectedly produced same hash %s", tc.name, h)
		}
	}
}

func TestParseObjectStatusJSON(t *testing.T) {
	t.Run("array_with_cyrillic_quotes_and_unknown_type", func(t *testing.T) {
		raw := []byte(`[
			{
				"type": 5,
				"id": 50100,
				"name": "  Помощник \"Продажи\"  ",
				"compiled": true,
				"modified": false,
				"date": "2026-12-25",
				"time": "14:05:06",
				"versionList": "  NAVW17.00,RUS \"v2\"  ",
				"locked": true,
				"lockedBy": "  DOMAIN\\ivanov  ",
				"rowVersion": "00000000001234ab"
			},
			{
				"type": "table",
				"id": 18,
				"name": "Customer",
				"compiled": false,
				"modified": true,
				"date": null,
				"time": null,
				"versionList": null,
				"locked": false,
				"lockedBy": null,
				"rowVersion": "00000000000000FF"
			},
			{
				"type": 0,
				"id": 18,
				"name": "TableData Should Be Skipped",
				"compiled": true,
				"modified": false,
				"locked": false,
				"rowVersion": "0000000000000001"
			},
			{
				"type": "Unknown",
				"id": 999,
				"name": "Skip Me",
				"compiled": false,
				"modified": false,
				"locked": false,
				"rowVersion": "0000000000000002"
			}
		]`)

		got, err := ParseObjectStatusJSON(raw)
		if err != nil {
			t.Fatalf("ParseObjectStatusJSON: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
		}

		c50100, ok := got[ObjectKey{Type: "Codeunit", ID: 50100}]
		if !ok {
			t.Fatalf("missing Codeunit 50100: %+v", got)
		}
		if c50100.Type != "Codeunit" || c50100.ID != 50100 {
			t.Errorf("unexpected key fields: %+v", c50100)
		}
		if c50100.Name != `Помощник "Продажи"` {
			t.Errorf("Name = %q", c50100.Name)
		}
		if !c50100.Compiled || c50100.Modified || !c50100.Locked {
			t.Errorf("flags mismatch: %+v", c50100)
		}
		if c50100.Date != "2026-12-25" || c50100.Time != "14:05:06" {
			t.Errorf("date/time = %q / %q", c50100.Date, c50100.Time)
		}
		if c50100.VersionList != `NAVW17.00,RUS "v2"` {
			t.Errorf("VersionList = %q", c50100.VersionList)
		}
		if c50100.LockedBy != `DOMAIN\ivanov` {
			t.Errorf("LockedBy = %q", c50100.LockedBy)
		}
		if c50100.RowVersion != "00000000001234AB" {
			t.Errorf("RowVersion = %q", c50100.RowVersion)
		}

		t18, ok := got[ObjectKey{Type: "Table", ID: 18}]
		if !ok {
			t.Fatalf("missing Table 18: %+v", got)
		}
		if t18.Compiled || !t18.Modified || t18.Locked {
			t.Errorf("Table 18 flags mismatch: %+v", t18)
		}
		if t18.LockedBy != "" || t18.VersionList != "" || t18.Date != "" || t18.Time != "" {
			t.Errorf("Table 18 nullable fields should be empty: %+v", t18)
		}
	})

	t.Run("single_object", func(t *testing.T) {
		raw := []byte(`{"type":8,"id":42,"name":"Sales Order","compiled":true,"modified":false,"locked":false,"rowVersion":"0000000000000ABC"}`)
		got, err := ParseObjectStatusJSON(raw)
		if err != nil {
			t.Fatalf("ParseObjectStatusJSON(single): %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("len(got) = %d, want 1", len(got))
		}
		st, ok := got[ObjectKey{Type: "Page", ID: 42}]
		if !ok || st.Name != "Sales Order" || !st.Compiled || st.RowVersion != "0000000000000ABC" {
			t.Fatalf("unexpected Page 42: %+v (ok=%v)", st, ok)
		}
	})

	t.Run("empty_inputs", func(t *testing.T) {
		for _, raw := range [][]byte{nil, {}, []byte("   "), []byte("null"), []byte("[]"), []byte("\xef\xbb\xbf[]")} {
			got, err := ParseObjectStatusJSON(raw)
			if err != nil {
				t.Fatalf("ParseObjectStatusJSON(%q): %v", string(raw), err)
			}
			if got == nil || len(got) != 0 {
				t.Fatalf("expected empty non-nil map for %q, got %#v", string(raw), got)
			}
		}
	})

	t.Run("invalid_json", func(t *testing.T) {
		for _, raw := range [][]byte{[]byte("{broken"), []byte("[{}"), []byte(`"string"`)} {
			if _, err := ParseObjectStatusJSON(raw); err == nil {
				t.Errorf("expected error for invalid JSON %q", string(raw))
			}
		}
	})
}

func TestQueryObjectStatusesValidation(t *testing.T) {
	t.Run("empty_servername", func(t *testing.T) {
		cfg := config.DefaultFinsql()
		cfg.Database = "NAVDB"
		if _, err := QueryObjectStatuses(context.Background(), cfg); err == nil {
			t.Fatal("expected error for empty ServerName")
		}
	})

	t.Run("empty_database", func(t *testing.T) {
		cfg := config.DefaultFinsql()
		cfg.ServerName = `.\NAVDEMO`
		if _, err := QueryObjectStatuses(context.Background(), cfg); err == nil {
			t.Fatal("expected error for empty Database")
		}
	})

	t.Run("sql_auth_missing_password_env", func(t *testing.T) {
		nt := false
		cfg := config.DefaultFinsql()
		cfg.ServerName = `.\NAVDEMO`
		cfg.Database = "NAVDB"
		cfg.NTAuthentication = &nt
		cfg.Username = "sa"
		t.Setenv(cfg.EffectivePasswordEnv(), "")

		_, err := QueryObjectStatuses(context.Background(), cfg)
		if err == nil {
			t.Fatal("expected error when SQL auth password env var is empty")
		}
		if !strings.Contains(err.Error(), cfg.EffectivePasswordEnv()) {
			t.Fatalf("error should mention %s, got: %v", cfg.EffectivePasswordEnv(), err)
		}
	})
}

func TestRunnerExportObject(t *testing.T) {
	t.Run("validation", func(t *testing.T) {
		runner := NewRunner(testFinsqlConfig())
		if _, err := runner.ExportObject(context.Background(), "TableData", 18); err == nil {
			t.Error("expected error for TableData object type")
		}
		if _, err := runner.ExportObject(context.Background(), "Bogus", 18); err == nil {
			t.Error("expected error for unknown object type")
		}
		if _, err := runner.ExportObject(context.Background(), "Codeunit", 0); err == nil {
			t.Error("expected error for objID == 0")
		}
		if _, err := runner.ExportObject(context.Background(), "Codeunit", -5); err == nil {
			t.Error("expected error for objID < 0")
		}

		badCfg := testFinsqlConfig()
		badCfg.Encoding = "unsupported-encoding"
		badRunner := NewRunner(badCfg)
		if _, err := badRunner.ExportObject(context.Background(), "Codeunit", 50100); err == nil {
			t.Error("expected error for invalid finsql config")
		}
	})

	t.Run("export_decodes_cp866_and_cleans_properties", func(t *testing.T) {
		fakeExe := buildFakeFinsql(t)
		tmp := t.TempDir()
		exportSource := filepath.Join(tmp, "single_cp866.txt")
		encoded, unrep, err := codec.Encode(pipelineSampleObject, "cp866")
		if err != nil || len(unrep) > 0 {
			t.Fatalf("encode sample: err=%v unrep=%+v", err, unrep)
		}
		if err := os.WriteFile(exportSource, encoded, 0o644); err != nil {
			t.Fatal(err)
		}

		scenarioPath := filepath.Join(tmp, "scenario.json")
		capturePath := filepath.Join(tmp, "capture.jsonl")
		writeScenario(t, scenarioPath, fakeScenario{ExportSourcePath: exportSource})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		got, err := runner.ExportObject(context.Background(), "codeunit", 50100)
		if err != nil {
			t.Fatalf("ExportObject: %v", err)
		}

		if strings.HasPrefix(got, "\ufeff") {
			t.Error("ExportObject result must not start with BOM")
		}
		if !strings.Contains(got, "Date=;\r\n") || !strings.Contains(got, "Time=;\r\n") {
			t.Errorf("OBJECT-PROPERTIES not cleaned:\n%s", got)
		}
		if strings.Contains(got, "Modified=") {
			t.Errorf("Modified line must be stripped:\n%s", got)
		}
		if !strings.Contains(got, "Version List=NAVW17.00;") {
			t.Errorf("Version List must be preserved:\n%s", got)
		}
		if !strings.Contains(got, "MESSAGE('Привет');") || !strings.Contains(got, "Обработано %1") {
			t.Errorf("Cyrillic content was not decoded from cp866 to UTF-8:\n%s", got)
		}

		invs := readCapturedInvocations(t, capturePath)
		if len(invs) != 1 || invs[0].Command != "exportobjects" {
			t.Fatalf("unexpected invocations: %+v", invs)
		}
		if invs[0].Params["filter"] != "Type=Codeunit;ID=50100" {
			t.Errorf("filter = %q, want %q", invs[0].Params["filter"], "Type=Codeunit;ID=50100")
		}
	})

	t.Run("export_failure_returns_error", func(t *testing.T) {
		fakeExe := buildFakeFinsql(t)
		tmp := t.TempDir()
		scenarioPath := filepath.Join(tmp, "scenario.json")
		writeScenario(t, scenarioPath, fakeScenario{
			ExportNavResultPath: fixturePath(t, "navcommandresult_failure_enu.txt"),
		})
		t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
		t.Setenv("FINSQL_FAKE_CAPTURE", filepath.Join(tmp, "capture.jsonl"))
		t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)

		runner := NewRunner(testFinsqlConfig(), WithResultDir(filepath.Join(tmp, "results")), WithWorkingDir(tmp))
		_, err := runner.ExportObject(context.Background(), "Codeunit", 50100)
		if err == nil {
			t.Fatal("expected error when navcommandresult.txt reports failure")
		}
		if !strings.Contains(err.Error(), "The command failed") {
			t.Fatalf("error should contain command result failure message, got: %v", err)
		}
	})
}
