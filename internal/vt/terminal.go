package vt

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// syncTimeout bounds how long a program may hold the display with a
// synchronized update, in case it dies halfway.
const syncTimeout = 150 * time.Millisecond

type cursor struct {
	x, y    int
	pending bool // the last column was written, the next character wraps
	style   Style
	charset [2]byte
	shift   int
	origin  bool
}

type modes struct {
	appCursor, appKeypad, insert, noWrap, hideCursor bool
	focus, paste, alt                                bool
	mouse                                            MouseMode
	mouseSGR                                         bool
	kitty                                            []int // flags stack
	cursorShape                                      int
}

// MouseMode is what a program wants to know about the mouse.
type MouseMode uint8

const (
	MouseOff MouseMode = iota
	MouseClick
	MouseDrag
	MouseMove
)

// Events are called while the terminal is locked and must not call it back.
type Events struct {
	Reply     func([]byte) // bytes to send to the program
	Title     func(string)
	CWD       func(string)
	Bell      func()
	Notify    func(string)
	Clipboard func([]byte)
	Prompt    func()             // the shell is ready for a command
	Command   func(started bool) // a command started or finished
}

// Command is the last command run by a shell with integration.
type Command struct {
	Text    string
	Running bool
	Code    int
	Count   int // number of commands finished so far
	start   int // absolute line of the first output line
	end     int
}

// Terminal is safe for concurrent use.
type Terminal struct {
	mu     sync.Mutex
	ev     Events
	parser parser

	cols, rows int
	main, alt  []*Line
	screen     []*Line
	history    []*Line
	limit      int
	trimmed    int // lines dropped from the start of history
	top, bot   int // scroll region, bot exclusive
	cur        cursor
	saved      [2]cursor
	tabs       []bool
	modes      modes
	lastRune   rune
	links      []string
	syncSince  time.Time
	command    Command
	startMarks bool
	atPrompt   bool // the shell waits for a command
	prompt     int  // absolute line of its prompt
	background [3]uint8
	foreground [3]uint8
}

func New(cols, rows, scrollback int, ev Events) *Terminal {
	t := &Terminal{cols: max(cols, 2), rows: max(rows, 1), limit: scrollback, ev: ev, links: []string{""}}
	t.reset()
	return t
}

// SetColors sets the default colors reported to programs that ask, which many
// use to pick a light or dark theme.
func (t *Terminal) SetColors(fg, bg [3]uint8) {
	t.mu.Lock()
	t.foreground, t.background = fg, bg
	t.mu.Unlock()
}

func (t *Terminal) reset() {
	t.main, t.alt = t.blankScreen(), t.blankScreen()
	t.screen = t.main
	t.history = nil
	t.top, t.bot = 0, t.rows
	t.cur, t.saved, t.modes = cursor{}, [2]cursor{}, modes{}
	t.resetTabs()
}

func (t *Terminal) resetTabs() {
	t.tabs = make([]bool, t.cols)
	for i := 0; i < t.cols; i += 8 {
		t.tabs[i] = true
	}
}

func (t *Terminal) blankLine() *Line {
	l := &Line{Cells: make([]Cell, t.cols)}
	if bg := t.cur.style.BG; bg != 0 {
		for i := range l.Cells {
			l.Cells[i].BG = bg
		}
	}
	return l
}

func (t *Terminal) blankScreen() []*Line {
	s := make([]*Line, t.rows)
	for i := range s {
		s[i] = t.blankLine()
	}
	return s
}

// Write feeds program output to the terminal.
func (t *Terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.parse(p)
	return len(p), nil
}

func (t *Terminal) print(r rune) {
	if r < 0x80 && t.cur.charset[t.cur.shift] == '0' {
		r = lineDrawing(r)
	}
	if prev := t.previous(); prev != nil && joins(prev, r) {
		t.extend(prev, r)
		return
	}
	w := runeWidth(r)
	if w == 0 {
		return
	}
	if t.cur.pending && !t.modes.noWrap || w == 2 && t.cur.x == t.cols-1 {
		if t.modes.noWrap {
			return
		}
		if !t.cur.pending {
			t.erase(t.cur.y, t.cur.x, t.cols)
		}
		t.screen[t.cur.y].Wrapped = true
		t.cur.x = 0
		t.lineFeed()
	}
	l := t.screen[t.cur.y]
	if t.modes.insert {
		copy(l.Cells[min(t.cur.x+w, t.cols):], l.Cells[t.cur.x:])
	}
	t.split(l, t.cur.x)
	t.split(l, t.cur.x+w)
	l.Cells[t.cur.x] = Cell{Style: t.cur.style, Rune: r, Width: uint8(w)}
	if w == 2 {
		l.Cells[t.cur.x+1] = Cell{Style: t.cur.style}
	}
	t.lastRune = r
	t.advance(w)
}

func (t *Terminal) advance(w int) {
	t.cur.x += w
	t.cur.pending = false
	if t.cur.x >= t.cols {
		t.cur.x = t.cols - 1
		t.cur.pending = true
	}
}

// previous returns the character just before the cursor.
func (t *Terminal) previous() *Cell {
	x := t.cur.x - 1
	if t.cur.pending {
		x = t.cur.x
	}
	cells := t.screen[t.cur.y].Cells
	if x > 0 && cells[x].Rune == 0 && cells[x-1].Width == 2 {
		x--
	}
	if x < 0 {
		return nil
	}
	return &cells[x]
}

func (t *Terminal) extend(c *Cell, r rune) {
	if len(c.Extra) > 64 {
		return
	}
	c.Extra += string(r)
	if r == emojiVariant && c.Width == 1 && !t.cur.pending && t.cur.x < t.cols {
		c.Width = 2
		t.screen[t.cur.y].Cells[t.cur.x] = Cell{Style: c.Style}
		t.advance(1)
	}
}

// split blanks a wide character about to be cut in half at column x.
func (t *Terminal) split(l *Line, x int) {
	if x > 0 && x < t.cols && l.Cells[x-1].Width == 2 {
		blank := Cell{Style: Style{BG: t.cur.style.BG}}
		l.Cells[x-1], l.Cells[x] = blank, blank
	}
}

func lineDrawing(r rune) rune {
	const glyphs = "◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·"
	if r < '`' || r > '~' {
		return r
	}
	return []rune(glyphs)[r-'`']
}

func (t *Terminal) charset(inter, b byte) {
	switch inter {
	case '(':
		t.cur.charset[0] = b
	case ')':
		t.cur.charset[1] = b
	case '#':
		if b == '8' {
			for y := range t.screen {
				l := t.screen[y]
				for x := range l.Cells {
					l.Cells[x] = Cell{Rune: 'E', Width: 1}
				}
			}
		}
	}
}

func (t *Terminal) control(b byte) {
	switch b {
	case 0x07:
		if t.ev.Bell != nil {
			t.ev.Bell()
		}
	case 0x08:
		if !t.cur.pending {
			t.cur.x = max(0, t.cur.x-1)
		} else {
			t.cur.x = max(0, t.cur.x-1)
			t.cur.pending = false
		}
	case 0x09:
		t.tab(1)
	case 0x0a, 0x0b, 0x0c:
		t.lineFeed()
	case 0x0d:
		t.cur.x, t.cur.pending = 0, false
	case 0x0e:
		t.cur.shift = 1
	case 0x0f:
		t.cur.shift = 0
	}
}

func (t *Terminal) tab(n int) {
	step := 1
	if n < 0 {
		n, step = -n, -1
	}
	for ; n > 0; n-- {
		x := t.cur.x + step
		for x > 0 && x < t.cols-1 && !t.tabs[x] {
			x += step
		}
		t.cur.x = min(max(x, 0), t.cols-1)
	}
	t.cur.pending = false
}

func (t *Terminal) lineFeed() {
	t.cur.pending = false
	if t.cur.y == t.bot-1 {
		t.scrollUp(1)
	} else if t.cur.y < t.rows-1 {
		t.cur.y++
	}
}

func (t *Terminal) reverseIndex() {
	t.cur.pending = false
	if t.cur.y == t.top {
		t.scrollDown(t.top, 1)
	} else if t.cur.y > 0 {
		t.cur.y--
	}
}

func (t *Terminal) scrollUp(n int) {
	n = min(n, t.bot-t.top)
	if t.top == 0 && !t.modes.alt {
		t.history = append(t.history, t.screen[:n]...)
		t.trim()
	}
	t.deleteLines(t.top, n)
}

func (t *Terminal) trim() {
	// Trimming in batches keeps scrolling cheap.
	if extra := len(t.history) - t.limit; extra > t.limit/10+64 {
		t.history = append([]*Line(nil), t.history[extra:]...)
		t.trimmed += extra
	}
}

func (t *Terminal) deleteLines(at, n int) {
	n = min(n, t.bot-at)
	copy(t.screen[at:t.bot], t.screen[at+n:t.bot])
	for y := t.bot - n; y < t.bot; y++ {
		t.screen[y] = t.blankLine()
	}
}

func (t *Terminal) scrollDown(at, n int) {
	n = min(n, t.bot-at)
	copy(t.screen[at+n:t.bot], t.screen[at:t.bot-n])
	for y := at; y < at+n; y++ {
		t.screen[y] = t.blankLine()
	}
}

func (t *Terminal) erase(y, from, to int) {
	l := t.screen[y]
	from, to = max(from, 0), min(to, t.cols)
	t.split(l, from)
	t.split(l, to)
	for x := from; x < to; x++ {
		l.Cells[x] = Cell{Style: Style{BG: t.cur.style.BG}}
	}
	if to == t.cols {
		l.Wrapped = false
	}
}

func (t *Terminal) moveTo(x, y int) {
	top, bot := 0, t.rows
	if t.cur.origin {
		y += t.top
		top, bot = t.top, t.bot
	}
	t.cur.x = min(max(x, 0), t.cols-1)
	t.cur.y = min(max(y, top), bot-1)
	t.cur.pending = false
}

func (t *Terminal) index() int {
	if t.modes.alt {
		return 1
	}
	return 0
}

func (t *Terminal) saveCursor()    { t.saved[t.index()] = t.cur }
func (t *Terminal) restoreCursor() { t.setCursor(t.saved[t.index()]) }

func (t *Terminal) setCursor(c cursor) {
	c.x, c.y = min(c.x, t.cols-1), min(c.y, t.rows-1)
	t.cur = c
}

func (t *Terminal) reply(format string, args ...any) {
	if t.ev.Reply != nil {
		t.ev.Reply(fmt.Appendf(nil, format, args...))
	}
}

func (t *Terminal) dispatch(b byte) {
	p := &t.parser
	if p.private != 0 || p.inter != 0 {
		t.dispatchPrivate(b)
		return
	}
	n := t.arg(0, 1)
	c := &t.cur
	switch b {
	case '@':
		l := t.screen[c.y]
		t.split(l, c.x)
		n = min(n, t.cols-c.x)
		copy(l.Cells[c.x+n:], l.Cells[c.x:])
		if last := &l.Cells[t.cols-1]; last.Width == 2 {
			*last = Cell{Style: Style{BG: c.style.BG}}
		}
		t.erase(c.y, c.x, c.x+n)
	case 'A':
		top := 0
		if c.y >= t.top {
			top = t.top
		}
		c.y, c.pending = max(c.y-n, top), false
	case 'B', 'e':
		t.down(n)
	case 'C', 'a':
		c.x, c.pending = min(c.x+n, t.cols-1), false
	case 'D':
		c.x, c.pending = max(c.x-n, 0), false
	case 'E':
		t.down(n)
		c.x = 0
	case 'F':
		c.y, c.x, c.pending = max(c.y-n, 0), 0, false
	case 'G', '`':
		c.x, c.pending = min(n, t.cols)-1, false
	case 'H', 'f':
		t.moveTo(t.arg(1, 1)-1, n-1)
	case 'I':
		t.tab(n)
	case 'Z':
		t.tab(-n)
	case 'J':
		t.eraseDisplay(t.arg(0, 0))
	case 'K':
		switch t.arg(0, 0) {
		case 0:
			t.erase(c.y, c.x, t.cols)
		case 1:
			t.erase(c.y, 0, c.x+1)
		case 2:
			t.erase(c.y, 0, t.cols)
		}
		c.pending = false
	case 'L', 'M':
		if c.y >= t.top && c.y < t.bot {
			if b == 'L' {
				t.scrollDown(c.y, n)
			} else {
				t.deleteLines(c.y, n)
			}
			c.x, c.pending = 0, false
		}
	case 'P':
		l := t.screen[c.y]
		n = min(n, t.cols-c.x)
		t.split(l, c.x)
		t.split(l, c.x+n)
		copy(l.Cells[c.x:], l.Cells[c.x+n:])
		t.erase(c.y, t.cols-n, t.cols)
	case 'S':
		t.scrollUp(n)
	case 'T':
		t.scrollDown(t.top, n)
	case 'X':
		t.erase(c.y, c.x, c.x+n)
	case 'b':
		if t.lastRune != 0 {
			for range min(n, t.cols*t.rows) {
				t.print(t.lastRune)
			}
		}
	case 'c':
		t.reply("\x1b[?62;22c")
	case 'd':
		t.moveTo(c.x, n-1)
	case 'g':
		switch t.arg(0, 0) {
		case 0:
			t.tabs[c.x] = false
		case 3:
			clear(t.tabs)
		}
	case 'h', 'l':
		for i := range p.params {
			if p.params[i].value == 4 {
				t.modes.insert = b == 'h'
			}
		}
	case 'm':
		t.sgr()
	case 'n':
		switch t.arg(0, 0) {
		case 5:
			t.reply("\x1b[0n")
		case 6:
			y := c.y
			if c.origin {
				y -= t.top
			}
			t.reply("\x1b[%d;%dR", y+1, c.x+1)
		}
	case 'r':
		top, bot := t.arg(0, 1)-1, min(t.arg(1, t.rows), t.rows)
		if top < bot-1 {
			t.top, t.bot = top, bot
			t.moveTo(0, 0)
		}
	case 's':
		t.saveCursor()
	case 'u':
		t.restoreCursor()
	case 't':
		if t.arg(0, 0) == 18 {
			t.reply("\x1b[8;%d;%dt", t.rows, t.cols)
		}
	}
}

func (t *Terminal) down(n int) {
	bot := t.rows
	if t.cur.y < t.bot {
		bot = t.bot
	}
	t.cur.y, t.cur.pending = min(t.cur.y+n, bot-1), false
}

func (t *Terminal) eraseDisplay(mode int) {
	c := t.cur
	switch mode {
	case 0:
		t.erase(c.y, c.x, t.cols)
		for y := c.y + 1; y < t.rows; y++ {
			t.screen[y] = t.blankLine()
		}
	case 1:
		for y := range c.y {
			t.screen[y] = t.blankLine()
		}
		t.erase(c.y, 0, c.x+1)
	case 2:
		for y := range t.screen {
			t.screen[y] = t.blankLine()
		}
	case 3:
		t.trimmed += len(t.history)
		t.history = nil
	}
	t.cur.pending = false
}

func (t *Terminal) dispatchPrivate(b byte) {
	p := &t.parser
	switch {
	case p.private == '?' && (b == 'h' || b == 'l') && p.inter == 0:
		for i := range p.params {
			t.setMode(p.params[i].value, b == 'h')
		}
	case p.private == '?' && b == 'p' && p.inter == '$':
		t.reply("\x1b[?%d;%d$y", t.arg(0, 0), t.modeState(t.arg(0, 0)))
	case p.private == '?' && b == 'n' && t.arg(0, 0) == 6:
		t.reply("\x1b[?%d;%dR", t.cur.y+1, t.cur.x+1)
	case p.private == '>' && b == 'c':
		t.reply("\x1b[>1;10;0c")
	case p.private == '>' && b == 'q':
		t.reply("\x1bP>|Termide\x1b\\")
	case p.inter == ' ' && b == 'q':
		t.modes.cursorShape = t.arg(0, 0)
	case p.inter == '!' && b == 'p':
		alt := t.modes.alt
		t.modes, t.modes.alt = modes{}, alt
		t.cur.style, t.cur.origin = Style{}, false
		t.top, t.bot = 0, t.rows
	case b == 'u':
		t.kitty(p.private)
	}
}

// kitty implements the progressive keyboard enhancement stack.
func (t *Terminal) kitty(op byte) {
	stack := &t.modes.kitty
	switch op {
	case '?':
		t.reply("\x1b[?%du", t.kittyFlags())
	case '>':
		if len(*stack) < 16 {
			*stack = append(*stack, t.arg(0, 0))
		}
	case '<':
		*stack = (*stack)[:max(0, len(*stack)-t.arg(0, 1))]
	case '=':
		if len(*stack) == 0 {
			*stack = append(*stack, 0)
		}
		(*stack)[len(*stack)-1] = t.arg(0, 0)
	}
}

func (t *Terminal) kittyFlags() int {
	if n := len(t.modes.kitty); n > 0 {
		// Only escape code disambiguation is implemented.
		return t.modes.kitty[n-1] & 1
	}
	return 0
}

func (t *Terminal) setMode(mode int, on bool) {
	mouse := func(m MouseMode) {
		t.modes.mouse = MouseOff
		if on {
			t.modes.mouse = m
		}
	}
	switch mode {
	case 1:
		t.modes.appCursor = on
	case 6:
		t.cur.origin = on
		t.moveTo(0, 0)
	case 7:
		t.modes.noWrap = !on
	case 25:
		t.modes.hideCursor = !on
	case 9, 1000:
		mouse(MouseClick)
	case 1002:
		mouse(MouseDrag)
	case 1003:
		mouse(MouseMove)
	case 1004:
		t.modes.focus = on
	case 1006:
		t.modes.mouseSGR = on
	case 47, 1047:
		t.setAlt(on)
	case 1048:
		if on {
			t.saveCursor()
		} else {
			t.restoreCursor()
		}
	case 1049:
		if on && !t.modes.alt {
			t.saveCursor()
			t.setAlt(true)
			t.eraseDisplay(2)
		} else if !on && t.modes.alt {
			t.setAlt(false)
			t.restoreCursor()
		}
	case 2004:
		t.modes.paste = on
	case 2026:
		t.syncSince = time.Time{}
		if on {
			t.syncSince = time.Now()
		}
	}
}

func (t *Terminal) modeState(mode int) int {
	on, known := map[int]bool{
		1: t.modes.appCursor, 6: t.cur.origin, 7: !t.modes.noWrap, 25: !t.modes.hideCursor,
		1000: t.modes.mouse == MouseClick, 1002: t.modes.mouse == MouseDrag, 1003: t.modes.mouse == MouseMove,
		1004: t.modes.focus, 1006: t.modes.mouseSGR, 1049: t.modes.alt, 2004: t.modes.paste, 2026: !t.syncSince.IsZero(),
	}[mode]
	switch {
	case !known:
		return 0
	case on:
		return 1
	}
	return 2
}

func (t *Terminal) setAlt(on bool) {
	if on == t.modes.alt {
		return
	}
	t.modes.alt = on
	t.screen = t.main
	if on {
		t.screen = t.alt
	}
	t.top, t.bot = 0, t.rows
}

func (t *Terminal) sgr() {
	ps := t.parser.params
	s := &t.cur.style
	if len(ps) == 0 {
		*s = Style{Link: s.Link}
		return
	}
	for i := 0; i < len(ps); i++ {
		v := max(ps[i].value, 0)
		switch {
		case ps[i].sub:
			// leftover of a style with sub parameters we do not support
		case v == 0:
			*s = Style{Link: s.Link}
		case v == 1:
			s.Attr |= Bold
		case v == 2:
			s.Attr |= Dim
		case v == 3:
			s.Attr |= Italic
		case v == 4 || v == 21:
			s.Attr |= Underline
			if i+1 < len(ps) && ps[i+1].sub && ps[i+1].value == 0 {
				s.Attr &^= Underline
			}
		case v == 5 || v == 6:
			s.Attr |= Blink
		case v == 7:
			s.Attr |= Reverse
		case v == 8:
			s.Attr |= Hidden
		case v == 9:
			s.Attr |= Strike
		case v == 22:
			s.Attr &^= Bold | Dim
		case v == 23:
			s.Attr &^= Italic
		case v == 24:
			s.Attr &^= Underline
		case v == 25:
			s.Attr &^= Blink
		case v == 27:
			s.Attr &^= Reverse
		case v == 28:
			s.Attr &^= Hidden
		case v == 29:
			s.Attr &^= Strike
		case v >= 30 && v <= 37:
			s.FG = Indexed(uint8(v - 30))
		case v == 39:
			s.FG = 0
		case v >= 40 && v <= 47:
			s.BG = Indexed(uint8(v - 40))
		case v == 49:
			s.BG = 0
		case v >= 90 && v <= 97:
			s.FG = Indexed(uint8(v - 82))
		case v >= 100 && v <= 107:
			s.BG = Indexed(uint8(v - 92))
		case v == 38 || v == 48 || v == 58:
			c, used, ok := extendedColor(ps[i+1:])
			i += used
			if ok && v == 38 {
				s.FG = c
			} else if ok && v == 48 {
				s.BG = c
			}
		}
	}
}

// extendedColor reads 5;n or 2;r;g;b, also written 2::r:g:b.
func extendedColor(ps []param) (c Color, used int, ok bool) {
	if len(ps) == 0 {
		return 0, 0, false
	}
	at := func(i int) uint8 { return uint8(min(max(ps[i].value, 0), 255)) }
	switch ps[0].value {
	case 5:
		if len(ps) > 1 {
			return Indexed(at(1)), 2, true
		}
	case 2:
		first := 1
		if ps[0].sub {
			n := 1
			for n < len(ps) && ps[n].sub {
				n++
			}
			if n >= 5 {
				first = 2 // a color space precedes the components
			}
		}
		if len(ps) >= first+3 {
			return RGB(at(first), at(first+1), at(first+2)), first + 3, true
		}
	}
	return 0, len(ps), false
}

// Resize changes the size of the screen and rewraps the lines of the main one.
func (t *Terminal) Resize(cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cols, rows = max(cols, 2), max(rows, 1)
	if cols == t.cols && rows == t.rows {
		return
	}
	mainCursor := &t.cur
	if t.modes.alt {
		mainCursor = &t.saved[0]
	}
	oldCols := t.cols
	t.cols, t.rows = cols, rows

	lines := append(append([]*Line(nil), t.history...), t.main...)
	at := len(t.history) + mainCursor.y
	if cols != oldCols {
		var moved []int
		lines, at, moved = t.reflow(lines, at, mainCursor)
		if i := t.command.start - t.trimmed; i >= 0 && i < len(moved) {
			t.command.start = t.trimmed + moved[i]
		}
		if i := t.command.end + 1 - t.trimmed; i >= 0 && i < len(moved) {
			t.command.end = t.trimmed + moved[i] - 1
		}
		if i := t.prompt - t.trimmed; i >= 0 && i < len(moved) {
			t.prompt = t.trimmed + moved[i]
		}
	}
	// Blank lines below the cursor are dropped first when the screen shrinks.
	for len(lines) > at+1 && len(lines) > rows && lines[len(lines)-1].Text() == "" {
		lines = lines[:len(lines)-1]
	}
	cut := max(0, len(lines)-rows)
	cut = min(cut, at)
	t.history = append([]*Line(nil), lines[:cut]...)
	t.main = lines[cut:]
	if len(t.main) > rows {
		t.main = t.main[:rows]
	}
	for len(t.main) < rows {
		t.main = append(t.main, &Line{Cells: make([]Cell, cols)})
	}
	mainCursor.y = min(max(at-cut, 0), rows-1)
	mainCursor.x = min(mainCursor.x, cols-1)

	alt := make([]*Line, rows)
	for y := range alt {
		alt[y] = &Line{Cells: make([]Cell, cols)}
		if y < len(t.alt) {
			copy(alt[y].Cells, t.alt[y].Cells)
		}
	}
	t.alt = alt
	t.screen = t.main
	if t.modes.alt {
		t.screen = t.alt
		t.setCursor(t.cur)
	}
	t.cur.pending = false
	t.top, t.bot = 0, rows
	t.resetTabs()
	t.trim()
}

// reflow rewraps lines to the current width. It returns where the cursor line
// and every other line went.
func (t *Terminal) reflow(lines []*Line, at int, c *cursor) ([]*Line, int, []int) {
	var out []*Line
	moved := make([]int, 0, len(lines))
	newAt := 0
	for i := 0; i < len(lines); {
		// Gather a logical line, keeping track of the cursor inside it.
		first := lines[i]
		var cells []Cell
		curOffset := -1
		for {
			l := lines[i]
			moved = append(moved, len(out)+len(cells)/t.cols)
			if i == at {
				curOffset = len(cells) + c.x
			}
			i++
			if !l.Wrapped || i == len(lines) {
				cells = append(cells, l.Cells...)
				break
			}
			cells = append(cells, l.Cells[:l.end(lines[i])]...)
		}
		n := len(cells)
		for n > 0 && cells[n-1].Rune == 0 && cells[n-1].BG == 0 && (n < 2 || cells[n-2].Width != 2) {
			n--
		}
		cells = cells[:n]
		start := len(out)
		for from := 0; ; {
			to := min(from+t.cols, n)
			if to < n && to > from && cells[to-1].Width == 2 {
				to-- // do not cut a wide character in half
			}
			l := &Line{Cells: make([]Cell, t.cols), Wrapped: to < n}
			copy(l.Cells, cells[from:to])
			if curOffset >= from && (curOffset < to || to >= n) {
				newAt = len(out)
				c.x = min(curOffset-from, t.cols-1)
			}
			out = append(out, l)
			if from = to; from >= n {
				break
			}
		}
		out[start].Failed = first.Failed
	}
	return out, newAt, moved
}

/* Access for the user interface */

// Frame describes the visible part of a terminal.
type Frame struct {
	Cols, Rows   int
	History      int // lines above the screen
	Top          int // absolute number of the first visible line
	CursorX      int
	CursorY      int // relative to Top, may be outside the view
	ShowCursor   bool
	CursorShape  int
	Alt          bool
	Mouse        MouseMode
	Synchronized bool // an update is in progress, keep showing the last frame
}

// View calls row for each visible line, offset lines back in the history. Rows
// must not be retained after the call.
func (t *Terminal) View(offset int, row func(y, abs int, l *Line)) Frame {
	t.mu.Lock()
	defer t.mu.Unlock()
	hist := len(t.history)
	if t.modes.alt {
		hist = 0
	}
	offset = min(max(offset, 0), hist)
	f := Frame{
		Cols: t.cols, Rows: t.rows, History: hist, Top: t.trimmed + len(t.history) - offset,
		CursorX: t.cur.x, CursorY: t.cur.y + offset, ShowCursor: !t.modes.hideCursor,
		CursorShape: t.modes.cursorShape, Alt: t.modes.alt, Mouse: t.modes.mouse,
		Synchronized: !t.syncSince.IsZero() && time.Since(t.syncSince) < syncTimeout,
	}
	if f.Synchronized || row == nil {
		return f
	}
	for y := range t.rows {
		if i := hist - offset + y; i < hist {
			row(y, f.Top+y, t.history[i])
		} else {
			row(y, f.Top+y, t.screen[i-hist])
		}
	}
	return f
}

// line returns a line by absolute number.
func (t *Terminal) line(abs int) *Line {
	i := abs - t.trimmed
	if i < 0 {
		return nil
	}
	if i < len(t.history) {
		return t.history[i]
	}
	if i -= len(t.history); i < len(t.screen) {
		return t.screen[i]
	}
	return nil
}

// Pos is a cell, with Y an absolute line number that stays valid as the
// terminal scrolls.
type Pos struct{ X, Y int }

func (p Pos) Before(q Pos) bool { return p.Y < q.Y || p.Y == q.Y && p.X < q.X }

// Range returns the text between two cells, both included.
func (t *Terminal) Range(from, to Pos) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rangeText(from, to)
}

func (t *Terminal) rangeText(from, to Pos) string {
	var b strings.Builder
	for y := max(from.Y, t.trimmed); y <= to.Y; y++ {
		l := t.line(y)
		if l == nil {
			break
		}
		x0, x1 := 0, len(l.Cells)
		if y == from.Y {
			x0 = from.X
		}
		if y == to.Y {
			x1 = min(to.X+1, x1)
		}
		if next := t.line(y + 1); l.Wrapped && y != to.Y && next != nil {
			b.WriteString(l.text(x0, min(x1, l.end(next))))
			continue
		}
		s := l.text(x0, x1)
		b.WriteString(strings.TrimRight(s, " "))
		if y != to.Y {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// LineText returns a line with its absolute number, for searches and links.
func (t *Terminal) LineText(abs int) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.line(abs)
	if l == nil {
		return "", false
	}
	return l.text(0, len(l.Cells)), true
}

// Word returns the bounds of the word at p.
func (t *Terminal) Word(p Pos) (Pos, Pos) {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.line(p.Y)
	if l == nil || p.X >= len(l.Cells) {
		return p, p
	}
	word := func(x int) bool {
		c := &l.Cells[x]
		return c.Rune != 0 && !strings.ContainsRune(" \t\"'`()[]{}<>|,;│", c.Rune) || c.Rune == 0 && x > 0 && l.Cells[x-1].Width == 2
	}
	from, to := p.X, p.X
	if !word(p.X) {
		return p, p
	}
	for from > 0 && word(from-1) {
		from--
	}
	for to < len(l.Cells)-1 && word(to+1) {
		to++
	}
	return Pos{from, p.Y}, Pos{to, p.Y}
}

// Link returns the hyperlink set by the program at p.
func (t *Terminal) Link(p Pos) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if l := t.line(p.Y); l != nil && p.X < len(l.Cells) {
		return t.links[l.Cells[p.X].Link]
	}
	return ""
}

// Tail returns the last n lines that are not blank, history included.
func (t *Terminal) Tail(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := t.trimmed + len(t.history) + len(t.screen) - 1
	for end >= t.trimmed && t.line(end).Text() == "" {
		end--
	}
	if end < t.trimmed {
		return ""
	}
	return t.rangeText(Pos{0, max(t.trimmed, end-n+1)}, Pos{t.cols, end})
}

// Search returns the position of every match, ignoring case.
func (t *Terminal) Search(query string) []Pos {
	if query == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	query = strings.ToLower(query)
	var out []Pos
	for y := t.trimmed; ; y++ {
		l := t.line(y)
		if l == nil {
			return out
		}
		text := strings.ToLower(l.text(0, len(l.Cells)))
		for from := 0; ; {
			i := strings.Index(text[from:], query)
			if i < 0 {
				break
			}
			from += i
			out = append(out, Pos{widths.StringWidth(text[:from]), y})
			from += len(query)
		}
	}
}

// Clear drops the history and everything above the cursor line.
func (t *Terminal) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.modes.alt {
		return
	}
	t.trimmed += len(t.history) + t.cur.y
	t.history = nil
	t.screen = append(t.screen[:0:0], t.screen[t.cur.y:]...)
	for len(t.screen) < t.rows {
		t.screen = append(t.screen, t.blankLine())
	}
	t.main = t.screen
	t.cur.y = 0
}

// StartsCommands reports whether the shell marks the start of commands. Those
// that do not report a first command that never existed.
func (t *Terminal) StartsCommands() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.startMarks
}

func (t *Terminal) LastCommand() Command {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.command
}

// CommandOutput returns at most n trailing lines of the last command's output.
func (t *Terminal) CommandOutput(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := t.command.end
	if t.command.Running {
		end = t.trimmed + len(t.history) + t.cur.y
	}
	return strings.TrimSpace(t.rangeText(Pos{0, max(t.command.start, end-n+1)}, Pos{t.cols, end}))
}
