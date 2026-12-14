// Package linediff provides a deterministic, linear-space line edit script.
package linediff

// Edit is one operation in an edit script. Equal and Delete refer to A;
// Insert refers to B.
type Edit struct {
	Kind byte
	A, B int
}

// Diff anchors common prefixes and suffixes, then computes a shortest
// insert/delete script with Myers' linear-space divide-and-conquer algorithm.
func Diff[T comparable](a, b []T) []Edit {
	out := make([]Edit, 0, max(len(a), len(b)))
	maxD := (len(a) + len(b) + 1) / 2
	vf, vb := make([]int, 2*maxD+3), make([]int, 2*maxD+3)
	var solve func(int, int, int, int)
	solve = func(a0, a1, b0, b1 int) {
		for a0 < a1 && b0 < b1 && a[a0] == b[b0] {
			out = append(out, Edit{Kind: ' ', A: a0, B: b0})
			a0++
			b0++
		}
		suffix := 0
		for a0 < a1 && b0 < b1 && a[a1-1] == b[b1-1] {
			a1--
			b1--
			suffix++
		}
		n, m := a1-a0, b1-b0
		switch {
		case n == 0:
			for j := b0; j < b1; j++ {
				out = append(out, Edit{Kind: '+', A: a0, B: j})
			}
		case m == 0:
			for i := a0; i < a1; i++ {
				out = append(out, Edit{Kind: '-', A: i, B: b0})
			}
		case n == 1:
			match := -1
			for j := b0; j < b1; j++ {
				if a[a0] == b[j] {
					match = j
					break
				}
			}
			if match < 0 {
				out = append(out, Edit{Kind: '-', A: a0, B: b0})
				for j := b0; j < b1; j++ {
					out = append(out, Edit{Kind: '+', A: a1, B: j})
				}
			} else {
				for j := b0; j < match; j++ {
					out = append(out, Edit{Kind: '+', A: a0, B: j})
				}
				out = append(out, Edit{Kind: ' ', A: a0, B: match})
				for j := match + 1; j < b1; j++ {
					out = append(out, Edit{Kind: '+', A: a1, B: j})
				}
			}
		default:
			x, y := bisect(a[a0:a1], b[b0:b1], vf, vb)
			// The one-element cases above guarantee that any valid split of
			// larger inputs makes progress. Keep a defensive shortest fallback.
			if (x == 0 && y == 0) || (x == n && y == m) {
				for i := a0; i < a1; i++ {
					out = append(out, Edit{Kind: '-', A: i, B: b0})
				}
				for j := b0; j < b1; j++ {
					out = append(out, Edit{Kind: '+', A: a1, B: j})
				}
			} else {
				solve(a0, a0+x, b0, b0+y)
				solve(a0+x, a1, b0+y, b1)
			}
		}
		for i := 0; i < suffix; i++ {
			out = append(out, Edit{Kind: ' ', A: a1 + i, B: b1 + i})
		}
	}
	solve(0, len(a), 0, len(b))
	return out
}

// bisect returns the overlap point of the forward and reverse Myers searches.
func bisect[T comparable](a, b []T, vf, vb []int) (int, int) {
	n, m := len(a), len(b)
	maxD := (n + m + 1) / 2
	offset := maxD + 1
	for i := offset - maxD - 1; i <= offset+maxD+1; i++ {
		vf[i], vb[i] = -1, -1
	}
	vf[offset+1], vb[offset+1] = 0, 0
	delta := n - m
	odd := delta%2 != 0
	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			idx := offset + k
			x := 0
			if k == -d || (k != d && vf[idx-1] < vf[idx+1]) {
				x = vf[idx+1]
			} else {
				x = vf[idx-1] + 1
			}
			y := x - k
			for x < n && y < m && x >= 0 && y >= 0 && a[x] == b[y] {
				x++
				y++
			}
			vf[idx] = x
			if odd {
				kr := delta - k
				ridx := offset + kr
				if kr >= -(d-1) && kr <= d-1 && ridx >= 0 && ridx < len(vb) && vb[ridx] >= 0 && x >= n-vb[ridx] && x >= 0 && x <= n && y >= 0 && y <= m {
					return x, y
				}
			}
		}
		for k := -d; k <= d; k += 2 {
			idx := offset + k
			x := 0
			if k == -d || (k != d && vb[idx-1] < vb[idx+1]) {
				x = vb[idx+1]
			} else {
				x = vb[idx-1] + 1
			}
			y := x - k
			for x < n && y < m && x >= 0 && y >= 0 && a[n-x-1] == b[m-y-1] {
				x++
				y++
			}
			vb[idx] = x
			if !odd {
				kf := delta - k
				fidx := offset + kf
				if kf >= -d && kf <= d && fidx >= 0 && fidx < len(vf) && vf[fidx] >= 0 && vf[fidx] >= n-x {
					fx := vf[fidx]
					fy := fx - kf
					if fx >= 0 && fx <= n && fy >= 0 && fy <= m {
						return fx, fy
					}
				}
			}
		}
	}
	return n, m
}
