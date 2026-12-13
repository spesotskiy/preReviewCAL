package linediff

import "testing"

func TestDiffRepeatedLinesDeterministic(t *testing.T) {
	a, b := []string{"same", "same", "tail"}, []string{"same", "tail"}
	first := Diff(a, b)
	second := Diff(a, b)
	if len(first) != len(second) {
		t.Fatalf("unstable lengths: %v / %v", first, second)
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("unstable scripts: %v / %v", first, second)
		}
	}
	if len(first) != 3 || first[0].Kind != ' ' || first[1].Kind != '-' || first[2].Kind != ' ' {
		t.Fatalf("unexpected duplicate matching: %v", first)
	}
}
