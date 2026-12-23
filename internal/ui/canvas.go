package ui

import (
	"image"
	"math"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ermos/termide/internal/vt"
)

type rect = image.Rectangle

// hit is an area that reacts to the pointer. Areas are registered while
// drawing, and the last one drawn is on top.
type hit struct {
	r       rect
	id      string
	tip     string
	cursor  pointer.Cursor
	press   func(e pointer.Event, clicks int)
	menu    func(e pointer.Event)
	drag    func(e pointer.Event)
	release func(e pointer.Event)
	scroll  func(e pointer.Event)
	move    func(e pointer.Event)
}

func (u *UI) dp(v float32) int { return int(v*u.scale + 0.5) }

func (u *UI) hit(h hit) {
	if h.r = h.r.Intersect(u.clip); !h.r.Empty() {
		u.hits = append(u.hits, h)
	}
}

// hovered reports whether an area was under the pointer in the last frame.
func (u *UI) hovered(id string) bool { return u.hover == id && u.captured == nil }

func (u *UI) within(r rect, fn func()) {
	old := u.clip
	u.clip = r.Intersect(old)
	stack := clip.Rect(r).Push(u.ops)
	fn()
	stack.Pop()
	u.clip = old
}

// rounded is within with round corners.
func (u *UI) rounded(r rect, radius float32, fn func()) {
	defer clip.UniformRRect(r, u.dp(radius)).Push(u.ops).Pop()
	u.within(r, fn)
}

func (u *UI) fill(r rect, c rgba) { fillRect(u.ops, r, c) }

func (u *UI) round(r rect, radius float32, c rgba) {
	if !r.Empty() {
		paint.FillShape(u.ops, c, clip.UniformRRect(r, u.dp(radius)).Op(u.ops))
	}
}

func (u *UI) outline(r rect, radius, width float32, c rgba) {
	paint.FillShape(u.ops, c, clip.Stroke{
		Path: clip.UniformRRect(r, u.dp(radius)).Path(u.ops), Width: max(1, width*u.scale),
	}.Op())
}

// shadow is a soft shadow made of a few translucent layers.
func (u *UI) shadow(r rect, radius float32) {
	for i := 7; i > 0; i-- {
		d := u.dp(float32(i) * 2.2)
		u.round(r.Inset(-d).Add(image.Pt(0, u.dp(5))), radius+float32(i)*2.2, rgba{A: 13})
	}
}

func (u *UI) stroke(c rgba, width float32, pts ...f32.Point) {
	var p clip.Path
	p.Begin(u.ops)
	p.MoveTo(pts[0])
	for _, q := range pts[1:] {
		p.LineTo(q)
	}
	paint.FillShape(u.ops, c, clip.Stroke{Path: p.End(), Width: width * u.scale}.Op())
}

func (u *UI) dot(x, y int, size float32, c rgba) {
	d := u.dp(size)
	paint.FillShape(u.ops, c, clip.Ellipse(image.Rect(x-d/2, y-d/2, x-d/2+d, y-d/2+d)).Op(u.ops))
}

// bell draws a hand bell, turned around the point it hangs from.
func (u *UI) bell(x, y int, angle float64, c rgba) {
	s := u.scale * 1.15
	top := f32.Pt(float32(x), float32(y)-4.5*s)
	at := func(dx, dy float32) f32.Point { return top.Add(f32.Pt(dx*s, dy*s)) }
	defer op.Affine(f32.AffineId().Rotate(top, float32(angle))).Push(u.ops).Pop()
	var p clip.Path
	p.Begin(u.ops)
	p.MoveTo(at(-4, 7))
	p.CubeTo(at(-2.6, 5.6), at(-3.4, 0.4), at(0, 0.4))
	p.CubeTo(at(3.4, 0.4), at(2.6, 5.6), at(4, 7))
	p.Close()
	paint.FillShape(u.ops, c, clip.Outline{Path: p.End()}.Op())
	k := at(0, 8.1)
	d := u.dp(2.6)
	low := image.Pt(int(k.X)-d/2, int(k.Y)-d/2)
	paint.FillShape(u.ops, c, clip.Ellipse(rect{Min: low, Max: low.Add(image.Pt(d, d))}).Op(u.ops))
}

/* Text */

func (u *UI) width(s string, size float32, f face) int {
	return int(u.f.word(wordKey{face: f, px: size * u.scale, text: s}).width + 0.99)
}

// str draws a line of text centered on y and returns where it ends. It is cut
// to fit in maxW, unless that is 0.
func (u *UI) str(x, y int, s string, size float32, f face, c rgba, maxW int) int {
	if s == "" || maxW < 0 {
		return x
	}
	if maxW > 0 {
		s = u.cut(s, size, f, maxW)
	}
	w := u.f.word(wordKey{face: f, px: size * u.scale, text: s})
	w.draw(u.ops, x, y+int(size*u.scale*0.36+0.5), c)
	return x + int(w.width+0.99)
}

func (u *UI) cut(s string, size float32, f face, maxW int) string {
	s, _, more := strings.Cut(s, "\n")
	if !more && (len(s) < 4 || u.width(s, size, f) <= maxW) {
		return s
	}
	room := float32(maxW) - float32(u.width("…", size, f))
	runes := []rune(s)
	for i, r := range runes {
		if room -= u.f.word(wordKey{face: f, px: size * u.scale, text: string(r)}).width; room < 0 {
			return strings.TrimRight(string(runes[:i]), " ") + "…"
		}
	}
	return s
}

// para draws wrapped text from the top y and returns its bottom.
func (u *UI) para(x, y, w int, s string, size float32, f face, c rgba, maxLines int) int {
	lineH := u.dp(size * 1.45)
	lines := u.wrap(s, size, f, w)
	for i, l := range lines {
		if i == maxLines-1 && len(lines) > maxLines {
			l = strings.Join(lines[i:], " ")
		}
		if i == maxLines {
			break
		}
		u.str(x, y+lineH/2, l, size, f, c, w)
		y += lineH
	}
	return y
}

func (u *UI) wrap(s string, size float32, f face, w int) []string {
	var out []string
	space := u.width(" ", size, f)
	for _, p := range strings.Split(strings.TrimSpace(s), "\n") {
		line, used := "", 0
		for _, word := range strings.Fields(p) {
			n := u.width(word, size, f)
			if used > 0 && used+space+n > w {
				out = append(out, line)
				line, used = "", 0
			}
			if used > 0 {
				line, used = line+" ", used+space
			}
			line, used = line+word, used+n
		}
		out = append(out, line)
		if len(out) > 60 {
			break
		}
	}
	return out
}

/* Character grid */

// grid is a font size with the size of its cells.
type grid struct {
	px       float32
	w, h, bl int
}

func (u *UI) grid(size float32) grid {
	px := size * u.scale
	w, h, bl := u.f.cell(px)
	return grid{px, w, h, bl}
}

// cells draws runes in the grid from the top left corner (x, y), and returns
// the number of columns used. Tabs advance to the next multiple of 4.
func (u *UI) cells(g grid, x, y, col int, runes []rune, f face, c rgba) int {
	start := col
	for i := 0; i < len(runes); {
		r := runes[i]
		if r == '\t' {
			col += tabWidth - col%tabWidth
			i++
			continue
		}
		if r == ' ' {
			col++
			i++
			continue
		}
		at := image.Pt(x+col*g.w, y)
		if special(r) {
			drawBox(u.ops, r, rect{Min: at, Max: at.Add(image.Pt(g.w, g.h))}, c)
			col++
			i++
			continue
		}
		j := i
		for j < len(runes) && j-i < 24 && runes[j] > ' ' && vt.Width(runes[j]) == 1 && !special(runes[j]) {
			j++
		}
		n := j - i
		if j == i || j < len(runes) && vt.Width(runes[j]) == 0 {
			// A wide character, or one followed by marks.
			j = max(j, i+1)
			for j < len(runes) && vt.Width(runes[j]) == 0 && runes[j] >= 0x300 {
				j++
			}
			n = max(n, vt.Width(r))
			if n == 0 {
				i = j
				continue
			}
		}
		u.f.word(wordKey{f, g.px, g.w, uint8(n), string(runes[i:j])}).draw(u.ops, at.X, y+g.bl, c)
		col += n
		i = j
	}
	return col - start
}

const tabWidth = 4

// column returns the display column of a position in a line.
func column(line []rune, at int) int {
	col := 0
	for _, r := range line[:min(at, len(line))] {
		if r == '\t' {
			col += tabWidth - col%tabWidth
		} else {
			col += vt.Width(r)
		}
	}
	return col
}

// position is the opposite of column.
func position(line []rune, col int) int {
	at := 0
	for i, r := range line {
		w := vt.Width(r)
		if r == '\t' {
			w = tabWidth - at%tabWidth
		}
		if at+(w+1)/2 > col {
			return i
		}
		at += w
	}
	return len(line)
}

/* Controls */

type icon int

const (
	iconClose icon = iota
	iconPlus
	iconMore
	iconChevron
	iconChevronDown
	iconCollapse
	iconExpand
	iconSaved
	iconSidebar
	iconBack
	iconForward
	iconReload
	iconSettings
	iconSearch
	iconLock
)

func (u *UI) icon(k icon, r rect, c rgba) {
	m := r.Min.Add(r.Size().Div(2))
	s := 4 * u.scale
	x, y := float32(m.X), float32(m.Y)
	pt := func(dx, dy float32) f32.Point { return f32.Pt(x+dx*s, y+dy*s) }
	switch k {
	case iconClose:
		u.stroke(c, 1.2, pt(-0.9, -0.9), pt(0.9, 0.9))
		u.stroke(c, 1.2, pt(0.9, -0.9), pt(-0.9, 0.9))
	case iconPlus:
		u.stroke(c, 1.2, pt(-1.1, 0), pt(1.1, 0))
		u.stroke(c, 1.2, pt(0, -1.1), pt(0, 1.1))
	case iconMore:
		for _, d := range []float32{-1, 0, 1} {
			u.dot(m.X+int(d*s), m.Y, 2.2, c)
		}
	case iconChevron:
		u.stroke(c, 1.3, pt(-0.4, -0.8), pt(0.4, 0), pt(-0.4, 0.8))
	case iconBack:
		u.stroke(c, 1.3, pt(0.4, -0.8), pt(-0.4, 0), pt(0.4, 0.8))
	case iconForward:
		u.stroke(c, 1.3, pt(-0.4, -0.8), pt(0.4, 0), pt(-0.4, 0.8))
	case iconReload:
		var arc []f32.Point
		for i := range 13 {
			a := -0.25*math.Pi + float64(i)/12*1.6*math.Pi
			arc = append(arc, pt(float32(math.Cos(a)*1.1), float32(math.Sin(a)*1.1)))
		}
		u.stroke(c, 1.2, arc...)
		u.stroke(c, 1.2, pt(0.85, -1.5), pt(0.85, -0.75), pt(0.1, -0.75))
	case iconExpand:
		u.stroke(c, 1.2, pt(-0.7, -0.3), pt(0, -1), pt(0.7, -0.3))
		u.stroke(c, 1.2, pt(-0.7, 0.3), pt(0, 1), pt(0.7, 0.3))
	case iconCollapse:
		u.stroke(c, 1.2, pt(-1.1, 0), pt(1.1, 0))
	case iconSidebar:
		u.stroke(c, 1.2, pt(-1.5, -1.2), pt(1.5, -1.2), pt(1.5, 1.2), pt(-1.5, 1.2), pt(-1.5, -1.2))
		u.stroke(c, 1.2, pt(-0.5, -1.2), pt(-0.5, 1.2))
	case iconLock:
		arc := []f32.Point{pt(-0.6, -0.15)}
		for i := range 13 {
			a := math.Pi + float64(i)/12*math.Pi
			arc = append(arc, pt(float32(math.Cos(a)*0.6), float32(math.Sin(a)*0.6)-0.55))
		}
		u.stroke(c, 1.2, append(arc, pt(0.6, -0.15))...)
		u.round(rect{Min: pt(-1, -0.2).Round(), Max: pt(1, 1.3).Round()}, 1.5, c)
	case iconSearch:
		var ring []f32.Point
		for i := range 25 {
			a := float64(i) / 12 * math.Pi
			ring = append(ring, pt(float32(math.Cos(a)*0.95)-0.25, float32(math.Sin(a)*0.95)-0.25))
		}
		u.stroke(c, 1.2, ring...)
		u.stroke(c, 1.3, pt(0.45, 0.45), pt(1.3, 1.3))
	case iconSettings:
		for i, knob := range []float32{0.6, -0.6} {
			dy := float32(i)*1.6 - 0.8
			u.stroke(c, 1.2, pt(-1.5, dy), pt(1.5, dy))
			u.dot(m.X+int(knob*s), m.Y+int(dy*s), 4.4, c)
		}
	case iconSaved:
		u.stroke(c, 1.2, pt(-0.8, -1.2), pt(0.8, -1.2), pt(0.8, 1.1), pt(0, 0.4), pt(-0.8, 1.1), pt(-0.8, -1.2))
	case iconChevronDown:
		u.stroke(c, 1.3, pt(-0.8, -0.4), pt(0, 0.4), pt(0.8, -0.4))
	}
}

func (u *UI) iconButton(id string, k icon, r rect, tip string, run func()) {
	c := u.t.dim
	if u.hovered(id) {
		u.round(r, 5, u.t.hover)
		c = u.t.text
	}
	u.icon(k, r, c)
	u.hit(hit{r: r, id: id, tip: tip, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { run() }})
}

// button draws a button whose left edge is x, centered on y, and returns its
// right edge.
func (u *UI) button(id string, x, y int, label string, primary bool, run func()) int {
	r := image.Rect(x, y-u.dp(12), x+u.buttonWidth(label), y+u.dp(12))
	bg, fg := u.t.raised, u.t.text
	if primary {
		bg, fg = u.t.accent, u.t.onAccent
	}
	if u.hovered(id) {
		bg = mix(bg, u.t.text, 0.14)
	}
	u.round(r, 6, bg)
	u.str(x+u.dp(10), y, label, 12, sansBold, fg, 0)
	u.hit(hit{r: r, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { run() }})
	return r.Max.X
}

// choice draws one of several options, of which one is on.
func (u *UI) choice(id string, x, y int, label string, on bool, run func()) int {
	r := image.Rect(x, y-u.dp(12), x+u.buttonWidth(label), y+u.dp(12))
	c := u.t.faint
	if on {
		u.round(r, 6, u.t.hover)
		c = u.t.text
	} else if u.hovered(id) {
		c = u.t.text
	}
	u.str(x+u.dp(10), y, label, 12, sansBold, c, 0)
	u.hit(hit{r: r, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { run() }})
	return r.Max.X
}

func (u *UI) buttonWidth(label string) int { return u.width(label, 12, sansBold) + u.dp(20) }

// scrolled draws content that may be taller than r. draw gets the y of the top
// of the content and returns that of its bottom.
func (u *UI) scrolled(id string, r rect, draw func(y int) int) {
	off := u.scrolls[id]
	limit := 0
	// It stops at the ends here, as past them it would show for a frame.
	u.hit(hit{r: r, id: id, scroll: func(e pointer.Event) { u.scrolls[id] = min(max(u.scrolls[id]+int(e.Scroll.Y), 0), limit) }})
	total := 0
	u.within(r, func() { total = draw(r.Min.Y-off) + off - r.Min.Y })
	limit = max(0, total-r.Dy())
	if next := min(max(off, 0), limit); next != off {
		u.scrolls[id] = next
		u.redraw()
	}
	u.thumb(r, off, r.Dy(), total)
}

// rowsOf turns a scroll into rows of a list, and keeps in rest what is less than one.
// A trackpad sends many small moves, and goes on for a while on its own.
func rowsOf(rest *float32, dy float32, row int) int {
	*rest += dy / float32(row)
	n := int(*rest)
	*rest -= float32(n)
	return n
}

// thumb draws the scroll position of a view, in any unit.
func (u *UI) thumb(r rect, at, view, total int) {
	if total <= view || total == 0 || !u.mouse.In(r) {
		return
	}
	h := max(u.dp(24), r.Dy()*view/total)
	y := r.Min.Y + (r.Dy()-h)*min(max(at, 0), total-view)/(total-view)
	u.round(image.Rect(r.Max.X-u.dp(6), y+u.dp(2), r.Max.X-u.dp(2), y+h-u.dp(2)), 2, alpha(u.t.faint, 0.6))
}

// card draws content over a background as tall as the content turns out to be.
func (u *UI) card(x, y, w int, bg, border rgba, draw func(y int) int) int {
	macro := op.Record(u.ops)
	bottom := draw(y)
	call := macro.Stop()
	r := image.Rect(x, y, x+w, bottom)
	u.round(r, 8, bg)
	if border.A > 0 {
		u.outline(r, 8, 1, border)
	}
	call.Add(u.ops)
	return bottom
}
