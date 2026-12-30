package navtest

import (
	"testing"

	"ripside/internal/codec"
)

func TestDecodeCallStackBLOB(t *testing.T) {
	if got := DecodeCallStackBLOB(nil); got != "" {
		t.Fatalf("DecodeCallStackBLOB(nil) = %q, want empty", got)
	}
	if got := DecodeCallStackBLOB([]byte{}); got != "" {
		t.Fatalf("DecodeCallStackBLOB(empty) = %q, want empty", got)
	}

	utf8Input := []byte("line1\r\nline2\rline3")
	if got := DecodeCallStackBLOB(utf8Input); got != "line1\nline2\nline3" {
		t.Fatalf("DecodeCallStackBLOB utf8 = %q", got)
	}

	withNul := append([]byte("abc\r\ndef"), 0, 0, 0)
	if got := DecodeCallStackBLOB(withNul); got != "abc\ndef" {
		t.Fatalf("DecodeCallStackBLOB trailing NUL = %q", got)
	}
	if got := DecodeCallStackBLOB([]byte{0, 0}); got != "" {
		t.Fatalf("DecodeCallStackBLOB all NUL = %q, want empty", got)
	}

	cp1251Bytes, _, err := codec.Encode("Ошибка теста\r\nстрока 2", "cp1251")
	if err != nil {
		t.Fatalf("encode cp1251: %v", err)
	}
	cp1251Bytes = append(cp1251Bytes, 0, 0)
	if got := DecodeCallStackBLOB(cp1251Bytes); got != "Ошибка теста\nстрока 2" {
		t.Fatalf("DecodeCallStackBLOB cp1251 = %q", got)
	}
}

func TestParseCallStack(t *testing.T) {
	stack := "\"Codeunit Name\"(Codeunit 134000).MethodName line 42\r\n" +
		"\"Codeunit Name\"(Codeunit 134000).MethodName line 42 - Extension Name\n" +
		"\"Sales-Post\"(Codeunit 80).OnRun(Trigger) line 123\n" +
		"\"Sales Header\"(Table 36).\"Sell-to Customer No. - OnValidate\"(Trigger) line 15\n" +
		"totally unknown line"
	frames := ParseCallStack(stack)
	if len(frames) != 5 {
		t.Fatalf("ParseCallStack frames = %d, want 5: %+v", len(frames), frames)
	}

	f0 := frames[0]
	if f0.ObjectType != "Codeunit" || f0.ObjectID != 134000 || f0.ObjectName != "Codeunit Name" ||
		f0.Procedure != "MethodName" || f0.Line != 42 || f0.Raw != `"Codeunit Name"(Codeunit 134000).MethodName line 42` {
		t.Fatalf("unexpected frame 0: %+v", f0)
	}
	f1 := frames[1]
	if f1.ObjectID != 134000 || f1.Procedure != "MethodName" || f1.Line != 42 ||
		f1.Raw != `"Codeunit Name"(Codeunit 134000).MethodName line 42 - Extension Name` {
		t.Fatalf("unexpected frame 1: %+v", f1)
	}
	f2 := frames[2]
	if f2.ObjectType != "Codeunit" || f2.ObjectID != 80 || f2.ObjectName != "Sales-Post" ||
		f2.Procedure != "OnRun(Trigger)" || f2.Line != 123 {
		t.Fatalf("unexpected frame 2: %+v", f2)
	}
	f3 := frames[3]
	if f3.ObjectType != "Table" || f3.ObjectID != 36 || f3.ObjectName != "Sales Header" ||
		f3.Procedure != "Sell-to Customer No. - OnValidate(Trigger)" || f3.Line != 15 {
		t.Fatalf("unexpected frame 3: %+v", f3)
	}
	f4 := frames[4]
	if f4.Raw != "totally unknown line" || f4.ObjectType != "" || f4.ObjectID != 0 || f4.Procedure != "" || f4.Line != 0 {
		t.Fatalf("unexpected frame 4: %+v", f4)
	}

	if got := ParseCallStack(""); len(got) != 0 {
		t.Fatalf("ParseCallStack empty = %+v, want no frames", got)
	}
	if got := ParseCallStack("  \r\n \n"); len(got) != 0 {
		t.Fatalf("ParseCallStack whitespace = %+v, want no frames", got)
	}
}

func TestParseClientError(t *testing.T) {
	output := "Microsoft.Dynamics.Nav.Client.exe\r\n" +
		"Error : \r\n" +
		"Microsoft.Dynamics.Nav.Types.NavPermissionException: You do not have the following permissions on Table CAL Test Result: Execute ---> Microsoft.Dynamics.Nav.Types.NavPermissionException: You do not have the following permissions on Table CAL Test Result: Execute\r\n" +
		"   at Microsoft.Dynamics.Nav.Types.NavPermissionException.Throw()\r\n" +
		"   at Microsoft.Dynamics.Nav.Client.Program.Main()"
	got := ParseClientError(output)
	want := "You do not have the following permissions on Table CAL Test Result: Execute"
	if got != want {
		t.Fatalf("ParseClientError = %q, want %q", got, want)
	}

	if got := ParseClientError(""); got != "" {
		t.Fatalf("ParseClientError empty = %q, want empty", got)
	}
	if got := ParseClientError("   \r\n\t\r\n"); got != "" {
		t.Fatalf("ParseClientError whitespace = %q, want empty", got)
	}
	if got := ParseClientError("Test run completed successfully\r\nAll tests passed"); got != "" {
		t.Fatalf("ParseClientError clean output = %q, want empty", got)
	}

	sameLine := "Error : Microsoft.Dynamics.Nav.Types.NavPermissionException: Access denied to table ---> inner details"
	if got := ParseClientError(sameLine); got != "Access denied to table" {
		t.Fatalf("ParseClientError same line = %q", got)
	}

	plain := "Error : Something bad happened"
	if got := ParseClientError(plain); got != "Something bad happened" {
		t.Fatalf("ParseClientError plain = %q", got)
	}
}
