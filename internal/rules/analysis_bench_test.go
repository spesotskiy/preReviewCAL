package rules

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// Measure CAL082 on the model shared with CAL080 and CAL081, excluding Bind.
func BenchmarkCAL082(b *testing.B) {
	for _, n := range []int{100, 400, 800} {
		b.Run(fmt.Sprintf("procedures=%d", n), func(b *testing.B) {
			obj, err := objectfile.Parse(generateLargeCodeunit(n))
			if err != nil {
				b.Fatal(err)
			}
			ws := scaleWorkspace(b)
			model := semantic.Bind(obj, ws)
			b.ReportAllocs()
			for b.Loop() {
				runTypeMismatchCheck(model, obj, ws, nil)
			}
		})
	}
}

func BenchmarkCAL085ReportLayout(b *testing.B) {
	for _, name := range []string{"RDLDATA", "WORDLAYOUT"} {
		b.Run(name, func(b *testing.B) {
			raw := []byte("OBJECT Report 50102 Demo\n{\n  CODE\n  {\n    BEGIN\n    END.\n  }\n  " +
				name + "\n  {\n    " + strings.Repeat("x", 1<<20) + "\n    END_OF_" + name + "\n  }\n}\n")
			b.ReportAllocs()
			for b.Loop() {
				if ds := runSyntaxCheck(nil, raw, nil); len(ds) != 0 {
					b.Fatal(ds)
				}
			}
		})
	}
}

func BenchmarkFormatBodies(b *testing.B) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"Codeunit400", generateLargeCodeunit(400)},
		{"Table200", generateLargeTable(200)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			obj, err := objectfile.Parse(tc.data)
			if err != nil {
				b.Fatal(err)
			}
			cfg, ws := config.Default(), scaleWorkspace(b)
			scope := diffscope.FullFileScope()
			b.ReportAllocs()
			for b.Loop() {
				if edits, _ := runFormatRules(obj, cfg, ws, scope); len(edits) == 0 {
					b.Fatal("expected formatting edits")
				}
			}
		})
	}
}
