package vt

import (
	"fmt"
	"strings"
)

// Dump returns the last n lines with their style, in a form that Write accepts.
// It leaves out full screen programs and the prompt that waits for a command.
func (t *Terminal) Dump(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := append(append([]*Line(nil), t.history...), t.main...)
	if end := t.prompt - t.trimmed; t.atPrompt && end >= 0 && end < len(lines) {
		lines = lines[:end]
	}
	for len(lines) > 0 && lines[len(lines)-1].Text() == "" {
		lines = lines[:len(lines)-1]
	}
	lines = lines[max(0, len(lines)-n):]
	var b strings.Builder
	var style Style
	for i, l := range lines {
		cells := l.Cells
		if l.Wrapped && i+1 < len(lines) {
			cells = cells[:l.end(lines[i+1])]
		} else {
			for len(cells) > 0 && cells[len(cells)-1].Rune == 0 && cells[len(cells)-1].BG == 0 {
				cells = cells[:len(cells)-1]
			}
		}
		for x := range cells {
			c := &cells[x]
			if c.Rune == 0 && x > 0 && cells[x-1].Width == 2 {
				continue
			}
			look := c.Style
			look.Link = 0
			if look != style {
				style = look
				b.WriteString(look.sgr())
			}
			b.WriteString(c.Text())
		}
		if l.Wrapped && i+1 < len(lines) {
			continue
		}
		// A colored background would spill over the next line.
		if style != (Style{}) {
			style = Style{}
			b.WriteString("\x1b[0m")
		}
		b.WriteString("\r\n")
	}
	return b.String()
}

// sgr returns the sequence that selects a style, whatever the current one is.
func (s Style) sgr() string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	for i, code := range []int{1, 2, 3, 4, 5, 7, 8, 9} {
		if s.Attr&(1<<i) != 0 {
			fmt.Fprintf(&b, ";%d", code)
		}
	}
	for _, c := range []struct {
		Color
		base int
	}{{s.FG, 38}, {s.BG, 48}} {
		if i, ok := c.Index(); ok {
			fmt.Fprintf(&b, ";%d;5;%d", c.base, i)
		} else if !c.IsDefault() {
			r, g, bl := c.RGB()
			fmt.Fprintf(&b, ";%d;2;%d;%d;%d", c.base, r, g, bl)
		}
	}
	b.WriteByte('m')
	return b.String()
}
