// Package vt is a terminal emulator: it turns the output of a program into a
// grid of styled cells, without any knowledge of how they are drawn.
package vt

import (
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
)

// Color is the default color (0), a palette index or a 24 bit color.
type Color uint32

const (
	colorIndexed Color = 1 << 24
	colorRGB     Color = 2 << 24
)

func Indexed(i uint8) Color     { return colorIndexed | Color(i) }
func RGB(r, g, b uint8) Color   { return colorRGB | Color(r)<<16 | Color(g)<<8 | Color(b) }
func (c Color) IsDefault() bool { return c == 0 }

// Index returns the palette index of an indexed color.
func (c Color) Index() (uint8, bool) { return uint8(c), c>>24 == 1 }

// RGB returns the components of a 24 bit color.
func (c Color) RGB() (r, g, b uint8) { return uint8(c >> 16), uint8(c >> 8), uint8(c) }

type Attr uint16

const (
	Bold Attr = 1 << iota
	Dim
	Italic
	Underline
	Blink
	Reverse
	Hidden
	Strike
)

type Style struct {
	FG, BG Color
	Attr   Attr
	Link   uint16 // index in the terminal's link table, 0 for none
}

// Cell is one column. A wide character owns the cell it starts in, and is
// followed by a cell of width 0.
type Cell struct {
	Style
	Rune  rune   // 0 for an empty cell
	Extra string // combining characters following Rune
	Width uint8
}

func (c *Cell) Text() string {
	if c.Rune == 0 {
		return " "
	}
	return string(c.Rune) + c.Extra
}

// Line is a row of cells.
type Line struct {
	Cells   []Cell
	Wrapped bool // continues on the next line
	Failed  bool // the prompt of a command that failed
}

func (l *Line) text(from, to int) string {
	var b strings.Builder
	for x := max(from, 0); x < min(to, len(l.Cells)); x++ {
		if c := &l.Cells[x]; c.Width != 0 || c.Rune != 0 {
			b.WriteString(c.Text())
		} else if x == 0 || l.Cells[x-1].Width != 2 {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// end returns where the content of a wrapped line stops. A wide character that
// did not fit leaves a blank last column which is not part of the text.
func (l *Line) end(next *Line) int {
	n := len(l.Cells)
	if n > 1 && l.Cells[n-1].Rune == 0 && l.Cells[n-2].Width != 2 && len(next.Cells) > 0 && next.Cells[0].Width == 2 {
		return n - 1
	}
	return n
}

// Text returns the line without trailing blanks.
func (l *Line) Text() string { return strings.TrimRight(l.text(0, len(l.Cells)), " ") }

var widths = &runewidth.Condition{}

// Width returns how many columns a character takes.
func Width(r rune) int { return runeWidth(r) }

func runeWidth(r rune) int {
	if r < 0x7f {
		return 1
	}
	return widths.RuneWidth(r)
}

const (
	zwj          = '\u200d'
	emojiVariant = '\ufe0f'
)

// joins reports whether r extends the character in c instead of starting a new
// one: combining marks, emoji modifiers, joined sequences and flags.
func joins(c *Cell, r rune) bool {
	if r < 0x300 || c.Rune == 0 {
		return false
	}
	if r == zwj || r >= 0xfe00 && r <= 0xfe0f || unicode.In(r, unicode.Mn, unicode.Me) {
		return true
	}
	if r >= 0x1f3fb && r <= 0x1f3ff && c.Width == 2 {
		return true
	}
	if strings.HasSuffix(c.Extra, string(zwj)) {
		return true
	}
	flag := func(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
	return flag(r) && flag(c.Rune) && c.Extra == ""
}
