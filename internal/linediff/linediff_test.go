package linediff

import (
	"math/rand"
	"testing"
	"time"
)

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

func TestDiffMyersProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(17))
	for trial := 0; trial < 500; trial++ {
		a := make([]byte, rng.Intn(31))
		b := make([]byte, rng.Intn(31))
		for i := range a {
			a[i] = byte(rng.Intn(4))
		}
		for i := range b {
			b[i] = byte(rng.Intn(4))
		}
		edits := Diff(a, b)
		var got []byte
		ai, bi, changes := 0, 0, 0
		for _, e := range edits {
			switch e.Kind {
			case ' ':
				if e.A != ai || e.B != bi || a[ai] != b[bi] {
					t.Fatalf("trial %d: invalid equal %v at %d,%d", trial, e, ai, bi)
				}
				got = append(got, a[ai])
				ai++
				bi++
			case '-':
				if e.A != ai {
					t.Fatalf("trial %d: invalid delete %v at %d", trial, e, ai)
				}
				ai++
				changes++
			case '+':
				if e.B != bi {
					t.Fatalf("trial %d: invalid insert %v at %d", trial, e, bi)
				}
				got = append(got, b[bi])
				bi++
				changes++
			default:
				t.Fatalf("trial %d: invalid edit %v", trial, e)
			}
		}
		if ai != len(a) || bi != len(b) || len(got) != len(b) {
			t.Fatalf("trial %d: incomplete script %v", trial, edits)
		}
		for i := range b {
			if got[i] != b[i] {
				t.Fatalf("trial %d: reconstruction %v != %v", trial, got, b)
			}
		}
		lcs := make([]int, len(b)+1)
		for _, av := range a {
			diag := 0
			for j := 1; j <= len(b); j++ {
				old := lcs[j]
				if av == b[j-1] {
					lcs[j] = diag + 1
				} else if lcs[j-1] > lcs[j] {
					lcs[j] = lcs[j-1]
				}
				diag = old
			}
		}
		if changes != len(a)+len(b)-2*lcs[len(b)] {
			t.Fatalf("trial %d: nonminimal edits %v", trial, edits)
		}
		again := Diff(a, b)
		if len(edits) != len(again) {
			t.Fatalf("trial %d: nondeterministic lengths", trial)
		}
		for i := range edits {
			if edits[i] != again[i] {
				t.Fatalf("trial %d: nondeterministic scripts", trial)
			}
		}
	}
}

func TestDiffLargeSparseChanges(t *testing.T) {
	a, b := make([]int, 15000), make([]int, 15000)
	for i := range a {
		a[i], b[i] = i, i
	}
	b[10] = -10
	b[14990] = -14990
	start := time.Now()
	edits := Diff(a, b)
	elapsed := time.Since(start)
	deletes, inserts := 0, 0
	ai, bi := 0, 0
	restored := make([]int, 0, len(b))
	for _, e := range edits {
		switch e.Kind {
		case ' ':
			if e.A != ai || e.B != bi || a[ai] != b[bi] {
				t.Fatalf("invalid equal %v at %d,%d", e, ai, bi)
			}
			restored = append(restored, a[ai])
			ai++
			bi++
		case '-':
			if e.A != ai {
				t.Fatalf("invalid delete %v at %d", e, ai)
			}
			ai++
			deletes++
		case '+':
			if e.B != bi {
				t.Fatalf("invalid insert %v at %d", e, bi)
			}
			restored = append(restored, b[bi])
			bi++
			inserts++
		}
	}
	if ai != len(a) || bi != len(b) || deletes != 2 || inserts != 2 || len(restored) != len(b) {
		t.Fatalf("unexpected result: deletes=%d inserts=%d positions=%d,%d", deletes, inserts, ai, bi)
	}
	for i := range b {
		if restored[i] != b[i] {
			t.Fatalf("reconstruction differs at %d", i)
		}
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("15k sparse diff took %v (limit 500ms)", elapsed)
	}
	t.Logf("15k sparse diff: %v", elapsed)
}

func TestDiffAsymmetricDisjointEdgeCases(t *testing.T) {
	cases := [][2]int{{0, 0}, {0, 5}, {5, 0}, {1, 1}, {1, 50}, {50, 1}, {2, 3}, {3, 2}, {2, 100}, {100, 2}, {2, 101}, {101, 2}}
	for _, c := range cases {
		a := make([]int, c[0])
		b := make([]int, c[1])
		for i := range a {
			a[i] = i + 1
		}
		for j := range b {
			b[j] = -(j + 1)
		}
		edits := Diff(a, b)
		ai, bi, del, ins := 0, 0, 0, 0
		for _, e := range edits {
			switch e.Kind {
			case '-':
				if e.A != ai {
					t.Fatalf("(%d,%d): bad delete %v at %d", c[0], c[1], e, ai)
				}
				ai++
				del++
			case '+':
				if e.B != bi {
					t.Fatalf("(%d,%d): bad insert %v at %d", c[0], c[1], e, bi)
				}
				bi++
				ins++
			default:
				t.Fatalf("(%d,%d): unexpected equal %v", c[0], c[1], e)
			}
		}
		if ai != c[0] || bi != c[1] || del != c[0] || ins != c[1] {
			t.Fatalf("(%d,%d): incomplete edits del=%d ins=%d", c[0], c[1], del, ins)
		}
	}
}
