package ui

import (
	"image"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ermos/termide/internal/markdown"
)

// mdBuilder places the blocks of a document. Everything is measured once, then
// drawing only looks for what is visible.
type mdBuilder struct {
	u    *UI
	m    *mdDoc
	dir  string
	base float32
	x    int // of the text
	full int // width of the page
}

func (u *UI) layoutMarkdown(d *doc, w int) {
	m := &d.md
	size := float32(u.core.Config.FontSize) + 1.5
	k := mdKey{m.version, w, u.pictures, size, u.scale, m.theme, u.f}
	if m.blocks == nil || m.key == k {
		return
	}
	m.key, m.items, m.marks = k, m.items[:0], m.marks[:0]
	b := &mdBuilder{u: u, m: m, dir: d.dir(), base: size}
	side := u.dp(28)
	inner := min(w-2*side, u.dp(size*50)) // some 80 characters are easier to read
	x := side
	if d.view == mdPreview {
		x = max(side, (w-inner)/2)
	}
	b.x, b.full = x, w
	m.h = b.blocks(m.blocks, x, u.dp(20), max(inner, u.dp(80)), u.t.text, false) + u.dp(60)
}

func (b *mdBuilder) add(it mdItem) { b.m.items = append(b.m.items, it) }

func (b *mdBuilder) mark(line, y int) {
	if n := len(b.m.marks); n == 0 || line > b.m.marks[n-1].line && y > b.m.marks[n-1].y {
		b.m.marks = append(b.m.marks, mdMark{line, y})
	}
}

// em is a length relative to the size of the text.
func (b *mdBuilder) em(v float32) int { return b.u.dp(v * b.base) }

func (b *mdBuilder) blocks(list []*markdown.Block, x, y, w int, c rgba, tight bool) int {
	for i, k := range list {
		if i > 0 {
			switch {
			case k.Kind == markdown.Heading:
				y += b.em(1.7)
			case tight:
				y += b.em(0.3)
			case list[i-1].Kind == markdown.Heading:
				y += b.em(0.6)
			default:
				y += b.em(0.95)
			}
		}
		if k.Kind != markdown.List { // its first item has the same line
			b.mark(k.Line, y)
		}
		y = b.block(k, x, y, w, c)
	}
	return y
}

var headingSizes = [...]float32{1.85, 1.45, 1.2, 1.05, 1, 1}

func (b *mdBuilder) block(k *markdown.Block, x, y, w int, c rgba) int {
	u := b.u
	switch k.Kind {
	case markdown.Heading:
		return b.flow(k.Text, x, y, w, mdStyle{size: b.base * headingSizes[min(max(k.Level, 1), 6)-1], bold: true, c: u.t.text, align: -1})
	case markdown.Rule:
		b.add(mdItem{kind: mdBox, r: image.Rect(x, y+b.em(0.5), x+w, y+b.em(0.5)+max(1, u.dp(1))), c: u.t.hover})
		return y + b.em(1)
	case markdown.Code:
		return b.code(k, x, y, w)
	case markdown.Quote:
		bar := u.t.faint
		at := len(b.m.items)
		b.add(mdItem{kind: mdBox})
		top, left := y, x+b.em(1.1)
		if k.Alert != "" {
			bar = map[string]rgba{"Note": u.t.done, "Tip": u.t.added, "Important": u.t.keyword, "Warning": u.t.attention, "Caution": u.t.failed}[k.Alert]
			y = b.flow([]markdown.Span{{Text: k.Alert}}, left, y, w, mdStyle{size: b.base, bold: true, c: bar, align: -1}) + b.em(0.2)
		} else {
			c = u.t.dim
		}
		y = b.blocks(k.Blocks, left, y, w-b.em(1.1), c, false)
		b.m.items[at].r, b.m.items[at].c = image.Rect(x, top, x+u.dp(3), y), bar
		return y
	case markdown.List:
		return b.list(k, x, y, w, c)
	case markdown.Table:
		return b.table(k, x, y, w, c)
	}
	return b.flow(k.Text, x, y, w, mdStyle{size: b.base, c: c, align: -1})
}

func (b *mdBuilder) list(k *markdown.Block, x, y, w int, c rgba) int {
	u := b.u
	indent := b.em(1.6)
	for _, it := range k.Blocks {
		if it.Number > 0 {
			indent = max(indent, u.width(itoa(it.Number)+".", b.base, sans)+b.em(0.6))
		}
	}
	line := b.em(1.6)
	for i, it := range k.Blocks {
		if i > 0 {
			y += b.em(0.3)
		}
		b.mark(it.Line, y)
		switch {
		case it.Task:
			s := b.em(1.05)
			top := y + (line-s)/2
			b.add(mdItem{kind: mdCheck, r: image.Rect(x, top, x+s, top+s), line: it.Line, done: it.Done})
		case it.Number > 0:
			n := itoa(it.Number) + "."
			right := x + indent - b.em(0.5)
			b.add(mdItem{kind: mdText, r: image.Rect(right-u.width(n, b.base, sans), y, right, y+line), text: n, size: b.base, face: sans, c: u.t.faint})
		default:
			b.add(mdItem{kind: mdDot, r: image.Rect(x+b.em(0.3), y, x+b.em(0.8), y+line), c: u.t.faint})
		}
		text := c
		if it.Done {
			text = u.t.faint
		}
		own := min(1, len(it.Blocks)) // what is under a done task may not be
		first := it.Blocks[:own]
		if it.Done && own == 1 && len(first[0].Text) > 0 {
			struck := *first[0]
			struck.Text = slices.Clone(struck.Text)
			for i := range struck.Text {
				struck.Text[i].Strike = true
			}
			first = []*markdown.Block{&struck}
		}
		end := b.blocks(first, x+indent, y, w-indent, text, true)
		if len(it.Blocks) > own {
			end = b.blocks(it.Blocks[own:], x+indent, end+b.em(0.3), w-indent, c, true)
		}
		y = max(end, y+line)
	}
	return y
}

func (b *mdBuilder) code(k *markdown.Block, x, y, w int) int {
	u := b.u
	problem := ""
	if g := b.m.diagrams[k.Code]; g != nil && k.Lang == "mermaid" {
		if g.scene != nil {
			return b.diagram(g, x, y, w)
		}
		problem = g.err
	}
	g := u.grid(b.base * 0.88)
	pad := b.em(0.8)
	cols := max(8, (w-2*pad)/g.w)
	at := len(b.m.items)
	b.add(mdItem{})
	top := y
	y += pad
	spans := b.m.colors[k]
	for i, l := range strings.Split(k.Code, "\n") {
		line := []rune(l)
		var colors []span
		if i < len(spans) {
			colors = spans[i]
		}
		for _, part := range wrapLine(line, cols) {
			b.add(mdItem{
				kind: mdCells, r: image.Rect(x+pad, y, x+w-pad, y+g.h), size: b.base * 0.88,
				code: line[part[0]:part[1]], spans: shift(colors, part[0], part[1]),
			})
			y += g.h + u.dp(1.5)
		}
	}
	y += pad
	b.m.items[at] = mdItem{kind: mdBox, r: image.Rect(x, top, x+w, y), c: b.surface(), block: k}
	if problem != "" {
		y = b.flow([]markdown.Span{{Text: problem}}, x, y+b.em(0.3), w, mdStyle{size: b.base * 0.88, c: u.t.dim, align: -1})
	}
	return y
}

// diagram places a diagram at its own size. One that is wider than the text may
// use the margins, then it is reduced.
func (b *mdBuilder) diagram(g *diagram, x, y, w int) int {
	u := b.u
	pad := b.em(0.8)
	natural := u.dp(float32(g.scene.Width) * b.base / diagramFont)
	if x == b.x && natural+2*pad > w {
		wide := min(natural+2*pad, b.full-2*u.dp(12))
		if wide > w {
			x, w = max(u.dp(12), x-(wide-w)/2), wide
		}
	}
	iw := max(1, min(natural, w-2*pad))
	ih := max(1, int(float64(iw)*g.scene.Height/g.scene.Width))
	b.add(mdItem{kind: mdBox, r: image.Rect(x, y, x+w, y+ih+2*pad), c: b.surface()})
	left := x + (w-iw)/2
	b.add(mdItem{kind: mdDiagram, r: image.Rect(left, y+pad, left+iw, y+pad+ih), diagram: g})
	return y + ih + 2*pad
}

func (b *mdBuilder) surface() rgba { return b.u.t.surface() }

/* Text */

type mdStyle struct {
	size  float32
	bold  bool
	c     rgba
	align int
}

// mdWord is a part of a line that is drawn at once.
type mdWord struct {
	markdown.Span
	size  float32
	face  face
	w     int
	pad   int  // on the left
	space bool // before it
	span  int  // where it comes from
}

func (b *mdBuilder) words(spans []markdown.Span, st mdStyle) []mdWord {
	u := b.u
	var out []mdWord
	space := false
	for i, s := range spans {
		if s.Image != "" && b.picture(s.Image) == nil {
			// An image that cannot be shown is a link to it.
			if s.Link == "" {
				s.Link = s.Image
			}
			if s.Image = ""; s.Text == "" {
				s.Text = "image"
			}
		}
		if s.Break || s.Image != "" {
			out = append(out, mdWord{Span: s, span: i})
			space = false
			continue
		}
		w := mdWord{Span: s, size: st.size, span: i, face: sans}
		switch bold := s.Bold || st.bold; {
		case s.Code:
			w.face, w.size = mono, st.size*0.88
			if bold {
				w.face = monoBold
			}
		case bold && s.Italic:
			w.face = sansBoldItalic
		case bold:
			w.face = sansBold
		case s.Italic:
			w.face = sansItalic
		}
		fields := strings.Fields(s.Text)
		if len(fields) == 0 {
			space = space || s.Text != ""
			continue
		}
		space = space || strings.TrimLeft(s.Text, " \t\n") != s.Text
		for j, f := range fields {
			w.Text, w.space, w.pad = f, space || j > 0, 0
			w.w = u.width(f, w.size, w.face)
			if s.Code {
				if j == 0 {
					w.pad = u.dp(4)
				}
				if w.w += w.pad; j == len(fields)-1 {
					w.w += u.dp(4)
				}
			}
			out = append(out, w)
		}
		space = strings.TrimRight(s.Text, " \t\n") != s.Text
	}
	return out
}

// picture returns an image that can be shown, or nil.
func (b *mdBuilder) picture(src string) *mdPicture {
	path := b.imagePath(src)
	if path == "" {
		return nil
	}
	if img := b.u.picture(path); img.ready {
		return img
	}
	return nil
}

func (b *mdBuilder) imagePath(src string) string {
	if strings.HasPrefix(src, "//") {
		src = "https:" + src
	}
	if onWeb(src) && b.u.core.Config.WebImages {
		return src
	}
	if strings.Contains(src, "://") || strings.HasPrefix(src, "data:") || src == "" {
		return ""
	}
	src, _, _ = strings.Cut(src, "?")
	if s, err := url.PathUnescape(src); err == nil {
		src = s
	}
	if filepath.IsAbs(src) {
		// Usually from the root of the project, unless it is a pasted image.
		if path := filepath.Join(b.u.core.Root, src); exists(path) || !exists(src) {
			return path
		}
		return src
	}
	return filepath.Join(b.dir, src)
}

// flow draws a text on as many lines as needed and returns its bottom.
func (b *mdBuilder) flow(spans []markdown.Span, x, y, w int, st mdStyle) int {
	u := b.u
	gap := u.width(" ", st.size, sans)
	lineH := u.dp(st.size * 1.6)
	if st.bold {
		lineH = u.dp(st.size * 1.35)
	}
	var line []mdWord
	used := 0
	flush := func() {
		if len(line) == 0 {
			return
		}
		at, box := x, 0 // the background of the current code
		if st.align >= 0 {
			at += max(0, w-used) * (st.align + 1) / 2
		}
		for i, k := range line {
			from, end := at, at
			if k.space && i > 0 {
				at += gap
			}
			joined := i > 0 && line[i-1].span == k.span
			if !joined {
				from = at
			}
			mid := y + lineH/2
			if k.Code && joined {
				b.m.items[box].r.Max.X = at + k.w
			} else if k.Code {
				box = len(b.m.items)
				b.add(mdItem{kind: mdBox, r: image.Rect(from, mid-u.dp(k.size*0.78), at+k.w, mid+u.dp(k.size*0.78)), c: b.surface()})
			}
			c := st.c
			if k.Link != "" {
				c = u.t.done
			}
			left := at + k.pad
			if joined && !k.Code { // so that lines and links have no holes
				left = from
			}
			reach := 0 // the stroke goes through the space before
			if i > 0 && k.Strike && line[i-1].Strike {
				reach = left - end
			}
			text := k.Text
			if left < at {
				text = " " + text
			}
			b.add(mdItem{
				kind: mdText, r: image.Rect(left, y, at+k.w, y+lineH), text: text, size: k.size, face: k.face, c: c,
				link: k.Link, strike: k.Strike, reach: reach,
			})
			at += k.w
		}
		line, used = nil, 0
		y += lineH
	}
	words := b.words(spans, st)
	for i := 0; i < len(words); {
		k := words[i]
		if k.Break {
			if len(line) == 0 {
				y += lineH / 2
			}
			flush()
			i++
			continue
		}
		if k.Image != "" {
			flush()
			img := b.picture(k.Image)
			size := img.op.Size()
			iw := int(float32(size.X) * u.scale / 2) // pictures are made for sharp screens
			if k.Width > 0 {
				iw = u.dp(float32(k.Width))
			}
			iw = max(1, min(iw, w))
			ih := max(1, size.Y*iw/size.X)
			left := x + max(0, w-iw)*(st.align+1)/2
			b.add(mdItem{kind: mdImage, r: image.Rect(left, y, left+iw, y+ih), text: b.imagePath(k.Image), link: k.Link})
			y += ih + b.em(0.3)
			i++
			continue
		}
		// Words without a space between them stay together.
		j, need := i+1, k.w
		for j < len(words) && !words[j].space && !words[j].Break && words[j].Image == "" {
			need += words[j].w
			j++
		}
		if k.space && len(line) > 0 {
			need += gap
		}
		if used+need > w && len(line) > 0 {
			flush()
			if k.space {
				need -= gap
			}
		}
		if need > w {
			words = append(words[:i:i], append(b.split(words[i:j], w), words[j:]...)...)
			// Each piece now fits, and starts a line.
			line, used = append(line, words[i]), used+words[i].w
			flush()
			i++
			continue
		}
		line, used = append(line, words[i:j]...), used+need
		i = j
	}
	flush()
	return y
}

// split cuts words that are too long for a line, such as addresses.
func (b *mdBuilder) split(words []mdWord, w int) []mdWord {
	var out []mdWord
	for _, k := range words {
		runes := []rune(k.Text)
		for len(runes) > 0 {
			n, used := 0, k.pad
			for n < len(runes) {
				used += b.u.width(string(runes[n]), k.size, k.face)
				if used > w && n > 0 {
					break
				}
				n++
			}
			part := k
			part.Text, part.space = string(runes[:n]), true
			part.w = k.pad + b.u.width(part.Text, k.size, k.face)
			out = append(out, part)
			runes = runes[n:]
		}
	}
	return out
}

/* Tables */

func (b *mdBuilder) table(k *markdown.Block, x, y, w int, c rgba) int {
	u := b.u
	n := 0
	for _, r := range k.Rows {
		n = max(n, len(r))
	}
	if n == 0 {
		return y
	}
	pad := b.em(0.7)
	style := func(row int) mdStyle { return mdStyle{size: b.base * 0.95, bold: row == 0, c: c, align: -1} }
	gap := u.width(" ", b.base, sans)
	least, best := make([]int, n), make([]int, n)
	for i, r := range k.Rows {
		for j, cell := range r {
			total := 0
			for _, word := range b.words(cell.Text, style(i)) {
				least[j] = max(least[j], min(word.w, w/3))
				total += word.w + gap
			}
			best[j] = max(best[j], total)
		}
	}
	room, sumLeast, sumBest := w-2*pad*n, 0, 0
	for j := range n {
		best[j] = max(best[j], least[j], u.dp(20))
		sumLeast, sumBest = sumLeast+least[j], sumBest+best[j]
	}
	cols := best
	if sumBest > room {
		for j := range n {
			if sumLeast >= room {
				cols[j] = max(u.dp(20), room*max(least[j], 1)/max(sumLeast, 1))
			} else {
				cols[j] = least[j] + (best[j]-least[j])*(room-sumLeast)/max(sumBest-sumLeast, 1)
			}
		}
	}
	width := 2 * pad * n
	for _, v := range cols {
		width += v
	}
	thin := max(1, u.dp(1))
	for i, r := range k.Rows {
		b.mark(k.Line+i+min(i, 1), y) // the second line only has dashes
		bottom, at := y, x
		for j, cell := range r {
			st := style(i)
			st.align = cell.Align
			bottom = max(bottom, b.flow(cell.Text, at+pad, y+b.em(0.35), cols[j], st))
			at += cols[j] + 2*pad
		}
		y = max(bottom, y+b.em(1.3)) + b.em(0.35)
		line := u.t.border
		if i == 0 {
			line = u.t.faint
		}
		b.add(mdItem{kind: mdBox, r: image.Rect(x, y, x+width, y+thin), c: line})
		y += thin
	}
	return y
}
