// Package edit is the text model behind the editor and every input field.
package edit

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// Pos is a position between two characters.
type Pos struct{ Line, Col int }

func (p Pos) Before(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Col < q.Col }

type change struct {
	at            Pos
	removed, text string
	anchor        Pos // before the change, like before
	before, after Pos // cursor
	when          time.Time
}

// mergeDelay is how long typing without a pause is undone as a whole.
const mergeDelay = time.Second

type Buffer struct {
	Lines   [][]rune
	Cur     Pos
	Anchor  Pos // the selection goes from here to Cur
	Version int // grows with each modification
	undo    []change
	redo    []change
	goal    int // column kept when moving through shorter lines
}

func New(text string) *Buffer {
	b := &Buffer{goal: -1}
	b.Lines = split(text)
	return b
}

func split(text string) [][]rune {
	parts := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lines := make([][]rune, len(parts))
	for i, p := range parts {
		lines[i] = []rune(p)
	}
	return lines
}

func (b *Buffer) Text() string {
	parts := make([]string, len(b.Lines))
	for i, l := range b.Lines {
		parts[i] = string(l)
	}
	return strings.Join(parts, "\n")
}

// Reset replaces everything, history included, keeping the cursor in place as
// far as possible.
func (b *Buffer) Reset(text string) {
	b.Lines, b.undo, b.redo = split(text), nil, nil
	b.Version++
	b.Cur, b.Anchor = b.clamp(b.Cur), b.clamp(b.Cur)
}

func (b *Buffer) clamp(p Pos) Pos {
	p.Line = min(max(p.Line, 0), len(b.Lines)-1)
	p.Col = min(max(p.Col, 0), len(b.Lines[p.Line]))
	return p
}

// Selection returns the bounds of the selection in order.
func (b *Buffer) Selection() (from, to Pos) {
	if b.Cur.Before(b.Anchor) {
		return b.Cur, b.Anchor
	}
	return b.Anchor, b.Cur
}

func (b *Buffer) HasSelection() bool { return b.Cur != b.Anchor }

func (b *Buffer) Selected() string { return b.slice(b.Selection()) }

func (b *Buffer) slice(from, to Pos) string {
	if from.Line == to.Line {
		return string(b.Lines[from.Line][from.Col:to.Col])
	}
	var s strings.Builder
	s.WriteString(string(b.Lines[from.Line][from.Col:]))
	for l := from.Line + 1; l < to.Line; l++ {
		s.WriteString("\n" + string(b.Lines[l]))
	}
	s.WriteString("\n" + string(b.Lines[to.Line][:to.Col]))
	return s.String()
}

func (b *Buffer) splice(from, to Pos, text string) (end Pos) {
	ins := split(text)
	end = Pos{from.Line + len(ins) - 1, len(ins[len(ins)-1])}
	if len(ins) == 1 {
		end.Col += from.Col
	}
	head, tail := b.Lines[from.Line][:from.Col], b.Lines[to.Line][to.Col:]
	ins[0] = slices.Concat(head, ins[0])
	last := len(ins) - 1
	ins[last] = slices.Concat(ins[last], tail)
	b.Lines = slices.Replace(b.Lines, from.Line, to.Line+1, ins...)
	b.Version++
	b.goal = -1
	return end
}

func (b *Buffer) replace(from, to Pos, text string) {
	c := change{at: from, removed: b.slice(from, to), text: strings.ReplaceAll(text, "\r\n", "\n"), before: b.Cur, anchor: b.Anchor, when: time.Now()}
	if c.removed == "" && c.text == "" {
		return
	}
	c.after = b.splice(from, to, c.text)
	b.Cur, b.Anchor, b.redo = c.after, c.after, nil
	if n := len(b.undo); n > 0 && len([]rune(c.text)) == 1 && c.removed == "" && !unicode.IsSpace([]rune(c.text)[0]) {
		if last := &b.undo[n-1]; last.after == from && last.removed == "" && c.when.Sub(last.when) < mergeDelay {
			last.text += c.text
			last.after, last.when = c.after, c.when
			return
		}
	}
	b.undo = append(b.undo, c)
}

// Insert types text over the selection.
func (b *Buffer) Insert(text string) {
	from, to := b.Selection()
	b.replace(from, to, text)
}

// NewLine breaks the line and keeps its indentation.
func (b *Buffer) NewLine() {
	from, _ := b.Selection()
	line := b.Lines[from.Line]
	n := 0
	for n < from.Col && (line[n] == ' ' || line[n] == '\t') {
		n++
	}
	b.Insert("\n" + string(line[:n]))
}

// Indent shifts the selected lines, or inserts a tab without a selection.
func (b *Buffer) Indent(out bool) {
	unit := b.unit()
	from, to := b.Selection()
	if from.Line == to.Line && !out {
		b.Insert(unit)
		return
	}
	lines := make([]string, 0, to.Line-from.Line+1)
	for _, l := range b.Lines[from.Line : to.Line+1] {
		s := string(l)
		switch {
		case !out && s != "":
			s = unit + s
		case out && strings.HasPrefix(s, unit):
			s = s[len(unit):]
		case out:
			s = strings.TrimLeft(s, " \t")
		}
		lines = append(lines, s)
	}
	b.replace(Pos{from.Line, 0}, Pos{to.Line, len(b.Lines[to.Line])}, strings.Join(lines, "\n"))
	b.Anchor = Pos{from.Line, 0}
}

// unit guesses what the file is indented with.
func (b *Buffer) unit() string {
	for _, l := range b.Lines[:min(len(b.Lines), 500)] {
		switch s := string(l); {
		case strings.HasPrefix(s, "\t"):
			return "\t"
		case strings.HasPrefix(s, "    "):
			return "    "
		case strings.HasPrefix(s, "  "):
			return "  "
		}
	}
	return "\t"
}

func (b *Buffer) Undo() { b.travel(&b.undo, &b.redo, true) }
func (b *Buffer) Redo() { b.travel(&b.redo, &b.undo, false) }

func (b *Buffer) travel(from, to *[]change, back bool) {
	if len(*from) == 0 {
		return
	}
	c := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, c)
	if back {
		b.splice(c.at, c.after, c.removed)
		b.Cur = c.before
	} else {
		end := c.at
		if n := strings.Count(c.removed, "\n"); n > 0 {
			end = Pos{c.at.Line + n, len([]rune(c.removed[strings.LastIndexByte(c.removed, '\n')+1:]))}
		} else {
			end.Col += len([]rune(c.removed))
		}
		b.splice(c.at, end, c.text)
		b.Cur = c.after
	}
	b.Cur = b.clamp(b.Cur)
	if b.Anchor = b.Cur; back {
		b.Anchor = b.clamp(c.anchor)
	}
}

type Motion int

const (
	Left Motion = iota
	Right
	WordLeft
	WordRight
	LineStart
	LineEnd
	Up
	Down
	Top
	Bottom
)

// Move moves the cursor n times, extending the selection if asked to.
func (b *Buffer) Move(m Motion, n int, extend bool) {
	if !extend && b.HasSelection() && (m == Left || m == Right) {
		from, to := b.Selection()
		if b.Cur = from; m == Right {
			b.Cur = to
		}
		b.Anchor = b.Cur
		return
	}
	for range n {
		b.Cur = b.target(b.Cur, m)
	}
	if m != Up && m != Down {
		b.goal = -1
	}
	if !extend {
		b.Anchor = b.Cur
	}
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func (b *Buffer) target(p Pos, m Motion) Pos {
	line := b.Lines[p.Line]
	switch m {
	case Left:
		if p.Col > 0 {
			p.Col--
		} else if p.Line > 0 {
			p.Line--
			p.Col = len(b.Lines[p.Line])
		}
	case Right:
		if p.Col < len(line) {
			p.Col++
		} else if p.Line < len(b.Lines)-1 {
			p = Pos{p.Line + 1, 0}
		}
	case WordLeft:
		if p.Col == 0 {
			return b.target(p, Left)
		}
		for p.Col > 0 && !isWord(line[p.Col-1]) {
			p.Col--
		}
		for p.Col > 0 && isWord(line[p.Col-1]) {
			p.Col--
		}
	case WordRight:
		if p.Col == len(line) {
			return b.target(p, Right)
		}
		for p.Col < len(line) && !isWord(line[p.Col]) {
			p.Col++
		}
		for p.Col < len(line) && isWord(line[p.Col]) {
			p.Col++
		}
	case LineStart:
		indent := 0
		for indent < len(line) && (line[indent] == ' ' || line[indent] == '\t') {
			indent++
		}
		if p.Col == indent {
			indent = 0
		}
		p.Col = indent
	case LineEnd:
		p.Col = len(line)
	case Up, Down:
		if b.goal < 0 {
			b.goal = p.Col
		}
		step := 1
		if m == Up {
			step = -1
		}
		if next := p.Line + step; next < 0 {
			return Pos{}
		} else if next == len(b.Lines) {
			return Pos{p.Line, len(line)}
		}
		p.Line += step
		p.Col = min(b.goal, len(b.Lines[p.Line]))
	case Top:
		p = Pos{}
	case Bottom:
		p.Line = len(b.Lines) - 1
		p.Col = len(b.Lines[p.Line])
	}
	return p
}

// Delete removes the selection, or what the motion covers.
func (b *Buffer) Delete(m Motion) {
	from, to := b.Selection()
	if from == to {
		if to = b.target(from, m); to.Before(from) {
			from, to = to, from
		}
	}
	b.replace(from, to, "")
}

func (b *Buffer) SelectAll() {
	b.Anchor = Pos{}
	b.Cur = b.target(b.Cur, Bottom)
}

func (b *Buffer) MoveTo(p Pos, extend bool) {
	b.Cur, b.goal = b.clamp(p), -1
	if !extend {
		b.Anchor = b.Cur
	}
}

func (b *Buffer) SelectWord(p Pos) {
	p = b.clamp(p)
	line := b.Lines[p.Line]
	from, to := p.Col, p.Col
	for from > 0 && isWord(line[from-1]) {
		from--
	}
	for to < len(line) && isWord(line[to]) {
		to++
	}
	b.Anchor, b.Cur = Pos{p.Line, from}, Pos{p.Line, to}
}

// Find selects the next match after the cursor, or the previous one, wrapping
// around. It ignores case.
func (b *Buffer) Find(query string, back bool) bool {
	q := []rune(strings.ToLower(query))
	if len(q) == 0 {
		return false
	}
	from, to := b.Selection()
	n := len(b.Lines)
	for i := range n + 1 {
		l := (from.Line + i) % n
		if back {
			l = ((from.Line-i)%n + n) % n
		}
		line := []rune(strings.ToLower(string(b.Lines[l])))
		if len(line) != len(b.Lines[l]) {
			line = b.Lines[l] // lowercasing changed the length
		}
		found := -1
		for c := 0; c+len(q) <= len(line); c++ {
			if !slices.Equal(line[c:c+len(q)], q) {
				continue
			}
			if back {
				if i > 0 || c < from.Col {
					found = c
				}
			} else if i > 0 || c >= to.Col {
				found = c
				break
			}
		}
		if found >= 0 {
			b.Anchor, b.Cur = Pos{l, found}, Pos{l, found + len(q)}
			b.goal = -1
			return true
		}
	}
	return false
}
