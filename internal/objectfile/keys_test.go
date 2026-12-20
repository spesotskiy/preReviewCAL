package objectfile

import (
	"strings"
	"testing"
)

func TestExtractKeyFieldSpans(t *testing.T) {
	body := "\r\n" +
		"    {    ;No.                              ;Clustered=Yes }\r\n" +
		"    {    ;Description,Status               ;Clustered=No }\r\n" +
		"    {    ;\"Sell-to Customer No.\",No.       ;Clustered=Yes }\r\n" +
		"    {    ;\"Country/Region Code\",\r\n" +
		"          \"Код Товара\"                     ;Clustered=No }\r\n" +
		"    {    ;\"A\"\"B\",\"A;B,C\"               ;Clustered=No }\r\n" +
		"    {    ;Missing Field                    ;Clustered=No }\r\n" +
		"    {    ; ;Clustered=Yes }\r\n"

	spans := ExtractKeyFieldSpans(body)
	wants := []struct {
		raw  string
		name string
	}{
		{"No.", "No."},
		{"Description", "Description"},
		{"Status", "Status"},
		{`"Sell-to Customer No."`, "Sell-to Customer No."},
		{"No.", "No."},
		{`"Country/Region Code"`, "Country/Region Code"},
		{`"Код Товара"`, "Код Товара"},
		{`"A""B"`, `A"B`},
		{`"A;B,C"`, "A;B,C"},
		{"Missing Field", "Missing Field"},
	}
	if len(spans) != len(wants) {
		t.Fatalf("ExtractKeyFieldSpans returned %d spans, want %d: %+v", len(spans), len(wants), spans)
	}
	for i, want := range wants {
		sp := spans[i]
		if sp.Raw != want.raw || sp.Name != want.name {
			t.Errorf("span %d = {Raw:%q Name:%q}, want {Raw:%q Name:%q}", i, sp.Raw, sp.Name, want.raw, want.name)
		}
		if sp.Start < 0 || sp.End > len(body) || sp.End <= sp.Start {
			t.Errorf("span %d has invalid offsets [%d,%d) in body len %d", i, sp.Start, sp.End, len(body))
			continue
		}
		if got := body[sp.Start:sp.End]; got != want.raw {
			t.Errorf("span %d body[%d:%d] = %q, want %q", i, sp.Start, sp.End, got, want.raw)
		}
	}

	if idx := strings.Index(body, "Description"); spans[1].Start != idx || spans[1].End != idx+len("Description") {
		t.Errorf("Description span = [%d,%d), want [%d,%d)", spans[1].Start, spans[1].End, idx, idx+len("Description"))
	}
	if idx := strings.Index(body, `"Код Товара"`); spans[6].Start != idx || spans[6].End != idx+len(`"Код Товара"`) {
		t.Errorf("Cyrillic span = [%d,%d), want [%d,%d)", spans[6].Start, spans[6].End, idx, idx+len(`"Код Товара"`))
	}

	if got := ExtractKeyFieldSpans(""); got != nil {
		t.Errorf("empty body spans = %+v, want nil", got)
	}
	if got := ExtractKeyFieldSpans("    { ;No. ;Clustered=Yes\n"); got != nil {
		t.Errorf("incomplete entry spans = %+v, want nil", got)
	}
}
