package ui

import (
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/vt"
)

// resizeDelay groups the sizes gone through while the user drags a border, as
// shells redraw their prompt each time.
const resizeDelay = 70 * time.Millisecond

type selection struct {
	on       bool
	from, to vt.Pos
	mode     int // 1 characters, 2 words, 3 lines
	start    vt.Pos
}

func (s selection) bounds() (vt.Pos, vt.Pos) {
	if s.to.Before(s.from) {
		return s.to, s.from
	}
	return s.from, s.to
}

// paneView is what the interface remembers about a window.
type paneView struct {
	shown    [4]float32 // animated position
	born     time.Time
	placed   bool
	content  rect
	cols     int
	rows     int
	want     image.Point
	wantAt   time.Time
	bufs     [2]*op.Ops
	buf      int
	call     op.CallOp
	anchor   int // first visible line when scrolled back, or -1
	scroll   float32
	sel      selection
	button   int // mouse button held in a program that tracks it
	lastCell image.Point
	find     *field
	matches  []vt.Pos
	match    int
	link     link
}

type link struct {
	line, from, to int
	target         string
	row            int // line number in the file
}

func (u *UI) paneView(id string) *paneView {
	pv := u.panes[id]
	if pv == nil {
		pv = &paneView{bufs: [2]*op.Ops{new(op.Ops), new(op.Ops)}, anchor: -1, born: u.now, button: vt.MouseNone}
		u.panes[id] = pv
	}
	return pv
}

func (u *UI) fitTerminal(p *core.Pane, pv *paneView, cols, rows int) {
	size := image.Pt(max(cols, 2), max(rows, 1))
	if size == image.Pt(pv.cols, pv.rows) {
		pv.want = size
		return
	}
	if pv.want != size {
		pv.want, pv.wantAt = size, u.now
	}
	if wait := resizeDelay - u.now.Sub(pv.wantAt); pv.cols > 0 && wait > 0 {
		u.after(wait)
		return
	}
	if size.X != pv.cols {
		pv.sel.on, pv.anchor, pv.matches = false, -1, nil
	}
	pv.cols, pv.rows = size.X, size.Y
	if p.Session != nil {
		p.Session.Resize(size.X, size.Y)
	} else {
		p.Screen.Resize(size.X, size.Y)
	}
}

func (u *UI) drawTerminal(p *core.Pane, pv *paneView, r rect, focused bool) {
	g := u.grid(float32(u.core.Config.FontSize))
	pad := u.dp(8)
	inner := rect{Min: r.Min.Add(image.Pt(pad, u.dp(2))), Max: r.Max.Sub(image.Pt(pad, u.dp(4)))}
	pv.content = inner
	u.fitTerminal(p, pv, inner.Dx()/g.w, inner.Dy()/g.h)

	offset := 0
	if pv.anchor >= 0 {
		now := p.Screen.View(0, nil)
		if offset = now.Top - pv.anchor; offset <= 0 || now.Alt {
			offset, pv.anchor = 0, -1
		}
	}
	// Drawn apart, so that a frame can be shown again while the program is in
	// the middle of an update.
	next := pv.bufs[1-pv.buf]
	next.Reset()
	window := u.ops
	u.ops = next
	macro := op.Record(next)
	painter := rowPainter{u: u, g: g, at: inner.Min, pv: pv}
	f := p.Screen.View(offset, painter.row)
	call := macro.Stop()
	u.ops = window
	if f.Synchronized {
		u.after(20 * time.Millisecond)
	} else {
		pv.buf, pv.call = 1-pv.buf, call
	}
	u.within(r, func() {
		pv.call.Add(u.ops)
		if f.ShowCursor && f.CursorY < f.Rows && !f.Synchronized {
			u.drawCursor(p, g, inner.Min, f, focused && u.core.Focused && u.input == nil && u.overlay == nil)
		}
	})
	if pv.anchor >= 0 {
		u.thumb(r, f.History-offset, f.Rows, f.History+f.Rows)
	}
	u.terminalMouse(p, pv, r, g, f)
}

// rowPainter draws the lines of an emulator.
type rowPainter struct {
	u  *UI
	g  grid
	at image.Point
	pv *paneView // nil for previews
}

func (rp rowPainter) colors(c *vt.Cell) (fg, bg rgba) {
	t := rp.u.t
	fg, bg = t.color(c.FG, t.text), t.color(c.BG, t.term)
	if c.Attr&vt.Reverse != 0 {
		fg, bg = bg, fg
	}
	if c.Attr&vt.Dim != 0 {
		fg = mix(fg, bg, 0.42)
	}
	return fg, bg
}

func (rp rowPainter) row(y, abs int, l *vt.Line) {
	u, g := rp.u, rp.g
	top := rp.at.Y + y*g.h
	left := func(x int) int { return rp.at.X + x*g.w }
	cells := l.Cells

	for x := 0; x < len(cells); {
		_, bg := rp.colors(&cells[x])
		n := x + 1
		for ; n < len(cells); n++ {
			if _, b := rp.colors(&cells[n]); b != bg {
				break
			}
		}
		if bg != u.t.term {
			u.fill(image.Rect(left(x), top, left(n), top+g.h), bg)
		}
		x = n
	}
	if rp.pv != nil {
		rp.marks(top, abs, l, len(cells))
	}
	for x := 0; x < len(cells); {
		c := &cells[x]
		if c.Rune == 0 || c.Attr&vt.Hidden != 0 {
			x++
			continue
		}
		fg, _ := rp.colors(c)
		n := x + max(1, int(c.Width))
		switch {
		case special(c.Rune):
			drawBox(u.ops, c.Rune, image.Rect(left(x), top, left(x+1), top+g.h), fg)
		case c.Rune == ' ':
			for n < len(cells) && cells[n].Rune == ' ' && cells[n].Style == c.Style {
				n++
			}
		case c.Width != 1 || c.Extra != "":
			u.f.word(wordKey{cellFace(c), g.px, g.w, c.Width, c.Text()}).draw(u.ops, left(x), top+g.bl, fg)
		default:
			for n < len(cells) && n-x < 24 && plain(&cells[n]) && cells[n].Style == c.Style {
				n++
			}
			text := make([]rune, 0, 24)
			for i := x; i < n; i++ {
				text = append(text, cells[i].Rune)
			}
			u.f.word(wordKey{cellFace(c), g.px, g.w, uint8(n - x), string(text)}).draw(u.ops, left(x), top+g.bl, fg)
		}
		line := max(1, g.h/16)
		if c.Attr&vt.Underline != 0 {
			u.fill(image.Rect(left(x), top+g.bl+line, left(n), top+g.bl+2*line), fg)
		} else if c.Link != 0 {
			u.fill(image.Rect(left(x), top+g.bl+line, left(n), top+g.bl+2*line), alpha(fg, 0.35))
		}
		if c.Attr&vt.Strike != 0 {
			u.fill(image.Rect(left(x), top+g.h/2, left(n), top+g.h/2+line), fg)
		}
		x = n
	}
}

func plain(c *vt.Cell) bool {
	return c.Rune > ' ' && c.Width == 1 && c.Extra == "" && !special(c.Rune)
}

func cellFace(c *vt.Cell) face {
	f := mono
	if c.Attr&vt.Bold != 0 {
		f = monoBold
	}
	if c.Attr&vt.Italic != 0 {
		f += 2
	}
	return f
}

// marks draws the selection, matches, link and failures of a line.
func (rp rowPainter) marks(top, abs int, l *vt.Line, cols int) {
	u, g, pv := rp.u, rp.g, rp.pv
	span := func(x0, x1 int, c rgba) {
		u.fill(image.Rect(rp.at.X+x0*g.w, top, rp.at.X+x1*g.w, top+g.h), c)
	}
	if l.Failed {
		u.fill(image.Rect(rp.at.X-u.dp(6), top+u.dp(2), rp.at.X-u.dp(4), top+g.h-u.dp(2)), u.t.failed)
	}
	if from, to := pv.sel.bounds(); pv.sel.on && abs >= from.Y && abs <= to.Y {
		x0, x1 := 0, cols
		if abs == from.Y {
			x0 = from.X
		}
		if abs == to.Y {
			x1 = min(to.X+1, cols)
		}
		span(x0, x1, u.t.selection)
	}
	if pv.find != nil {
		n := len([]rune(pv.find.text()))
		for i, m := range pv.matches {
			if m.Y == abs {
				c := alpha(u.t.attention, 0.3)
				if i == pv.match {
					c = alpha(u.t.attention, 0.65)
				}
				span(m.X, m.X+n, c)
			}
		}
	}
	if pv.link.target != "" && pv.link.line == abs {
		y := top + g.bl + max(1, g.h/16)
		u.fill(image.Rect(rp.at.X+pv.link.from*g.w, y, rp.at.X+pv.link.to*g.w, y+max(1, g.h/14)), u.t.accent)
	}
}

func (u *UI) drawCursor(p *core.Pane, g grid, at image.Point, f vt.Frame, active bool) {
	x, y := at.X+f.CursorX*g.w, at.Y+f.CursorY*g.h
	r := image.Rect(x, y, x+g.w, y+g.h)
	c := u.t.accent
	switch {
	case !active:
		w := max(1, u.dp(1))
		u.fill(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w), u.t.faint)
		u.fill(image.Rect(r.Min.X, r.Max.Y-w, r.Max.X, r.Max.Y), u.t.faint)
		u.fill(image.Rect(r.Min.X, r.Min.Y, r.Min.X+w, r.Max.Y), u.t.faint)
		u.fill(image.Rect(r.Max.X-w, r.Min.Y, r.Max.X, r.Max.Y), u.t.faint)
	case f.CursorShape == 5 || f.CursorShape == 6:
		u.fill(image.Rect(x, y, x+max(2, u.dp(2)), y+g.h), c)
	case f.CursorShape == 3 || f.CursorShape == 4:
		u.fill(image.Rect(x, y+g.h-u.dp(2), x+g.w, y+g.h), c)
	default:
		u.fill(r, c)
		if text, ok := p.Screen.LineText(f.Top + f.CursorY); ok {
			line := []rune(text)
			if i := position(line, f.CursorX); i < len(line) && line[i] > ' ' && vt.Width(line[i]) == 1 {
				u.cells(g, x, y, 0, line[i:i+1], mono, u.t.term)
			}
		}
	}
	if u.composing && active {
		w := column([]rune(u.typed), len([]rune(u.typed)))
		u.fill(image.Rect(x, y, x+w*g.w, y+g.h), u.t.raised)
		u.cells(g, x, y, 0, []rune(u.typed), mono, u.t.text)
		u.fill(image.Rect(x, y+g.h-u.dp(1), x+w*g.w, y+g.h), c)
	}
}

// preview draws the end of a terminal in a small font.
func (u *UI) preview(p *core.Pane, r rect, size float32) {
	g := u.grid(size)
	rows := r.Dy() / g.h
	u.within(r, func() {
		// Show the lines around the cursor rather than an empty bottom.
		f := p.Screen.View(0, nil)
		last := f.Rows
		if !f.Alt {
			last = min(f.Rows, max(f.CursorY+1, rows))
		}
		first := max(0, last-rows)
		painter := rowPainter{u: u, g: g, at: image.Pt(r.Min.X, r.Min.Y-first*g.h)}
		p.Screen.View(0, func(y, abs int, l *vt.Line) {
			if y >= first && y < first+rows {
				painter.row(y, abs, l)
			}
		})
	})
}

/* Mouse */

func (u *UI) terminalMouse(p *core.Pane, pv *paneView, r rect, g grid, f vt.Frame) {
	cell := func(e pointer.Event) (x, y int, inside bool) {
		q := e.Position.Round().Sub(pv.content.Min)
		x, y = floorDiv(q.X, g.w), floorDiv(q.Y, g.h)
		inside = x >= 0 && y >= 0 && x < f.Cols && y < f.Rows
		return min(max(x, 0), f.Cols-1), min(max(y, 0), f.Rows-1), inside
	}
	report := func(a vt.MouseAction, button int, e pointer.Event) bool {
		if f.Mouse == vt.MouseOff || e.Modifiers.Contain(key.ModShift) || pv.anchor >= 0 {
			return false
		}
		x, y, _ := cell(e)
		if a == vt.MouseMotion {
			if pv.lastCell == image.Pt(x, y) {
				return true
			}
			pv.lastCell = image.Pt(x, y)
		}
		if p.Session != nil {
			p.Session.Write(p.Screen.EncodeMouse(a, button, x, y, modsOf(e.Modifiers)))
		}
		return true
	}
	h := hit{r: r, id: "term:" + p.ID, cursor: pointer.CursorText}
	if pv.link.target != "" {
		h.cursor = pointer.CursorPointer
	}
	h.press = func(e pointer.Event, clicks int) {
		u.focusPane(p.ID)
		x, y, _ := cell(e)
		at := vt.Pos{X: x, Y: f.Top + y}
		if e.Modifiers.Contain(key.ModCommand) {
			if l := u.linkAt(p, at); l.target != "" {
				u.follow(l)
				return
			}
		}
		button := vt.MouseLeft
		if e.Buttons.Contain(pointer.ButtonTertiary) {
			button = vt.MouseMiddle
		} else if e.Buttons.Contain(pointer.ButtonSecondary) {
			button = vt.MouseRight
		}
		if report(vt.MousePress, button, e) {
			pv.button, pv.sel.on = button, false
			return
		}
		if e.Modifiers.Contain(key.ModShift) && pv.sel.on {
			pv.sel.to = at
			return
		}
		pv.sel = selection{on: clicks > 1, from: at, to: at, start: at, mode: min(clicks, 3)}
		u.extend(p, pv, at)
	}
	h.menu = func(e pointer.Event) {
		if f.Mouse != vt.MouseOff && !e.Modifiers.Contain(key.ModShift) {
			h.press(e, 1)
			u.captured = &h
			return
		}
		u.focusPane(p.ID)
		u.terminalMenu(p, pv)
	}
	h.drag = func(e pointer.Event) {
		if pv.button != vt.MouseNone {
			report(vt.MouseMotion, pv.button, e)
			return
		}
		x, y, _ := cell(e)
		if over := e.Position.Round().Y; over < r.Min.Y {
			u.scrollBy(p, pv, 1)
		} else if over > r.Max.Y {
			u.scrollBy(p, pv, -1)
		}
		pv.sel.on = true
		u.extend(p, pv, vt.Pos{X: x, Y: f.Top + y})
	}
	h.release = func(e pointer.Event) {
		if pv.button != vt.MouseNone {
			report(vt.MouseRelease, pv.button, e)
			pv.button = vt.MouseNone
		}
	}
	h.move = func(e pointer.Event) {
		x, y, inside := cell(e)
		pv.link = link{}
		if inside && e.Modifiers.Contain(key.ModCommand) {
			pv.link = u.linkAt(p, vt.Pos{X: x, Y: f.Top + y})
		}
		report(vt.MouseMotion, vt.MouseNone, e)
		u.redraw()
	}
	h.scroll = func(e pointer.Event) {
		pv.scroll += e.Scroll.Y / float32(g.h)
		lines := int(pv.scroll)
		pv.scroll -= float32(lines)
		if lines == 0 {
			return
		}
		button, k := vt.MouseWheelDwn, vt.KeyDown
		if lines < 0 {
			button, k = vt.MouseWheelUp, vt.KeyUp
		}
		n := min(max(lines, -lines), 20)
		switch {
		case report(vt.MousePress, button, e):
			for range n - 1 {
				report(vt.MousePress, button, e)
			}
		case f.Alt:
			// Pagers without mouse support scroll with the arrows.
			if p.Session != nil {
				p.Session.Write(strings.Repeat(p.Screen.EncodeKey(k, 0), n))
			}
		default:
			u.scrollBy(p, pv, -lines)
		}
	}
	u.hit(h)
}

func floorDiv(a, b int) int {
	if a < 0 {
		return -((-a + b - 1) / b)
	}
	return a / b
}

// scrollBy moves the view n lines back in the history.
func (u *UI) scrollBy(p *core.Pane, pv *paneView, n int) {
	now := p.Screen.View(0, nil)
	top := now.Top
	if pv.anchor >= 0 {
		top = pv.anchor
	}
	top = max(top-n, now.Top-now.History)
	if pv.anchor = top; top >= now.Top {
		pv.anchor = -1
	}
	u.redraw()
}

func (u *UI) extend(p *core.Pane, pv *paneView, at vt.Pos) {
	s := &pv.sel
	s.from, s.to = s.start, at
	if at.Before(s.start) {
		s.from, s.to = at, s.start
	}
	switch s.mode {
	case 2:
		s.from, _ = p.Screen.Word(s.from)
		_, s.to = p.Screen.Word(s.to)
	case 3:
		s.from.X, s.to.X = 0, 1<<20
	}
}

func (u *UI) selected(p *core.Pane) string {
	pv := u.panes[p.ID]
	if pv == nil || !pv.sel.on || p.Screen == nil {
		return ""
	}
	return p.Screen.Range(pv.sel.bounds())
}

var (
	urlPattern  = regexp.MustCompile(`https?://[^\s"'<>\x60│]+`)
	pathPattern = regexp.MustCompile(`(~/|\.{1,2}/|/)?[\w@.+-]+(/[\w@.+-]+)*(:\d+)?`)
)

func (u *UI) linkAt(p *core.Pane, at vt.Pos) link {
	if uri := p.Screen.Link(at); uri != "" {
		return link{line: at.Y, from: at.X, to: at.X + 1, target: uri}
	}
	text, ok := p.Screen.LineText(at.Y)
	if !ok {
		return link{}
	}
	cols := func(bytes int) int { r := []rune(text[:bytes]); return column(r, len(r)) }
	for _, m := range urlPattern.FindAllStringIndex(text, -1) {
		target := strings.TrimRight(text[m[0]:m[1]], ".,;:)]}")
		if from, to := cols(m[0]), cols(m[0]+len(target)); at.X >= from && at.X < to {
			return link{line: at.Y, from: from, to: to, target: target}
		}
	}
	for _, m := range pathPattern.FindAllStringIndex(text, -1) {
		from, to := cols(m[0]), cols(m[1])
		if at.X < from || at.X >= to {
			continue
		}
		path, row := text[m[0]:m[1]], 0
		if i := strings.LastIndexByte(path, ':'); i > 0 {
			row, _ = strconv.Atoi(path[i+1:])
			path = path[:i]
		}
		if rest, ok := strings.CutPrefix(path, "~/"); ok {
			path = filepath.Join(u.core.Home, rest)
		} else if !filepath.IsAbs(path) {
			path = filepath.Join(p.CWD, path)
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return link{line: at.Y, from: from, to: to, target: path, row: row}
		}
	}
	return link{}
}

func (u *UI) follow(l link) {
	if filepath.IsAbs(l.target) {
		u.openFile(l.target, l.row)
		return
	}
	// A program decides what a link points to, so only the web is allowed.
	if strings.HasPrefix(l.target, "http://") || strings.HasPrefix(l.target, "https://") {
		openExternal(l.target)
	} else {
		u.say("This link is not a web address: " + l.target)
	}
}

/* Search */

func (u *UI) openFind() {
	p := u.core.FocusedPane()
	if p == nil {
		return
	}
	if p.Kind == core.Editor {
		u.editorFind(p)
		return
	}
	pv := u.paneView(p.ID)
	if pv.find == nil {
		pv.find = newField("Find")
	}
	pv.find.buf.SelectAll()
	u.input = pv.find
}

func (u *UI) updateFind(p *core.Pane, pv *paneView) {
	pv.matches = p.Screen.Search(pv.find.text())
	pv.match = len(pv.matches) - 1
	u.showMatch(p, pv)
}

func (u *UI) nextMatch(p *core.Pane, pv *paneView, step int) {
	if n := len(pv.matches); n > 0 {
		pv.match = (pv.match + step + n) % n
		u.showMatch(p, pv)
	}
}

func (u *UI) showMatch(p *core.Pane, pv *paneView) {
	if pv.match < 0 || pv.match >= len(pv.matches) {
		return
	}
	now := p.Screen.View(0, nil)
	y := pv.matches[pv.match].Y
	if y >= now.Top {
		pv.anchor = -1
	} else if pv.anchor < 0 || y < pv.anchor || y >= pv.anchor+now.Rows {
		pv.anchor = max(y-now.Rows/2, now.Top-now.History)
	}
}

func (u *UI) drawFind(r rect, f *field, status string, next func(step int), done func()) {
	w := min(u.dp(300), r.Dx()-u.dp(16))
	box := image.Rect(r.Max.X-w-u.dp(8), r.Min.Y+u.dp(6), r.Max.X-u.dp(8), r.Min.Y+u.dp(38))
	u.shadow(box, 8)
	u.round(box, 8, u.t.raised)
	u.outline(box, 8, 1, u.t.border)
	u.hit(hit{r: box, id: "find"})
	sw := u.width(status, 11, sans)
	u.drawField(f, image.Rect(box.Min.X+u.dp(10), box.Min.Y+u.dp(5), box.Max.X-sw-u.dp(44), box.Max.Y-u.dp(5)), 12.5)
	y := box.Min.Y + box.Dy()/2
	u.str(box.Max.X-sw-u.dp(36), y, status, 11, sans, u.t.dim, 0)
	u.iconButton("find-close", iconClose, image.Rect(box.Max.X-u.dp(28), y-u.dp(10), box.Max.X-u.dp(8), y+u.dp(10)), "Close (Esc)", done)
	f.enter = func(shift bool) {
		if shift {
			next(1)
		} else {
			next(-1)
		}
	}
	f.escape = done
}

/* Keyboard */

func modsOf(m key.Modifiers) vt.Mod {
	var out vt.Mod
	if m.Contain(key.ModShift) {
		out |= vt.Shift
	}
	if m.Contain(key.ModAlt) {
		out |= vt.Alt
	}
	if m.Contain(key.ModCtrl) {
		out |= vt.Ctrl
	}
	return out
}

var termKeys = map[key.Name]vt.Key{
	key.NameUpArrow: vt.KeyUp, key.NameDownArrow: vt.KeyDown, key.NameLeftArrow: vt.KeyLeft, key.NameRightArrow: vt.KeyRight,
	key.NameHome: vt.KeyHome, key.NameEnd: vt.KeyEnd, key.NamePageUp: vt.KeyPageUp, key.NamePageDown: vt.KeyPageDown,
	key.NameDeleteForward: vt.KeyDelete, key.NameDeleteBackward: vt.KeyBackspace, key.NameReturn: vt.KeyEnter,
	key.NameEnter: vt.KeyEnter, key.NameTab: vt.KeyTab, key.NameEscape: vt.KeyEscape,
	key.NameF1: vt.KeyF1, key.NameF2: vt.KeyF1 + 1, key.NameF3: vt.KeyF1 + 2, key.NameF4: vt.KeyF1 + 3, key.NameF5: vt.KeyF1 + 4,
	key.NameF6: vt.KeyF1 + 5, key.NameF7: vt.KeyF1 + 6, key.NameF8: vt.KeyF1 + 7, key.NameF9: vt.KeyF1 + 8, key.NameF10: vt.KeyF1 + 9,
	key.NameF11: vt.KeyF1 + 10, key.NameF12: vt.KeyF1 + 11,
}

// macKeys are the editing shortcuts of macOS, in terms of what shells know.
var macKeys = map[string]string{
	"cmd+left": "\x01", "cmd+right": "\x05", "cmd+backspace": "\x15", "alt+left": "\x1bb", "alt+right": "\x1bf", "alt+delete": "\x1bd",
}

func (u *UI) terminalKey(p *core.Pane, e key.Event, chord string) {
	pv := u.paneView(p.ID)
	if (chord == "enter" || chord == "escape") && (u.core.Dismiss() || p.Exited) {
		if p.Exited {
			u.core.Close(p.ID)
		}
		return
	}
	switch chord {
	case "cmd+c":
		u.copy(u.selected(p))
		return
	case "cmd+v":
		u.paste()
		return
	case "cmd+a":
		now := p.Screen.View(0, nil)
		pv.sel = selection{on: true, from: vt.Pos{Y: now.Top - now.History}, to: vt.Pos{X: 1 << 20, Y: now.Top + now.CursorY}}
		return
	case "shift+pageup":
		u.scrollBy(p, pv, pv.rows-1)
		return
	case "shift+pagedown":
		u.scrollBy(p, pv, 1-pv.rows)
		return
	case "cmd+up", "cmd+home":
		u.scrollBy(p, pv, 1<<30)
		return
	case "cmd+down", "cmd+end":
		pv.anchor = -1
		return
	}
	if s, ok := macKeys[chord]; ok {
		u.send(p, s)
		return
	}
	if e.Modifiers.Contain(key.ModCommand) {
		return
	}
	if k, ok := termKeys[e.Name]; ok {
		u.send(p, p.Screen.EncodeKey(k, modsOf(e.Modifiers)))
		return
	}
	name := []rune(string(e.Name))
	if e.Name == key.NameSpace {
		name = []rune{' '}
	}
	if len(name) != 1 {
		return
	}
	if e.Modifiers.Contain(key.ModCtrl) {
		u.send(p, p.Screen.EncodeCtrl(name[0], modsOf(e.Modifiers)))
	} else if e.Modifiers.Contain(key.ModAlt) && u.core.Config.OptionAsMeta {
		s := string(name)
		if !e.Modifiers.Contain(key.ModShift) {
			s = strings.ToLower(s)
		}
		u.send(p, "\x1b"+s)
	}
}

// send types in a terminal, or in all those of the tab when broadcasting.
func (u *UI) send(p *core.Pane, data string) {
	targets := []string{p.ID}
	if u.broadcast {
		targets = u.core.Tab().Panes()
	}
	for _, id := range targets {
		if o := u.core.Panes[id]; o != nil && o.Kind == core.Terminal {
			pv := u.paneView(id)
			pv.anchor, pv.sel.on = -1, false
			u.core.Input(id, data)
		}
	}
}

func (u *UI) typingInTerminal() bool {
	p := u.core.FocusedPane()
	return u.overlay == nil && u.input == nil && p != nil && p.Kind == core.Terminal
}

func (u *UI) terminalMenu(p *core.Pane, pv *paneView) {
	items := []menuItem{}
	if text := u.selected(p); text != "" {
		items = append(items, menuItem{"Copy", func() { u.copy(text) }}, menuItem{"Ask an agent about the selection…", func() { u.askAbout(text) }})
	}
	items = append(items,
		menuItem{"Paste", u.paste},
		menuItem{"Find…", u.openFind},
		menuItem{"Clear", func() { p.Screen.Clear() }},
		menuItem{"Copy the output of the last command", func() { u.copy(p.Screen.CommandOutput(100_000)) }},
		menuItem{"Rename window…", func() {
			u.ask("Window name", p.Name, func(s string) { p.Name = s })
		}},
	)
	u.menu(items)
	pv.link = link{}
}
