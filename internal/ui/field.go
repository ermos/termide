package ui

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/edit"
)

func itoa(n int) string { return strconv.Itoa(n) }

// field is a text input. Long lines wrap when it is multi, and scroll sideways
// otherwise.
type field struct {
	buf    *edit.Buffer
	hint   string
	multi  bool
	on     bool // it has the keyboard without being the input
	change func()
	enter  func(shift bool)
	escape func()
	top    int // first row or column shown
	rows   []fieldRow
}

type fieldRow struct{ line, from, to int }

func newField(hint string) *field { return &field{buf: edit.New(""), hint: hint} }

func (f *field) text() string { return f.buf.Text() }

func (f *field) set(s string) {
	f.buf.Reset(s)
	f.buf.Move(edit.Bottom, 1, false)
	f.changed()
}

func (f *field) insert(s string) { f.buf.Insert(s); f.changed() }

func (f *field) changed() {
	if f.change != nil {
		f.change()
	}
}

func (f *field) wrap(cols int) {
	f.rows = f.rows[:0]
	for i, line := range f.buf.Lines {
		from := 0
		for f.multi && column(line[from:], len(line)-from) > cols {
			to := from + max(1, position(line[from:], cols))
			// Break after the last space that fits.
			for b := to; b > from; b-- {
				if line[b-1] == ' ' {
					to = b
					break
				}
			}
			f.rows = append(f.rows, fieldRow{i, from, to})
			from = to
		}
		f.rows = append(f.rows, fieldRow{i, from, len(line)})
	}
}

func (f *field) rowOf(p edit.Pos) int {
	for i := len(f.rows) - 1; i >= 0; i-- {
		if r := f.rows[i]; r.line == p.Line && p.Col >= r.from {
			return i
		}
	}
	return 0
}

// drawField draws the content of a field, without any decoration.
func (u *UI) drawField(f *field, r rect, size float32) {
	g := u.grid(size)
	focused := f.on || u.input == f || u.overlay != nil && u.overlay.field() == f
	cols, visible := max(1, r.Dx()/g.w-1), max(1, r.Dy()/g.h)
	f.wrap(cols)
	cur := f.rowOf(f.buf.Cur)
	left, y := 0, r.Min.Y
	if f.multi {
		if focused && cur < f.top {
			f.top = cur
		} else if focused && cur >= f.top+visible {
			f.top = cur - visible + 1
		}
		f.top = min(max(f.top, 0), max(0, len(f.rows)-visible))
	} else {
		at := column(f.buf.Lines[0], f.buf.Cur.Col)
		f.top = min(max(f.top, at-cols), at)
		left = f.top
		y += (r.Dy() - g.h) / 2
	}
	first := f.top
	if !f.multi {
		first = 0
	}
	pos := func(e pointer.Event) edit.Pos {
		q := e.Position.Round()
		row := f.rows[min(max(floorDiv(q.Y-y, g.h)+first, 0), len(f.rows)-1)]
		line := f.buf.Lines[row.line][row.from:row.to]
		return edit.Pos{Line: row.line, Col: row.from + position(line, max(0, (q.X-r.Min.X+g.w/2)/g.w+left))}
	}
	u.within(r, func() {
		if f.text() == "" {
			u.str(r.Min.X, y+g.h/2, f.hint, size-0.5, sans, u.t.faint, r.Dx())
		}
		from, to := f.buf.Selection()
		for i := first; i < min(len(f.rows), first+visible+1); i++ {
			row := f.rows[i]
			line := f.buf.Lines[row.line][row.from:row.to]
			top := y + (i-first)*g.h
			if focused && from != to && row.line >= from.Line && row.line <= to.Line {
				a, b := 0, len(line)
				if row.line == from.Line {
					a = min(max(from.Col-row.from, 0), len(line))
				}
				if row.line == to.Line {
					b = min(max(to.Col-row.from, 0), len(line))
				}
				u.fill(image.Rect(r.Min.X+(column(line, a)-left)*g.w, top, r.Min.X+(column(line, b)-left)*g.w, top+g.h), u.t.selection)
			}
			u.cells(g, r.Min.X-left*g.w, top, 0, line, mono, u.t.text)
			if focused && i == cur {
				x := r.Min.X + (column(line, f.buf.Cur.Col-row.from)-left)*g.w
				if u.composing {
					n := u.cells(g, x, top, 0, []rune(u.typed), mono, u.t.accent)
					x += n * g.w
				}
				u.caret = image.Rect(x, top+u.dp(1), x+u.dp(1.6), top+g.h-u.dp(1))
				u.fill(u.caret, u.t.accent)
			}
		}
	})
	u.hit(hit{
		r: r, id: "field:" + f.hint, cursor: pointer.CursorText,
		press: func(e pointer.Event, clicks int) {
			if u.overlay == nil {
				u.input = f
			} else if o, ok := u.overlay.(interface{ focus(*field) }); ok {
				o.focus(f)
			}
			switch f.buf.MoveTo(pos(e), e.Modifiers.Contain(key.ModShift)); clicks {
			case 2:
				f.buf.SelectWord(f.buf.Cur)
			case 3:
				f.buf.SelectAll()
			}
		},
		drag: func(e pointer.Event) { f.buf.MoveTo(pos(e), true) },
	})
}

// box draws a field with a border.
func (u *UI) box(f *field, r rect, size float32) {
	c := u.t.border
	if f.on || u.input == f || u.overlay != nil && u.overlay.field() == f {
		c = u.t.dim
	}
	u.round(r, 7, u.t.term)
	u.outline(r, 7, 1, c)
	u.drawField(f, r.Inset(u.dp(7)), size)
}

func (u *UI) fieldKey(f *field, chord string) {
	switch chord {
	case "escape":
		if f.escape != nil {
			f.escape()
		} else {
			u.input = nil
		}
		return
	case "enter", "shift+enter", "cmd+enter":
		if f.multi && chord != "cmd+enter" {
			f.insert("\n")
		} else if f.enter != nil {
			f.enter(chord == "shift+enter")
		}
		return
	}
	v := f.buf.Version
	if f.multi && (chord == "up" || chord == "down") {
		// Move by rows as shown, not by lines.
		i := f.rowOf(f.buf.Cur)
		next := i + 1
		if chord == "up" {
			next = i - 1
		}
		if next >= 0 && next < len(f.rows) {
			a, b := f.rows[i], f.rows[next]
			f.buf.MoveTo(edit.Pos{Line: b.line, Col: min(b.from+f.buf.Cur.Col-a.from, b.to)}, false)
		}
		return
	}
	u.editKey(f.buf, chord)
	if f.buf.Version != v {
		f.changed()
	}
}

// editKey applies the usual editing keys and reports whether chord is one.
func (u *UI) editKey(b *edit.Buffer, chord string) bool {
	base, shift := strings.Replace(chord, "shift+", "", 1), strings.Contains(chord, "shift+")
	if m, ok := map[string]edit.Motion{
		"left": edit.Left, "right": edit.Right, "up": edit.Up, "down": edit.Down,
		"alt+left": edit.WordLeft, "alt+right": edit.WordRight, "cmd+left": edit.LineStart, "cmd+right": edit.LineEnd,
		"home": edit.LineStart, "end": edit.LineEnd, "cmd+up": edit.Top, "cmd+down": edit.Bottom,
		"ctrl+a": edit.LineStart, "ctrl+e": edit.LineEnd,
	}[base]; ok {
		b.Move(m, 1, shift)
		return true
	}
	if m, ok := map[string]edit.Motion{
		"backspace": edit.Left, "delete": edit.Right, "alt+backspace": edit.WordLeft, "alt+delete": edit.WordRight,
		"cmd+backspace": edit.LineStart, "ctrl+k": edit.LineEnd, "ctrl+d": edit.Right, "ctrl+w": edit.WordLeft,
	}[base]; ok {
		b.Delete(m)
		return true
	}
	switch chord {
	case "cmd+a":
		b.SelectAll()
	case "cmd+c":
		u.copy(b.Selected())
	case "cmd+x":
		u.copy(b.Selected())
		if b.HasSelection() {
			b.Insert("")
		}
	case "cmd+v":
		u.paste()
	case "cmd+z":
		b.Undo()
	case "shift+cmd+z":
		b.Redo()
	default:
		return false
	}
	return true
}
