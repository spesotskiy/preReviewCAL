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

func cal072Object(objType string, id int, name, code string) string {
	return fmt.Sprintf("OBJECT %s %d %s\n{\n  OBJECT-PROPERTIES\n  {\n    Date=28.11.26;\n    Time=12:00:00;\n    Modified=Yes;\n    Version List=TEST;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n%s    BEGIN\n    END.\n  }\n}\n",
		objType, id, name, code)
}

// cal072PublisherSrc is the publisher registered in the workspace. It covers
// a VAR handled flag, a plain Record/Date pair and a LOCAL [Integration] event.
var cal072PublisherSrc = cal072Object("Codeunit", 50010, "CAL072 Publisher",
	"    [Integration]\n"+
		"    PROCEDURE OnBeforePost@1(VAR IsHandled@1000 : Boolean;Rec@1001 : Record 18;Amount@1002 : Decimal;CustNo@1003 : Code[20]);\n"+
		"    BEGIN\n"+
		"    END;\n"+
		"\n"+
		"    [Integration]\n"+
		"    PROCEDURE OnAfterPost@2(Rec@1000 : Record 18;DocDate@1001 : Date);\n"+
		"    BEGIN\n"+
		"    END;\n"+
		"\n"+
		"    [Integration]\n"+
		"    LOCAL PROCEDURE OnLocalInt@3(VAR IsHandled@1000 : Boolean;Rec@1001 : Record 18);\n"+
		"    BEGIN\n"+
		"    END;\n")

// cal072CustomerSrc is Table 18 registered in the workspace (fields for the
// standard validate-event element check and name-based lookup).
const cal072CustomerSrc = "OBJECT Table 18 CAL072 Customer\n" +
	"{\n" +
	"  FIELDS\n" +
	"  {\n" +
	"    { 1   ;   ;No.                 ;Code20         }\n" +
	"    { 2   ;   ;Name                ;Text50         }\n" +
	"  }\n" +
	"  KEYS\n" +
	"  {\n" +
	"    {    ;No.                                       ;Clustered=Yes }\n" +
	"  }\n" +
	"  CODE\n" +
	"  {\n" +
	"    BEGIN\n" +
	"    END.\n" +
	"  }\n" +
	"}\n"

func cal072WS(t *testing.T) *objectfile.WorkspaceIndex {
	t.Helper()
	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	for _, src := range []string{cal072PublisherSrc, cal072CustomerSrc} {
		obj, err := objectfile.Parse([]byte(src))
		if err != nil {
			t.Fatalf("objectfile.Parse(helper): %v", err)
		}
		ws.RegisterObject(obj)
	}
	return ws
}

// cal072Run parses src as the subscriber object and runs CAL072 against the
// workspace fixtures (full file scope when fscope is nil).
func cal072Run(t *testing.T, src string, fscope *diffscope.FileScope) []Diagnostic {
	t.Helper()
	obj, err := objectfile.Parse([]byte(src))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	return runEventContractCheck(obj, cal072WS(t), fscope)
}

type cal072Want struct {
	key    string
	needle string // substring that identifies the line (must be unique)
	span   string // exact source text covered by the diagnostic
	enu    string
	rus    string
}

// expectCAL072 asserts exactly one unfixed SeverityError CAL072 diagnostic
// matching want, including its line, byte span and ENU/RUS messages.
func expectCAL072(t *testing.T, src string, diags []Diagnostic, want cal072Want) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 CAL072 diagnostic, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != config.RuleEventContract || d.Severity != SeverityError || d.Fixed {
		t.Errorf("want unfixed CAL072 error, got %+v", d)
	}
	if wantLine := mustLineOf(t, src, want.needle); d.Line != wantLine {
		t.Errorf("Line = %d, want %d", d.Line, wantLine)
	}
	if d.Start < 0 || d.End < d.Start || d.End > len(src) {
		t.Fatalf("span [%d,%d) out of range for %+v", d.Start, d.End, d)
	}
	if got := src[d.Start:d.End]; got != want.span {
		t.Errorf("span text = %q, want %q (span [%d,%d))", got, want.span, d.Start, d.End)
	}
	if d.MessageKey != want.key {
		t.Errorf("MessageKey = %q, want %q", d.MessageKey, want.key)
	}
	if d.Message != want.enu {
		t.Errorf("Message = %q, want %q", d.Message, want.enu)
	}
	if got := d.LocalizedMessage("rus"); got != want.rus {
		t.Errorf("LocalizedMessage(rus) = %q, want %q", got, want.rus)
	}
}

func TestCAL072PositiveDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		code string
		want cal072Want
	}{
		{
			name: "publisher event not found in known codeunit",
			code: "    [EventSubscriber(Codeunit,50010,OnNoSuchEvent)]\n" +
				"    LOCAL PROCEDURE SubMissing@10(VAR IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072PublisherNotFound,
				needle: "LOCAL PROCEDURE SubMissing@10",
				span:   "SubMissing",
				enu:    "event publisher 'OnNoSuchEvent' was not found in Codeunit 50010 (CAL072 Publisher)",
				rus:    "издатель события 'OnNoSuchEvent' не найден в объекте Codeunit 50010 (CAL072 Publisher)",
			},
		},
		{
			name: "VAR missing in subscriber while publisher passes VAR",
			code: "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
				"    LOCAL PROCEDURE SubVarMissing@10(IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072VarMismatch,
				needle: "LOCAL PROCEDURE SubVarMissing@10",
				span:   "IsHandled",
				enu:    "parameter 'IsHandled' of subscriber 'SubVarMissing' has mismatched VAR modifier compared to publisher 'OnBeforePost'",
				rus:    "параметр 'IsHandled' подписчика 'SubVarMissing' отличается модификатором VAR от издателя 'OnBeforePost'",
			},
		},
		{
			name: "VAR added in subscriber while publisher passes by value",
			code: "    [EventSubscriber(Codeunit,50010,OnAfterPost)]\n" +
				"    LOCAL PROCEDURE SubVarExtra@11(VAR DocDate@1001 : Date);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072VarMismatch,
				needle: "LOCAL PROCEDURE SubVarExtra@11",
				span:   "DocDate",
				enu:    "parameter 'DocDate' of subscriber 'SubVarExtra' has mismatched VAR modifier compared to publisher 'OnAfterPost'",
				rus:    "параметр 'DocDate' подписчика 'SubVarExtra' отличается модификатором VAR от издателя 'OnAfterPost'",
			},
		},
		{
			name: "record subtype mismatch",
			code: "    [EventSubscriber(Codeunit,50010,OnAfterPost)]\n" +
				"    LOCAL PROCEDURE SubRecType@12(Rec@1000 : Record 27);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072ParamTypeMismatch,
				needle: "LOCAL PROCEDURE SubRecType@12",
				span:   "Rec",
				enu:    "parameter 'Rec' of subscriber 'SubRecType' has type Record 27 incompatible with publisher parameter type Record 18",
				rus:    "параметр 'Rec' подписчика 'SubRecType' имеет тип Record 27, несовместимый с типом параметра издателя Record 18",
			},
		},
		{
			name: "date versus integer",
			code: "    [EventSubscriber(Codeunit,50010,OnAfterPost)]\n" +
				"    LOCAL PROCEDURE SubDateType@13(Rec@1000 : Record 18;DocDate@1001 : Integer);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072ParamTypeMismatch,
				needle: "LOCAL PROCEDURE SubDateType@13",
				span:   "DocDate",
				enu:    "parameter 'DocDate' of subscriber 'SubDateType' has type Integer incompatible with publisher parameter type Date",
				rus:    "параметр 'DocDate' подписчика 'SubDateType' имеет тип Integer, несовместимый с типом параметра издателя Date",
			},
		},
		{
			name: "subscriber parameter absent from publisher",
			code: "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
				"    LOCAL PROCEDURE SubTypo@14(VAR IsHandled@1000 : Boolean;Amoutn@1001 : Decimal);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072ParamNotFound,
				needle: "LOCAL PROCEDURE SubTypo@14",
				span:   "Amoutn",
				enu:    "subscriber parameter 'Amoutn' does not match any parameter of publisher 'OnBeforePost'",
				rus:    "параметр подписчика 'Amoutn' не соответствует ни одному параметру издателя 'OnBeforePost'",
			},
		},
		{
			name: "validate element missing from table",
			code: "    [EventSubscriber(Table,18,OnAfterValidateEvent,Nonexistent)]\n" +
				"    LOCAL PROCEDURE SubElement@20(Rec@1000 : Record 18);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072TriggerElementNotFound,
				needle: "LOCAL PROCEDURE SubElement@20",
				span:   "SubElement",
				enu:    "trigger event element 'Nonexistent' was not found in Table 18 (CAL072 Customer)",
				rus:    "элемент триггерного события 'Nonexistent' не найден в объекте Table 18 (CAL072 Customer)",
			},
		},
		{
			name: "name-based table target resolved through workspace",
			code: "    [EventSubscriber(Table,Database::\"CAL072 Customer\",OnNoSuchEvent)]\n" +
				"    LOCAL PROCEDURE SubNamed@21();\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072PublisherNotFound,
				needle: "LOCAL PROCEDURE SubNamed@21",
				span:   "SubNamed",
				enu:    "event publisher 'OnNoSuchEvent' was not found in Table 18 (CAL072 Customer)",
				rus:    "издатель события 'OnNoSuchEvent' не найден в объекте Table 18 (CAL072 Customer)",
			},
		},
		{
			name: "self-subscription to LOCAL integration with VAR mismatch",
			code: "    [Integration]\n" +
				"    LOCAL PROCEDURE OnSelfEvent@1(VAR IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n" +
				"\n" +
				"    [EventSubscriber(Codeunit,50011,OnSelfEvent)]\n" +
				"    LOCAL PROCEDURE SubSelf@2(IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n",
			want: cal072Want{
				key:    i18n.MsgCAL072VarMismatch,
				needle: "LOCAL PROCEDURE SubSelf@2",
				span:   "IsHandled",
				enu:    "parameter 'IsHandled' of subscriber 'SubSelf' has mismatched VAR modifier compared to publisher 'OnSelfEvent'",
				rus:    "параметр 'IsHandled' подписчика 'SubSelf' отличается модификатором VAR от издателя 'OnSelfEvent'",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal072Object("Codeunit", 50011, "CAL072 Subscriber", tc.code)
			expectCAL072(t, src, cal072Run(t, src, nil), tc.want)
		})
	}
}

func TestCAL072NoFalsePositives(t *testing.T) {
	cases := []struct {
		name string
		code string
	}{
		{
			name: "subset of publisher parameters with exact VAR match",
			code: "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
				"    LOCAL PROCEDURE SubOk@10(VAR IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n" +
				"\n" +
				"    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
				"    LOCAL PROCEDURE SubOkFull@11(VAR IsHandled@1000 : Boolean;Rec@1001 : Record 18;CustNo@1002 : Code[20]);\n" +
				"    BEGIN\n    END;\n",
		},
		{
			name: "Sender accepted when publisher has no Sender (IncludeSender)",
			code: "    [EventSubscriber(Codeunit,50010,OnAfterPost)]\n" +
				"    LOCAL PROCEDURE SubSender@10(Sender@1000 : Codeunit 50010;Rec@1001 : Record 18;DocDate@1002 : Date);\n" +
				"    BEGIN\n    END;\n",
		},
		{
			name: "standard table insert and validate events with valid fields",
			code: "    [EventSubscriber(Table,18,OnAfterInsertEvent,'',false,false)]\n" +
				"    LOCAL PROCEDURE OnIns@10(Rec@1000 : Record 18);\n" +
				"    BEGIN\n    END;\n" +
				"\n" +
				"    [EventSubscriber(Table,18,OnAfterValidateEvent,Name)]\n" +
				"    LOCAL PROCEDURE OnValName@11(VAR Rec@1000 : Record 18);\n" +
				"    BEGIN\n    END;\n" +
				"\n" +
				"    [EventSubscriber(Table,18,OnBeforeValidateEvent,\"No.\")]\n" +
				"    LOCAL PROCEDURE OnValNo@12(VAR Rec@1000 : Record 18);\n" +
				"    BEGIN\n    END;\n",
		},
		{
			name: "target object missing from workspace",
			code: "    [EventSubscriber(Codeunit,99999,OnSomething)]\n" +
				"    LOCAL PROCEDURE SubNoTarget@10(VAR IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n" +
				"\n" +
				"    [EventSubscriber(Codeunit,\"Sales-Post\",OnBeforePost)]\n" +
				"    LOCAL PROCEDURE SubNameCodeunit@11(IsHandled@1000 : Boolean);\n" +
				"    BEGIN\n    END;\n" +
				"\n" +
				"    [EventSubscriber(Table,\"Missing Table\",OnAfterInsertEvent)]\n" +
				"    LOCAL PROCEDURE SubNameTable@12(Rec@1000 : Record 18);\n" +
				"    BEGIN\n    END;\n",
		},
		{
			name: "LOCAL integration publisher of another object in workspace",
			code: "    [EventSubscriber(Codeunit,50010,OnLocalInt)]\n" +
				"    LOCAL PROCEDURE SubLocalOk@12(VAR IsHandled@1000 : Boolean;Rec@1001 : Record 18);\n" +
				"    BEGIN\n    END;\n",
		},
		{
			name: "platform trigger subscription is not publisher-backed",
			code: "    [EventSubscriber(Codeunit,50010,OnRun)]\n" +
				"    LOCAL PROCEDURE SubOnRun@13();\n" +
				"    BEGIN\n    END;\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := cal072Object("Codeunit", 50011, "CAL072 Subscriber", tc.code)
			if diags := cal072Run(t, src, nil); len(diags) != 0 {
				t.Errorf("expected 0 CAL072 diagnostics, got %+v", diags)
			}
		})
	}
}

func TestCAL072NilAndNoSubscribers(t *testing.T) {
	if diags := runEventContractCheck(nil, nil, nil); diags != nil {
		t.Errorf("nil object: got %+v, want nil", diags)
	}
	noSub, err := objectfile.Parse([]byte(cal072CustomerSrc))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if diags := runEventContractCheck(noSub, nil, nil); len(diags) != 0 {
		t.Errorf("object without subscribers: got %+v", diags)
	}
	withSub, err := objectfile.Parse([]byte(cal072Object("Codeunit", 50011, "CAL072 Subscriber",
		"    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n"+
			"    LOCAL PROCEDURE SubNoWS@10(VAR IsHandled@1000 : Boolean);\n"+
			"    BEGIN\n    END;\n")))
	if err != nil {
		t.Fatalf("objectfile.Parse: %v", err)
	}
	if diags := runEventContractCheck(withSub, nil, nil); len(diags) != 0 {
		t.Errorf("nil workspace must skip unresolved targets, got %+v", diags)
	}
}

func TestCAL072DiffModes(t *testing.T) {
	const subA = "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
		"    LOCAL PROCEDURE SubA@10(IsHandled@1000 : Boolean);\n" +
		"    BEGIN\n" +
		"      MESSAGE('1');\n" +
		"      MESSAGE('2');\n" +
		"      MESSAGE('3');\n" +
		"      MESSAGE('4');\n" +
		"    END;\n"
	const subB = "    [EventSubscriber(Codeunit,50010,OnBeforePost)]\n" +
		"    LOCAL PROCEDURE SubB@11(IsHandled@1000 : Boolean);\n" +
		"    BEGIN\n" +
		"      MESSAGE('1');\n" +
		"      MESSAGE('2');\n" +
		"      MESSAGE('3');\n" +
		"      MESSAGE('4');\n" +
		"    END;\n"
	base := cal072Object("Codeunit", 50011, "CAL072 Subscriber", subA+"\n"+subB)

	t.Run("ModeSkip", func(t *testing.T) {
		fscope, err := diffscope.Build([]byte(base), []byte(base), 3)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		if diags := cal072Run(t, base, fscope); len(diags) != 0 {
			t.Errorf("ModeSkip: untouched subscribers must not report, got %+v", diags)
		}
	})

	t.Run("ModePartial", func(t *testing.T) {
		// Both subscribers are large old procedures (maxOldFunctionLines=3).
		// SubA gets a body-only edit, SubB a header edit (ID change): only the
		// header-changed SubB is reportable.
		curr := cal072Object("Codeunit", 50011, "CAL072 Subscriber",
			strings.Replace(subA, "MESSAGE('4')", "MESSAGE('5')", 1)+"\n"+
				strings.Replace(subB, "SubB@11", "SubB@12", 1))
		fscope, err := diffscope.Build([]byte(base), []byte(curr), 3)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		expectCAL072(t, curr, cal072Run(t, curr, fscope), cal072Want{
			key:    i18n.MsgCAL072VarMismatch,
			needle: "LOCAL PROCEDURE SubB@12",
			span:   "IsHandled",
			enu:    "parameter 'IsHandled' of subscriber 'SubB' has mismatched VAR modifier compared to publisher 'OnBeforePost'",
			rus:    "параметр 'IsHandled' подписчика 'SubB' отличается модификатором VAR от издателя 'OnBeforePost'",
		})
	})

	t.Run("ModeFull_new_subscriber", func(t *testing.T) {
		const regular = "    PROCEDURE RegularProc@12(AmountP@1000 : Decimal);\n" +
			"    BEGIN\n    END;\n"
		baseNoSub := cal072Object("Codeunit", 50011, "CAL072 Subscriber", regular)
		curr := cal072Object("Codeunit", 50011, "CAL072 Subscriber", subB+"\n"+regular)
		fscope, err := diffscope.Build([]byte(baseNoSub), []byte(curr), 1)
		if err != nil {
			t.Fatalf("diffscope.Build: %v", err)
		}
		expectCAL072(t, curr, cal072Run(t, curr, fscope), cal072Want{
			key:    i18n.MsgCAL072VarMismatch,
			needle: "LOCAL PROCEDURE SubB@11",
			span:   "IsHandled",
			enu:    "parameter 'IsHandled' of subscriber 'SubB' has mismatched VAR modifier compared to publisher 'OnBeforePost'",
			rus:    "параметр 'IsHandled' подписчика 'SubB' отличается модификатором VAR от издателя 'OnBeforePost'",
		})
	})
}
