package ui

import (
	"sort"

	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/vt"
)

// row is what fits on one line of the screen: a whole line, or a part of it when
// long lines are wrapped.
type row struct{ line, from, to int }

type rowsKey struct {
	version, cols int // no columns when lines are not wrapped
}

// layout updates the rows of a document.
func (d *doc) layout(cols int) {
	k := rowsKey{d.buf.Version, cols}
	if d.rows != nil && d.rowsFor == k {
		return
	}
	d.rowsFor, d.rows = k, d.rows[:0]
	for i, l := range d.buf.Lines {
		if cols == 0 {
			d.rows = append(d.rows, row{i, 0, len(l)})
			continue
		}
		for _, part := range wrapLine(l, cols) {
			d.rows = append(d.rows, row{i, part[0], part[1]})
		}
	}
}

// wrapLine cuts a line after the last space that fits.
func wrapLine(l []rune, cols int) [][2]int {
	var out [][2]int
	from, col, space := 0, 0, 0
	for i := 0; i < len(l); i++ {
		w := vt.Width(l[i])
		if l[i] == '\t' {
			w = tabWidth - col%tabWidth
		}
		if col+w > cols && i > from && l[i] != ' ' {
			cut := i
			if space > from {
				cut = space
			}
			out = append(out, [2]int{from, cut})
			from, col = cut, column(l[cut:i], i-cut)
		}
		col += w
		if l[i] == ' ' {
			space = i + 1
		}
	}
	return append(out, [2]int{from, len(l)})
}

// rowOf returns the row of a position.
func (d *doc) rowOf(p edit.Pos) int {
	return max(0, sort.Search(len(d.rows), func(i int) bool {
		r := d.rows[i]
		return r.line > p.Line || r.line == p.Line && r.from > p.Col
	})-1)
}

// text returns the characters of a row.
func (d *doc) text(r row) []rune {
	l := d.buf.Lines[min(r.line, len(d.buf.Lines)-1)]
	return l[min(r.from, len(l)):min(r.to, len(l))]
}

// moveRows moves the cursor by rows, so that a long paragraph is not a single
// step.
func (d *doc) moveRows(n int, extend bool) {
	d.layout(d.rowsFor.cols)
	i := d.rowOf(d.buf.Cur)
	r := d.rows[i]
	if d.goalAt != d.buf.Cur {
		d.goal = column(d.text(r), d.buf.Cur.Col-r.from)
	}
	to := min(max(i+n, 0), len(d.rows)-1)
	r = d.rows[to]
	at := r.from + position(d.text(r), d.goal)
	if at == r.to && to+1 < len(d.rows) && d.rows[to+1].line == r.line && at > r.from {
		at-- // the end belongs to the next row
	}
	d.buf.MoveTo(edit.Pos{Line: r.line, Col: at}, extend)
	d.goalAt = d.buf.Cur
}

// shift moves the colors of a line to a part of it.
func shift(spans []span, from, to int) []span {
	if from == 0 {
		return spans
	}
	var out []span
	for _, s := range spans {
		if s.to > from && s.from < to {
			out = append(out, span{max(s.from-from, 0), s.to - from, s.c})
		}
	}
	return out
}
