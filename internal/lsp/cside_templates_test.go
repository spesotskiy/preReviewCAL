package lsp

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/syntax"
)

// csideTplExpandSnippet expands ${N:default} to its default and $N/$0 to "".
func csideTplExpandSnippet(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '$' && i+1 < len(s) {
			if s[i+1] == '{' {
				end := strings.IndexByte(s[i+2:], '}')
				if end >= 0 {
					inner := s[i+2 : i+2+end]
					if colon := strings.IndexByte(inner, ':'); colon >= 0 {
						b.WriteString(inner[colon+1:])
					}
					i = i + 2 + end + 1
					continue
				}
			} else if s[i+1] >= '0' && s[i+1] <= '9' {
				j := i + 1
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
				i = j
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func csideTplMakeDoc(t *testing.T, text string, enc PositionEncoding) *docSemantic {
	t.Helper()
	if enc == "" {
		enc = PositionEncodingUTF16
	}
	bom := 0
	raw := text
	if strings.HasPrefix(raw, "\xef\xbb\xbf") {
		bom = 3
		raw = raw[3:]
	}
	head, _ := objectfile.SplitRawLayoutTail([]byte(raw))
	obj, _ := objectfile.Parse(head)
	return &docSemantic{
		URI:      "file:///C:/work/cside_tpl_test.cal",
		Encoding: enc,
		BOM:      bom,
		Text:     text,
		Raw:      raw,
		Tree:     syntax.Parse(head),
		Obj:      obj,
		Conv:     NewConverter(text, enc),
	}
}

func csideTplDocAt(t *testing.T, marked string, enc PositionEncoding) (*docSemantic, int) {
	t.Helper()
	idx := strings.Index(marked, "|")
	if idx < 0 || strings.Index(marked[idx+1:], "|") >= 0 {
		t.Fatalf("expected exactly one '|' cursor marker")
	}
	raw := marked[:idx] + marked[idx+1:]
	return csideTplMakeDoc(t, raw, enc), idx
}

func csideTplLabels(items []CompletionItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}

func csideTplFind(t *testing.T, items []CompletionItem, label string) CompletionItem {
	t.Helper()
	for _, it := range items {
		if it.Label == label {
			return it
		}
	}
	t.Fatalf("missing item %q; got %v", label, csideTplLabels(items))
	return CompletionItem{}
}

func csideTplAssertSnippetKind(t *testing.T, items []CompletionItem) {
	t.Helper()
	for _, it := range items {
		if it.Kind != CompletionItemKindSnippet {
			t.Fatalf("%q kind = %d, want Snippet (%d)", it.Label, it.Kind, CompletionItemKindSnippet)
		}
		if it.InsertTextFormat != InsertTextFormatSnippet {
			t.Fatalf("%q insertTextFormat = %d, want Snippet (%d)", it.Label, it.InsertTextFormat, InsertTextFormatSnippet)
		}
		if strings.TrimSpace(it.InsertText) == "" {
			t.Fatalf("%q has empty InsertText", it.Label)
		}
	}
}

func csideTplAssertObjectParses(t *testing.T, item CompletionItem, wantType string, wantID int) {
	t.Helper()
	expanded := csideTplExpandSnippet(item.InsertText)
	obj, err := objectfile.Parse([]byte(expanded))
	if err != nil {
		t.Fatalf("%q expanded objectfile.Parse error: %v\nexpanded:\n%s", item.Label, err, expanded)
	}
	if obj.ObjectType != wantType {
		t.Fatalf("%q ObjectType = %q, want %q\nexpanded:\n%s", item.Label, obj.ObjectType, wantType, expanded)
	}
	if obj.ObjectID != wantID {
		t.Fatalf("%q ObjectID = %d, want %d\nexpanded:\n%s", item.Label, obj.ObjectID, wantID, expanded)
	}
	tree := syntax.Parse([]byte(expanded))
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("%q syntax diagnostics = %+v\nexpanded:\n%s", item.Label, tree.Diagnostics, expanded)
	}
}

func csideTplInsertedDoc(t *testing.T, doc *docSemantic, offset int, item CompletionItem) string {
	t.Helper()
	prefix := csideTplIdentPrefix(doc.Raw, offset)
	start := offset - len(prefix)
	return doc.Raw[:start] + csideTplExpandSnippet(item.InsertText) + doc.Raw[offset:]
}

func csideTplAssertTriggerParses(t *testing.T, doc *docSemantic, offset int, item CompletionItem) {
	t.Helper()
	inserted := csideTplInsertedDoc(t, doc, offset, item)
	obj, err := objectfile.Parse([]byte(inserted))
	if err != nil {
		t.Fatalf("%q inserted objectfile.Parse error: %v\ninserted:\n%s", item.Label, err, inserted)
	}
	found := false
	for _, tr := range obj.Triggers {
		if strings.EqualFold(tr.Name, item.Label) {
			found = true
			break
		}
	}
	if !found {
		names := make([]string, 0, len(obj.Triggers))
		for _, tr := range obj.Triggers {
			names = append(names, tr.Name)
		}
		t.Fatalf("%q trigger not in obj.Triggers %v\ninserted:\n%s", item.Label, names, inserted)
	}
	tree := syntax.Parse([]byte(inserted))
	if len(tree.Diagnostics) != 0 {
		t.Fatalf("%q inserted syntax diagnostics = %+v\ninserted:\n%s", item.Label, tree.Diagnostics, inserted)
	}
}

func TestCsideTplObjectTemplatesEmptyDoc(t *testing.T) {
	doc, off := csideTplDocAt(t, "|", PositionEncodingUTF16)
	if doc.Obj != nil {
		t.Fatalf("empty doc Obj = %+v, want nil", doc.Obj)
	}
	items := csideTplTemplateCompletionsForTest(doc, off, nil)
	if len(items) != 6 {
		t.Fatalf("empty doc items = %v, want 6 object templates", csideTplLabels(items))
	}
	csideTplAssertSnippetKind(t, items)
	want := []struct {
		label string
		typ   string
	}{
		{"OBJECT Table", "Table"},
		{"OBJECT Page", "Page"},
		{"OBJECT Codeunit", "Codeunit"},
		{"OBJECT Report", "Report"},
		{"OBJECT XMLport", "XMLport"},
		{"OBJECT Query", "Query"},
	}
	for _, w := range want {
		it := csideTplFind(t, items, w.label)
		csideTplAssertObjectParses(t, it, w.typ, 50000)
		if !strings.Contains(it.InsertText, "${1:50000}") {
			t.Fatalf("%q InsertText missing ${1:50000} tabstop:\n%s", w.label, it.InsertText)
		}
		if !strings.Contains(it.InsertText, "\r\n") {
			t.Fatalf("%q default template should use CRLF:\n%q", w.label, it.InsertText)
		}
	}
	// Required skeleton sections.
	table := csideTplFind(t, items, "OBJECT Table").InsertText
	for _, sec := range []string{"OBJECT-PROPERTIES", "PROPERTIES", "FIELDS", "KEYS", "FIELDGROUPS", "CODE", "Entry No.", "Clustered=Yes", "BEGIN", "END."} {
		if !strings.Contains(table, sec) {
			t.Fatalf("Table template missing %q:\n%s", sec, table)
		}
	}
	page := csideTplFind(t, items, "OBJECT Page").InsertText
	for _, sec := range []string{"OBJECT-PROPERTIES", "PROPERTIES", "CONTROLS", "CODE", "SourceTable=Table${3:18};"} {
		if !strings.Contains(page, sec) {
			t.Fatalf("Page template missing %q:\n%s", sec, page)
		}
	}
	for label, secs := range map[string][]string{
		"OBJECT Codeunit": {"OBJECT-PROPERTIES", "PROPERTIES", "CODE", "OnRun=BEGIN"},
		"OBJECT Report":   {"OBJECT-PROPERTIES", "PROPERTIES", "DATASET", "REQUESTPAGE", "CODE"},
		"OBJECT XMLport":  {"OBJECT-PROPERTIES", "PROPERTIES", "ELEMENTS", "CODE"},
		"OBJECT Query":    {"OBJECT-PROPERTIES", "PROPERTIES", "ELEMENTS", "CODE"},
	} {
		text := csideTplFind(t, items, label).InsertText
		for _, sec := range secs {
			if !strings.Contains(text, sec) {
				t.Fatalf("%s template missing %q:\n%s", label, sec, text)
			}
		}
	}
}

func csideTplTemplateCompletionsForTest(doc *docSemantic, offset int, cfg *config.Config) []CompletionItem {
	return csideTemplateCompletions(doc, offset, cfg)
}

func TestCsideTplObjectTemplatesCustomRangesAndLF(t *testing.T) {
	cfg := config.Default()
	cfg.Uniqueness.ObjectIDRanges = map[string]string{
		"Table": "51000-51099", "Page": "52000-52099", "Codeunit": "53000-53099",
		"Report": "54000-54099", "XMLport": "55000-55099", "Query": "56000-56099",
		"Default": "50000-99999",
	}
	doc, off := csideTplDocAt(t, "|", PositionEncodingUTF16)
	items := csideTemplateCompletions(doc, off, cfg)
	if len(items) != 6 {
		t.Fatalf("custom range items = %v, want 6", csideTplLabels(items))
	}
	wantIDs := map[string]int{
		"OBJECT Table": 51000, "OBJECT Page": 52000, "OBJECT Codeunit": 53000,
		"OBJECT Report": 54000, "OBJECT XMLport": 55000, "OBJECT Query": 56000,
	}
	wantTypes := map[string]string{
		"OBJECT Table": "Table", "OBJECT Page": "Page", "OBJECT Codeunit": "Codeunit",
		"OBJECT Report": "Report", "OBJECT XMLport": "XMLport", "OBJECT Query": "Query",
	}
	for label, id := range wantIDs {
		it := csideTplFind(t, items, label)
		placeholder := "${1:" + strconv.Itoa(id) + "}"
		if !strings.Contains(it.InsertText, placeholder) {
			t.Fatalf("%s missing %s:\n%s", label, placeholder, it.InsertText)
		}
		csideTplAssertObjectParses(t, it, wantTypes[label], id)
	}

	cfgLF := config.Default()
	cfgLF.LineEnding = "lf"
	items = csideTemplateCompletions(doc, off, cfgLF)
	if len(items) != 6 {
		t.Fatalf("lf items = %v, want 6", csideTplLabels(items))
	}
	for _, it := range items {
		if strings.Contains(it.InsertText, "\r\n") || !strings.Contains(it.InsertText, "\n") {
			t.Fatalf("%s lf template not LF-only:\n%q", it.Label, it.InsertText)
		}
		csideTplAssertObjectParses(t, it, wantTypes[it.Label], 50000)
	}
}

func TestCsideTplObjectPrefixFilteringAndTextEdit(t *testing.T) {
	cases := []struct {
		name      string
		marked    string
		want      []string
		wantStart int
		wantEnd   int
	}{
		{"obj", "obj|", []string{"OBJECT Table", "OBJECT Page", "OBJECT Codeunit", "OBJECT Report", "OBJECT XMLport", "OBJECT Query"}, 0, 3},
		{"object code", "OBJECT Code|", []string{"OBJECT Codeunit"}, 0, 11},
		{"table", "table|", []string{"OBJECT Table"}, 0, 5},
		{"object word", "OBJECT |", []string{"OBJECT Table", "OBJECT Page", "OBJECT Codeunit", "OBJECT Report", "OBJECT XMLport", "OBJECT Query"}, 0, 7},
		{"indented obj", "  obj|", []string{"OBJECT Table", "OBJECT Page", "OBJECT Codeunit", "OBJECT Report", "OBJECT XMLport", "OBJECT Query"}, 2, 5},
		{"leading blank lines", "\n\nobj|", []string{"OBJECT Table", "OBJECT Page", "OBJECT Codeunit", "OBJECT Report", "OBJECT XMLport", "OBJECT Query"}, 0, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, off := csideTplDocAt(t, tc.marked, PositionEncodingUTF16)
			items := csideTemplateCompletions(doc, off, config.Default())
			if len(items) != len(tc.want) {
				t.Fatalf("items = %v, want %v", csideTplLabels(items), tc.want)
			}
			for i, label := range tc.want {
				if items[i].Label != label {
					t.Fatalf("items[%d] = %q, want %q (all %v)", i, items[i].Label, label, csideTplLabels(items))
				}
			}
			csideTplAssertSnippetKind(t, items)
			wantLine := strings.Count(tc.marked[:strings.Index(tc.marked, "|")], "\n")
			for _, it := range items {
				if it.TextEdit == nil {
					t.Fatalf("%q TextEdit nil, want range replacing typed prefix", it.Label)
				}
				if it.TextEdit.NewText != it.InsertText {
					t.Fatalf("%q TextEdit.NewText != InsertText", it.Label)
				}
				r := it.TextEdit.Range
				if r.Start.Line != wantLine || r.End.Line != wantLine || r.Start.Character != tc.wantStart || r.End.Character != tc.wantEnd {
					t.Fatalf("%q TextEdit range = %+v, want line %d chars %d..%d", it.Label, r, wantLine, tc.wantStart, tc.wantEnd)
				}
				// Applying expanded TextEdit must yield a parseable object.
				expandedDoc := doc.Raw
				ls := csideTplLineStart(expandedDoc, off)
				replStart := ls + tc.wantStart
				if tc.name == "object word" {
					replStart = ls
				}
				applied := expandedDoc[:replStart] + csideTplExpandSnippet(it.TextEdit.NewText) + expandedDoc[off:]
				if _, err := objectfile.Parse([]byte(applied)); err != nil {
					t.Fatalf("%q applied TextEdit does not parse: %v\n%s", it.Label, err, applied)
				}
				if tree := syntax.Parse([]byte(applied)); len(tree.Diagnostics) != 0 {
					t.Fatalf("%q applied TextEdit syntax diagnostics %+v\n%s", it.Label, tree.Diagnostics, applied)
				}
			}
		})
	}

	doc, off := csideTplDocAt(t, "xyz|", PositionEncodingUTF16)
	if items := csideTemplateCompletions(doc, off, config.Default()); len(items) != 0 {
		t.Fatalf("xyz prefix items = %v, want none", csideTplLabels(items))
	}
	// Non-first-line garbage must not offer objects.
	doc, off = csideTplDocAt(t, "hello\nobj|", PositionEncodingUTF16)
	if items := csideTemplateCompletions(doc, off, config.Default()); len(items) != 0 {
		t.Fatalf("second-line items = %v, want none", csideTplLabels(items))
	}
	if items := csideTemplateCompletions(nil, 0, nil); items != nil {
		t.Fatalf("nil doc items = %v, want nil", items)
	}
	// Offset clamping.
	doc, _ = csideTplDocAt(t, "|", PositionEncodingUTF16)
	if items := csideTemplateCompletions(doc, 9999, nil); len(items) != 6 {
		t.Fatalf("clamped offset items = %v, want 6", csideTplLabels(items))
	}
	if items := csideTemplateCompletions(doc, -5, nil); len(items) != 6 {
		t.Fatalf("negative offset items = %v, want 6", csideTplLabels(items))
	}
}

type csideTplTriggerCase struct {
	name     string
	marked   string
	want     []string
	parseOne string // trigger to insert+parse (first candidate if empty)
}

func csideTplTriggerCases() []csideTplTriggerCase {
	return []csideTplTriggerCase{
		{
			name:   "codeunit properties",
			marked: "OBJECT Codeunit 50000 Demo\n{\n  PROPERTIES\n  {\n    |\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnRun"},
		},
		{
			name:   "table properties",
			marked: "OBJECT Table 50000 Demo\n{\n  PROPERTIES\n  {\n    |\n  }\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnInsert", "OnModify", "OnDelete", "OnRename"},
		},
		{
			name:   "table fields",
			marked: "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;\n      |\n    }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnValidate", "OnLookup"},
		},
		{
			name:   "page properties",
			marked: "OBJECT Page 50000 Demo\n{\n  PROPERTIES\n  {\n    SourceTable=Table18;\n    |\n  }\n  CONTROLS\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnInit", "OnOpenPage", "OnClosePage", "OnFindRecord", "OnNextRecord", "OnAfterGetRecord", "OnAfterGetCurrRecord", "OnNewRecord", "OnInsertRecord", "OnModifyRecord", "OnDeleteRecord", "OnQueryClosePage"},
		},
		{
			name:   "page controls inline",
			marked: "OBJECT Page 50000 Demo\n{\n  PROPERTIES\n  {\n    SourceTable=Table18;\n  }\n  CONTROLS\n  {\n    { 1 ;0 ;Field ;SourceExpr=No.;\n      |\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnValidate", "OnLookup", "OnDrillDown", "OnAssistEdit", "OnAction"},
		},
		{
			name:   "page controls nested properties",
			marked: "OBJECT Page 50000 Demo\n{\n  PROPERTIES\n  {\n    SourceTable=Table18;\n  }\n  CONTROLS\n  {\n    { 1 ;0 ;Field ;Field ;\n      { PROPERTIES\n        |\n      }\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnValidate", "OnLookup", "OnDrillDown", "OnAssistEdit", "OnAction"},
		},
		{
			name:   "report properties",
			marked: "OBJECT Report 50000 Demo\n{\n  PROPERTIES\n  {\n    |\n  }\n  DATASET\n  {\n    { 1000 ; ;Item ;DataItem ;DataItemTable=Table32 }\n  }\n  REQUESTPAGE\n  {\n    PROPERTIES\n    {\n    }\n    CONTROLS\n    {\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnInitReport", "OnPreReport", "OnPostReport"},
		},
		{
			name:   "report dataset",
			marked: "OBJECT Report 50000 Demo\n{\n  PROPERTIES\n  {\n  }\n  DATASET\n  {\n    { 1000 ; ;Item ;DataItem ;DataItemTable=Table32 ;\n      |\n    }\n  }\n  REQUESTPAGE\n  {\n    PROPERTIES\n    {\n    }\n    CONTROLS\n    {\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n",
			want:   []string{"OnPreDataItem", "OnAfterGetRecord", "OnPostDataItem"},
		},
	}
}

func TestCsideTplTriggerTemplatesInContexts(t *testing.T) {
	for _, tc := range csideTplTriggerCases() {
		t.Run(tc.name, func(t *testing.T) {
			doc, off := csideTplDocAt(t, tc.marked, PositionEncodingUTF16)
			if doc.Obj == nil {
				t.Fatalf("fixture did not parse as object")
			}
			items := csideTemplateCompletions(doc, off, config.Default())
			csideTplAssertSnippetKind(t, items)
			if len(items) != len(tc.want) {
				t.Fatalf("items = %v, want %v", csideTplLabels(items), tc.want)
			}
			for i, label := range tc.want {
				if items[i].Label != label {
					t.Fatalf("items[%d]=%q want %q (all %v)", i, items[i].Label, label, csideTplLabels(items))
				}
				if strings.HasPrefix(items[i].Label, "OBJECT ") {
					t.Fatalf("object template offered inside existing object: %q", items[i].Label)
				}
				if items[i].TextEdit == nil {
					t.Fatalf("%q TextEdit nil", label)
				}
			}
		})
	}
}

func TestCsideTplEveryTriggerSnippetParsesCleanly(t *testing.T) {
	for _, tc := range csideTplTriggerCases() {
		// The nested-{PROPERTIES} control fixture is covered for offering
		// in TestCsideTplTriggerTemplatesInContexts, but excluded here:
		// internal/syntax rejects even an EMPTY nested PROPERTIES block
		// inside a control entry (pre-existing parser limitation), while
		// the realistic inline control style parses cleanly below.
		if tc.name == "page controls nested properties" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			doc, off := csideTplDocAt(t, tc.marked, PositionEncodingUTF16)
			items := csideTemplateCompletions(doc, off, config.Default())
			if len(items) == 0 {
				t.Fatalf("no trigger items for %s", tc.name)
			}
			for _, it := range items {
				csideTplAssertTriggerParses(t, doc, off, it)
				// Snippet shape: Name=BEGIN ... END;
				if !strings.HasPrefix(it.InsertText, it.Label+"=BEGIN") || !strings.HasSuffix(it.InsertText, "END;") {
					t.Fatalf("%q snippet shape unexpected: %q", it.Label, it.InsertText)
				}
				if !strings.Contains(it.InsertText, "$0") {
					t.Fatalf("%q snippet missing $0 tabstop: %q", it.Label, it.InsertText)
				}
			}
		})
	}
}

func TestCsideTplTriggerDuplicateSuppression(t *testing.T) {
	// Codeunit OnRun already declared: no OnRun again.
	doc, off := csideTplDocAt(t, "OBJECT Codeunit 50000 Demo\n{\n  PROPERTIES\n  {\n    OnRun=BEGIN\n    END;\n    |\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items := csideTemplateCompletions(doc, off, config.Default())
	if len(items) != 0 {
		t.Fatalf("duplicate OnRun items = %v, want none", csideTplLabels(items))
	}

	// Table PROPERTIES OnInsert already declared: others remain.
	doc, off = csideTplDocAt(t, "OBJECT Table 50000 Demo\n{\n  PROPERTIES\n  {\n    OnInsert=BEGIN\n    END;\n    |\n  }\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items = csideTemplateCompletions(doc, off, config.Default())
	for _, l := range csideTplLabels(items) {
		if l == "OnInsert" {
			t.Fatalf("OnInsert re-suggested: %v", csideTplLabels(items))
		}
	}
	csideTplFind(t, items, "OnModify")

	// Field 1 has OnValidate; cursor in field 1 after it: OnLookup only.
	doc, off = csideTplDocAt(t, "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;OnValidate=BEGIN\n      END;\n      |\n    }\n    { 2 ; ;Name ;Text[50] ;\n    }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items = csideTemplateCompletions(doc, off, config.Default())
	if got := csideTplLabels(items); len(got) != 1 || got[0] != "OnLookup" {
		t.Fatalf("field1 items = %v, want [OnLookup]", got)
	}

	// Field 2 without OnValidate still gets it.
	doc, off = csideTplDocAt(t, "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;OnValidate=BEGIN\n      END;\n    }\n    { 2 ; ;Name ;Text[50] ;\n      |\n    }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items = csideTemplateCompletions(doc, off, config.Default())
	csideTplFind(t, items, "OnValidate")
	csideTplFind(t, items, "OnLookup")
}

func TestCsideTplTriggerPrefixFilteringAndTextEdit(t *testing.T) {
	doc, off := csideTplDocAt(t, "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;\n      OnVal|\n    }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items := csideTemplateCompletions(doc, off, config.Default())
	if len(items) != 1 || items[0].Label != "OnValidate" {
		t.Fatalf("OnVal items = %v, want [OnValidate]", csideTplLabels(items))
	}
	it := items[0]
	if it.TextEdit == nil {
		t.Fatalf("TextEdit nil")
	}
	// Cursor line is line index 5 (0-based): indented 6 spaces.
	if it.TextEdit.Range.Start.Line != 5 || it.TextEdit.Range.End.Line != 5 || it.TextEdit.Range.Start.Character != 6 || it.TextEdit.Range.End.Character != 11 {
		t.Fatalf("TextEdit range = %+v, want line5 chars 6..11", it.TextEdit.Range)
	}
	csideTplAssertTriggerParses(t, doc, off, it)

	// Case-insensitive prefix.
	doc, off = csideTplDocAt(t, "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;\n      onval|\n    }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items = csideTemplateCompletions(doc, off, config.Default())
	if len(items) != 1 || items[0].Label != "OnValidate" {
		t.Fatalf("onval items = %v, want [OnValidate]", csideTplLabels(items))
	}
}

func TestCsideTplTriggerUTF16UTF8AndBOM(t *testing.T) {
	const marked = "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;\"Nö.\" ;Code[20] ;OnVal|\n    }\n  }\n  KEYS\n  {\n    { ;No. ;Clustered=Yes }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
	linePrefix := "    { 1 ; ;\"Nö.\" ;Code[20] ;"
	wantUTF16Start := len(utf16.Encode([]rune(linePrefix)))
	wantUTF8Start := len(linePrefix)
	if wantUTF16Start == wantUTF8Start {
		t.Fatalf("test line prefix does not distinguish encodings")
	}
	for _, enc := range []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8} {
		doc, off := csideTplDocAt(t, marked, enc)
		items := csideTemplateCompletions(doc, off, config.Default())
		if len(items) != 1 || items[0].Label != "OnValidate" {
			t.Fatalf("enc %s items = %v, want [OnValidate]", enc, csideTplLabels(items))
		}
		wantStart := wantUTF8Start
		if enc == PositionEncodingUTF16 {
			wantStart = wantUTF16Start
		}
		r := items[0].TextEdit.Range
		if r.Start.Line != 4 || r.Start.Character != wantStart || r.End.Character != wantStart+len("OnVal") {
			t.Fatalf("enc %s range = %+v, want line4 chars %d..%d", enc, r, wantStart, wantStart+len("OnVal"))
		}
		csideTplAssertTriggerParses(t, doc, off, items[0])
	}

	// BOM: strip from Raw, keep in Text/Converter, offset in Raw coordinates.
	idx := strings.Index(marked, "|")
	rawMarked := marked[:idx] + marked[idx+1:]
	bomText := "\ufeff" + rawMarked
	doc, off := csideTplDocAt(t, marked, PositionEncodingUTF16)
	doc.Text = bomText
	doc.BOM = 3
	if !strings.HasPrefix(doc.Text, "\xef\xbb\xbf") {
		t.Fatalf("BOM text prefix missing")
	}
	doc.Conv = NewConverter(bomText, PositionEncodingUTF16)
	items := csideTemplateCompletions(doc, off, config.Default())
	if len(items) != 1 || items[0].Label != "OnValidate" {
		t.Fatalf("BOM items = %v, want [OnValidate]", csideTplLabels(items))
	}
	if items[0].TextEdit.Range.Start.Line != 4 || items[0].TextEdit.Range.Start.Character != wantUTF16Start {
		t.Fatalf("BOM range = %+v, want line4 char %d", items[0].TextEdit.Range, wantUTF16Start)
	}
}

func TestCsideTplNegativeContexts(t *testing.T) {
	cases := []struct {
		name   string
		marked string
	}{
		{"inside CODE body", "OBJECT Codeunit 50000 Demo\n{\n  CODE\n  {\n    BEGIN\n      |\n    END.\n  }\n}\n"},
		{"inside field OnValidate body", "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;\n      OnValidate=VAR\n        LocalCheck@1000 : Integer;\n      BEGIN\n        |\n      END;\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"inside CODE comment", "OBJECT Codeunit 50000 Demo\n{\n  CODE\n  {\n    BEGIN\n      { OnRu| }\n    END.\n  }\n}\n"},
		{"after CaptionML assign in fields", "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;\n      CaptionML=ENU=No.|\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"after SourceTable assign in page properties", "OBJECT Page 50000 Demo\n{\n  PROPERTIES\n  {\n    SourceTable=Table1|\n  }\n  CONTROLS\n  {\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"inside line comment in properties", "OBJECT Codeunit 50000 Demo\n{\n  PROPERTIES\n  {\n    // OnRu|\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"inside string in properties", "OBJECT Codeunit 50000 Demo\n{\n  PROPERTIES\n  {\n    Description='OnRu|';\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"inside string in fields", "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; ;No. ;Code[20] ;CaptionML=ENU='OnVal|'\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"field header area", "OBJECT Table 50000 Demo\n{\n  FIELDS\n  {\n    { 1 ; |\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"dataset column entry", "OBJECT Report 50000 Demo\n{\n  DATASET\n  {\n    { 1001 ;1 ;Col ;Column ;No. ;\n      |\n    }\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
		{"inside OBJECT-PROPERTIES", "OBJECT Table 50000 Demo\n{\n  OBJECT-PROPERTIES\n  {\n    |\n  }\n  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, off := csideTplDocAt(t, tc.marked, PositionEncodingUTF16)
			items := csideTemplateCompletions(doc, off, config.Default())
			if len(items) != 0 {
				t.Fatalf("items = %v, want none", csideTplLabels(items))
			}
		})
	}
}

func TestCsideTplNoObjectTemplatesInsideParsedObject(t *testing.T) {
	doc, off := csideTplDocAt(t, "OBJECT Codeunit 50000 Demo\n{\n  CODE\n  {\n    BEGIN\n      |\n    END.\n  }\n}\n", PositionEncodingUTF16)
	items := csideTemplateCompletions(doc, off, config.Default())
	for _, it := range items {
		if strings.HasPrefix(it.Label, "OBJECT ") {
			t.Fatalf("object template inside parsed object: %q", it.Label)
		}
	}
	if len(items) != 0 {
		t.Fatalf("CODE body items = %v, want none", csideTplLabels(items))
	}
}
