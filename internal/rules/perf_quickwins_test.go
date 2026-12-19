package rules

import (
	"bytes"
	"strings"
	"testing"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// --- mapRangeInLayer indexed vs linear differential tests ---

func buildSpanEditsNewRaw(old string, edits []objectfile.SpanEdit) string {
	var b strings.Builder
	cursor := 0
	for _, ed := range edits {
		b.WriteString(old[cursor:ed.Start])
		b.WriteString(ed.NewText)
		cursor = ed.End
	}
	b.WriteString(old[cursor:])
	return b.String()
}

func newIndexedTestLayer(t *testing.T, old string, edits []objectfile.SpanEdit) appliedLayer {
	t.Helper()
	newRaw := buildSpanEditsNewRaw(old, edits)
	layer, ok := buildAppliedLayer(old, edits, newRaw)
	if !ok {
		t.Fatalf("buildAppliedLayer returned ok=false for %d edits", len(edits))
	}
	if len(layer.editNewStarts) != len(layer.edits) || len(layer.editNewEnds) != len(layer.edits) {
		t.Fatalf("index not populated: starts=%d ends=%d edits=%d",
			len(layer.editNewStarts), len(layer.editNewEnds), len(layer.edits))
	}
	return layer
}

func withoutLayerIndex(layer appliedLayer) appliedLayer {
	return appliedLayer{
		edits:  layer.edits,
		oldLen: layer.oldLen,
		newLen: layer.newLen,
		valid:  layer.valid,
	}
}

func TestMapRangeInLayerIndexedMatchesLinear(t *testing.T) {
	old := strings.Repeat("abcdefghij", 10)
	var edits50 []objectfile.SpanEdit
	for i := 0; i < 50; i++ {
		pos := i * 2
		switch i % 4 {
		case 0:
			edits50 = append(edits50, objectfile.SpanEdit{Start: pos, End: pos + 2, NewText: "ZZ"})
		case 1:
			edits50 = append(edits50, objectfile.SpanEdit{Start: pos, End: pos + 2, NewText: ""})
		case 2:
			edits50 = append(edits50, objectfile.SpanEdit{Start: pos, End: pos, NewText: "<ins>"})
		case 3:
			edits50 = append(edits50, objectfile.SpanEdit{Start: pos, End: pos + 2, NewText: "Q"})
		}
	}
	edits1 := []objectfile.SpanEdit{{Start: 3, End: 5, NewText: "XYZ"}}

	layers := []struct {
		name  string
		layer appliedLayer
	}{
		{
			name: "0 edits",
			layer: appliedLayer{
				edits:  nil,
				oldLen: len(old),
				newLen: len(old),
				valid:  true,
				// Empty index (len==len(edits)==0) exercises the indexed path.
				editNewStarts: []int{},
				editNewEnds:   []int{},
			},
		},
		{
			name:  "1 edit",
			layer: newIndexedTestLayer(t, "0123456789", edits1),
		},
		{
			name:  "50 edits",
			layer: newIndexedTestLayer(t, old, edits50),
		},
	}

	for _, tc := range layers {
		t.Run(tc.name, func(t *testing.T) {
			layer := tc.layer
			raw := withoutLayerIndex(layer)
			for s := 0; s <= layer.newLen; s++ {
				for e := s; e <= layer.newLen; e++ {
					wantS, wantE, wantOK := mapRangeInLayerLinear(layer, s, e)
					gotS, gotE, gotOK := mapRangeInLayer(layer, s, e)
					if gotS != wantS || gotE != wantE || gotOK != wantOK {
						t.Fatalf("indexed mapRangeInLayer(%d,%d) = (%d,%d,%v), linear = (%d,%d,%v)",
							s, e, gotS, gotE, gotOK, wantS, wantE, wantOK)
					}
					// A literal appliedLayer without the index must take the
					// linear fallback and agree byte-for-byte.
					rawS, rawE, rawOK := mapRangeInLayer(raw, s, e)
					if rawS != wantS || rawE != wantE || rawOK != wantOK {
						t.Fatalf("literal/no-index mapRangeInLayer(%d,%d) = (%d,%d,%v), linear = (%d,%d,%v)",
							s, e, rawS, rawE, rawOK, wantS, wantE, wantOK)
					}
				}
			}
			// Invalid calls.
			if _, _, ok := mapRangeInLayer(layer, -1, 0); ok {
				t.Fatalf("negative start must be rejected")
			}
			if _, _, ok := mapRangeInLayer(layer, 0, layer.newLen+1); ok {
				t.Fatalf("end beyond newLen must be rejected")
			}
			if _, _, ok := mapRangeInLayer(layer, 2, 1); ok {
				t.Fatalf("start > end must be rejected")
			}
			invalid := layer
			invalid.valid = false
			if _, _, ok := mapRangeInLayer(invalid, 0, 0); ok {
				t.Fatalf("invalid layer must be rejected")
			}
		})
	}
}

func TestMapRangeInLayerBoundarySemantics(t *testing.T) {
	old := "abcdefghij"
	edits := []objectfile.SpanEdit{
		{Start: 2, End: 2, NewText: "XX"}, // insertion at old offset 2 -> new [2,4)
		{Start: 4, End: 6, NewText: "Y"},  // replacement -> new [6,7)
		{Start: 8, End: 9, NewText: ""},   // deletion -> zero-width new [9,9)
	}
	layer := newIndexedTestLayer(t, old, edits)
	if layer.newLen != 10 {
		t.Fatalf("newLen = %d, want 10", layer.newLen)
	}
	wantStarts := []int{2, 6, 9}
	wantEnds := []int{4, 7, 9}
	if len(layer.editNewStarts) != 3 || len(layer.editNewEnds) != 3 {
		t.Fatalf("unexpected index lengths: starts=%v ends=%v", layer.editNewStarts, layer.editNewEnds)
	}
	for i := range wantStarts {
		if layer.editNewStarts[i] != wantStarts[i] || layer.editNewEnds[i] != wantEnds[i] {
			t.Fatalf("edit %d new span = [%d,%d), want [%d,%d)",
				i, layer.editNewStarts[i], layer.editNewEnds[i], wantStarts[i], wantEnds[i])
		}
	}

	cases := []struct {
		name         string
		start, end   int
		wantS, wantE int
		wantOK       bool
	}{
		{"before first edit", 0, 2, 0, 2, true},
		{"zero at gap right boundary == insertion start", 2, 2, 2, 2, true},
		{"crosses into insertion", 0, 3, -1, -1, false},
		{"exactly insertion span", 2, 4, -1, -1, false},
		{"zero inside insertion", 3, 3, -1, -1, false},
		{"zero at insertion end", 4, 4, 2, 2, true},
		{"gap after insertion", 4, 6, 2, 4, true},
		{"zero at gap right boundary == replacement start", 6, 6, 4, 4, true},
		{"crosses replacement", 5, 7, -1, -1, false},
		{"zero at replacement end", 7, 7, 6, 6, true},
		{"gap before deletion", 7, 9, 6, 8, true},
		{"crosses zero-width deletion", 7, 10, -1, -1, false},
		{"zero at zero-width deletion point maps before deletion", 9, 9, 8, 8, true},
		{"range starting at deletion maps after deletion", 9, 10, 9, 10, true},
		{"trailing end", 10, 10, 10, 10, true},
		{"past newLen", 10, 11, -1, -1, false},
		{"negative start", -1, 0, -1, -1, false},
		{"start > end", 3, 2, -1, -1, false},
	}
	for _, tc := range cases {
		gotS, gotE, gotOK := mapRangeInLayer(layer, tc.start, tc.end)
		if gotS != tc.wantS || gotE != tc.wantE || gotOK != tc.wantOK {
			t.Errorf("%s: mapRangeInLayer(%d,%d) = (%d,%d,%v), want (%d,%d,%v)",
				tc.name, tc.start, tc.end, gotS, gotE, gotOK, tc.wantS, tc.wantE, tc.wantOK)
		}
		raw := withoutLayerIndex(layer)
		rawS, rawE, rawOK := mapRangeInLayer(raw, tc.start, tc.end)
		if rawS != tc.wantS || rawE != tc.wantE || rawOK != tc.wantOK {
			t.Errorf("%s (linear fallback): mapRangeInLayer(%d,%d) = (%d,%d,%v), want (%d,%d,%v)",
				tc.name, tc.start, tc.end, rawS, rawE, rawOK, tc.wantS, tc.wantE, tc.wantOK)
		}
	}
}

// --- occupiedNameSet tests ---

func TestOccupiedNameSetLookupAddAndNoCopy(t *testing.T) {
	osym := &objectSymbols{
		globals:   map[string]*cal.VarDecl{"globalx": {}},
		procs:     map[string]*cal.ProcDecl{"procx": {}},
		dataItems: map[string]int{"datax": 50100},
	}
	params := []*cal.VarDecl{{Name: "ParamOne"}}
	retVar := &cal.VarDecl{Name: "RetVal"}
	locals := &cal.VarSection{Decls: []*cal.VarDecl{{Name: "LocalVar"}, {Name: "Shared"}}}

	occ := buildOccupiedNames(params, retVar, locals, osym)
	if len(occ.local) != 4 {
		t.Fatalf("local set len = %d, want only 4 local names (not copied globals/procs/dataItems)", len(occ.local))
	}
	for _, k := range []string{"globalx", "procx", "datax"} {
		if occ.local[k] {
			t.Errorf("symbol %q must not be copied into local map", k)
		}
	}
	for _, name := range []string{"paramone", "retval", "localvar", "shared", "globalx", "procx", "datax"} {
		if !occ.has(name) {
			t.Errorf("has(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"free", "globalx2", "proc", "localva", "claimed", ""} {
		if occ.has(name) {
			t.Errorf("has(%q) = true, want false", name)
		}
	}
	occ.add("claimed")
	if !occ.has("claimed") {
		t.Errorf("has(claimed) = false after add")
	}
	if occ.local["globalx"] {
		t.Errorf("add must not materialize object symbols in local map")
	}

	// Empty local set still consults osym and add() lazily allocates local map.
	empty := buildOccupiedNames(nil, nil, nil, osym)
	if len(empty.local) != 0 {
		t.Fatalf("empty local set len = %d, want 0", len(empty.local))
	}
	if empty.has("claimed") || !empty.has("globalx") {
		t.Fatalf("empty set lookup mismatch: claimed=%v globalx=%v", empty.has("claimed"), empty.has("globalx"))
	}
	empty.add("claimed")
	if !empty.has("claimed") {
		t.Fatalf("has(claimed) = false after add on empty set")
	}

	// nil osym: local lookups still work and shared lookups do not panic.
	noSym := buildOccupiedNames(params, retVar, nil, nil)
	if !noSym.has("paramone") || !noSym.has("retval") {
		t.Fatalf("nil osym lost local names")
	}
	if noSym.has("globalx") || noSym.has("free") {
		t.Fatalf("nil osym reported unexpected match")
	}
	noSym.add("newlocal")
	if !noSym.has("newlocal") {
		t.Fatalf("add on nil-osym set failed")
	}

	var nilOcc *occupiedNameSet
	if nilOcc.has("anything") {
		t.Fatalf("nil *occupiedNameSet must report false")
	}
}

// --- blockCommentLineSet tests ---

func assertLineSet(t *testing.T, name string, got map[int]bool, want ...int) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: set = %v, want %v", name, got, want)
		return
	}
	for _, ln := range want {
		if !got[ln] {
			t.Errorf("%s: expected line %d protected, got %v", name, ln, got)
		}
	}
	for ln := range got {
		found := false
		for _, w := range want {
			if ln == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: unexpected protected line %d in %v", name, ln, got)
		}
	}
}

func TestBlockCommentLineSetFastPathAndTokenHelper(t *testing.T) {
	noBrace := []string{
		"",
		"BEGIN\r\n  DoA();\r\nEND;\r\n",
		"  X := 1;\r\n  Y := 2;\r\n",
	}
	for _, text := range noBrace {
		if got := blockCommentLineSet(text); got != nil {
			t.Errorf("blockCommentLineSet(%q) = %v, want nil without '{'", text, got)
		}
		if got := blockCommentLineSetFromTokens(cal.Lex(text)); got != nil {
			t.Errorf("blockCommentLineSetFromTokens(%q) = %v, want nil", text, got)
		}
	}

	// Braces in string literals/inline comments must not protect the wrong lines.
	for _, text := range []string{
		"Msg := 'a { b } c';\r\nDoA();\r\n",
		"BEGIN { inline }\r\nDoA();\r\n",
	} {
		got := blockCommentLineSet(text)
		assertLineSet(t, "no standalone block "+text, got)
		fromTokens := blockCommentLineSetFromTokens(cal.Lex(text))
		assertLineSet(t, "no standalone block from tokens "+text, fromTokens)
	}

	cases := []struct {
		name string
		text string
		want []int
	}{
		{
			name: "single line standalone block",
			text: "{ comment }\r\n",
			want: []int{0},
		},
		{
			name: "multi-line standalone block between code",
			text: "BEGIN\r\n{\r\n  note\r\n}\r\nEND;\r\n",
			want: []int{1, 2, 3},
		},
		{
			name: "nested block comment",
			text: "BEGIN\r\n{ outer\r\n  { inner }\r\n  tail\r\n}\r\nEND;\r\n",
			want: []int{1, 2, 3, 4},
		},
	}
	for _, tc := range cases {
		got := blockCommentLineSet(tc.text)
		assertLineSet(t, tc.name, got, tc.want...)
		fromTokens := blockCommentLineSetFromTokens(cal.Lex(tc.text))
		assertLineSet(t, tc.name+" (from tokens)", fromTokens, tc.want...)
	}
}

// --- formatInLists fast path and positives ---

func TestFormatInListsFastPathAndPositiveCases(t *testing.T) {
	noBracket := []string{
		"",
		"DoA();\r\nDoB();\r\n",
		"IF X IN (1, 2) THEN\r\n  DoA();\r\n",
		"BEGIN\r\n  X := 1;\r\nEND;\r\n",
	}
	for _, in := range noBracket {
		got, changed := formatInLists(in, "\r\n", 132, 0, 2, nil, true)
		if changed || got != in {
			t.Errorf("body without '[' must be unchanged: in=%q got=%q changed=%v", in, got, changed)
		}
	}

	unchanged := []struct {
		name   string
		in     string
		maxLen int
	}{
		{"short single-line list", "IF X IN [1, 2] THEN\r\n", 132},
		{"single-element list", "IF X IN [1] THEN\r\n", 5},
		{"bracket inside string literal", "Msg := '[not a list]';\r\n", 132},
	}
	for _, tc := range unchanged {
		got, changed := formatInLists(tc.in, "\r\n", tc.maxLen, 0, 2, nil, false)
		if changed || got != tc.in {
			t.Errorf("%s: must be unchanged, got=%q changed=%v", tc.name, got, changed)
		}
	}

	const want = "IF X IN\r\n  [1,\r\n   2]\r\nTHEN\r\n"
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"already multiline list", "IF X IN [1,\r\n  2] THEN\r\n"},
		{"overlong single-line list", "IF X IN [1,2] THEN\r\n"},
	} {
		maxLen := 132
		if tc.name == "overlong single-line list" {
			maxLen = 10
		}
		got, changed := formatInLists(tc.in, "\r\n", maxLen, 0, 2, nil, false)
		if !changed || got != want {
			t.Errorf("%s: got changed=%v %q, want %q", tc.name, changed, got, want)
		}
		got2, changed2 := formatInLists(got, "\r\n", maxLen, 0, 2, nil, false)
		if changed2 || got2 != got {
			t.Errorf("%s: not idempotent, second pass=%q changed=%v", tc.name, got2, changed2)
		}
	}
}

// --- wrapLongLines / checkOverlongLines / bodyHasLineLongerThan tests ---

func refMaxCodeBlockRuneLen(body string, codeOrigin int) int {
	max := 0
	for _, raw := range splitLinesKeepEOL(body) {
		text, _ := splitLineEOL(raw)
		if n := codeBlockRuneLen(text, codeOrigin); n > max {
			max = n
		}
	}
	return max
}

func TestBodyHasLineLongerThanIsConservative(t *testing.T) {
	bodies := []struct {
		name   string
		body   string
		origin int
	}{
		{"empty", "", 2},
		{"single short", "  DoA();\r\n", 2},
		{"multi ascii", "BEGIN\r\n  IF X = 1 THEN\r\n    DoA();\r\nEND;\r\n", 2},
		{"cyrillic bytes exceed runes", "  " + strings.Repeat("Я", 10) + ";\r\n", 2},
		{"cyrillic no indent", strings.Repeat("Ж", 5) + "\r\n", 2},
		{"leading spaces clamp shift", "      " + strings.Repeat("z", 20) + "\r\n", 6},
		{"tab lead", "\t\t" + strings.Repeat("x", 7) + "\r\n", 2},
		{"mixed eol", "  abc\r\n\tdef\n  " + strings.Repeat("я", 8) + "\r\n", 4},
		{"long line without trailing eol", strings.Repeat("q", 15), 2},
		{"long line inside block comment", "{\r\n" + strings.Repeat("k", 50) + "\r\n}\r\n", 2},
	}
	for _, tc := range bodies {
		refMax := refMaxCodeBlockRuneLen(tc.body, tc.origin)
		for maxLen := 0; maxLen <= refMax+5; maxLen++ {
			got := bodyHasLineLongerThan(tc.body, maxLen, tc.origin)
			if refMax > maxLen && !got {
				t.Errorf("%s: refMax=%d > maxLen=%d but bodyHasLineLongerThan=false (false negative)",
					tc.name, refMax, maxLen)
			}
			if maxLen >= len(tc.body)+1 && got {
				t.Errorf("%s: maxLen=%d larger than byte len %d but bodyHasLineLongerThan=true",
					tc.name, maxLen, len(tc.body))
			}
		}
	}

	// Short bodies must take the fast path (no line can exceed 132).
	for _, body := range []string{
		"",
		"BEGIN\r\n  Short();\r\nEND;\r\n",
		"BEGIN\r\n  X := 1;\r\nEND;\r\n",
		"BEGIN\r\n  Сообщение := 'Привет';\r\nEND;\r\n",
	} {
		if bodyHasLineLongerThan(body, 132, 2) {
			t.Errorf("short body should not require slow wrap path: %q", body)
		}
	}
}

func TestWrapLongLinesAndOverlongCheckFastPath(t *testing.T) {
	shortBodies := []string{
		"",
		"BEGIN\r\n  Short();\r\nEND;\r\n",
		"BEGIN\r\n  X := 1;\r\n  Y := 2;\r\nEND;\r\n",
		"BEGIN\r\n  Сообщение := 'Привет';\r\nEND;\r\n",
	}
	for _, body := range shortBodies {
		got, changed := wrapLongLines(body, "\r\n", 132, 0, 2, nil)
		if changed || got != body {
			t.Errorf("short body must not wrap: got=%q changed=%v", got, changed)
		}
		obj := &objectfile.ObjectFile{Raw: body}
		if diags := checkOverlongLines(body, 132, 0, 2, nil, obj, 0); len(diags) != 0 {
			t.Errorf("short body must report no overlong diags, got %+v", diags)
		}
	}

	// Long lines inside {...} block comments are protected.
	commentBody := "{\r\n  " + strings.Repeat("x", 200) + "\r\n}\r\n"
	if got, changed := wrapLongLines(commentBody, "\r\n", 30, 0, 2, nil); changed || got != commentBody {
		t.Errorf("protected block comment must not wrap: got=%q changed=%v", got, changed)
	}
	obj := &objectfile.ObjectFile{Raw: commentBody}
	if diags := checkOverlongLines(commentBody, 30, 0, 2, nil, obj, 0); len(diags) != 0 {
		t.Errorf("protected block comment must not warn, got %+v", diags)
	}

	// Positive: overlong call line is wrapped and result is idempotent.
	const inCall = "  DoSomething(FirstArg, SecondArg, ThirdArg);\r\n"
	const wantCall = "  DoSomething(\r\n    FirstArg, SecondArg,\r\n    ThirdArg);\r\n"
	gotCall, changedCall := wrapLongLines(inCall, "\r\n", 30, 0, 2, nil)
	if !changedCall || gotCall != wantCall {
		t.Errorf("wrapLongLines call mismatch:\n got changed=%v %q\nwant %q", changedCall, gotCall, wantCall)
	}
	if gotAgain, changedAgain := wrapLongLines(gotCall, "\r\n", 30, 0, 2, nil); changedAgain || gotAgain != gotCall {
		t.Errorf("wrapped call not idempotent: %q changed=%v", gotAgain, changedAgain)
	}

	// Positive UTF-8/Cyrillic boundary for checkOverlongLines:
	// line "  ЯЯЯЯЯЯЯЯЯЯ;" has 13 runes, shift 2 => codeBlockRuneLen = 11.
	cyrBody := "  " + strings.Repeat("Я", 10) + ";\r\n"
	cyrObj := &objectfile.ObjectFile{Raw: cyrBody}
	diags := checkOverlongLines(cyrBody, 10, 0, 2, nil, cyrObj, 0)
	if len(diags) != 1 {
		t.Fatalf("expected 1 overlong diagnostic at maxLen=10, got %d: %+v", len(diags), diags)
	}
	d := diags[0]
	if d.Rule != config.RuleIndentation || d.Severity != SeverityWarning || d.Line != 1 {
		t.Errorf("unexpected diagnostic header: %+v", d)
	}
	if len(d.MessageArgs) != 2 || d.MessageArgs[0] != 10 || d.MessageArgs[1] != 11 {
		t.Errorf("unexpected MessageArgs: %#v, want [10 11]", d.MessageArgs)
	}
	if diags11 := checkOverlongLines(cyrBody, 11, 0, 2, nil, cyrObj, 0); len(diags11) != 0 {
		t.Errorf("same line fits at maxLen=11, got %+v", diags11)
	}

	// Partial-mode gate: unchanged overlong line is skipped.
	partialBody := cyrBody + "  Short();\r\n"
	partialObj := &objectfile.ObjectFile{Raw: partialBody}
	if diags := checkOverlongLines(partialBody, 10, 0, 2, map[int]bool{2: true}, partialObj, 0); len(diags) != 0 {
		t.Errorf("unchanged overlong line must be skipped in partial mode, got %+v", diags)
	}
}

// --- applyCaseCleanup tests ---

func TestApplyCaseCleanupFastPathAndMixedCase(t *testing.T) {
	// Positive: lowercase/mixed-case CASE is still recognized and cleaned.
	inMixed := "BEGIN\r\n  CaSe X Of\r\n    1: ;\r\n  EnD;\r\nEND;\r\n"
	obj := &objectfile.ObjectFile{Raw: inMixed}
	got, diags := applyCaseCleanup(inMixed, nil, obj, 0)
	const wantMixed = "BEGIN\r\nEND;\r\n"
	if got != wantMixed {
		t.Errorf("mixed-case empty CASE cleanup:\n got: %q\nwant: %q", got, wantMixed)
	}
	if !hasDiag(diags, SeverityInfo, "removed empty CASE") {
		t.Errorf("expected empty CASE diagnostic, got %+v", diags)
	}

	// Positive: Unicode long-s (U+017F) also simple-case-folds to 's', matching
	// cal.Token.IsWord's strings.EqualFold("CASE").
	inFold := "BEGIN\r\n  ca\u017fe X of\r\n    1: ;\r\n  end;\r\nEND;\r\n"
	objFold := &objectfile.ObjectFile{Raw: inFold}
	gotFold, _ := applyCaseCleanup(inFold, nil, objFold, 0)
	if gotFold != wantMixed {
		t.Errorf("long-s case-fold cleanup:\n got: %q\nwant: %q", gotFold, wantMixed)
	}

	inMixedArm := "BEGIN\r\n  cAsE X oF\r\n    1: DoOne();\r\n    2: ;\r\n  eNd;\r\nEND;\r\n"
	obj2 := &objectfile.ObjectFile{Raw: inMixedArm}
	got2, diags2 := applyCaseCleanup(inMixedArm, nil, obj2, 0)
	const wantMixedArm = "BEGIN\r\n  cAsE X oF\r\n    1: DoOne();\r\n  eNd;\r\nEND;\r\n"
	if got2 != wantMixedArm {
		t.Errorf("mixed-case empty arm cleanup:\n got: %q\nwant: %q", got2, wantMixedArm)
	}
	if len(diags2) == 0 {
		t.Errorf("expected diagnostic for removed empty arm")
	}

	// Negative cases: no CASE token must be touched, even when "case"
	// appears in strings, comments, or identifiers.
	negative := []string{
		"BEGIN\r\n  DoWork();\r\nEND;\r\n",
		"BEGIN\r\n  Msg := 'case 1: ;';\r\nEND;\r\n",
		"BEGIN\r\n  // case 1: ;\r\n  DoWork();\r\nEND;\r\n",
		"CaseValue := 1;\r\n",
		"BEGIN\r\n  CASE X OF\r\n    1: DoWork();\r\n  END;\r\nEND;\r\n",
	}
	for _, in := range negative {
		obj := &objectfile.ObjectFile{Raw: in}
		got, diags := applyCaseCleanup(in, nil, obj, 0)
		if got != in || len(diags) != 0 {
			t.Errorf("negative case cleanup changed input:\n in: %q\n got: %q\ndiags: %+v", in, got, diags)
		}
	}
}

// --- applyBlankLinesAndSemicolons & splitLinesKeepEOL tests ---

func TestApplyBlankLinesAndSemicolonsCombined(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		changed bool
	}{
		{
			name:    "duplicate semicolon",
			in:      "BEGIN\r\n  DoA();;\r\n  DoB();\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\n  DoB();\r\nEND;\r\n",
			changed: true,
		},
		{
			name:    "duplicate semicolon separated by space",
			in:      "BEGIN\r\n  DoA(); ;\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\nEND;\r\n",
			changed: true,
		},
		{
			name:    "duplicate semis plus blanks after BEGIN and before END",
			in:      "BEGIN\r\n  DoA();;\r\n\r\n\r\n  DoB();\r\n\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\n\r\n  DoB();\r\nEND;\r\n",
			changed: true,
		},
		{
			name:    "duplicate semis with block comment blank protected",
			in:      "BEGIN\r\n  DoA();;\r\n{\r\n  note\r\n\r\n  more\r\n}\r\n  DoB();\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\n{\r\n  note\r\n\r\n  more\r\n}\r\n  DoB();\r\nEND;\r\n",
			changed: true,
		},
		{
			name:    "BLANK line immediately after BEGIN removed",
			in:      "BEGIN\r\n\r\n  DoA();\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\nEND;\r\n",
			changed: true,
		},
		{
			name:    "duplicate semis in string literal untouched",
			in:      "BEGIN\r\n  Msg := 'a;;b';\r\nEND;\r\n",
			want:    "BEGIN\r\n  Msg := 'a;;b';\r\nEND;\r\n",
			changed: false,
		},
		{
			name:    "duplicate semis in block comment untouched",
			in:      "BEGIN\r\n  {\r\n    ;;\r\n  }\r\nEND;\r\n",
			want:    "BEGIN\r\n  {\r\n    ;;\r\n  }\r\nEND;\r\n",
			changed: false,
		},
		{
			name:    "regular single blank between statements stays",
			in:      "BEGIN\r\n  DoA();\r\n\r\n  DoB();\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\n\r\n  DoB();\r\nEND;\r\n",
			changed: false,
		},
		{
			name:    "clean body untouched",
			in:      "BEGIN\r\n  DoA();\r\n  DoB();\r\nEND;\r\n",
			want:    "BEGIN\r\n  DoA();\r\n  DoB();\r\nEND;\r\n",
			changed: false,
		},
	}
	for _, tc := range cases {
		got, changed := applyBlankLinesAndSemicolons(tc.in, nil)
		if got != tc.want || changed != tc.changed {
			t.Errorf("%s:\n got: %q (changed=%v)\nwant: %q (changed=%v)",
				tc.name, got, changed, tc.want, tc.changed)
		}
		again, changed2 := applyBlankLinesAndSemicolons(got, nil)
		if again != got || changed2 {
			t.Errorf("%s: not idempotent: second=%q changed=%v", tc.name, again, changed2)
		}
	}
}

func TestSplitLinesKeepEOL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"no newline", "abc", []string{"abc"}},
		{"one trailing LF", "abc\n", []string{"abc\n"}},
		{"multiple LF", "a\n\nb\n", []string{"a\n", "\n", "b\n"}},
		{"no trailing newline", "a\r\nb", []string{"a\r\n", "b"}},
		{"CRLF lines", "a\r\nb\r\n", []string{"a\r\n", "b\r\n"}},
		{"only LF", "\n", []string{"\n"}},
		{"only CRLF", "\r\n", []string{"\r\n"}},
		{"CR without LF", "a\rb", []string{"a\rb"}},
	}
	for _, tc := range cases {
		got := splitLinesKeepEOL(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("%s: len=%d %q, want len=%d %q", tc.name, len(got), got, len(tc.want), tc.want)
			continue
		}
		if tc.want == nil {
			if got != nil {
				t.Errorf("%s: got %#v, want nil", tc.name, got)
			}
			continue
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("%s: line %d = %q, want %q", tc.name, i, got[i], tc.want[i])
			}
		}
	}
}

// --- Full Process idempotency with combined rules ---

func TestProcessQuickWinsCombinedIdempotent(t *testing.T) {
	const src = `OBJECT Codeunit 50993 Perf Quick Wins Combined
{
  OBJECT-PROPERTIES
  {
    Date=19.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=PERF;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      UsedGlobal@1000 : Integer;
      Status@1001 : Integer;

    procedure Run@1(ItemNo@1000 : Code[20]; Total@1001 : Decimal) Result : Decimal;
    var
      TempRec@1002 : Record 18;
      ConfirmMsg@1003 : TextConst 'ENU=Proceed with %1?;RUS=Продолжить для %1?';
    begin
      usedglobal:=1;;


      {
        standalone block comment
        inside code
      }
      if (status in [1,2,3]) then begin
        message('case in string');
      end;
      case Status of
        1: ;
      end;
      IF (Status IN [1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36,37,38,39,40,41,42,43,44,45,46,47,48,49,50]) THEN
        Result := Total;
      IF Status = 1 THEN
        Message('Очень длинная строка для проверки границы переноса: 0123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789');
    end;

    BEGIN
    END.
  }
}
`
	res1, out1 := processTestObject(t, src)
	if !res1.Changed {
		t.Fatalf("first Process pass must change input")
	}
	if strings.Contains(out1, ";;") {
		t.Errorf("duplicate semicolons must be removed:\n%s", out1)
	}
	if strings.Contains(out1, "standalone block comment") {
		t.Errorf("standalone block comment must be removed:\n%s", out1)
	}
	if strings.Contains(out1, "case Status of") || strings.Contains(out1, "1: ;") {
		t.Errorf("empty CASE must be cleaned up:\n%s", out1)
	}
	if !strings.Contains(out1, "case in string") {
		t.Errorf("string literal containing 'case' must be preserved:\n%s", out1)
	}

	res2, err := Process(res1.Output, config.Default(), testWorkspace(t))
	if err != nil {
		t.Fatalf("second Process pass failed: %v", err)
	}
	if res2.Changed {
		t.Errorf("second Process pass must be idempotent (Changed=true):\n%s", string(res2.Output))
	}
	if !bytes.Equal(res2.Output, res1.Output) {
		t.Errorf("second Process pass changed bytes:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", out1, string(res2.Output))
	}
}
