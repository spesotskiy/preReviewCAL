package finsql

import (
	"strings"
	"testing"
	"time"
)

const sampleObjectWithProps = "OBJECT Codeunit 50100 Sales Helper\r\n{\r\n  OBJECT-PROPERTIES\r\n  {\r\n    Date=01.01.25;\r\n    Time=01:02:03;\r\n    Modified=Yes;\r\n    Version List=NAVW17.00;\r\n  }\r\n  PROPERTIES\r\n  {\r\n    OnRun=BEGIN\r\n      MESSAGE('Привет');\r\n    END;\r\n  }\r\n  CODE\r\n  {\r\n    PROCEDURE ProcessEntries@1(ItemNo@1000 : Code@20);\r\n    BEGIN\r\n      IF ItemNo = '' THEN\r\n        EXIT;\r\n    END;\r\n  }\r\n}\r\n"

func TestPrepareForImportDateFormatAndClock(t *testing.T) {
	now := time.Date(2026, 12, 19, 14, 5, 6, 0, time.UTC)
	original := sampleObjectWithProps

	got, err := PrepareForImport(original, "dd.MM.yy", now)
	if err != nil {
		t.Fatalf("PrepareForImport: %v", err)
	}
	if !strings.Contains(got, "    Date=19.12.26;\r\n") {
		t.Fatalf("rus date not injected:\n%s", got)
	}
	if !strings.Contains(got, "    Time=14:05:06;\r\n") {
		t.Fatalf("time not injected:\n%s", got)
	}
	if !strings.Contains(got, "    Modified=Yes;\r\n") {
		t.Fatalf("Modified=Yes not present:\n%s", got)
	}
	if !strings.Contains(got, "    Version List=NAVW17.00;\r\n") {
		t.Fatalf("Version List must be preserved:\n%s", got)
	}
	if strings.Contains(got, "Date=01.01.25") {
		t.Fatalf("old date must be replaced:\n%s", got)
	}
	if original != sampleObjectWithProps {
		t.Fatalf("PrepareForImport must not mutate its input string")
	}
	if strings.Contains(got, "\n") && strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("PrepareForImport output must use CRLF only")
	}
	if strings.HasPrefix(got, "\ufeff") {
		t.Fatalf("PrepareForImport output must not have BOM")
	}

	gotENU, err := PrepareForImport(sampleObjectWithProps, "MM/dd/yy", now)
	if err != nil {
		t.Fatalf("PrepareForImport enu: %v", err)
	}
	if !strings.Contains(gotENU, "    Date=12/19/26;\r\n") {
		t.Fatalf("enu date not injected:\n%s", gotENU)
	}
	if strings.Contains(gotENU, "19.12.26") {
		t.Fatalf("enu formatting must not use rus format:\n%s", gotENU)
	}
}

func TestPrepareForImportInsertsMissingFieldsAndNormalizes(t *testing.T) {
	// LF line endings, BOM, and only a Version List property; no Date/Time/Modified.
	input := "\ufeffOBJECT Codeunit 50100 Sales Helper\n{\n  OBJECT-PROPERTIES\n  {\n    Version List=TEST;\n  }\n  CODE\n  {\n  }\n}\n"
	now := time.Date(2026, 1, 5, 9, 8, 7, 0, time.UTC)
	got, err := PrepareForImport(input, "dd.MM.yyyy", now)
	if err != nil {
		t.Fatalf("PrepareForImport: %v", err)
	}
	if strings.HasPrefix(got, "\ufeff") {
		t.Fatalf("BOM must be removed")
	}
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("output must contain only CRLF")
	}
	for _, want := range []string{
		"    Date=05.01.2026;\r\n",
		"    Time=09:08:07;\r\n",
		"    Modified=Yes;\r\n",
		"    Version List=TEST;\r\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	// Ensure the inserted fields are inside OBJECT-PROPERTIES before Version List.
	blockStart := strings.Index(got, "OBJECT-PROPERTIES")
	blockEnd := strings.Index(got[blockStart:], "  }\r\n")
	if blockEnd < 0 {
		t.Fatalf("OBJECT-PROPERTIES block end not found")
	}
	block := got[blockStart : blockStart+blockEnd]
	for _, field := range []string{"Date=", "Time=", "Modified=Yes;", "Version List=TEST;"} {
		if !strings.Contains(block, field) {
			t.Fatalf("field %q not inside OBJECT-PROPERTIES block:\n%s", field, block)
		}
	}
}

func TestPrepareForImportWithModifiedFlag(t *testing.T) {
	now := time.Date(2026, 12, 19, 14, 5, 6, 0, time.UTC)

	legacy, err := PrepareForImport(sampleObjectWithProps, "dd.MM.yy", now)
	if err != nil {
		t.Fatalf("PrepareForImport: %v", err)
	}
	yes, err := PrepareForImportWithModified(sampleObjectWithProps, "dd.MM.yy", now, true)
	if err != nil {
		t.Fatalf("PrepareForImportWithModified(true): %v", err)
	}
	if yes != legacy {
		t.Fatalf("modified=true must equal PrepareForImport output:\n%s\n---\n%s", yes, legacy)
	}

	no, err := PrepareForImportWithModified(sampleObjectWithProps, "dd.MM.yy", now, false)
	if err != nil {
		t.Fatalf("PrepareForImportWithModified(false): %v", err)
	}
	if !strings.Contains(no, "    Modified=No;\r\n") || strings.Contains(no, "Modified=Yes;") {
		t.Fatalf("modified=false must replace Modified=Yes with Modified=No:\n%s", no)
	}
	if strings.Count(no, "Modified=") != 1 {
		t.Fatalf("exactly one Modified line expected:\n%s", no)
	}
	if !strings.Contains(no, "    Date=19.12.26;\r\n") || !strings.Contains(no, "    Version List=NAVW17.00;\r\n") {
		t.Fatalf("Date and Version List must be kept:\n%s", no)
	}

	input := "OBJECT Codeunit 50100 Sales Helper\n{\n  OBJECT-PROPERTIES\n  {\n    Version List=TEST;\n  }\n}\n"
	inserted, err := PrepareForImportWithModified(input, "dd.MM.yy", now, false)
	if err != nil {
		t.Fatalf("PrepareForImportWithModified insert: %v", err)
	}
	if !strings.Contains(inserted, "    Modified=No;\r\n") || strings.Count(inserted, "Modified=") != 1 {
		t.Fatalf("missing Modified=No must be inserted once:\n%s", inserted)
	}
}

func TestPrepareForImportInvalidDateFormat(t *testing.T) {
	if _, err := PrepareForImport(sampleObjectWithProps, "dd.mm.yy", time.Now()); err == nil {
		t.Fatalf("invalid date format must fail")
	}
}

func TestCleanForExport(t *testing.T) {
	input := "\ufeffOBJECT Codeunit 50100 Sales Helper\n{\n  OBJECT-PROPERTIES\n  {\n    Date=19.12.26;\n    Time=14:05:06;\n    Modified=Yes;\n    Version List=NAVW17.00;\n  }\n  CODE\n  {\n    PROCEDURE ProcessEntries@1();\n    BEGIN\n      MESSAGE('Привет');\n    END;\n  }\n}\n"
	cleaned, err := CleanForExport(input)
	if err != nil {
		t.Fatalf("CleanForExport: %v", err)
	}
	if strings.HasPrefix(cleaned, "\ufeff") {
		t.Fatalf("CleanForExport must remove BOM")
	}
	if strings.Contains(strings.ReplaceAll(cleaned, "\r\n", ""), "\n") {
		t.Fatalf("CleanForExport must normalize to CRLF")
	}
	for _, want := range []string{
		"    Date=;\r\n",
		"    Time=;\r\n",
		"    Version List=NAVW17.00;\r\n",
		"MESSAGE('Привет');",
	} {
		if !strings.Contains(cleaned, want) {
			t.Fatalf("missing %q in cleaned output:\n%s", want, cleaned)
		}
	}
	for _, forbidden := range []string{"Modified=", "Date=19.12.26", "Time=14:05:06"} {
		if strings.Contains(cleaned, forbidden) {
			t.Fatalf("cleaned output must not contain %q:\n%s", forbidden, cleaned)
		}
	}

	again, err := CleanForExport(cleaned)
	if err != nil {
		t.Fatalf("second CleanForExport: %v", err)
	}
	if again != cleaned {
		t.Fatalf("CleanForExport must be idempotent:\n--- first ---\n%q\n--- second ---\n%q", cleaned, again)
	}
}

func TestCleanForExportRemovesModifiedNoAndAddsMissingDateFields(t *testing.T) {
	input := "OBJECT Codeunit 50100 Sales Helper\n{\n  OBJECT-PROPERTIES\n  {\n    Modified=No;\n    Version List=X;\n  }\n}\n"
	cleaned, err := CleanForExport(input)
	if err != nil {
		t.Fatalf("CleanForExport: %v", err)
	}
	if strings.Contains(cleaned, "Modified=") {
		t.Fatalf("Modified=No must be removed:\n%s", cleaned)
	}
	if !strings.Contains(cleaned, "Date=;\r\n") || !strings.Contains(cleaned, "Time=;\r\n") {
		t.Fatalf("missing Date=;/Time=; lines:\n%s", cleaned)
	}
	if !strings.Contains(cleaned, "Version List=X;") {
		t.Fatalf("Version List must be preserved:\n%s", cleaned)
	}
	if strings.Contains(strings.ReplaceAll(cleaned, "\r\n", ""), "\n") {
		t.Fatalf("must use CRLF")
	}
}
