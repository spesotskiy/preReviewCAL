// Package linediff provides a deterministic, linear-space line edit script.
package linediff

// Edit is one operation in an edit script. Equal and Delete refer to A;
// Insert refers to B.
type Edit struct {
	Kind byte
	A, B int
}

// Diff anchors the common prefix and suffix, then computes a shortest
// insert/delete script for the remaining portion using Hirschberg's LCS.
// It uses linear space and quadratic time in the worst case.
func Diff[T comparable](a, b []T) []Edit {
	out := make([]Edit, 0, max(len(a), len(b)))
	start, aEnd, bEnd := 0, len(a), len(b)
	for start < aEnd && start < bEnd && a[start] == b[start] {
		out = append(out, Edit{Kind: ' ', A: start, B: start})
		start++
	}
	for aEnd > start && bEnd > start && a[aEnd-1] == b[bEnd-1] {
		aEnd--
		bEnd--
	}

	left := make([]int, bEnd-start+1)
	right := make([]int, len(left))
	var walk func(int, int, int, int)
	walk = func(a0, a1, b0, b1 int) {
		if a0 == a1 {
			for j := b0; j < b1; j++ {
				out = append(out, Edit{Kind: '+', A: a0, B: j})
			}
			return
		}
		if b0 == b1 {
			for i := a0; i < a1; i++ {
				out = append(out, Edit{Kind: '-', A: i, B: b0})
			}
			return
		}
		if a1-a0 == 1 {
			for j := b0; j < b1; j++ {
				if a[a0] == b[j] {
					for k := b0; k < j; k++ {
						out = append(out, Edit{Kind: '+', A: a0, B: k})
					}
					out = append(out, Edit{Kind: ' ', A: a0, B: j})
					for k := j + 1; k < b1; k++ {
						out = append(out, Edit{Kind: '+', A: a1, B: k})
					}
					return
				}
			}
			for i := a0; i < a1; i++ {
				out = append(out, Edit{Kind: '-', A: i, B: b0})
			}
			for j := b0; j < b1; j++ {
				out = append(out, Edit{Kind: '+', A: a1, B: j})
			}
			return
		}
		mid := a0 + (a1-a0)/2
		n := b1 - b0
		lcsLengths(left[:n+1], a[a0:mid], b[b0:b1], false)
		lcsLengths(right[:n+1], a[mid:a1], b[b0:b1], true)
		split, best := 0, -1
		for j := 0; j <= n; j++ {
			score := left[j] + right[n-j]
			if score > best {
				best, split = score, j
			}
		}
		walk(a0, mid, b0, b0+split)
		walk(mid, a1, b0+split, b1)
	}
	walk(start, aEnd, start, bEnd)
	for aEnd < len(a) {
		out = append(out, Edit{Kind: ' ', A: aEnd, B: bEnd})
		aEnd++
		bEnd++
	}
	return out
}

func lcsLengths[T comparable](row []int, a, b []T, reverse bool) {
	clear(row)
	for i := 0; i < len(a); i++ {
		oldDiag := 0
		ai := a[i]
		if reverse {
			ai = a[len(a)-1-i]
		}
		for j := 1; j <= len(b); j++ {
			old := row[j]
			bj := b[j-1]
			if reverse {
				bj = b[len(b)-j]
			}
			if ai == bj {
				row[j] = oldDiag + 1
			} else if row[j-1] > row[j] {
				row[j] = row[j-1]
			}
			oldDiag = old
		}
	}
}
