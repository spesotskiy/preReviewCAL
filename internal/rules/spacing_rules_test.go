package rules

import (
	"testing"
)

// Task 5 (CAL032): no space between inline {...} block comment and closing
// brackets/delimiters (), ], ,, ; or after opening brackets (, [.
func TestSpacingInlineBlockComments(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "no space before closing paren",
			in:   "  _ErrorText := cuMiniPartnersMgt.MakeOrder(Rec, _MiniPartnerSalesLine, FALSE {OzonOnly} );",
			want: "  _ErrorText := cuMiniPartnersMgt.MakeOrder(Rec, _MiniPartnerSalesLine, FALSE {OzonOnly});",
		},
		{
			name: "no space before comma and closing bracket in IN list",
			in:   "  IF Kind IN [1 {Amount} , 2 {Percent} ] THEN",
			want: "  IF Kind IN [1 {Amount}, 2 {Percent}] THEN",
		},
		{
			name: "no space before semicolon",
			in:   "  DoSomething() {done} ;",
			want: "  DoSomething() {done};",
		},
		{
			name: "no space after opening paren or bracket before block comment",
			in:   "  ERROR( {'old'} Msg, [ {first} 1, 2]);",
			want: "  ERROR({'old'} Msg, [{first} 1, 2]);",
		},
		{
			name: "spaces preserved between code tokens and inline block comment",
			in:   "  IF CodeP>0{ inline }THEN",
			want: "  IF CodeP > 0 { inline } THEN",
		},
		{
			name: "trailing line comment after paren keeps space",
			in:   "  ERROR(// keep space before line comment",
			want: "  ERROR( // keep space before line comment",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatLineSpacing(tc.in)
			if got != tc.want {
				t.Fatalf("formatLineSpacing():\n got: %q\nwant: %q", got, tc.want)
			}
			// Idempotency check.
			if got2 := formatLineSpacing(got); got2 != got {
				t.Fatalf("formatLineSpacing() not idempotent:\npass1: %q\npass2: %q", got, got2)
			}
		})
	}
}
