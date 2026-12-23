package ui

import (
	"image"
	"slices"
	"strings"
	"unicode"

	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/markdown"
)

const maxPage = 400 << 10 // bytes

// page is a Markdown document written as it looks. The source stays the
// truth: each row shows some of its lines, without their marks.
type page struct {
	rows     []markdown.Row
	version  int // of the buffer rows come from
	outlined bool
	laid     []pageRow
	key      pageKey
	boxes    map[boxKey]*pageBox
	x, w     int // of the text
	y, h     int
	goal     int // where the cursor goes when moving up and down, -1 if anywhere
	slash    *slash
	touched  bool // by the user, so what the cursor is in may show its source
	carried  int  // row being dragged, -1 if none
	drop     int  // line it would go to
}

type pageKey struct {
	version, w, images, active int
	size, scale                float32
	theme                      *theme
	fonts                      *fonts
	diagrams                   *markdown.Block // changes with them
}

type pageRow struct {
	markdown.Row
	y   int
	box *pageBox
}

type boxKey struct {
	text, number, alert string
	kind                markdown.RowKind
	level, count        int
	done, title, raw    bool
	diagram             *diagram
}

// pageBox is a row ready to be drawn, from its own corner. Its lines count from
// the first one of the row, so that it can be used again when the row moves.
type pageBox struct {
	h     int
	lines []pageLine
	items []mdItem
}

type pageLine struct {
	y, h  int
	stops []pageStop
	end   int
}

// pageStop is a place for the cursor. Hidden marks give several positions to a
// single place: from lo to hi, at being the one to use.
type pageStop struct {
	lo, hi, at edit.Pos
	x          int
}

func (u *UI) hasPage(d *doc) bool { return d.view == mdPage && isMarkdown(d.path) }

func (d *doc) outline() []markdown.Row {
	m := &d.page
	if !m.outlined || m.version != d.buf.Version {
		m.rows, m.version, m.outlined = markdown.Outline(d.buf.Lines), d.buf.Version, true
	}
	return m.rows
}

// rowAt returns the row that holds a line.
func (d *doc) rowAt(line int) int {
	rows := d.outline()
	i, ok := slices.BinarySearchFunc(rows, line, func(r markdown.Row, l int) int { return r.From - l })
	if !ok {
		i--
	}
	return min(max(i, 0), len(rows)-1)
}

// written tells whether a row is made of styled text.
func written(r markdown.Row) bool {
	switch r.Kind {
	case markdown.RowText, markdown.RowHeading, markdown.RowBullet, markdown.RowNumber, markdown.RowTask:
		return true
	case markdown.RowQuote:
		return !r.Title
	}
	return false
}

func isListItem(r markdown.Row) bool {
	return r.Kind == markdown.RowBullet || r.Kind == markdown.RowNumber || r.Kind == markdown.RowTask
}

// content returns the text of a row without what starts its lines.
func (d *doc) content(r markdown.Row) string {
	var b strings.Builder
	for i, l := range d.buf.Lines[r.From : r.To+1] {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(l[min(r.Prefix[i], len(l)):]))
	}
	return b.String()
}

// index and place go from a position in the source to one in the content of a
// row, and back.
func index(r markdown.Row, lines [][]rune, p edit.Pos) int {
	n := 0
	for l := r.From; l < p.Line; l++ {
		n += len(lines[l]) - r.Prefix[l-r.From] + 1
	}
	return n + max(p.Col-r.Prefix[p.Line-r.From], 0)
}

func place(content []rune, prefix func(line int) int, i int) edit.Pos {
	p := edit.Pos{Col: prefix(0)}
	for _, r := range content[:min(i, len(content))] {
		if p.Col++; r == '\n' {
			p.Line++
			p.Col = prefix(p.Line)
		}
	}
	return p
}

/* Layout */

func (u *UI) layoutPage(d *doc, w int, focused bool) {
	m := &d.page
	rows := d.outline()
	active := -1
	if focused {
		active = d.rowAt(d.buf.Cur.Line)
		// A file that starts with an image must open on the image.
		if r := rows[active]; !m.touched && !written(r) && r.Kind != markdown.RowBlank {
			active = -1
		}
	}
	size := float32(u.core.Config.FontSize) + 1.5
	k := pageKey{d.buf.Version, w, u.pictures, active, size, u.scale, u.t, u.f, nil}
	if len(d.md.blocks) > 0 {
		k.diagrams = d.md.blocks[0]
	}
	if m.laid != nil && m.key == k {
		return
	}
	old := m.boxes
	if o := m.key; o.w != w || o.images != k.images || o.size != size || o.scale != u.scale || o.theme != u.t || o.fonts != u.f {
		old = nil
	}
	m.key, m.boxes, m.laid = k, map[boxKey]*pageBox{}, m.laid[:0]
	left, right := u.dp(54), u.dp(24)
	m.w = max(min(w-left-right, u.dp(size*50)), u.dp(80))
	m.x = max(left, (w-m.w)/2)
	b := &mdBuilder{u: u, m: &mdDoc{diagrams: d.md.diagrams}, dir: d.dir(), base: size, x: 0, full: m.w}
	y, last := u.dp(24), -1
	for i, r := range rows {
		if r.Gap && i != active {
			m.laid = append(m.laid, pageRow{Row: r, y: y})
			continue
		}
		bk := boxKey{
			text: strings.Join(linesOf(d.buf, r), "\n"), number: r.Number, alert: r.Alert, kind: r.Kind, level: r.Level,
			count: len(r.Prefix), done: r.Done, title: r.Title, raw: i == active,
		}
		if written(r) {
			bk.raw = false
		}
		if r.Lang == "mermaid" {
			bk.diagram = d.md.diagrams[fenced(d.buf, r)]
		}
		if last >= 0 {
			y += b.space(rows[last], r)
		}
		box := old[bk]
		if box == nil {
			b.m.items = nil
			box = b.row(d, r, bk)
			box.items = b.m.items
		}
		m.boxes[bk] = box
		m.laid = append(m.laid, pageRow{r, y, box})
		y += box.h
		last = i
	}
	m.h = y + u.dp(120)
}

func linesOf(b *edit.Buffer, r markdown.Row) []string {
	out := make([]string, 0, r.To-r.From+1)
	for _, l := range b.Lines[r.From : r.To+1] {
		out = append(out, string(l))
	}
	return out
}

// fenced returns some code without its fences.
func fenced(b *edit.Buffer, r markdown.Row) string {
	lines := linesOf(b, r)
	if r.Fenced {
		lines = lines[1:]
	}
	if r.Closed && len(lines) > 0 {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func (b *mdBuilder) space(prev, r markdown.Row) int {
	code := func(r markdown.Row) bool { return r.Kind == markdown.RowCode || r.Kind == markdown.RowRich }
	switch {
	case r.Kind == markdown.RowHeading:
		return b.em(1.3)
	case prev.Kind == markdown.RowQuote && r.Kind == markdown.RowQuote && !r.Title:
		return 0
	case isListItem(prev) && isListItem(r):
		return b.em(0.2)
	case code(prev) || code(r):
		return b.em(0.8)
	case prev.Kind == markdown.RowHeading:
		return b.em(0.4)
	}
	return b.em(0.6)
}

func (b *mdBuilder) row(d *doc, r markdown.Row, k boxKey) *pageBox {
	u, w := b.u, d.page.w
	line := b.em(1.6)
	// whole is a row that is not edited in place: a single stop stands for it.
	whole := func(h int, at edit.Pos) *pageBox {
		return &pageBox{h: h, lines: []pageLine{{h: h, end: w, stops: []pageStop{{lo: edit.Pos{}, hi: at, at: at}}}}}
	}
	st := mdStyle{size: b.base, c: u.t.text}
	switch r.Kind {
	case markdown.RowBlank:
		return &pageBox{h: line, lines: []pageLine{{h: line, stops: []pageStop{{hi: edit.Pos{Col: 1 << 20}}}}}}
	case markdown.RowHeading:
		st.size, st.bold = b.base*headingSizes[r.Level-1], true
	case markdown.RowBullet, markdown.RowNumber, markdown.RowTask:
		x := r.Level * b.em(1.6)
		indent := b.em(1.6)
		switch r.Kind {
		case markdown.RowTask:
			s := b.em(1.05)
			b.add(mdItem{kind: mdCheck, r: image.Rect(x, (line-s)/2, x+s, (line-s)/2+s), done: r.Done})
			if r.Done {
				st.c = u.t.faint
			}
		case markdown.RowNumber:
			n := r.Number + "."
			nw := u.width(n, b.base, sans)
			indent = max(indent, nw+b.em(0.6))
			right := x + indent - b.em(0.5)
			b.add(mdItem{kind: mdText, r: image.Rect(right-nw, 0, right, line), text: n, size: b.base, face: sans, c: u.t.faint})
		default:
			b.add(mdItem{kind: mdDot, r: image.Rect(x+b.em(0.3), 0, x+b.em(0.8), line), c: u.t.faint})
		}
		return b.text(d, r, x+indent, w-x-indent, st, r.Done)
	case markdown.RowQuote:
		bar := u.t.faint
		if r.Alert != "" {
			bar = map[string]rgba{"Note": u.t.done, "Tip": u.t.added, "Important": u.t.keyword, "Warning": u.t.attention, "Caution": u.t.failed}[r.Alert]
		} else {
			st.c = u.t.dim
		}
		at := len(b.m.items)
		b.add(mdItem{})
		var box *pageBox
		left := b.em(1.1)
		if r.Title && !k.raw {
			b.add(mdItem{kind: mdText, r: image.Rect(left, 0, w, line), text: r.Alert, size: b.base, face: sansBold, c: bar})
			box = whole(line, edit.Pos{Col: len(d.buf.Lines[r.From])})
		} else {
			box = b.text(d, r, left, w-left, st, false)
		}
		b.m.items[at] = mdItem{kind: mdBox, r: image.Rect(0, -u.dp(1.5), u.dp(3), box.h+u.dp(1.5)), c: bar} // those of a quote touch
		return box
	case markdown.RowRule:
		if !k.raw {
			b.add(mdItem{kind: mdBox, r: image.Rect(0, line/2, w, line/2+max(1, u.dp(1))), c: u.t.hover})
			return whole(line, edit.Pos{Col: len(d.buf.Lines[r.From])})
		}
		return b.source(d, r, w)
	case markdown.RowCode:
		if g := k.diagram; g != nil && g.scene != nil && !k.raw {
			return whole(b.diagram(g, 0, 0, w), edit.Pos{Line: min(1, r.To-r.From)})
		}
		box := b.source(d, r, w)
		if g := k.diagram; g != nil && g.err != "" && !k.raw {
			box.h = b.flow([]markdown.Span{{Text: g.err}}, 0, box.h+b.em(0.3), w, mdStyle{size: b.base * 0.88, c: u.t.dim, align: -1})
		}
		return box
	case markdown.RowRich:
		if k.raw {
			return b.source(d, r, w)
		}
		blocks := markdown.Parse(k.text)
		h := b.blocks(blocks, 0, 0, w, u.t.text, false)
		if h == 0 { // hidden HTML
			return b.source(d, r, w)
		}
		return whole(h, edit.Pos{})
	}
	return b.text(d, r, 0, w, st, false)
}

// text lays a paragraph out, with a stop between all characters that show.
func (b *mdBuilder) text(d *doc, r markdown.Row, x, w int, st mdStyle, struck bool) *pageBox {
	u := b.u
	type char struct {
		at    int
		r     rune
		st    markdown.Style
		face  face
		size  float32
		adv   float32
		brk   bool // the line ends here
		space bool
	}
	content := d.content(r)
	runes, styles := []rune(content), markdown.Inline(content)
	pos := make([]edit.Pos, len(runes)+1)
	pos[0].Col = r.Prefix[0]
	for i, c := range runes {
		if pos[i+1] = pos[i]; c == '\n' {
			pos[i+1].Line++
			pos[i+1].Col = r.Prefix[pos[i+1].Line]
		} else {
			pos[i+1].Col++
		}
	}
	var chars []char
	for i, c := range runes {
		if styles[i].Mark {
			continue
		}
		k := char{at: i, r: c, st: styles[i], face: sans, size: st.size, space: c == ' ' || c == '\n' || c == '\t'}
		if struck {
			k.st.Strike = true
		}
		switch bold := st.bold || k.st.Bold; {
		case k.st.Code:
			if k.face, k.size = mono, st.size*0.88; bold {
				k.face = monoBold
			}
		case bold && k.st.Italic:
			k.face = sansBoldItalic
		case bold:
			k.face = sansBold
		case k.st.Italic:
			k.face = sansItalic
		}
		if c == '\n' {
			k.r = ' '
			k.brk = i > 0 && runes[i-1] == '\\' || i > 1 && runes[i-1] == ' ' && runes[i-2] == ' '
		}
		if !k.brk {
			k.adv = u.f.word(wordKey{face: k.face, px: k.size * u.scale, text: string(k.r)}).width
		}
		chars = append(chars, k)
	}
	stop := func(k, x int) pageStop {
		lo, hi := 0, len(runes)
		if k > 0 {
			lo = chars[k-1].at + 1
		}
		if k < len(chars) {
			hi = chars[k].at
		}
		s := pageStop{lo: pos[lo], hi: pos[hi], at: pos[hi], x: x}
		plain := k == 0
		if !plain {
			before := chars[k-1].st
			before.Strike = before.Strike && !struck
			plain = before == markdown.Style{}
		}
		if plain { // what is typed goes out of the style that follows
			s.at = s.lo
		}
		return s
	}
	lineH := u.dp(st.size * 1.6)
	if st.bold {
		lineH = u.dp(st.size * 1.35)
	}
	box := &pageBox{}
	for from := 0; ; {
		// The end of the line, after a space if there is one.
		to, used, space := from, float32(0), -1
		broken := false
		for to < len(chars) && !broken {
			c := chars[to]
			if !c.space && used+c.adv > float32(w) && to > from {
				if space > from {
					to = space
				}
				break
			}
			used += c.adv
			if to++; c.space {
				space = to
			}
			broken = c.brk
		}
		l := pageLine{y: box.h, h: lineH}
		at := float32(x)
		mid := l.y + lineH/2
		for k := from; k < to; {
			c, start := chars[k], at
			var text strings.Builder
			if c.st.Code {
				at += float32(u.dp(2.5))
				start = at
			}
			for ; k < to && chars[k].st == c.st && chars[k].brk == c.brk; k++ {
				l.stops = append(l.stops, stop(k, int(at)))
				text.WriteRune(chars[k].r)
				at += chars[k].adv
			}
			if c.brk {
				continue
			}
			color := st.c
			if c.st.Link != "" {
				color = u.t.done
			}
			run := image.Rect(int(start), l.y, int(at+0.99), l.y+lineH)
			if c.st.Code {
				pad, high := u.dp(3.5), u.dp(c.size*0.78)
				at += float32(u.dp(2.5))
				b.add(mdItem{kind: mdBox, r: image.Rect(run.Min.X-pad, mid-high, run.Max.X+pad, mid+high), c: b.surface()})
			}
			b.add(mdItem{kind: mdText, r: run, text: text.String(), size: c.size, face: c.face, c: color, link: c.st.Link, strike: c.st.Strike})
		}
		l.end = int(at)
		done := to == len(chars) && !broken
		if done {
			l.stops = append(l.stops, stop(to, int(at)))
		}
		box.lines = append(box.lines, l)
		box.h += lineH
		if from = to; done {
			return box
		}
	}
}

// source lays out lines that show as they are written: code, and the rest while
// the cursor is in it.
func (b *mdBuilder) source(d *doc, r markdown.Row, w int) *pageBox {
	u := b.u
	size := b.base * 0.88
	g := u.grid(size)
	pad := b.em(0.8)
	cols := max(8, (w-2*pad)/g.w)
	box := &pageBox{}
	at := len(b.m.items)
	b.add(mdItem{})
	lines := linesOf(d.buf, r)
	first, last := 0, len(lines)
	y := pad
	add := func(l pageLine) { box.lines = append(box.lines, l) }
	if head := lines[0]; r.Fenced {
		if first++; r.Closed && last > 1 {
			last--
		}
		if t := strings.TrimLeft(head, " "); !strings.HasPrefix(t, "---") {
			// The language is written in the corner.
			fence := len(head) - len(strings.TrimLeft(t, "`~"))
			small := b.base * 0.8
			h := u.dp(small * 1.5)
			y = b.em(0.45)
			l := pageLine{y: y, h: h}
			lang, x := []rune(head[fence:]), pad
			for i := range len(lang) + 1 {
				p := edit.Pos{Col: fence + i}
				if l.stops = append(l.stops, pageStop{lo: p, hi: p, at: p, x: x}); i == 0 {
					l.stops[0].lo.Col = 0
				}
				if i < len(lang) {
					x += u.width(string(lang[i]), small, sans)
				}
			}
			l.end = x
			label := string(lang)
			if label == "" {
				label = "Language"
			}
			b.add(mdItem{kind: mdText, r: image.Rect(pad, y, w, y+h), text: label, size: small, face: sans, c: u.t.faint})
			add(l)
			y += h + b.em(0.15)
		}
	}
	code := strings.Join(lines[first:last], "\n")
	var colors [][]span
	if lexer := lexers.Get(r.Lang); r.Lang != "" && lexer != nil {
		colors = highlightWith(lexer, code, u.t)
	}
	for i := first; i < last; i++ {
		line := []rune(lines[i])
		var spans []span
		if i-first < len(colors) {
			spans = colors[i-first]
		}
		parts := wrapLine(line, cols)
		for n, part := range parts {
			text := line[part[0]:part[1]]
			l := pageLine{y: y, h: g.h + u.dp(1.5), end: pad + column(text, len(text))*g.w}
			for k := range len(text) + 1 {
				if k == len(text) && n < len(parts)-1 {
					break
				}
				p := edit.Pos{Line: i, Col: part[0] + k}
				l.stops = append(l.stops, pageStop{lo: p, hi: p, at: p, x: pad + column(text, k)*g.w})
			}
			add(l)
			b.add(mdItem{kind: mdCells, r: image.Rect(pad, y, w-pad, y+g.h), size: size, code: text, spans: shift(spans, part[0], part[1])})
			y += l.h
		}
	}
	if n := len(box.lines); n > 0 && r.Closed { // the closing fence is the end of the code
		s := box.lines[n-1].stops
		s[len(s)-1].hi = edit.Pos{Line: len(lines) - 1, Col: 1 << 20}
	}
	box.h = y + pad
	b.m.items[at] = mdItem{kind: mdBox, r: image.Rect(0, 0, w, box.h), c: b.surface()}
	if r.Kind == markdown.RowCode {
		b.m.items[at].block = &markdown.Block{Code: code}
	}
	return box
}

/* Places */

// spot is a place for the cursor in the page.
type spot struct{ row, line, stop int }

func (m *page) stop(s spot) (pageRow, pageLine, pageStop) {
	r := m.laid[s.row]
	l := r.box.lines[s.line]
	return r, l, l.stops[s.stop]
}

func (m *page) pos(s spot) edit.Pos {
	r, _, k := m.stop(s)
	return edit.Pos{Line: r.From + k.at.Line, Col: k.at.Col}
}

// spot finds the place of a position in the source.
func (m *page) spot(p edit.Pos) spot {
	i, ok := slices.BinarySearchFunc(m.laid, p.Line, func(r pageRow, l int) int { return r.From - l })
	if !ok {
		i--
	}
	if i = max(i, 0); m.laid[i].box == nil {
		if next := m.near(i, 1); next >= 0 {
			return spot{row: next}
		}
		i = max(m.near(i, -1), 0)
	}
	p.Line -= m.laid[i].From
	lines := m.laid[i].box.lines
	for l := range lines {
		for s, k := range lines[l].stops {
			if !k.hi.Before(p) {
				return spot{i, l, s}
			}
		}
	}
	return spot{i, len(lines) - 1, len(lines[len(lines)-1].stops) - 1}
}

// near returns the closest row that shows in a direction, -1 if none.
func (m *page) near(i, step int) int {
	for i += step; i >= 0 && i < len(m.laid); i += step {
		if m.laid[i].box != nil {
			return i
		}
	}
	return -1
}

func (m *page) step(s spot, step int) (spot, bool) {
	lines := m.laid[s.row].box.lines
	switch {
	case step > 0 && s.stop+1 < len(lines[s.line].stops):
		s.stop++
	case step > 0 && s.line+1 < len(lines):
		s.line, s.stop = s.line+1, 0
	case step < 0 && s.stop > 0:
		s.stop--
	case step < 0 && s.line > 0:
		s.line--
		s.stop = len(lines[s.line].stops) - 1
	default:
		i := m.near(s.row, step)
		if i < 0 {
			return s, false
		}
		if s = (spot{row: i}); step < 0 {
			lines = m.laid[i].box.lines
			s.line = len(lines) - 1
			s.stop = len(lines[s.line].stops) - 1
		}
	}
	return s, true
}

// after returns the character after a place, a space at the end of a row.
func (m *page) after(b *edit.Buffer, s spot) rune {
	r, _, k := m.stop(s)
	if l := b.Lines[min(r.From+k.hi.Line, len(b.Lines)-1)]; k.hi.Col < len(l) {
		return l[k.hi.Col]
	}
	return ' '
}

// word moves to the next word, or the previous one.
func (m *page) word(b *edit.Buffer, s spot, step int) spot {
	letter := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	in := false
	for {
		next, ok := m.step(s, step)
		if !ok {
			return s
		}
		crossed := next
		if step > 0 {
			crossed = s
		}
		if is := letter(m.after(b, crossed)); in && !is {
			return s
		} else if in = is; next.row != s.row && !is {
			return next
		}
		s = next
	}
}

// vertical moves by a number of lines, keeping to the same column.
func (m *page) vertical(s spot, n int) (spot, bool) {
	_, _, k := m.stop(s)
	if m.goal < 0 {
		m.goal = k.x
	}
	step := 1
	if n < 0 {
		n, step = -n, -1
	}
	for range n {
		if l := s.line + step; l >= 0 && l < len(m.laid[s.row].box.lines) {
			s.line = l
		} else if i := m.near(s.row, step); i >= 0 {
			if s.row, s.line = i, 0; step < 0 {
				s.line = len(m.laid[i].box.lines) - 1
			}
		} else {
			return s, false
		}
	}
	s.stop = m.closest(s, m.goal)
	return s, true
}

func (m *page) closest(s spot, x int) int {
	best, stops := 0, m.laid[s.row].box.lines[s.line].stops
	for i, k := range stops {
		if abs(k.x-x) <= abs(stops[best].x-x) {
			best = i
		}
	}
	return best
}

// under returns the row at a height, the closest one between two of them.
func (m *page) under(y int) int {
	best, far := -1, 0
	for i, r := range m.laid {
		if r.box == nil {
			continue
		}
		off := max(r.y-y, y-(r.y+r.box.h), 0)
		if best < 0 || off < far {
			best, far = i, off
		}
	}
	return best
}

func (m *page) at(p image.Point) spot {
	s := spot{row: max(m.under(p.Y), 0)}
	r := m.laid[s.row]
	for i, l := range r.box.lines {
		if p.Y >= r.y+l.y {
			s.line = i
		}
	}
	s.stop = m.closest(s, p.X-m.x)
	return s
}
