package objectfile

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"prereviewcal/internal/config"
)

func TestParseAndRoundTripCodeunit(t *testing.T) {
	sample := "OBJECT Codeunit 50000 Sales Helper\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=21.11.26;\r\n" +
		"    Time=12:00:00;\r\n" +
		"    Modified=Yes;\r\n" +
		"    Version List=CUSTOM;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"    TableNo=36;\r\n" +
		"    OnRun=BEGIN\r\n" +
		"            MESSAGE('Hello {world}');\r\n" +
		"          END;\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    VAR\r\n" +
		"      GlobalVar@1000 : Integer;\r\n" +
		"\r\n" +
		"    PROCEDURE DoWork@1();\r\n" +
		"    BEGIN\r\n" +
		"      // comment with unmatched }\r\n" +
		"      GlobalVar := 1;\r\n" +
		"    END;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    {\r\n" +
		"      Documentation\r\n" +
		"    }\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"

	obj, err := Parse([]byte(sample))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if obj.ObjectType != "Codeunit" || obj.ObjectID != 50000 || obj.ObjectName != "Sales Helper" {
		t.Fatalf("unexpected header: %+v", obj)
	}
	if obj.SourceTable != 36 {
		t.Fatalf("SourceTable = %d, want 36", obj.SourceTable)
	}
	if len(obj.Triggers) != 1 || obj.Triggers[0].Name != "OnRun" {
		t.Fatalf("expected 1 OnRun trigger, got %+v", obj.Triggers)
	}
	if obj.Triggers[0].BaseIndent != 10 {
		t.Fatalf("BaseIndent = %d, want 10", obj.Triggers[0].BaseIndent)
	}
	if obj.Code == nil {
		t.Fatalf("expected Code section")
	}

	out := obj.ApplyEdits(nil)
	if !bytes.Equal(out, []byte(sample)) {
		t.Fatalf("round-trip mismatch")
	}
}

func TestParseReportWithRDLDataAndDataset(t *testing.T) {
	sample := "OBJECT Report 50020 Test Report\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"    Date=21.11.26;\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  DATASET\r\n" +
		"  {\r\n" +
		"    { 1000;    ;ItemLedgerEntry     ;DataItem;DataItemTable=Table32 }\r\n" +
		"    { 1001;1   ;TotalQtyCol         ;Column  ;TotalQtyGlobal }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    VAR\r\n" +
		"      TotalQtyGlobal@1000 : Decimal;\r\n" +
		"\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"  RDLDATA\r\n" +
		"  {\r\n" +
		"    <?xml version=\"1.0\"?>\r\n" +
		"    <Report>{arbitrary braces}</Report>\r\n" +
		"    END_OF_RDLDATA\r\n" +
		"  }\r\n" +
		"}\r\n"

	obj, err := Parse([]byte(sample))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !obj.HasRDLData {
		t.Fatalf("expected HasRDLData=true")
	}
	if !obj.ExternalRefs["totalqtyglobal"] {
		t.Fatalf("expected totalqtyglobal in ExternalRefs, got %+v", obj.ExternalRefs)
	}
	if len(obj.DataItems) != 1 || obj.DataItems[0].TableID != 32 {
		t.Fatalf("expected DataItem Table 32, got %+v", obj.DataItems)
	}
	if !bytes.Equal(obj.ApplyEdits(nil), []byte(sample)) {
		t.Fatalf("round-trip mismatch for report with RDLDATA")
	}
}

func TestWorkspaceIndexFindsConfiguredTableFilename(t *testing.T) {
	dir := t.TempDir()
	tableSrc := "OBJECT Table 32 Item Ledger Entry\r\n" +
		"{\r\n" +
		"  OBJECT-PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  PROPERTIES\r\n" +
		"  {\r\n" +
		"  }\r\n" +
		"  FIELDS\r\n" +
		"  {\r\n" +
		"    { 1   ;   ;Entry No.           ;Integer        }\r\n" +
		"    { 2   ;   ;Item No.            ;Code20         }\r\n" +
		"    { 13  ;   ;Quantity            ;Decimal        }\r\n" +
		"  }\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"}\r\n"
	filePath := filepath.Join(dir, "t32 - Item Ledger Entry.txt")
	if err := os.WriteFile(filePath, []byte(tableSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := NewWorkspaceIndex(dir, config.Default().FileNaming)
	schema := idx.LookupTable(32)
	if schema == nil {
		t.Fatalf("expected schema for table 32")
	}
	if !schema.HasField("Entry No.") || !schema.HasField("quantity") || !schema.HasField("Item No.") {
		t.Fatalf("missing fields in schema: %+v", schema.Fields)
	}
}

func TestParseObjectPropertiesVersionListIsPlainText(t *testing.T) {
	versionLines := []string{
		"    Version List=[{NAVW110.00.00.30699}];",
		"    Version List=A}B;",
		"    Version List=A{B;",
		"    Version List=}}]];",
		"    Version List=NAVW1;A}B{C//D'x';",
		"    Version List=;",
		"    Version List=TEST",
		"    Version List=",
	}
	for _, versionLine := range versionLines {
		t.Run(versionLine, func(t *testing.T) {
			lines := []string{
				"OBJECT Codeunit 50010 Version Edge",
				"{",
				"  OBJECT-PROPERTIES",
				"  {",
				"    Date=21.11.26;",
				"    Time=12:00:00;",
				versionLine,
				"  }",
				"  PROPERTIES",
				"  {",
				"    OnRun=BEGIN",
				"            MESSAGE('x');",
				"          END;",
				"",
				"  }",
				"  CODE",
				"  {",
				"    PROCEDURE DoWork@1();",
				"    BEGIN",
				"      // comment with unmatched }",
				"    END;",
				"",
				"    BEGIN",
				"    END.",
				"  }",
				"}",
			}
			sample := strings.Join(lines, "\r\n") + "\r\n"

			obj, err := Parse([]byte(sample))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if len(obj.Sections) != 3 {
				t.Fatalf("expected 3 sections, got %d: %+v", len(obj.Sections), obj.Sections)
			}
			props := obj.Sections[0]
			if props.Name != "OBJECT-PROPERTIES" {
				t.Fatalf("first section = %q, want OBJECT-PROPERTIES", props.Name)
			}
			headerEnd := strings.Index(sample, "  OBJECT-PROPERTIES\r\n") + len("  OBJECT-PROPERTIES\r\n") + len("  {\r\n")
			closeStart := strings.Index(sample, "  }\r\n  PROPERTIES")
			if props.BodyStart != headerEnd {
				t.Fatalf("OBJECT-PROPERTIES BodyStart = %d, want %d", props.BodyStart, headerEnd)
			}
			if props.BodyEnd != closeStart {
				t.Fatalf("OBJECT-PROPERTIES BodyEnd = %d, want %d", props.BodyEnd, closeStart)
			}
			if props.EndOffset != closeStart+len("  }") {
				t.Fatalf("OBJECT-PROPERTIES EndOffset = %d, want %d", props.EndOffset, closeStart+len("  }"))
			}
			if obj.Sections[1].Name != "PROPERTIES" || obj.Sections[2].Name != "CODE" {
				t.Fatalf("unexpected sections after OBJECT-PROPERTIES: %+v", obj.Sections)
			}
			if len(obj.Triggers) != 1 || obj.Triggers[0].Name != "OnRun" {
				t.Fatalf("expected 1 OnRun trigger, got %+v", obj.Triggers)
			}
			if obj.Code == nil {
				t.Fatalf("expected Code section")
			}
			if cs := obj.CodeSection(); cs == nil || len(cs.Procedures) != 1 {
				t.Fatalf("expected 1 procedure in CODE, got %+v", cs)
			}
			if !bytes.Equal(obj.ApplyEdits(nil), []byte(sample)) {
				t.Fatalf("round-trip mismatch")
			}
		})
	}
}

func TestSplitRawLayoutTail(t *testing.T) {
	report := "OBJECT Report 50102 Test\r\n" +
		"{\r\n" +
		"  CODE\r\n" +
		"  {\r\n" +
		"    BEGIN\r\n" +
		"      // RDLDATA mentioned in comment\r\n" +
		"    END.\r\n" +
		"  }\r\n" +
		"  RDLDATA\r\n" +
		"  {\r\n" +
		"    <Report>XML</Report>\r\n" +
		"    END_OF_RDLDATA\r\n" +
		"  }\r\n" +
		"  WORDLAYOUT\r\n" +
		"  {\r\n" +
		"    base64data\r\n" +
		"    END_OF_WORDLAYOUT\r\n" +
		"  }\r\n" +
		"}\r\n"

	head, tail := SplitRawLayoutTail([]byte(report))
	if len(tail) == 0 {
		t.Fatalf("expected non-empty RDLDATA/WORDLAYOUT tail")
	}
	if string(head)+string(tail) != report {
		t.Fatalf("head+tail mismatch")
	}
	if bytes.Contains(head, []byte("<Report>XML</Report>")) {
		t.Fatalf("head still contains RDLDATA payload")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(tail), []byte("RDLDATA")) {
		t.Fatalf("unexpected tail prefix: %q", string(tail[:30]))
	}
	if _, err := Parse(head); err != nil {
		t.Fatalf("Parse(head) failed: %v", err)
	}

	cu := "OBJECT Codeunit 50000 CU\r\n{\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n"
	h2, t2 := SplitRawLayoutTail([]byte(cu))
	if len(t2) != 0 || string(h2) != cu {
		t.Fatalf("non-report should not split")
	}
}
