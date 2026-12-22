package ui

import (
	"image"
	_ "image/gif" // the other formats are registered with the fonts
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"github.com/alecthomas/chroma/v2/lexers"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // common in documentation

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/markdown"
)

// mdView is how a Markdown file is shown.
type mdView int

const (
	mdPreview mdView = iota
	mdSplit
	mdEdit
)

const (
	maxPreview   = 1 << 20 // bytes
	maxImageSide = 2048    // pixels, larger ones are reduced
	maxImageArea = 64 << 20
)

// mdDoc is the preview of a document.
type mdDoc struct {
	blocks  []*markdown.Block
	colors  map[*markdown.Block][][]span
	version int // of the buffer it comes from, -1 if none
	theme   *theme
	parsing bool
	tooBig  bool

	items []mdItem
	marks []mdMark
	key   mdKey
	h     int
	y     int
	leads bool // it was scrolled last, so the source follows it
}

type mdKey struct {
	version, w, images int
	size, scale        float32
	theme              *theme
	fonts              *fonts
}

// mdMark ties a line of the source to a place in the preview.
type mdMark struct{ line, y int }

type mdKind int

const (
	mdText mdKind = iota
	mdBox
	mdCells
	mdImage
	mdCheck
	mdDot
)

type mdItem struct {
	kind   mdKind
	r      rect // from the top left corner of the document
	text   string
	size   float32
	face   face
	c      rgba
	link   string
	strike bool
	code   []rune
	spans  []span
	line   int             // of a task
	done   bool            // same
	block  *markdown.Block // of the box of some code
}

func isMarkdown(path string) bool {
	return slices.Contains([]string{".md", ".markdown", ".mdx", ".mdown"}, strings.ToLower(filepath.Ext(path)))
}

/* Modes */

// markdown returns the Markdown file in front in a window, or nil.
func (u *UI) markdown(p *core.Pane) *doc {
	if p == nil || p.Kind != core.Editor {
		return nil
	}
	if d := u.activeDoc(p); d != nil && isMarkdown(d.path) {
		return d
	}
	return nil
}

// showSource makes the source of a document visible.
func (d *doc) showSource() {
	if d.view == mdPreview && isMarkdown(d.path) {
		d.view = mdSplit
	}
}

func (u *UI) cycleMarkdown() {
	d := u.markdown(u.core.FocusedPane())
	if d == nil {
		u.say("This is not a Markdown file")
		return
	}
	d.view = (d.view + 1) % 3
	d.follow = d.view != mdPreview
}

// viewChoices draws the modes in the title of a window.
func (u *UI) viewChoices(p *core.Pane, x, right, y int) int {
	d := u.markdown(p)
	if d == nil {
		return x
	}
	names := []string{"Preview", "Split", "Edit"}
	w := 0
	for _, n := range names {
		w += u.buttonWidth(n)
	}
	if x+w > right {
		return x
	}
	for i, n := range names {
		x = u.choice("view-"+strings.ToLower(n)+":"+p.ID, x, y, n, d.view == mdView(i), func() {
			u.focusPane(p.ID)
			d.view = mdView(i)
		})
	}
	return x + u.dp(8)
}

func (u *UI) newMarkdown() {
	dir := u.core.Root
	u.ask("Name of the Markdown file, in "+u.core.Short(dir), "notes.md", func(s string) {
		if s = strings.TrimSpace(s); s == "" {
			return
		}
		if !isMarkdown(s) {
			s += ".md"
		}
		path := filepath.Join(dir, s)
		if err := files.Create(path, false); err != nil {
			u.say(err.Error())
			return
		}
		u.openFile(path, 0)
		u.doc(path).view = mdSplit
	})
}

/* Keyboard */

// markdownKey handles the shortcuts that only make sense while writing.
func (u *UI) markdownKey(chord string) bool {
	d := u.markdown(u.core.FocusedPane())
	if d == nil || d.view == mdPreview || u.input != nil {
		return false
	}
	switch chord {
	case "cmd+b":
		d.buf.Wrap("**")
	case "cmd+i":
		d.buf.Wrap("*")
	case "cmd+k":
		text := d.buf.Selected()
		d.buf.Insert("[" + text + "]()")
		back := 1
		if text == "" {
			back = 3
		}
		d.buf.MoveTo(edit.Pos{Line: d.buf.Cur.Line, Col: d.buf.Cur.Col - back}, false)
	default:
		return false
	}
	d.follow = true
	return true
}

func (u *UI) previewKey(p *core.Pane, d *doc, chord string) {
	step, page := u.dp(48), u.paneView(p.ID).content.Dy()-u.dp(48)
	switch chord {
	case "down":
		d.md.y += step
	case "up":
		d.md.y -= step
	case "pagedown", "space":
		d.md.y += page
	case "pageup", "shift+space":
		d.md.y -= page
	case "home", "cmd+up":
		d.md.y = 0
	case "end", "cmd+down":
		d.md.y = d.md.h
	case "enter":
		d.view = mdSplit
		d.md.leads = true
	}
}

var webAddress = regexp.MustCompile(`^https?://\S+$`)

/* Drawing */

func (u *UI) drawMarkdown(p *core.Pane, d *doc, r rect, focused bool) {
	if u.gotos[d.path] > 0 {
		d.showSource()
	}
	m := &d.md
	if !d.loaded || d.view == mdEdit {
		u.drawDoc(p, d, r, focused)
		return
	}
	left, right := r, r
	if d.view == mdSplit {
		if r.Dx() >= u.dp(640) {
			mid := r.Min.X + r.Dx()/2
			left.Max.X, right.Min.X = mid, mid+u.dp(1)
			u.fill(image.Rect(mid, r.Min.Y, mid+u.dp(1), r.Max.Y), u.t.border)
		} else {
			mid := r.Min.Y + r.Dy()/2
			left.Max.Y, right.Min.Y = mid, mid+u.dp(1)
			u.fill(image.Rect(r.Min.X, mid, r.Max.X, mid+u.dp(1)), u.t.border)
		}
	}
	u.parseMarkdown(d)
	u.layoutMarkdown(d, right.Dx())
	limit := max(0, m.h-right.Dy())
	if d.view == mdPreview {
		if d.conflict { // the bar that solves it is above the source
			d.view = mdSplit
		}
		m.leads = true
		m.y = min(max(m.y, 0), limit)
		u.drawPreview(p, d, right)
		return
	}
	lineH := u.grid(float32(u.core.Config.FontSize)).h + u.dp(2)
	if m.y = min(max(m.y, 0), limit); m.leads && !d.follow && len(d.rows) > 0 {
		line, part := m.lineAt(m.y)
		at := d.rowOf(edit.Pos{Line: line})
		next := d.rowOf(edit.Pos{Line: line + 1})
		d.y = int((float32(at) + part*float32(max(next-at, 1))) * float32(lineH))
	}
	u.drawDoc(p, d, left, focused)
	if !m.leads && len(d.rows) > 0 {
		i := min(d.y/lineH, len(d.rows)-1)
		line := d.rows[i].line
		first, next := d.rowOf(edit.Pos{Line: line}), d.rowOf(edit.Pos{Line: line + 1})
		part := (float32(d.y)/float32(lineH) - float32(first)) / float32(max(next-first, 1))
		m.y = min(m.yAt(line, min(part, 1)), limit)
	}
	u.drawPreview(p, d, right)
}

func (u *UI) parseMarkdown(d *doc) {
	m := &d.md
	if m.parsing || m.blocks != nil && m.version == d.buf.Version && m.theme == u.t {
		return
	}
	text, version, t := d.buf.Text(), d.buf.Version, u.t
	if m.tooBig = len(text) > maxPreview; m.tooBig {
		m.blocks, m.version, m.theme = []*markdown.Block{}, version, t
		return
	}
	m.parsing = true
	u.async(func() func() {
		blocks := markdown.Parse(text)
		if blocks == nil {
			blocks = []*markdown.Block{}
		}
		colors := map[*markdown.Block][][]span{}
		colorBlocks(blocks, colors, t)
		return func() {
			m.parsing = false
			m.blocks, m.colors, m.version, m.theme = blocks, colors, version, t
		}
	})
}

func colorBlocks(list []*markdown.Block, out map[*markdown.Block][][]span, t *theme) {
	for _, b := range list {
		if b.Kind == markdown.Code && b.Lang != "" {
			if lexer := lexers.Get(b.Lang); lexer != nil {
				out[b] = highlightWith(lexer, b.Code, t)
			}
		}
		colorBlocks(b.Blocks, out, t)
	}
}

// yAt returns the place of a line of the source, part being how far in it.
func (m *mdDoc) yAt(line int, part float32) int {
	i, _ := slices.BinarySearchFunc(m.marks, line+1, func(k mdMark, l int) int { return k.line - l })
	from, to := mdMark{}, mdMark{line + 1, m.h}
	if i > 0 {
		from = m.marks[i-1]
	}
	if i < len(m.marks) {
		to = m.marks[i]
	}
	at := (float32(line-from.line) + part) / float32(max(to.line-from.line, 1))
	return from.y + int(at*float32(to.y-from.y))
}

func (m *mdDoc) lineAt(y int) (line int, part float32) {
	i, _ := slices.BinarySearchFunc(m.marks, y+1, func(k mdMark, y int) int { return k.y - y })
	if i == 0 || len(m.marks) == 0 {
		return 0, 0
	}
	from := m.marks[i-1]
	to := mdMark{from.line + 1, max(m.h, from.y+1)}
	if i < len(m.marks) {
		to = m.marks[i]
	}
	at := float32(from.line) + float32(y-from.y)/float32(max(to.y-from.y, 1))*float32(to.line-from.line)
	return int(at), at - float32(int(at))
}

func (u *UI) drawPreview(p *core.Pane, d *doc, r rect) {
	m := &d.md
	switch {
	case m.tooBig:
		u.para(r.Min.X+u.dp(14), r.Min.Y+u.dp(14), r.Dx()-u.dp(28), "This file is too large for a preview.", 12.5, sans, u.t.dim, 3)
		return
	case m.blocks == nil:
		return
	}
	origin := image.Pt(r.Min.X, r.Min.Y-m.y)
	under := func(q image.Point) *mdItem {
		q = q.Sub(origin)
		for i := range m.items {
			if it := &m.items[i]; (it.link != "" || it.kind == mdCheck) && q.In(it.r) {
				return it
			}
		}
		return nil
	}
	h := hit{r: r, id: "md:" + p.ID}
	if u.mouse.In(r) {
		if it := under(u.mouse); it != nil {
			h.cursor = pointer.CursorPointer
			if it.kind != mdCheck {
				h.tip = it.link
			}
		}
	}
	h.press = func(e pointer.Event, clicks int) {
		u.focusPane(p.ID)
		q := e.Position.Round()
		if it := under(q); it != nil {
			if it.kind == mdCheck {
				u.toggleTask(d, it.line)
			} else {
				u.followMarkdown(d, it.link)
			}
			return
		}
		if clicks == 2 {
			line, _ := m.lineAt(q.Y - origin.Y)
			d.showSource()
			d.buf.MoveTo(edit.Pos{Line: line}, false)
			d.follow = true
		}
	}
	h.menu = func(pointer.Event) {
		u.focusPane(p.ID)
		u.menu([]menuItem{
			{"Copy the document", func() { u.copy(d.buf.Text()) }},
			{"Copy the path", func() { u.copy(d.path) }},
			{"Show in Finder", func() { reveal(d.path) }},
		})
	}
	h.scroll = func(e pointer.Event) { m.y += int(e.Scroll.Y); m.leads = true }
	u.hit(h)
	u.within(r, func() {
		if len(m.blocks) == 0 {
			u.str(r.Min.X+u.dp(24), r.Min.Y+u.dp(28), "Nothing to preview yet", 12.5, sans, u.t.faint, 0)
		}
		for i := range m.items {
			it := &m.items[i]
			if at := it.r.Add(origin); at.Max.Y >= r.Min.Y && at.Min.Y <= r.Max.Y {
				u.drawItem(p, it, at)
			}
		}
	})
	u.thumb(r, m.y, r.Dy(), m.h)
}

func (u *UI) drawItem(p *core.Pane, it *mdItem, r rect) {
	mid := r.Min.Y + r.Dy()/2
	switch it.kind {
	case mdText:
		u.str(r.Min.X, mid, it.text, it.size, it.face, it.c, 0)
		if it.strike {
			u.fill(image.Rect(r.Min.X, mid, r.Max.X, mid+max(1, u.dp(1))), it.c)
		}
	case mdBox:
		u.round(r, min(6, float32(min(r.Dx(), r.Dy()))/2/u.scale), it.c)
		if it.block != nil && u.mouse.In(r) {
			// Above the text, which is drawn later.
			defer u.button("md-copy:"+p.ID, r.Max.X-u.buttonWidth("Copy")-u.dp(6), r.Min.Y+u.dp(18), "Copy", false, func() {
				u.copy(it.block.Code)
				u.say("Copied")
			})
		}
	case mdCells:
		u.code(u.grid(it.size), r.Min.X, r.Min.Y, it.code, it.spans, u.t.text)
	case mdImage:
		if img := u.images[it.text]; img != nil && img.ready {
			s := float32(r.Dx()) / float32(img.op.Size().X)
			defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(s, s)).Offset(pt(r.Min.X, r.Min.Y))).Push(u.ops).Pop()
			defer clip.Rect{Max: img.op.Size()}.Push(u.ops).Pop()
			img.op.Add(u.ops)
			paint.PaintOp{}.Add(u.ops)
		}
	case mdDot:
		u.dot(r.Min.X+r.Dx()/2, mid, 5, it.c)
	case mdCheck:
		if !it.done {
			u.outline(r, 4, 1.2, u.t.faint)
			return
		}
		u.round(r, 4, u.t.accent)
		s := float32(r.Dx())
		o := pt(r.Min.X, r.Min.Y)
		u.stroke(u.t.onAccent, 1.6, o.Add(f32.Pt(s*0.26, s*0.52)), o.Add(f32.Pt(s*0.44, s*0.7)), o.Add(f32.Pt(s*0.75, s*0.32)))
	}
}

// toggleTask ticks a task in the source. It is saved at once if the rest of the
// file is.
func (u *UI) toggleTask(d *doc, line int) {
	if d.md.version != d.buf.Version || line >= len(d.buf.Lines) {
		return // the preview is about to change
	}
	at, mark, ok := markdown.Checkbox(string(d.buf.Lines[line]))
	if !ok {
		return
	}
	clean := !d.modified() && !d.conflict
	d.buf.Replace(edit.Pos{Line: line, Col: at}, edit.Pos{Line: line, Col: at + 1}, mark)
	if clean {
		u.write(d, d.disk)
	}
}

func (u *UI) followMarkdown(d *doc, link string) {
	target, err := url.Parse(link)
	switch {
	case err != nil:
		u.say("This link is not valid: " + link)
	case target.Scheme == "http" || target.Scheme == "https" || target.Scheme == "mailto":
		openExternal(link)
	case target.Scheme != "":
		u.say("This link is not a web address: " + link)
	case target.Path == "":
		for i, b := range d.md.blocks {
			if b.Kind == markdown.Heading && markdown.Slug(markdown.Plain(b.Text)) == target.Fragment {
				d.md.y, d.md.leads = d.md.yAt(d.md.blocks[i].Line, 0), true
				return
			}
		}
		u.say("There is no heading for " + link)
	default:
		path := target.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(d.dir(), path)
		} else if u.core.Root != "" { // from the root of the repository
			path = filepath.Join(u.core.Root, path)
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			u.say("There is no file at " + u.core.Short(path))
			return
		}
		u.openFile(path, 0)
	}
}

/* Images */

type mdPicture struct {
	op    paint.ImageOp
	ready bool
	mod   time.Time
}

// picture returns a local image, which shows up later if it is not loaded yet.
// Remote ones are never fetched: opening a file must not call anyone.
func (u *UI) picture(path string) *mdPicture {
	if img := u.images[path]; img != nil {
		return img
	}
	img := &mdPicture{}
	u.images[path] = img
	u.async(func() func() {
		src, mod := loadPicture(path)
		return func() {
			img.mod = mod
			if src != nil {
				img.op, img.ready = paint.NewImageOp(src), true
				u.pictures++
			}
		}
	})
	return img
}

func loadPicture(path string) (image.Image, time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, time.Time{}
	}
	c, _, err := image.DecodeConfig(f)
	if err != nil || c.Width*c.Height > maxImageArea || c.Width < 1 || c.Height < 1 {
		return nil, info.ModTime()
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, info.ModTime()
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, info.ModTime()
	}
	side := max(c.Width, c.Height)
	if side <= maxImageSide {
		return src, info.ModTime()
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, c.Width*maxImageSide/side), max(1, c.Height*maxImageSide/side)))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst, info.ModTime()
}

// reloadPictures forgets the images that changed on disk.
func (u *UI) reloadPictures() {
	for path, img := range u.images {
		u.async(func() func() {
			info, err := os.Stat(path)
			if err != nil || info.ModTime().Equal(img.mod) {
				return nil
			}
			return func() {
				if u.images[path] == img && !img.mod.IsZero() || err == nil && img.mod.IsZero() && !img.ready {
					delete(u.images, path)
					u.pictures++
				}
			}
		})
	}
}
