package edit

import "strings"

// Row is a line of a diff. Line numbers start at 1, 0 when it has none.
type Row struct {
	Kind     byte // ' ', '-' or '+'
	Old, New int
	Text     string
}

// maxEdits bounds the work spent on finding a minimal diff.
const maxEdits = 4000

// Diff compares two texts line by line.
func Diff(old, updated string) []Row {
	a, b := lines(old), lines(updated)
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA, endB = endA-1, endB-1
	}
	rows := make([]Row, 0, len(b)+16)
	same := func(i, j int) { rows = append(rows, Row{' ', i + 1, j + 1, b[j]}) }
	for i := range start {
		same(i, i)
	}
	i, j := start, start
	for _, op := range script(a[start:endA], b[start:endB]) {
		switch op {
		case ' ':
			same(i, j)
			i, j = i+1, j+1
		case '-':
			rows = append(rows, Row{'-', i + 1, 0, a[i]})
			i++
		case '+':
			rows = append(rows, Row{'+', 0, j + 1, b[j]})
			j++
		}
	}
	for ; i < len(a); i, j = i+1, j+1 {
		same(i, j)
	}
	return rows
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// script is the greedy algorithm of Myers.
func script(a, b []string) []byte {
	n, m := len(a), len(b)
	limit := min(n+m, maxEdits)
	v := make([]int, 2*limit+3)
	at := func(k int) *int { return &v[k+limit+1] }
	var trace [][]int
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int(nil), v[limit+1-d:limit+2+d]...))
		for k := -d; k <= d; k += 2 {
			x := 0
			if k == -d || k != d && *at(k - 1) < *at(k + 1) {
				x = *at(k + 1)
			} else {
				x = *at(k - 1) + 1
			}
			for x < n && x-k < m && a[x] == b[x-k] {
				x++
			}
			*at(k) = x
			if x >= n && x-k >= m {
				return backtrack(trace, n, m)
			}
		}
	}
	return []byte(strings.Repeat("-", n) + strings.Repeat("+", m))
}

func backtrack(trace [][]int, x, y int) []byte {
	var ops []byte
	for d := len(trace) - 1; d > 0; d-- {
		prev := trace[d] // values before round d, for diagonals -d to d
		at := func(k int) int { return prev[k+d] }
		k := x - y
		down := k == -d || k != d && at(k-1) < at(k+1)
		px := 0
		if down {
			px = at(k + 1)
		} else {
			px = at(k - 1)
		}
		py := px - (k + 1)
		if !down {
			py = px - (k - 1)
		}
		sx, sy := px, py // after the edit, before the common lines
		if down {
			sy++
		} else {
			sx++
		}
		for x > sx && y > sy {
			ops = append(ops, ' ')
			x, y = x-1, y-1
		}
		if down {
			ops = append(ops, '+')
		} else {
			ops = append(ops, '-')
		}
		x, y = px, py
	}
	for ; x > 0; x-- {
		ops = append(ops, ' ')
	}
	for i, j := 0, len(ops)-1; i < j; i, j = i+1, j-1 {
		ops[i], ops[j] = ops[j], ops[i]
	}
	return ops
}
