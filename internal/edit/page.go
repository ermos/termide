package edit

import (
	"strconv"
	"strings"
)

func (b *Buffer) blank(line int) bool {
	return line < 0 || line >= len(b.Lines) || strings.TrimSpace(string(b.Lines[line])) == ""
}

// OpenLine makes sure that what is typed on a blank line is a block of its own,
// which takes blank lines around it.
func (b *Buffer) OpenLine() {
	l := b.Cur.Line
	if b.HasSelection() || !b.blank(l) {
		return
	}
	if !b.blank(l + 1) {
		b.replace(Pos{l, len(b.Lines[l])}, Pos{l, len(b.Lines[l])}, "\n")
	}
	if !b.blank(l - 1) {
		b.replace(Pos{l, 0}, Pos{l, 0}, "\n")
		l++
	}
	b.MoveTo(Pos{l, 0}, false)
}

// SplitBlock ends a paragraph and starts another one.
func (b *Buffer) SplitBlock() {
	if b.blank(b.Cur.Line) && !b.HasSelection() {
		b.Insert("\n")
		return
	}
	from, to := b.Selection()
	line := b.Lines[to.Line]
	for to.Col < len(line) && line[to.Col] == ' ' {
		to.Col++
	}
	b.replace(from, to, "\n\n")
}

// JoinBlock deletes backwards from the start of a block: the empty ones before
// it, then what separates it from the previous one.
func (b *Buffer) JoinBlock() {
	l := b.Cur.Line
	up := l - 1
	for up >= 0 && b.blank(up) {
		up--
	}
	switch {
	case !b.blank(l) && l-up > 3: // an empty block, with the blank line it needs
		b.replace(Pos{l - 2, 0}, Pos{l, 0}, "")
	case up < 0 && l > 0 || b.blank(l) && l-up > 2:
		b.replace(Pos{l - 1, 0}, Pos{l, 0}, "")
	case up >= 0:
		b.replace(Pos{up, len(b.Lines[up])}, Pos{l, 0}, "")
	}
}

// ShiftLines adds spaces at the start of some lines, or removes as many if n is
// negative.
func (b *Buffer) ShiftLines(from, to, n int) {
	cur := b.Cur
	lines := make([]string, 0, to-from+1)
	for l := from; l <= to; l++ {
		s, moved := string(b.Lines[l]), n
		if n < 0 {
			moved = -min(-n, len(s)-len(strings.TrimLeft(s, " \t")))
			s = s[-moved:]
		} else if s != "" {
			s = strings.Repeat(" ", n) + s
		}
		if l == cur.Line {
			cur.Col = max(cur.Col+moved, 0)
		}
		lines = append(lines, s)
	}
	b.replace(Pos{from, 0}, Pos{to, len(b.Lines[to])}, strings.Join(lines, "\n"))
	b.MoveTo(cur, false)
}

// SetLines replaces whole lines. Blank lines keep the new ones apart from those
// around, except between the items of a list or the lines of a quote. It returns
// the line where the text now starts.
func (b *Buffer) SetLines(from, to int, text string) int {
	lines := split(text)
	apart := func(l int, edge []rune) bool {
		if b.blank(l) || strings.TrimSpace(string(edge)) == "" {
			return false
		}
		together := isItem(b.Lines[l]) && isItem(edge) || isQuote(b.Lines[l]) && isQuote(edge)
		return !together
	}
	start := from
	if apart(to+1, lines[len(lines)-1]) {
		text += "\n"
	}
	if apart(from-1, lines[0]) {
		text = "\n" + text
		start++
	}
	b.replace(Pos{from, 0}, Pos{to, len(b.Lines[to])}, text)
	return start
}

func isQuote(line []rune) bool { return strings.HasPrefix(strings.TrimLeft(string(line), " "), ">") }

func isItem(line []rune) bool { return item.FindStringSubmatch(string(line))[2] != "" }

// MoveLines moves some lines before another one, keeping blank lines between
// blocks that need them.
func (b *Buffer) MoveLines(from, to, dest int) {
	if dest >= from && dest <= to+1 {
		return
	}
	block := make([]string, 0, to-from+1)
	for _, l := range b.Lines[from : to+1] {
		block = append(block, string(l))
	}
	item := isItem(b.Lines[from])
	text := func(from, to int) []string {
		var out []string
		for i := from; i < to; i++ {
			out = append(out, string(b.Lines[i]))
		}
		return out
	}
	// join puts parts together with what they need in between.
	join := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			for len(out) > 0 && len(p) > 0 && strings.TrimSpace(out[len(out)-1]) == "" && strings.TrimSpace(p[0]) == "" {
				p = p[1:]
			}
			if len(p) == 0 {
				continue
			}
			if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) != "" && strings.TrimSpace(p[0]) != "" {
				if list := item && isItem([]rune(out[n-1])) && isItem([]rune(p[0])); !list {
					out = append(out, "")
				}
			}
			out = append(out, p...)
		}
		return out
	}
	low, high := min(from, dest), max(to+1, dest)
	// The lines around take part, so that the blank ones next to them count.
	head, tail := text(max(low-1, 0), low), text(high, min(high+1, len(b.Lines)))
	var all []string
	start := 0
	if dest < from {
		top := join(head, block)
		start = len(top) - len(block)
		all = join(top, text(dest, from), tail)
	} else {
		next := text(to+1, dest)
		for len(head) == 0 && len(next) > 1 && strings.TrimSpace(next[0]) == "" {
			next = next[1:] // no blank line at the top of the document
		}
		top := join(join(head, next), block)
		start = len(top) - len(block)
		all = join(top, tail)
	}
	first := max(low-1, 0)
	last := min(high, len(b.Lines)-1)
	b.replace(Pos{first, 0}, Pos{last, len(b.Lines[last])}, strings.Join(all, "\n"))
	b.MoveTo(Pos{first + start, 0}, false)
}

// Renumber counts the items of the numbered list around a line again.
func (b *Buffer) Renumber(line int) {
	number := func(l int) []string {
		if l < 0 || l >= len(b.Lines) {
			return nil
		}
		if m := item.FindStringSubmatch(string(b.Lines[l])); m[3] != "" {
			return m
		}
		return nil
	}
	m := number(line)
	if m == nil {
		return
	}
	first := line
	for prev := number(first - 1); prev != nil && prev[1] == m[1]; prev = number(first - 1) {
		first--
	}
	n, _ := strconv.Atoi(number(first)[3])
	cur := b.Cur
	for l := first; ; l++ {
		k := number(l)
		if k == nil || k[1] != m[1] {
			break
		}
		if want := strconv.Itoa(n + l - first); want != k[3] {
			at := len([]rune(k[1]))
			b.replace(Pos{l, at}, Pos{l, at + len(k[3])}, want)
			if l == cur.Line && cur.Col > at {
				cur.Col += len(want) - len(k[3])
			}
		}
	}
	b.MoveTo(cur, false)
}
