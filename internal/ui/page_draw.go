package ui

import (
	"image"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/markdown"
)

func (u *UI) drawPage(p *core.Pane, d *doc, r rect, focused bool) {
	m := &d.page
	if d.conflict {
		r.Min.Y = u.conflictBar(d, r)
	}
	if d.md.tooBig || len(d.buf.Lines) > maxPage/40 && len(d.buf.Text()) > maxPage {
		u.para(r.Min.X+u.dp(14), r.Min.Y+u.dp(14), r.Dx()-u.dp(28), "This file is too large to be written as a page. Use Edit.", 12.5, sans, u.t.dim, 3)
		return
	}
	center := u.takeGoto(d)
	u.layoutPage(d, r.Dx(), focused)
	b := d.buf
	cur := m.spot(b.Cur)
	row, line, stop := m.stop(cur)
	if d.follow {
		d.follow = false
		top := row.y + line.y
		if center {
			m.y = top - r.Dy()/3
		}
		m.y = min(max(m.y, top+line.h+u.dp(40)-r.Dy()), max(top-u.dp(16), 0))
	}
	m.y = min(max(m.y, 0), max(0, m.h-r.Dy()))
	origin := image.Pt(r.Min.X+m.x, r.Min.Y-m.y)
	local := func(e pointer.Event) image.Point { return e.Position.Round().Sub(image.Pt(r.Min.X, r.Min.Y-m.y)) }

	item := func(q image.Point) (pageRow, *mdItem) {
		q = q.Sub(origin)
		if i := m.under(q.Y); i >= 0 {
			l := m.laid[i]
			for k := range l.box.items {
				if it := &l.box.items[k]; (it.link != "" || it.kind == mdCheck || it.kind == mdImage || it.kind == mdDiagram) && q.In(it.r.Add(image.Pt(0, l.y))) {
					return l, it
				}
			}
		}
		return pageRow{}, nil
	}
	h := hit{r: r, id: "page:" + p.ID, cursor: pointer.CursorText}
	if _, it := item(u.mouse); it != nil && u.mouse.In(r) {
		switch {
		case it.kind == mdCheck:
			h.cursor = pointer.CursorPointer
		case it.link != "":
			h.tip = it.link + "  (⌘ click)"
		default:
			h.tip = "Enlarge  (⌘ click)"
		}
	}
	h.press = func(e pointer.Event, clicks int) {
		u.focusPane(p.ID)
		m.slash, m.goal, m.touched = nil, -1, true
		l, it := item(e.Position.Round())
		switch {
		case it != nil && it.kind == mdCheck:
			u.toggleTask(d, l.From)
			return
		case it != nil && e.Modifiers.Contain(key.ModCommand):
			if it.link != "" {
				u.followMarkdown(d, it.link)
			} else {
				u.enlarge(it)
			}
			return
		}
		q := local(e)
		if last := m.near(len(m.laid), -1); last >= 0 && q.Y > m.laid[last].y+m.laid[last].box.h+u.dp(8) && !written(m.laid[last].Row) {
			d.below()
			return
		}
		b.MoveTo(m.pos(m.at(q)), e.Modifiers.Contain(key.ModShift))
		switch clicks {
		case 2:
			b.SelectWord(b.Cur)
		case 3:
			l := m.laid[d.rowAt(b.Cur.Line)]
			b.MoveTo(edit.Pos{Line: l.From, Col: l.Prefix[0]}, false)
			b.MoveTo(edit.Pos{Line: l.To, Col: 1 << 20}, true)
		}
	}
	h.drag = func(e pointer.Event) {
		if m.laid[0].From != 0 || m.version != b.Version {
			return
		}
		b.MoveTo(m.pos(m.at(local(e))), true)
		if y := e.Position.Round().Y; y < r.Min.Y || y > r.Max.Y {
			d.follow = true
		}
	}
	h.scroll = func(e pointer.Event) { m.y += int(e.Scroll.Y) }
	h.menu = func(e pointer.Event) {
		u.focusPane(p.ID)
		if !b.HasSelection() {
			b.MoveTo(m.pos(m.at(local(e))), false)
		}
		u.menu([]menuItem{
			{"Copy", func() { u.copy(b.Selected()) }}, {"Paste", u.paste},
			{"Comment for the agent…", func() { u.comment(p) }},
			{"Copy the document", func() { u.copy(b.Text()) }},
			{"Copy the path", func() { u.copy(d.path) }},
			{"Show in Finder", func() { reveal(d.path) }},
		})
	}
	u.hit(h)

	from, to := b.Selection()
	base := float32(u.core.Config.FontSize) + 1.5
	u.within(r, func() {
		for i, l := range m.laid {
			if l.box == nil {
				continue
			}
			at := origin.Add(image.Pt(0, l.y))
			if at.Y > r.Max.Y || at.Y+l.box.h < r.Min.Y {
				continue
			}
			u.drawRow(p, l, at, from, to)
			hint := ""
			switch here := i == cur.row && focused; {
			case l.Kind == markdown.RowHeading:
				hint = "Heading " + itoa(l.Level)
			case here && isListItem(l.Row):
				hint = "List"
			case here && l.Kind == markdown.RowBlank, len(b.Lines) == 1 && l.Kind == markdown.RowBlank:
				hint = "Write, or type / for blocks"
			}
			if first := l.box.lines[0]; hint != "" && len(first.stops) == 1 && first.end == first.stops[0].x && u.typed == "" {
				size, f := base, sans
				if l.Kind == markdown.RowHeading {
					size, f = base*headingSizes[l.Level-1], sansBold
				}
				u.str(at.X+first.end, at.Y+first.h/2, hint, size, f, alpha(u.t.faint, 0.7), m.w)
			}
		}
		if focused && u.input == nil && u.overlay == nil {
			x, y := origin.X+stop.x, origin.Y+row.y+line.y
			if u.composing {
				w := u.width(u.typed, base, sans)
				u.fill(image.Rect(x, y, x+w, y+line.h), u.t.term)
				u.str(x, y+line.h/2, u.typed, base, sans, u.t.accent, 0)
				x += w
			}
			high := min(line.h, u.dp(float32(line.h)/u.scale*0.8))
			if row.Kind == markdown.RowRich || row.Kind == markdown.RowRule || row.Kind == markdown.RowCode {
				high = min(high, u.dp(base*1.4))
			}
			top := y + (min(line.h, u.dp(100))-high)/2
			u.caret = image.Rect(x, top, x+u.dp(1.6), top+high)
			u.fill(u.caret, u.t.accent)
		}
		u.pageHandles(p, d, r, origin)
	})
	u.thumb(r, m.y, r.Dy(), m.h)
	if focused && u.overlay == nil {
		if m.slash != nil {
			u.drawSlash(d, r)
		} else if b.HasSelection() && u.captured == nil && d.find == nil {
			u.drawStyles(d, r, origin, m.spot(from))
		}
	}
	u.drawDocFind(d, r)
}

func (u *UI) drawRow(p *core.Pane, l pageRow, at image.Point, from, to edit.Pos) {
	later := []int{}
	for i := range l.box.items {
		if it := &l.box.items[i]; it.kind == mdBox {
			u.drawItem(p, it, it.r.Add(at))
		} else {
			later = append(later, i)
		}
	}
	if from != to && l.From <= to.Line && l.To >= from.Line {
		abs := func(p edit.Pos) edit.Pos { return edit.Pos{Line: l.From + p.Line, Col: p.Col} }
		for _, line := range l.box.lines {
			a, z := -1, 0
			for i, s := range line.stops {
				// The character after the stop.
				if abs(s.hi).Before(from) || !abs(s.hi).Before(to) {
					continue
				}
				if a < 0 {
					a = s.x
				}
				if z = line.end; i+1 < len(line.stops) {
					z = line.stops[i+1].x
				}
			}
			if a >= 0 {
				u.fill(image.Rect(at.X+a, at.Y+line.y, at.X+max(z, a+u.dp(5)), at.Y+line.y+line.h), alpha(u.t.done, 0.32))
			}
		}
	}
	for _, i := range later {
		it := &l.box.items[i]
		u.drawItem(p, it, it.r.Add(at))
	}
}

// pageHandles draws what is on the left of the row under the pointer: "+" adds
// one below, and the grip moves it or opens its menu.
func (u *UI) pageHandles(p *core.Pane, d *doc, r rect, origin image.Point) {
	m := &d.page
	if m.carried >= 0 {
		if m.carried < len(m.laid) {
			y := origin.Y + m.h - u.dp(120)
			for i, l := range m.laid {
				if l.From >= m.drop && l.box != nil {
					if y = origin.Y + l.y - u.dp(3); i > 0 {
						if prev := m.near(i, -1); prev >= 0 {
							y = origin.Y + (l.y+m.laid[prev].y+m.laid[prev].box.h)/2
						}
					}
					break
				}
			}
			u.fill(image.Rect(origin.X, y-u.dp(1), origin.X+m.w, y+u.dp(1)), u.t.done)
		}
		return
	}
	if !u.mouse.In(r) || u.captured != nil || u.overlay != nil {
		return
	}
	i := m.under(u.mouse.Y - origin.Y)
	if i < 0 || u.mouse.Y > origin.Y+m.laid[i].y+m.laid[i].box.h+u.dp(6) {
		return
	}
	l := m.laid[i]
	size := u.dp(22)
	y := origin.Y + l.y + min(l.box.lines[0].h, u.dp(40))/2 + l.box.lines[0].y
	grip := image.Rect(origin.X-size-u.dp(4), y-size/2, origin.X-u.dp(4), y-size/2+size)
	plus := grip.Sub(image.Pt(size, 0))
	u.iconButton("page-add:"+p.ID, iconPlus, plus, "Add a block below", func() {
		u.focusPane(p.ID)
		u.addBlock(d, i)
	})
	if l.Kind == markdown.RowBlank {
		return
	}
	id := "page-grip:" + p.ID
	c := u.t.faint
	if u.hovered(id) {
		u.round(grip, 5, u.t.hover)
		c = u.t.text
	}
	mid := grip.Min.Add(grip.Max).Div(2)
	for _, dx := range []float32{-2.5, 2.5} {
		for _, dy := range []float32{-5, 0, 5} {
			u.dot(mid.X+int(dx*u.scale), mid.Y+int(dy*u.scale), 2.4, c)
		}
	}
	version := d.buf.Version
	u.hit(hit{
		r: grip, id: id, cursor: pointer.CursorGrab, tip: "Drag to move, click for more",
		press: func(pointer.Event, int) { u.focusPane(p.ID) },
		drag: func(e pointer.Event) {
			q := e.Position.Round()
			if m.carried < 0 && dist(q, u.clickPos) < u.dp(4) || d.buf.Version != version {
				return
			}
			m.carried, m.drop = i, d.dropAt(q.Y-(r.Min.Y-m.y))
			if q.Y < r.Min.Y+u.dp(24) {
				m.y -= u.dp(12)
			} else if q.Y > r.Max.Y-u.dp(24) {
				m.y += u.dp(12)
			}
		},
		release: func(pointer.Event) {
			carried := m.carried
			if m.carried = -1; d.buf.Version != version {
				return
			}
			if carried >= 0 {
				d.carry(carried, m.drop)
				return
			}
			u.rowMenu(d, i)
		},
	})
}

// dropAt returns the line before which a row dropped at a height goes.
func (d *doc) dropAt(y int) int {
	m := &d.page
	last := m.near(len(m.laid), -1)
	for last > 0 && m.laid[last].Kind == markdown.RowBlank {
		if prev := m.near(last, -1); prev >= 0 {
			last = prev
		} else {
			break
		}
	}
	best, far := m.laid[last].To+1, abs(m.laid[last].y+m.laid[last].box.h-y)
	for i, l := range m.laid {
		if l.box == nil || l.Kind == markdown.RowBlank {
			continue
		}
		if l.Kind == markdown.RowQuote {
			if first, _ := d.extent(i); first != i {
				continue // not in the middle of a quote
			}
		}
		if off := abs(l.y - y); off < far {
			best, far = l.From, off
		}
	}
	return best
}

func (u *UI) addBlock(d *doc, i int) {
	b := d.buf
	r := d.outline()[i]
	if r.Kind != markdown.RowBlank {
		_, last := d.extent(i)
		end := d.outline()[last].To
		b.MoveTo(edit.Pos{Line: end, Col: 1 << 20}, false)
		b.Insert("\n\n")
	} else {
		b.MoveTo(edit.Pos{Line: r.From}, false)
	}
	u.pageText(d, "/", false)
}

func (u *UI) rowMenu(d *doc, i int) {
	r := d.outline()[i]
	a, z := d.extent(i)
	from, to := d.outline()[a].From, d.outline()[z].To
	lines := linesOf(d.buf, markdown.Row{From: from, To: to})
	version := d.buf.Version
	var items []menuItem
	add := func(name string, run func()) {
		items = append(items, menuItem{name, func() {
			if d.buf.Version == version {
				run()
				d.follow, d.page.goal = true, -1
			}
		}})
	}
	add("Copy", func() { u.copy(strings.Join(lines, "\n")) })
	add("Duplicate", func() {
		text := strings.Join(lines, "\n")
		sep := "\n\n"
		if isListItem(r) {
			sep = "\n"
		}
		start := d.buf.SetLines(from, to, text+sep+text)
		d.buf.MoveTo(edit.Pos{Line: start + to - from + len(sep), Col: r.Prefix[0]}, false)
		d.buf.Renumber(d.buf.Cur.Line)
	})
	add("Delete", func() {
		d.buf.MoveTo(edit.Pos{Line: from}, false)
		if to+1 < len(d.buf.Lines) {
			next := to + 1
			if from > 0 && strings.TrimSpace(string(d.buf.Lines[from-1])) == "" || from == 0 {
				for next+1 < len(d.buf.Lines) && strings.TrimSpace(string(d.buf.Lines[next])) == "" {
					next++
				}
			}
			d.buf.MoveTo(edit.Pos{Line: next}, true)
		} else {
			d.buf.MoveTo(edit.Pos{Line: to, Col: 1 << 20}, true)
		}
		d.buf.Insert("")
		d.buf.Renumber(d.buf.Cur.Line)
	})
	if written(r) {
		for _, k := range pageBlocks {
			if !k.insert {
				add("Turn into "+strings.ToLower(k.name[:1])+k.name[1:], func() {
					d.buf.MoveTo(edit.Pos{Line: r.To, Col: 1 << 20}, false)
					d.turn(i, k)
				})
			}
		}
	}
	u.menu(items)
}

func (u *UI) drawSlash(d *doc, r rect) {
	s := d.page.slash
	list := s.choices(d.buf)
	if len(list) == 0 {
		d.page.slash = nil
		return
	}
	s.sel = min(s.sel, len(list)-1)
	line, w := u.dp(28), min(u.dp(250), r.Dx()-u.dp(16))
	above, below := u.caret.Min.Y-r.Min.Y, r.Max.Y-u.caret.Max.Y
	n := min(len(list), max((max(above, below)-u.dp(24))/line, 1))
	first := min(max(s.sel-n+1, 0), len(list)-n)
	high := n*line + u.dp(10)
	x := min(u.caret.Min.X, r.Max.X-w-u.dp(8))
	y := u.caret.Max.Y + u.dp(6)
	if below < high+u.dp(12) && above > below {
		y = u.caret.Min.Y - high - u.dp(6)
	}
	box := image.Rect(x, y, x+w, y+high)
	u.dialog(box)
	u.hit(hit{r: box, id: "slash", scroll: func(e pointer.Event) {
		if e.Scroll.Y > 0 {
			s.sel = min(s.sel+1, len(list)-1)
		} else if e.Scroll.Y < 0 {
			s.sel = max(s.sel-1, 0)
		}
	}})
	for i, k := range list[first : first+n] {
		it := image.Rect(box.Min.X+u.dp(5), box.Min.Y+u.dp(5)+i*line, box.Max.X-u.dp(5), box.Min.Y+u.dp(5)+(i+1)*line)
		id := "slash:" + k.name
		if first+i == s.sel || u.hovered(id) {
			u.round(it, 6, u.t.hover)
		}
		mid := it.Min.Y + line/2
		u.str(it.Min.X+u.dp(10), mid, k.name, 12.5, sans, u.t.text, 0)
		u.str(it.Max.X-u.dp(10)-u.width(k.hint, 11.5, mono), mid, k.hint, 11.5, mono, u.t.faint, 0)
		u.hit(hit{r: it, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { d.pickSlash(k) }})
	}
}

// drawStyles draws the styles to give to the selection, above it.
func (u *UI) drawStyles(d *doc, r rect, origin image.Point, at spot) {
	row, line, stop := d.page.stop(at)
	if !written(row.Row) {
		return
	}
	now := d.styleOf()
	names := []string{"Bold", "Italic", "Strike", "Code", "Link"}
	w := u.dp(8)
	for _, n := range names {
		w += u.buttonWidth(n)
	}
	high := u.dp(32)
	x := max(min(origin.X+stop.x, r.Max.X-w-u.dp(6)), r.Min.X+u.dp(6))
	y := origin.Y + row.y + line.y - high - u.dp(5)
	if y < r.Min.Y+u.dp(2) {
		_, to := d.buf.Selection()
		last, l, _ := d.page.stop(d.page.spot(to))
		y = origin.Y + last.y + l.y + l.h + u.dp(5)
	}
	box := image.Rect(x, y, x+w, y+high)
	if box.Max.Y > r.Max.Y {
		return
	}
	u.dialog(box)
	u.hit(hit{r: box, id: "styles"})
	x += u.dp(4)
	for _, n := range names {
		on := map[string]bool{"Bold": now.Bold, "Italic": now.Italic, "Strike": now.Strike, "Code": now.Code, "Link": now.Link != ""}[n]
		x = u.choice("style-"+strings.ToLower(n), x, y+high/2, n, on, func() { u.pageStyle(d, n) })
	}
}
