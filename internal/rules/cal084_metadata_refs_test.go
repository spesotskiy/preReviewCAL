package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

func cal084Parse(t *testing.T, src string) *objectfile.ObjectFile {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return obj
}

func cal084TableSrc(id int, name string, fields []string, keys string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OBJECT Table %d %s\n{\n  FIELDS\n  {\n", id, name)
	for _, f := range fields {
		b.WriteString(f + "\n")
	}
	b.WriteString("  }\n")
	if keys != "" {
		b.WriteString("  KEYS\n  {\n" + keys + "\n  }\n")
	}
	b.WriteString("  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n")
	return b.String()
}

func cal084WS(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex("", cfg.FileNaming)
	tables := []string{
		cal084TableSrc(50101, "Customer", []string{
			"    { 1   ;   ;No.                 ;Code20 }",
			"    { 2   ;   ;Name                ;Text50 }",
		}, "    {    ;No.                                    ;Clustered=Yes }"),
		cal084TableSrc(50102, "Item Ledger Entry", []string{
			"    { 1   ;   ;Entry No.           ;Integer }",
			"    { 2   ;   ;Document No.        ;Code20 }",
			"    { 3   ;   ;Quantity            ;Decimal }",
		}, "    {    ;Entry No.                              ;Clustered=Yes }"),
		cal084TableSrc(50103, "Gen. Journal Line", []string{
			"    { 1   ;   ;Document No.        ;Code20 }",
			"    { 2   ;   ;Line No.            ;Integer }",
		}, "    {    ;Document No.,Line No.                  ;Clustered=Yes }"),
	}
	for _, src := range tables {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("parse helper table: %v", err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

// cal084Source builds the table under test (50100, "CAL084 Source").
func cal084Source(fields, keys string) string {
	return "OBJECT Table 50100 CAL084 Source\n" +
		"{\n  FIELDS\n  {\n" + fields + "\n  }\n" +
		"  KEYS\n  {\n" + keys + "\n  }\n" +
		"  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
}

func cal084LineOf(t *testing.T, src, needle string) int {
	t.Helper()
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found in:\n%s", needle, src)
	}
	return strings.Count(src[:idx], "\n") + 1
}

func cal084Run(t *testing.T, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fs *diffscope.FileScope) []Diagnostic {
	t.Helper()
	before := obj.Raw
	diags := runMetadataRefsCheck(obj, ws, fs)
	if obj.Raw != before {
		t.Errorf("runMetadataRefsCheck must not modify obj.Raw")
	}
	return diags
}

func cal084AssertDiag(t *testing.T, obj *objectfile.ObjectFile, d Diagnostic, line int, key, wantENU, wantRUS, spanText string) {
	t.Helper()
	if d.Rule != config.RuleMetadataRefs {
		t.Errorf("Rule = %q, want CAL084", d.Rule)
	}
	if d.Severity != SeverityError || d.Fixed {
		t.Errorf("want unfixed SeverityError, got %+v", d)
	}
	if d.Line != line {
		t.Errorf("Line = %d, want %d", d.Line, line)
	}
	if d.MessageKey != key {
		t.Errorf("MessageKey = %q, want %q", d.MessageKey, key)
	}
	if d.Message != wantENU {
		t.Errorf("Message = %q, want %q", d.Message, wantENU)
	}
	if got := d.LocalizedMessage(i18n.LangRUS); got != wantRUS {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", got, wantRUS)
	}
	if spanText != "" {
		if d.Start < 0 || d.End > len(obj.Raw) || obj.Raw[d.Start:d.End] != spanText {
			t.Errorf("span = [%d,%d) %q, want %q", d.Start, d.End, spanAt(obj, d), spanText)
		}
	}
}

func spanAt(obj *objectfile.ObjectFile, d Diagnostic) string {
	if d.Start < 0 || d.End > len(obj.Raw) || d.End < d.Start {
		return "<invalid>"
	}
	return obj.Raw[d.Start:d.End]
}

func cal084AssertNone(t *testing.T, diags []Diagnostic) {
	t.Helper()
	if len(diags) != 0 {
		t.Fatalf("expected no CAL084 diagnostics, got %+v", diags)
	}
}

func TestCAL084KeysUnknownField(t *testing.T) {
	ws := cal084WS(t)
	src := cal084Source(
		"    { 1   ;   ;No.                 ;Code20 }\n"+
			"    { 2   ;   ;Description         ;Text50 }",
		"    {    ;\"Missing PK\"                          ;Clustered=Yes }\n"+
			"    {    ;Description,\"Missing Secondary\"       }",
	)
	obj := cal084Parse(t, src)
	diags := cal084Run(t, obj, ws, diffscope.FullFileScope())
	if len(diags) != 2 {
		t.Fatalf("expected 2 CAL084 diagnostics, got %d: %+v", len(diags), diags)
	}
	cal084AssertDiag(t, obj, diags[0], cal084LineOf(t, src, `"Missing PK"`),
		i18n.MsgCAL084KeyFieldNotFound,
		"key references unknown field 'Missing PK' in table 50100 (CAL084 Source)",
		"ключ ссылается на неизвестное поле 'Missing PK' в таблице 50100 (CAL084 Source)",
		`"Missing PK"`)
	cal084AssertDiag(t, obj, diags[1], cal084LineOf(t, src, `"Missing Secondary"`),
		i18n.MsgCAL084KeyFieldNotFound,
		"key references unknown field 'Missing Secondary' in table 50100 (CAL084 Source)",
		"ключ ссылается на неизвестное поле 'Missing Secondary' в таблице 50100 (CAL084 Source)",
		`"Missing Secondary"`)
}

func TestCAL084TableRelationUnknownField(t *testing.T) {
	ws := cal084WS(t)
	src := cal084Source(
		"    { 1   ;   ;Customer No.        ;Code20         ;TableRelation=Customer.\"Missing Field\" }",
		"    {    ;Customer No.                             ;Clustered=Yes }",
	)
	obj := cal084Parse(t, src)
	diags := cal084Run(t, obj, ws, diffscope.FullFileScope())
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL084 diagnostic, got %d: %+v", len(diags), diags)
	}
	cal084AssertDiag(t, obj, diags[0], cal084LineOf(t, src, `TableRelation=Customer."Missing Field"`),
		i18n.MsgCAL084RelationFieldNotFound,
		"TableRelation of field 'Customer No.' references unknown field 'Missing Field' in table 50101 (Customer)",
		"TableRelation поля 'Customer No.' ссылается на неизвестное поле 'Missing Field' в таблице 50101 (Customer)",
		`"Missing Field"`)
}

func TestCAL084TableRelationConditionalBranch(t *testing.T) {
	ws := cal084WS(t)
	src := cal084Source(
		"    { 1   ;   ;Type                ;Option         ;OptionString=A,B }\n"+
			"    { 2   ;   ;Ref No.             ;Code20         ;TableRelation=IF (Type=CONST(A)) Customer.\"Missing Field\" ELSE Customer.\"No.\" }",
		"    {    ;Ref No.                                  ;Clustered=Yes }",
	)
	obj := cal084Parse(t, src)
	diags := cal084Run(t, obj, ws, diffscope.FullFileScope())
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL084 diagnostic, got %d: %+v", len(diags), diags)
	}
	cal084AssertDiag(t, obj, diags[0], cal084LineOf(t, src, `"Missing Field"`),
		i18n.MsgCAL084RelationFieldNotFound,
		"TableRelation of field 'Ref No.' references unknown field 'Missing Field' in table 50101 (Customer)",
		"TableRelation поля 'Ref No.' ссылается на неизвестное поле 'Missing Field' в таблице 50101 (Customer)",
		`"Missing Field"`)
}

func TestCAL084CalcFormulaUnknownField(t *testing.T) {
	ws := cal084WS(t)
	cases := []struct {
		name     string
		formula  string
		spanText string
	}{
		{
			name:     "Sum quoted missing field",
			formula:  `Sum("Item Ledger Entry"."Missing Qty" WHERE ("Document No."=FIELD(Document No.)))`,
			spanText: `"Missing Qty"`,
		},
		{
			name:     "negated Sum missing field",
			formula:  `-Sum("Item Ledger Entry"."Missing Qty")`,
			spanText: `"Missing Qty"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal084Source(
				"    { 1   ;   ;Document No.        ;Code20 }\n"+
					"    { 10  ;   ;Total Qty           ;Decimal        ;FieldClass=FlowField;\n"+
					"                                                    CalcFormula="+tc.formula+" }",
				"    {    ;Document No.                           ;Clustered=Yes }",
			)
			obj := cal084Parse(t, src)
			diags := cal084Run(t, obj, ws, diffscope.FullFileScope())
			if len(diags) != 1 {
				t.Fatalf("expected 1 CAL084 diagnostic, got %d: %+v", len(diags), diags)
			}
			cal084AssertDiag(t, obj, diags[0], cal084LineOf(t, src, tc.spanText),
				i18n.MsgCAL084CalcFormulaFieldNotFound,
				"CalcFormula of field 'Total Qty' references unknown field 'Missing Qty' in table 50102 (Item Ledger Entry)",
				"CalcFormula поля 'Total Qty' ссылается на неизвестное поле 'Missing Qty' в таблице 50102 (Item Ledger Entry)",
				tc.spanText)
		})
	}
}

func TestCAL084DiffScope(t *testing.T) {
	ws := cal084WS(t)
	base := cal084Source(
		"    { 1   ;   ;Ref One             ;Code20         ;TableRelation=Customer.\"Missing One\" }\n"+
			"    { 2   ;   ;Ref Two             ;Code20         ;TableRelation=Customer.\"Missing Two\" }",
		"    {    ;Ref One                                    ;Clustered=Yes }",
	)
	current := cal084Source(
		"    { 1   ;   ;Ref One             ;Code20         ;TableRelation=Customer.\"Missing One\" }\n"+
			"    { 2   ;   ;Ref Two             ;Code20         ;CaptionML=ENU=Ref Two;TableRelation=Customer.\"Missing Two\" }",
		"    {    ;Ref One                                    ;Clustered=Yes }",
	)
	obj := cal084Parse(t, current)
	fs, err := diffscope.Build([]byte(base), []byte(current), 0)
	if err != nil {
		t.Fatalf("diffscope.Build: %v", err)
	}
	diags := cal084Run(t, obj, ws, fs)
	if len(diags) != 1 {
		t.Fatalf("diff scope: expected only the changed line to report, got %d: %+v", len(diags), diags)
	}
	cal084AssertDiag(t, obj, diags[0], cal084LineOf(t, current, `"Missing Two"`),
		i18n.MsgCAL084RelationFieldNotFound,
		"TableRelation of field 'Ref Two' references unknown field 'Missing Two' in table 50101 (Customer)",
		"TableRelation поля 'Ref Two' ссылается на неизвестное поле 'Missing Two' в таблице 50101 (Customer)",
		`"Missing Two"`)

	// Full-file scope on the same object reports both bad references.
	all := cal084Run(t, obj, ws, diffscope.FullFileScope())
	if len(all) != 2 {
		t.Fatalf("full-file scope: expected 2 diagnostics, got %d: %+v", len(all), all)
	}
}

func TestCAL084ValidKeysNoFalsePositives(t *testing.T) {
	ws := cal084WS(t)
	src := cal084Source(
		"    { 1   ;   ;Document Type       ;Option         ;OptionString=Quote,Order }\n"+
			"    { 2   ;   ;No.                 ;Code20 }\n"+
			"    { 3   ;   ;Document No.        ;Code20 }\n"+
			"    { 4   ;   ;Description         ;Text50 }",
		"    {    ;Document Type,No.                        ;Clustered=Yes }\n"+
			"    {    ;\"Document No.\",Description              }",
	)
	obj := cal084Parse(t, src)
	cal084AssertNone(t, cal084Run(t, obj, ws, diffscope.FullFileScope()))
}

func TestCAL084TableRelationNoFalsePositives(t *testing.T) {
	ws := cal084WS(t)
	cases := []struct {
		name   string
		fields string
	}{
		{
			name: "implicit primary key and valid explicit field",
			fields: "    { 1   ;   ;Implicit Ref        ;Code20         ;TableRelation=Customer }\n" +
				"    { 2   ;   ;Explicit Ref        ;Code20         ;TableRelation=Customer.\"No.\" }",
		},
		{
			name:   "unknown target table by name",
			fields: "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=\"No Such Table\".\"Missing\" }",
		},
		{
			name:   "unknown target table by id",
			fields: "    { 1   ;   ;Ref                 ;Code20         ;TableRelation=59999.Missing }",
		},
		{
			name:   "valid virtual table field by id",
			fields: "    { 1   ;   ;Ref                 ;Integer        ;TableRelation=2000000026.Number }",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal084Source(tc.fields,
				"    {    ;Ref                                        ;Clustered=Yes }")
			// The implicit/explicit case keys on Implicit Ref instead.
			if strings.Contains(tc.name, "implicit") {
				src = cal084Source(tc.fields,
					"    {    ;Implicit Ref                               ;Clustered=Yes }")
			}
			obj := cal084Parse(t, src)
			cal084AssertNone(t, cal084Run(t, obj, ws, diffscope.FullFileScope()))
		})
	}
}

func TestCAL084TableRelationUnknownVirtualField(t *testing.T) {
	ws := cal084WS(t)
	src := cal084Source(
		"    { 1   ;   ;Ref                 ;Integer        ;TableRelation=2000000026.\"Missing Field\" }",
		"    {    ;Ref                                        ;Clustered=Yes }",
	)
	obj := cal084Parse(t, src)
	diags := cal084Run(t, obj, ws, diffscope.FullFileScope())
	if len(diags) != 1 {
		t.Fatalf("expected 1 CAL084 diagnostic, got %d: %+v", len(diags), diags)
	}
	cal084AssertDiag(t, obj, diags[0], cal084LineOf(t, src, `"Missing Field"`),
		i18n.MsgCAL084RelationFieldNotFound,
		"TableRelation of field 'Ref' references unknown field 'Missing Field' in table 2000000026 (Integer)",
		"TableRelation поля 'Ref' ссылается на неизвестное поле 'Missing Field' в таблице 2000000026 (Integer)",
		`"Missing Field"`)
}

func TestCAL084CalcFormulaNoFalsePositives(t *testing.T) {
	ws := cal084WS(t)
	cases := []struct {
		name    string
		formula string
	}{
		{
			name:    "Count has no target field",
			formula: `Count("Item Ledger Entry" WHERE ("Document No."=FIELD(Document No.)))`,
		},
		{
			name:    "Exist has no target field",
			formula: `Exist(Customer WHERE (No.=FIELD(Document No.)))`,
		},
		{
			name:    "Lookup with dots inside quoted table and field names",
			formula: `Lookup("Gen. Journal Line"."Document No." WHERE ("Document No."=FIELD(Document No.)))`,
		},
		{
			name:    "Sum with dots inside quoted names and valid field",
			formula: `Sum("Gen. Journal Line"."Line No." WHERE ("Document No."=FIELD(Document No.)))`,
		},
		{
			name:    "unknown target table",
			formula: `Sum("No Such Table"."Missing Qty" WHERE (X=FIELD(Document No.)))`,
		},
		{
			name:    "valid virtual table field by name",
			formula: `Lookup(Integer.Number)`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal084Source(
				"    { 1   ;   ;Document No.        ;Code20 }\n"+
					"    { 10  ;   ;Flow Value          ;Decimal        ;FieldClass=FlowField;\n"+
					"                                                    CalcFormula="+tc.formula+" }",
				"    {    ;Document No.                           ;Clustered=Yes }",
			)
			obj := cal084Parse(t, src)
			cal084AssertNone(t, cal084Run(t, obj, ws, diffscope.FullFileScope()))
		})
	}
}

func TestCAL084SelfRelationWithoutWorkspace(t *testing.T) {
	src := "OBJECT Table 50100 CAL084 My Table\n" +
		"{\n  FIELDS\n  {\n" +
		"    { 1   ;   ;No.                 ;Code20 }\n" +
		"    { 2   ;   ;Parent Code         ;Code20         ;TableRelation=\"CAL084 My Table\".\"No.\" }\n" +
		"  }\n" +
		"  KEYS\n  {\n" +
		"    {    ;No.                                    ;Clustered=Yes }\n" +
		"  }\n" +
		"  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
	obj := cal084Parse(t, src)
	cal084AssertNone(t, cal084Run(t, obj, nil, diffscope.FullFileScope()))
}

func TestCAL084NonTableAndNil(t *testing.T) {
	ws := cal084WS(t)
	codeunit := "OBJECT Codeunit 50100 CAL084 CU\n" +
		"{\n  PROPERTIES\n  {\n  }\n" +
		"  CODE\n  {\n    BEGIN\n    END.\n  }\n}\n"
	obj := cal084Parse(t, codeunit)
	cal084AssertNone(t, cal084Run(t, obj, ws, diffscope.FullFileScope()))

	if diags := runMetadataRefsCheck(nil, ws, diffscope.FullFileScope()); len(diags) != 0 {
		t.Fatalf("nil object must be a no-op, got %+v", diags)
	}
}
