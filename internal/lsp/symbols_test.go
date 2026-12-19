package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func symFixtureText(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read fixture %s: %v", rel, err)
	}
	return string(data)
}

const (
	symTableFixture    = "testdata/cases/all_rules_table/input/t50101 - Custom Entry.txt"
	symCodeunitFixture = "testdata/cases/all_rules_codeunit/input/c50100 - All Rules Combined.txt"
	symReportFixture   = "testdata/cases/all_rules_report/input/r50102 - Custom Report.txt"
	symXMLportFixture  = "testdata/cases/all_rules_xmlport/input/x50103 - Custom Export.txt"
)

func symFind(syms []DocumentSymbol, name string) (DocumentSymbol, bool) {
	for _, s := range syms {
		if s.Name == name {
			return s, true
		}
		if found, ok := symFind(s.Children, name); ok {
			return found, true
		}
	}
	return DocumentSymbol{}, false
}

func symSection(root DocumentSymbol, name string) (DocumentSymbol, bool) {
	for _, s := range root.Children {
		if s.Name == name {
			return s, true
		}
	}
	return DocumentSymbol{}, false
}

func symNames(syms []DocumentSymbol) []string {
	out := make([]string, len(syms))
	for i, s := range syms {
		out[i] = s.Name
	}
	return out
}

func symPosLess(a, b Position) bool {
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.Character < b.Character
}

// assertSymInvariants recursively checks the LSP invariant on every symbol.
func assertSymInvariants(t *testing.T, syms []DocumentSymbol) {
	t.Helper()
	var walk func(path string, s DocumentSymbol)
	walk = func(path string, s DocumentSymbol) {
		p := path + "/" + s.Name
		if s.Name == "" {
			t.Errorf("%s: empty name", p)
		}
		if s.Kind == 0 {
			t.Errorf("%s: zero kind", p)
		}
		if symPosLess(s.Range.End, s.Range.Start) {
			t.Errorf("%s: Range start %+v after end %+v", p, s.Range.Start, s.Range.End)
		}
		if symPosLess(s.SelectionRange.Start, s.Range.Start) {
			t.Errorf("%s: SelectionRange.Start %+v before Range.Start %+v", p, s.SelectionRange.Start, s.Range.Start)
		}
		if symPosLess(s.SelectionRange.End, s.SelectionRange.Start) {
			t.Errorf("%s: SelectionRange start %+v after end %+v", p, s.SelectionRange.Start, s.SelectionRange.End)
		}
		if symPosLess(s.Range.End, s.SelectionRange.End) {
			t.Errorf("%s: SelectionRange.End %+v after Range.End %+v", p, s.SelectionRange.End, s.Range.End)
		}
		for _, c := range s.Children {
			walk(p, c)
		}
	}
	for _, s := range syms {
		walk("", s)
	}
}

func symMustSection(t *testing.T, root DocumentSymbol, name string) DocumentSymbol {
	t.Helper()
	sec, ok := symSection(root, name)
	if !ok {
		t.Fatalf("missing section %q; sections = %v", name, symNames(root.Children))
	}
	if sec.Kind != SymbolKindNamespace {
		t.Fatalf("section %q kind = %d, want Namespace (%d)", name, sec.Kind, SymbolKindNamespace)
	}
	return sec
}

func TestBuildDocumentSymbolsTable(t *testing.T) {
	for _, enc := range []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8} {
		text := symFixtureText(t, symTableFixture)
		syms := BuildDocumentSymbols(text, enc)
		assertSymInvariants(t, syms)
		if len(syms) != 1 {
			t.Fatalf("enc=%s: got %d roots, want 1", enc, len(syms))
		}
		root := syms[0]
		if root.Name != "Table 50101 Custom Entry" {
			t.Fatalf("enc=%s: root name = %q, want %q", enc, root.Name, "Table 50101 Custom Entry")
		}
		if root.Kind != SymbolKindClass {
			t.Fatalf("root kind = %d, want Class (%d)", root.Kind, SymbolKindClass)
		}
		if root.SelectionRange.Start.Line != 0 || root.SelectionRange.End.Line != 0 {
			t.Fatalf("root selection = %+v, want header line 0", root.SelectionRange)
		}
		// Sections must be present in document order.
		wantSections := []string{"OBJECT-PROPERTIES", "PROPERTIES", "FIELDS", "KEYS", "CODE"}
		last := -1
		for _, want := range wantSections {
			idx := -1
			for i, s := range root.Children {
				if s.Name == want {
					idx = i
					break
				}
			}
			if idx < 0 {
				t.Fatalf("enc=%s: missing section %q in %v", enc, want, symNames(root.Children))
			}
			if idx <= last {
				t.Fatalf("enc=%s: section %q out of document order in %v", enc, want, symNames(root.Children))
			}
			last = idx
		}

		props := symMustSection(t, root, "PROPERTIES")
		onInsert, ok := symFind(props.Children, "OnInsert")
		if !ok || onInsert.Kind != SymbolKindEvent {
			t.Fatalf("PROPERTIES OnInsert = %+v, ok=%v; want Event trigger", onInsert, ok)
		}

		fields := symMustSection(t, root, "FIELDS")
		wantFields := []string{"Entry No.", "Item No.", "Posting Date", "Quantity"}
		if got := symNames(fields.Children); strings.Join(got, "|") != strings.Join(wantFields, "|") {
			t.Fatalf("field children = %v, want %v", got, wantFields)
		}
		for _, f := range fields.Children {
			if f.Kind != SymbolKindField {
				t.Fatalf("field %q kind = %d, want Field (%d)", f.Name, f.Kind, SymbolKindField)
			}
		}
		itemNo := fields.Children[1]
		if !strings.Contains(itemNo.Detail, "Code20") {
			t.Fatalf("Item No. detail = %q, want containing Code20", itemNo.Detail)
		}
		if !strings.Contains(itemNo.Detail, "#2") {
			t.Fatalf("Item No. detail = %q, want containing #2", itemNo.Detail)
		}
		if len(itemNo.Children) != 1 || itemNo.Children[0].Name != "OnValidate" || itemNo.Children[0].Kind != SymbolKindEvent {
			t.Fatalf("Item No. children = %+v, want nested OnValidate event", itemNo.Children)
		}
		quantity := fields.Children[3]
		if !strings.Contains(quantity.Detail, "Decimal") {
			t.Fatalf("Quantity detail = %q, want containing Decimal", quantity.Detail)
		}

		keys := symMustSection(t, root, "KEYS")
		if len(keys.Children) != 1 || keys.Children[0].Kind != SymbolKindKey || !strings.Contains(keys.Children[0].Name, "Entry No.") {
			t.Fatalf("KEYS children = %+v, want one Key containing 'Entry No.'", keys.Children)
		}

		code := symMustSection(t, root, "CODE")
		if len(code.Children) != 0 {
			t.Fatalf("table CODE children = %v, want none (BEGIN..END. only)", symNames(code.Children))
		}
	}
}

func TestBuildDocumentSymbolsCodeunitBothEncodings(t *testing.T) {
	text := symFixtureText(t, symCodeunitFixture)
	var confirmByEnc = map[PositionEncoding]DocumentSymbol{}
	for _, enc := range []PositionEncoding{PositionEncodingUTF16, PositionEncodingUTF8} {
		syms := BuildDocumentSymbols(text, enc)
		assertSymInvariants(t, syms)
		if len(syms) != 1 {
			t.Fatalf("enc=%s: got %d roots", enc, len(syms))
		}
		root := syms[0]
		if root.Name != "Codeunit 50100 All Rules Combined" {
			t.Fatalf("enc=%s: root = %q", enc, root.Name)
		}
		if root.Kind != SymbolKindClass {
			t.Fatalf("root kind = %d, want Class", root.Kind)
		}
		props := symMustSection(t, root, "PROPERTIES")
		onRun, ok := symFind(props.Children, "OnRun")
		if !ok || onRun.Kind != SymbolKindEvent {
			t.Fatalf("enc=%s: OnRun = %+v ok=%v, want Event under PROPERTIES", enc, onRun, ok)
		}

		code := symMustSection(t, root, "CODE")
		varGroup, ok := symFind(code.Children, "VAR")
		if !ok {
			t.Fatalf("enc=%s: CODE missing VAR group; children=%v", enc, symNames(code.Children))
		}
		if varGroup.Kind != SymbolKindNamespace {
			t.Fatalf("VAR group kind = %d, want Namespace", varGroup.Kind)
		}
		wantGlobals := []string{"UnusedGlobal", "UsedGlobal"}
		if got := symNames(varGroup.Children); strings.Join(got, "|") != strings.Join(wantGlobals, "|") {
			t.Fatalf("enc=%s: global VAR children = %v, want %v", enc, got, wantGlobals)
		}
		for _, v := range varGroup.Children {
			if v.Kind != SymbolKindVariable {
				t.Fatalf("global %q kind = %d, want Variable", v.Name, v.Kind)
			}
		}
		if !strings.Contains(varGroup.Children[0].Detail, "Text[30]") {
			t.Fatalf("UnusedGlobal detail = %q, want Text[30]", varGroup.Children[0].Detail)
		}

		proc, ok := symFind(code.Children, "ProcessEntries")
		if !ok {
			t.Fatalf("enc=%s: missing ProcessEntries; CODE=%v", enc, symNames(code.Children))
		}
		if proc.Kind != SymbolKindMethod {
			t.Fatalf("ProcessEntries kind = %d, want Method", proc.Kind)
		}
		if !strings.Contains(proc.Detail, "Decimal") {
			t.Fatalf("ProcessEntries detail = %q, want return type Decimal", proc.Detail)
		}
		if proc.SelectionRange.Start.Line != 26 {
			t.Fatalf("ProcessEntries selection line = %d, want 26 (line 27)", proc.SelectionRange.Start.Line)
		}

		sub, ok := symFind(code.Children, "OnAfterPost")
		if !ok {
			t.Fatalf("enc=%s: missing OnAfterPost", enc)
		}
		if sub.Kind != SymbolKindEvent {
			t.Fatalf("OnAfterPost kind = %d, want Event (EventSubscriber)", sub.Kind)
		}
		if !strings.Contains(sub.Detail, "EventSubscriber") || !strings.Contains(sub.Detail, "LOCAL") {
			t.Fatalf("OnAfterPost detail = %q, want EventSubscriber + LOCAL", sub.Detail)
		}

		confirm, ok := symFind(syms, "ConfirmMsg")
		if !ok {
			t.Fatalf("enc=%s: missing ConfirmMsg (local TextConst)", enc)
		}
		if confirm.Kind != SymbolKindConstant {
			t.Fatalf("ConfirmMsg kind = %d, want Constant (%d)", confirm.Kind, SymbolKindConstant)
		}
		if !strings.Contains(confirm.Detail, "TextConst") {
			t.Fatalf("ConfirmMsg detail = %q, want TextConst", confirm.Detail)
		}
		confirmByEnc[enc] = confirm
	}
	// Same line containing Cyrillic is wider in UTF-8 bytes than UTF-16 units:
	// ConfirmMsg's declaration range ends at that line's end.
	if confirmByEnc[PositionEncodingUTF8].Range.End.Character <= confirmByEnc[PositionEncodingUTF16].Range.End.Character {
		t.Fatalf("ConfirmMsg range end char utf8=%d utf16=%d, want utf8 > utf16 (Cyrillic line)",
			confirmByEnc[PositionEncodingUTF8].Range.End.Character,
			confirmByEnc[PositionEncodingUTF16].Range.End.Character)
	}
}

func TestBuildDocumentSymbolsReportAndXMLport(t *testing.T) {
	t.Run("report", func(t *testing.T) {
		text := symFixtureText(t, symReportFixture)
		syms := BuildDocumentSymbols(text, PositionEncodingUTF16)
		assertSymInvariants(t, syms)
		if len(syms) != 1 || syms[0].Name != "Report 50102 Custom Report" {
			t.Fatalf("report roots = %+v", syms)
		}
		root := syms[0]
		props := symMustSection(t, root, "PROPERTIES")
		if trig, ok := symFind(props.Children, "OnPreReport"); !ok || trig.Kind != SymbolKindEvent {
			t.Fatalf("OnPreReport = %+v ok=%v, want Event under PROPERTIES", trig, ok)
		}
		dataset := symMustSection(t, root, "DATASET")
		if trig, ok := symFind(dataset.Children, "OnAfterGetRecord"); !ok || trig.Kind != SymbolKindEvent {
			t.Fatalf("OnAfterGetRecord = %+v ok=%v, want Event under DATASET", trig, ok)
		}
		symMustSection(t, root, "REQUESTPAGE")
		code := symMustSection(t, root, "CODE")
		varGroup, ok := symFind(code.Children, "VAR")
		if !ok {
			t.Fatalf("report CODE missing VAR: %v", symNames(code.Children))
		}
		if got := symNames(varGroup.Children); !strings.Contains(strings.Join(got, ","), "CompanyLabel") {
			t.Fatalf("report global vars = %v, want CompanyLabel", got)
		}
	})

	t.Run("xmlport", func(t *testing.T) {
		text := symFixtureText(t, symXMLportFixture)
		syms := BuildDocumentSymbols(text, PositionEncodingUTF8)
		assertSymInvariants(t, syms)
		if len(syms) != 1 || syms[0].Name != "XMLport 50103 Custom Export" {
			t.Fatalf("xmlport roots = %+v", syms)
		}
		root := syms[0]
		props := symMustSection(t, root, "PROPERTIES")
		if trig, ok := symFind(props.Children, "OnPreXMLport"); !ok || trig.Kind != SymbolKindEvent {
			t.Fatalf("OnPreXMLport = %+v ok=%v, want Event under PROPERTIES", trig, ok)
		}
		symMustSection(t, root, "ELEMENTS")
		code := symMustSection(t, root, "CODE")
		varGroup, ok := symFind(code.Children, "VAR")
		if !ok {
			t.Fatalf("xmlport CODE missing VAR: %v", symNames(code.Children))
		}
		if got := symNames(varGroup.Children); !strings.Contains(strings.Join(got, ","), "ExportDate") {
			t.Fatalf("xmlport global vars = %v, want ExportDate", got)
		}
	})
}

func TestBuildDocumentSymbolsEventsAndGlobalTextConst(t *testing.T) {
	doc := "OBJECT Codeunit 50200 Events\n" +
		"{\n" +
		"  CODE\n" +
		"  {\n" +
		"    VAR\n" +
		"      Greeting@1000 : TextConst 'ENU=Hi;RUS=Привет';\n" +
		"      Counter@1001 : Integer;\n" +
		"\n" +
		"    [Integration]\n" +
		"    PROCEDURE Notify@1();\n" +
		"    BEGIN\n" +
		"    END;\n" +
		"\n" +
		"    [EventSubscriber(Codeunit,80,OnAfterPostSalesDoc,'',false,false)]\n" +
		"    LOCAL PROCEDURE Handle@2(VAR Rec@1000 : Record 36);\n" +
		"    BEGIN\n" +
		"    END;\n" +
		"\n" +
		"    PROCEDURE Plain@3() Result : Boolean;\n" +
		"    BEGIN\n" +
		"      EXIT(TRUE);\n" +
		"    END;\n" +
		"  }\n" +
		"}\n"
	syms := BuildDocumentSymbols(doc, PositionEncodingUTF16)
	assertSymInvariants(t, syms)
	if len(syms) != 1 {
		t.Fatalf("roots = %d, want 1", len(syms))
	}
	code := symMustSection(t, syms[0], "CODE")
	greeting, ok := symFind(code.Children, "Greeting")
	if !ok || greeting.Kind != SymbolKindConstant {
		t.Fatalf("Greeting = %+v ok=%v, want Constant global TextConst", greeting, ok)
	}
	if !strings.Contains(greeting.Detail, "TextConst") {
		t.Fatalf("Greeting detail = %q, want TextConst", greeting.Detail)
	}
	counter, ok := symFind(code.Children, "Counter")
	if !ok || counter.Kind != SymbolKindVariable {
		t.Fatalf("Counter = %+v ok=%v, want Variable", counter, ok)
	}
	for name, wantDetail := range map[string]string{
		"Notify": "Integration",
		"Handle": "EventSubscriber",
	} {
		p, ok := symFind(code.Children, name)
		if !ok || p.Kind != SymbolKindEvent {
			t.Fatalf("%s = %+v ok=%v, want Event", name, p, ok)
		}
		if !strings.Contains(p.Detail, wantDetail) {
			t.Fatalf("%s detail = %q, want containing %q", name, p.Detail, wantDetail)
		}
	}
	plain, ok := symFind(code.Children, "Plain")
	if !ok || plain.Kind != SymbolKindMethod {
		t.Fatalf("Plain = %+v ok=%v, want Method", plain, ok)
	}
	if !strings.Contains(plain.Detail, "Boolean") {
		t.Fatalf("Plain detail = %q, want return Boolean", plain.Detail)
	}
}

func TestBuildDocumentSymbolsBOMAndUnparseable(t *testing.T) {
	base := symFixtureText(t, symTableFixture)
	bomText := "\ufeff" + base
	for enc, wantCol := range map[PositionEncoding]int{
		PositionEncodingUTF8:  3, // BOM is 3 UTF-8 bytes on line 0
		PositionEncodingUTF16: 1, // BOM is 1 UTF-16 unit
	} {
		syms := BuildDocumentSymbols(bomText, enc)
		assertSymInvariants(t, syms)
		if len(syms) != 1 || syms[0].Name != "Table 50101 Custom Entry" {
			t.Fatalf("enc=%s: BOM roots = %+v", enc, syms)
		}
		root := syms[0]
		if root.SelectionRange.Start.Line != 0 || root.SelectionRange.Start.Character != wantCol {
			t.Fatalf("enc=%s: root selection start = %+v, want line 0 char %d", enc, root.SelectionRange.Start, wantCol)
		}
		// A field nested after the BOM still resolves with shifted offsets.
		field, ok := symFind(root.Children, "Item No.")
		if !ok {
			t.Fatalf("enc=%s: BOM text missing Item No. field", enc)
		}
		if field.Range.Start.Line != 21 {
			t.Fatalf("enc=%s: Item No. line = %+v, want line 21", enc, field.Range.Start)
		}
	}
	for _, bad := range []string{"", "not a nav object\n", "OBJECT Foo bar\n", "{\n}\n"} {
		syms := BuildDocumentSymbols(bad, PositionEncodingUTF16)
		if syms == nil {
			t.Fatalf("unparseable %q: got nil slice, want non-nil empty", bad)
		}
		if len(syms) != 0 {
			t.Fatalf("unparseable %q: got %d symbols, want 0", bad, len(syms))
		}
	}
}

func TestDocumentSymbolEndToEnd(t *testing.T) {
	rootDir := t.TempDir()
	writeTestFile(t, filepath.Join(rootDir, ".prereviewcal.json"), `{}`)
	text := symFixtureText(t, symCodeunitFixture)
	c := startServer(t, func(s *Server) {
		s.registerDocumentSymbols()
	})
	initializeServer(t, c, []string{"utf-16"}, rootDir, nil)
	uri := PathToFileURI(filepath.Join(rootDir, "c50100 - All Rules Combined.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": text,
		},
	})
	_ = recvPublish(t, c)

	c.request(2, "textDocument/documentSymbol", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
	m := c.recv()
	if m.Error != nil {
		t.Fatalf("documentSymbol error: %+v", m.Error)
	}
	var syms []DocumentSymbol
	if err := json.Unmarshal(m.Result, &syms); err != nil {
		t.Fatalf("decode documentSymbol result: %v (%s)", err, m.Result)
	}
	assertSymInvariants(t, syms)
	if len(syms) != 1 || syms[0].Name != "Codeunit 50100 All Rules Combined" {
		t.Fatalf("e2e roots = %+v", syms)
	}
	if sub, ok := symFind(syms, "OnAfterPost"); !ok || sub.Kind != SymbolKindEvent {
		t.Fatalf("e2e OnAfterPost = %+v ok=%v, want Event", sub, ok)
	}

	// Unknown document returns an empty JSON array, not null, and no error.
	c.request(3, "textDocument/documentSymbol", map[string]any{
		"textDocument": map[string]any{"uri": "file:///C:/work/nope.cal"},
	})
	m = c.recv()
	if m.Error != nil {
		t.Fatalf("documentSymbol unknown doc error: %+v", m.Error)
	}
	if string(m.Result) != "[]" {
		t.Fatalf("unknown doc result = %s, want []", m.Result)
	}

	c.shutdown(4)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
