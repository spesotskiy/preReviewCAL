package lsp

import (
	"reflect"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
)

func getArgCursor(t *testing.T, src string) (string, int) {
	t.Helper()
	if strings.Count(src, "|") != 1 {
		t.Fatalf("source %q must contain exactly one cursor marker '|'", src)
	}
	off := strings.IndexByte(src, '|')
	return src[:off] + src[off+1:], off
}

func TestActiveGetArgument(t *testing.T) {
	tests := []struct {
		src     string
		wantGet int
		wantArg int
		wantOK  bool
	}{
		{"Rec.GET(|)", 2, 0, true},
		{"Rec.GET( | )", 2, 0, true},
		{"Rec.GET(|", 2, 0, true},
		{"Rec.GET(DocNo|, 2)", 2, 0, true},
		{"Rec.GET(DocNo, |2)", 2, 1, true},
		{"Rec.GET(DocNo, 2|)", 2, 1, true},
		{"Rec.GET(DocNo, 2)|", 0, 0, false},
		{"Rec.GET(DocNo, 2) + |c", 0, 0, false},
		{"Rec.GET(A, |, C)", 2, 1, true},
		{"Rec.GET(A,,|C)", 2, 2, true},
		{"Rec.GET(|,A)", 2, 0, true},
		{"rec.get(A, |b)", 2, 1, true},
		{"IF Товар.GET(\n  'Ключ',\n  |Количество\n) THEN", 3, 1, true},
		{"Rec.GET('a, b', {x, y}\n  |c)", 2, 1, true},
		{"Rec.GET({GET(A)}, |B)", 2, 1, true},
		{"Rec.GET((A + B|), C)", 2, 0, true},
		{"Rec.GET((A + B), |C)", 2, 1, true},
		{"Rec.GET((A, |B), C)", 2, 0, true},
		{"Rec.GET(Arr[1, |2], C)", 2, 0, true},
		{"Rec.GET(Arr[1, 2], |C)", 2, 1, true},
		{"Rec.GET(Foo(a, |b), c)", 0, 0, false},
		{"Rec.GET(Foo(a, b)|, c)", 2, 0, true},
		{"Rec.GET(Foo(a, b), |c)", 2, 1, true},
		{"Rec.GET(A, Rec.GET(B, |C))", 8, 1, true},
		{"Rec.GET(A, Rec.GET(B, C)|)", 2, 1, true},
		{"Rec.GET(A,\n  |B", 2, 1, true},
		{"Rec.GET(A, B|", 2, 1, true},
		{"Rec.GET(A|; X := 2)", 2, 0, true},
		{"Rec.GET(A;| X := 2)", 0, 0, false},
		{"Rec.GET(A| END;", 2, 0, true},
		{"Rec.GET(A END|;", 0, 0, false},
		{"Rec.GET(A\nY| := 1", 0, 0, false},
		{"Rec.GET(A\n|Y := 1", 0, 0, false},
		{"Rec.GET(A,\n|Y := 1", 0, 0, false},
		{"Rec.GET(A\n|IF Y THEN", 0, 0, false},
		{"Msg := 'Rec.GET(|A, B)';", 0, 0, false},
		{"Foo(|A, B)", 0, 0, false},
		{"\"GET\"(|A)", 0, 0, false},
		{"GET|", 0, 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.src, func(t *testing.T) {
			src, offset := getArgCursor(t, tc.src)
			toks := hoverSignificantTokens(src)
			gotGet, gotArg, gotOK := activeGetArgument(toks, offset)
			if gotGet != tc.wantGet || gotArg != tc.wantArg || gotOK != tc.wantOK {
				t.Fatalf("activeGetArgument(%q, %d) = (%d, %d, %v), want (%d, %d, %v)",
					src, offset, gotGet, gotArg, gotOK, tc.wantGet, tc.wantArg, tc.wantOK)
			}
		})
	}
}

func TestGetArgumentOffsets(t *testing.T) {
	tests := []struct {
		src      string
		getIndex int
		want     []int
	}{
		{"Rec.GET()", 2, nil},
		{"Rec.GET( )", 2, nil},
		{"Rec.GET(A)", 2, []int{8}},
		{"Rec.GET(A, B, C)", 2, []int{8, 11, 14}},
		{"Rec.GET(,A,,B,)", 2, []int{-1, 9, -1, 12, -1}},
		{"Rec.GET(,)", 2, []int{-1, -1}},
		{"SalesHeader.GET(\n  'Тип док.',\n  'Номер',\n  Дата)", 2, []int{19, 39, 55}},
		{"Rec.GET(Foo(A, B), (C + D), Arr[I, J], 'x, y', {a, b} Rec.FIELD)", 2, []int{8, 19, 28, 39, 54}},
		{"Rec.GET(A, Rec.GET(B, C), D)", 2, []int{8, 11, 26}},
		{"rec.get( A )", 2, []int{9}},
		{"GET(A)", 0, []int{4}},
		{"GET(A[F(I, J)], B)", 0, []int{4, 16}},
		{"GET(A[(I + 1)], B)", 0, []int{4, 16}},
		{"GET(A[(I]), B)", 0, nil},
		{"Rec.GET(A, B", 2, nil},
		{"Rec.GET(A, B;", 2, nil},
		{"Rec.GET(A\nEND;", 2, nil},
		{"Rec.GET(A,\nY := 1;", 2, nil},
		{"Rec.GET(A\nIF X THEN;", 2, nil},
		{"Rec.GET(A\nFoo(B))", 2, nil},
		{"Rec.GET((A, B)", 2, nil},
		{"Rec.GET(A])", 2, nil},
		{"Rec.GET + A", 2, nil},
		{"Rec.GET(A)", -1, nil},
		{"Rec.GET", 2, nil},
	}

	for _, tc := range tests {
		t.Run(tc.src, func(t *testing.T) {
			toks := hoverSignificantTokens(tc.src)
			if tc.want == nil {
				if got := getArgumentOffsets(toks, tc.getIndex); got != nil {
					t.Fatalf("getArgumentOffsets(%q, %d) = %v, want nil", tc.src, tc.getIndex, got)
				}
				return
			}
			got := getArgumentOffsets(toks, tc.getIndex)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("getArgumentOffsets(%q, %d) = %v, want %v", tc.src, tc.getIndex, got, tc.want)
			}
		})
	}
}

func TestGetArgumentInvalidInputNoPanicAndNoMutation(t *testing.T) {
	sources := []string{
		"",
		"GET(",
		"GET())",
		"GET([",
		"GET(A])",
		"Rec.GET(,",
		"Rec.GET(\"unterminated",
		"Rec.GET((A",
		"Rec.GET(A\nY := 1;",
		"Rec.GET(A; X := 1",
	}
	for _, src := range sources {
		toks := hoverSignificantTokens(src)
		snapshot := make([]cal.Token, len(toks))
		copy(snapshot, toks)
		for off := -1; off <= len(src)+1; off++ {
			activeGetArgument(toks, off)
		}
		for gi := -1; gi <= len(toks)+1; gi++ {
			if gi < 0 || gi >= len(toks) {
				if got := getArgumentOffsets(toks, gi); got != nil {
					t.Fatalf("getArgumentOffsets(%q, %d) = %v, want nil for invalid index", src, gi, got)
				}
				continue
			}
			getArgumentOffsets(toks, gi)
		}
		if !reflect.DeepEqual(toks, snapshot) {
			t.Fatalf("tokens mutated for source %q", src)
		}
	}
}
