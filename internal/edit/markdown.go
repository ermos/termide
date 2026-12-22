package edit

import (
	"regexp"
	"strconv"
	"strings"
)

// Replace changes a part of the text and leaves the cursor where it was.
func (b *Buffer) Replace(from, to Pos, text string) {
	cur := b.Cur
	b.replace(b.clamp(from), b.clamp(to), text)
	b.MoveTo(cur, false)
}

var item = regexp.MustCompile(`^([ \t]*(?:>[ \t]?)*)(?:([-*+]|(\d+)([.)]))([ \t]+)(\[[ xX]\][ \t]+)?)?`)

// ContinueList is NewLine for Markdown: it starts the next item of a list or the
// next line of a quote, and ends them on an empty one.
func (b *Buffer) ContinueList() {
	from, _ := b.Selection()
	line := string(b.Lines[from.Line])
	m := item.FindStringSubmatch(line)
	head := len([]rune(m[0]))
	if b.HasSelection() || from.Col < head || strings.TrimSpace(m[0]) == "" {
		b.NewLine()
		return
	}
	if strings.TrimSpace(line[len(m[0]):]) == "" {
		b.replace(Pos{from.Line, 0}, Pos{from.Line, len(b.Lines[from.Line])}, "")
		return
	}
	b.Insert("\n" + b.NextMark(from.Line))
}

// NextMark is what the item after the one of a line starts with.
func (b *Buffer) NextMark(line int) string {
	m := item.FindStringSubmatch(string(b.Lines[line]))
	next := m[1]
	if m[2] != "" {
		mark := m[2]
		if n, err := strconv.Atoi(m[3]); err == nil {
			mark = strconv.Itoa(n+1) + m[4]
		}
		next += mark + m[5]
		if m[6] != "" {
			next += "[ ] "
		}
	}
	return next
}

// IndentItem moves the item of a list under the previous one. It returns false
// if the cursor is not in a list.
func (b *Buffer) IndentItem() bool {
	line := string(b.Lines[b.Cur.Line])
	m := item.FindStringSubmatch(line)
	if m[2] == "" || b.HasSelection() {
		return false
	}
	pad := strings.Repeat(" ", len(m[2])+1)
	cur := b.Cur
	b.replace(Pos{cur.Line, 0}, Pos{cur.Line, 0}, pad)
	b.MoveTo(Pos{cur.Line, cur.Col + len(pad)}, false)
	return true
}

// Wrap puts marks around the selection or the word under the cursor, or removes
// them.
func (b *Buffer) Wrap(mark string) {
	if !b.HasSelection() {
		b.SelectWord(b.Cur)
		if strings.TrimSpace(b.Selected()) == "" {
			b.MoveTo(b.Cur, false)
		}
	}
	from, to := b.Selection()
	n := len([]rune(mark))
	text := b.Selected()
	line, last := b.Lines[from.Line], b.Lines[to.Line]
	// Three stars are bold and italic: an odd number of them has the single one.
	stars := 0
	for i := from.Col - 1; i >= 0 && line[i] == '*'; i-- {
		stars++
	}
	if from.Col >= n && to.Col+n <= len(last) && string(line[from.Col-n:from.Col]) == mark && string(last[to.Col:to.Col+n]) == mark &&
		(mark != "*" || stars%2 == 1) {
		from.Col -= n
		b.replace(from, Pos{to.Line, to.Col + n}, text)
		b.selectBack(from, 0, text)
		return
	}
	b.replace(from, to, mark+text+mark)
	b.selectBack(from, n, text)
}

// selectBack selects text again, skip characters after from.
func (b *Buffer) selectBack(from Pos, skip int, text string) {
	from.Col += skip
	lines := split(text)
	to := Pos{from.Line + len(lines) - 1, len(lines[len(lines)-1])}
	if len(lines) == 1 {
		to.Col += from.Col
	}
	b.MoveTo(from, false)
	b.MoveTo(to, true)
}
