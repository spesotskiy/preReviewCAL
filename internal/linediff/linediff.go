// Package linediff provides a deterministic, linear-space line edit script.
package linediff

// Edit is one operation in an edit script. Equal and Delete refer to A;
// Insert refers to B.
type Edit struct {
	Kind byte
	A, B int
}

// Diff computes a shortest insert/delete script using Hirschberg's LCS
// algorithm. It uses O(len(a)+len(b)) auxiliary memory (and O(m*n) time).
// On ties it chooses the earliest split in B; matching is stable and
// deterministic.
func Diff(a, b []string) []Edit {
	var out []Edit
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
					for k := a0 + 1; k < a1; k++ {
						out = append(out, Edit{Kind: '-', A: k, B: b1})
					}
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
		left := lcsLengths(a[a0:mid], b[b0:b1], false)
		right := lcsLengths(a[mid:a1], b[b0:b1], true)
		split, best := 0, -1
		for j := range left {
			score := left[j] + right[len(right)-1-j]
			if score > best {
				best, split = score, j
			}
		}
		walk(a0, mid, b0, b0+split)
		walk(mid, a1, b0+split, b1)
	}
	walk(0, len(a), 0, len(b))
	return out
}

func lcsLengths(a, b []string, reverse bool) []int {
	row := make([]int, len(b)+1)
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
	return row
}
