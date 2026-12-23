package ui

import (
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/git"
	"github.com/ermos/termide/internal/web"
)

const (
	maxColored = 1 << 20 // bytes
	foldAround = 4       // unchanged lines kept around the changes of a diff
)

// doc is an open file, shared by the editors that show it.
type doc struct {
	path     string
	buf      *edit.Buffer
	loaded   bool
	err      string
	disk     string // version of the file the buffer comes from
	saved    int    // buffer version that is on disk
	conflict bool
	colors   [][]span
	colored  int // buffer version of colors, -1 if none
	coloring bool
	y, x     int // scroll, in pixels and columns
	follow   bool
	find     *field
	rows     []row
	rowsFor  rowsKey
	goal     int // column kept when moving through shorter rows
	goalAt   edit.Pos
	view     mdView
	md       mdDoc
	page     page
	edited   int // last version of a note, and when it was seen
	editedAt time.Time
}

type span struct {
	from, to int
	c        rgba
}

func (d *doc) modified() bool { return d.loaded && d.buf.Version != d.saved }
func (d *doc) dir() string    { return filepath.Dir(d.path) }

type comment struct {
	path     string
	from, to int
	code     string
	text     string
}

type diffView struct {
	digits   int // of the largest line number
	loaded   bool
	err      string
	rows     []edit.Row
	items    []diffItem
	colors   [][]span // one per row
	open     map[int]bool
	y        int
	from, to int // selected rows, -1 if none
}

// diffItem is a row, or a fold hiding the rows from first to last.
type diffItem struct {
	first, last int
	fold        bool
}

func (u *UI) openFile(path string, line int) {
	if line > 0 {
		u.gotos[path] = line
	}
	u.input = nil
	if filepath.Ext(path) == web.PackExt && web.IsPack(path) {
		u.installPack(path)
		return
	}
	if t := u.core.Tab(); t != nil && u.isNote(path) && filepath.Dir(path) == u.core.NotesDir(t) {
		u.openNote(path)
		return
	}
	u.opened(path)
	u.core.OpenFile(u.core.Tab(), core.File{Path: path})
}

func (u *UI) doc(path string) *doc {
	d := u.docs[path]
	if d == nil {
		d = &doc{path: path, buf: edit.New(""), colored: -1, page: page{goal: -1, carried: -1}}
		if isMermaid(path) {
			d.view = mdPreview
		}
		u.docs[path] = d
		u.async(func() func() {
			f, err := files.Read(path)
			return func() { d.load(f, err) }
		})
	}
	return d
}

func (d *doc) load(f *files.File, err error) {
	if err != nil {
		d.err = err.Error()
		return
	}
	d.err, d.loaded, d.conflict = "", true, false
	d.buf.Reset(f.Content)
	if len(f.Content) > maxPage && d.view == mdPage {
		d.view = mdEdit
	}
	d.disk, d.saved = f.Version, d.buf.Version
	if !f.Exists {
		d.err = "This file does not exist anymore"
	}
}

// reloadDocs follows changes made by other programs, agents above all.
func (u *UI) reloadDocs() {
	for path, d := range u.docs {
		if !d.loaded {
			continue
		}
		was := d.disk
		u.async(func() func() {
			f, err := files.Read(path)
			return func() {
				if err != nil || f.Version == d.disk {
					return
				}
				if d.disk != was { // saved since it was read
					u.stale.Store(true)
					return
				}
				if d.modified() {
					d.conflict = true
				} else {
					d.load(f, nil)
				}
			}
		})
	}
	u.reloadPictures()
	for f, v := range u.diffs {
		if f.Rev == "" { // a commit never changes
			u.loadDiff(f, v)
		}
	}
}

func (u *UI) save() {
	p := u.core.FocusedPane()
	if p == nil || p.Kind != core.Editor || p.Active >= len(p.Files) || p.Files[p.Active].Diff() {
		return
	}
	d := u.docs[p.Files[p.Active].Path]
	if d == nil || !d.loaded {
		return
	}
	u.write(d, d.disk)
}

func (u *UI) write(d *doc, expected string) {
	text, version := d.buf.Text(), d.buf.Version
	u.async(func() func() {
		disk, err := files.Write(d.path, text, expected)
		return func() {
			if err != nil {
				d.conflict = true
				u.say(err.Error())
				return
			}
			d.disk, d.saved, d.conflict, d.err = disk, version, false, ""
			u.stale.Store(true)
			u.projectSaved(d.path)
			if d.path == u.core.Store.Path() {
				if err := u.core.ReloadConfig(); err != nil {
					u.say("Settings not applied: " + err.Error())
				} else if u.applyConfig() == nil {
					u.say("Settings applied")
				}
			}
		}
	})
}

func (u *UI) confirmDiscard(d *doc, then func()) {
	u.confirm("Discard your changes?", u.core.Short(d.path)+" is not saved.", "Discard", func() {
		d.saved = d.buf.Version
		delete(u.docs, d.path)
		then()
	})
}

func (u *UI) closeFile(p *core.Pane, i int) {
	f := p.Files[i]
	if t := u.core.TabOf(p.ID); len(p.Files) == 1 && t.Fixed(p.ID) && u.core.Refuse(t) {
		return
	}
	if d := u.docs[f.Path]; !f.Diff() && u.unsaved(d) {
		u.confirmDiscard(d, func() { u.core.CloseFile(p, i) })
		return
	}
	if u.isNotes(p) {
		u.backToNotes(p)
		return
	}
	u.core.CloseFile(p, i)
}

/* Drawing */

func (u *UI) drawEditor(p *core.Pane, pv *paneView, r rect, focused bool) {
	if l := u.notesOf(p); l != nil {
		pv.content = r
		u.drawNotes(p, l, r, focused)
		return
	}
	if len(p.Files) == 0 {
		return
	}
	p.Active = min(max(p.Active, 0), len(p.Files)-1)
	if len(p.Files) > 1 { // the title is enough for a single one
		bar := image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+u.dp(28))
		u.drawFileTabs(p, bar)
		r.Min.Y = bar.Max.Y
	}
	if n := len(u.comments); n > 0 {
		r.Max.Y -= u.commentsBar(image.Rect(r.Min.X, r.Max.Y-u.dp(36), r.Max.X, r.Max.Y), n)
	}
	pv.content = r
	if f := p.Files[p.Active]; f.Diff() {
		u.drawDiff(p, f, r)
	} else if isPicture(f.Path) && !u.asText[f.Path] {
		u.drawPictureFile(p, f.Path, r)
	} else if isMarkdown(f.Path) {
		u.drawMarkdown(p, u.doc(f.Path), r, focused)
	} else {
		u.drawDoc(p, u.doc(f.Path), r, focused)
	}
}

func (u *UI) drawFileTabs(p *core.Pane, r rect) {
	x, y := r.Min.X+u.dp(4), r.Min.Y+r.Dy()/2
	for i, f := range slices.Clone(p.Files) {
		name := filepath.Base(f.Path)
		if f.Diff() && f.Rev == "" {
			name += "  diff"
		}
		w := min(u.width(name, 12, sans)+u.dp(38), u.dp(220))
		tab := image.Rect(x, r.Min.Y+u.dp(1), x+w, r.Max.Y-u.dp(3))
		if tab.Min.X > r.Max.X {
			break
		}
		c := u.t.dim
		if i == p.Active {
			u.round(tab, 6, u.t.hover)
			c = u.t.text
		}
		u.hit(hit{r: tab, id: fmt.Sprintf("file:%s:%d", p.ID, i), tip: u.core.Short(f.Path), press: func(pointer.Event, int) { p.Active = i; u.focusPane(p.ID) }})
		u.str(tab.Min.X+u.dp(10), y-u.dp(1), name, 12, sans, c, w-u.dp(32))
		closing := image.Rect(tab.Max.X-u.dp(22), tab.Min.Y+u.dp(2), tab.Max.X-u.dp(3), tab.Max.Y-u.dp(2))
		if d := u.docs[f.Path]; d != nil && d.modified() && !f.Diff() && !u.mouse.In(tab) {
			u.dot(closing.Min.X+closing.Dx()/2, y, 7, u.t.mod)
		} else {
			u.iconButton(fmt.Sprintf("file-close:%s:%d", p.ID, i), iconClose, closing, "", func() { u.closeFile(p, i) })
		}
		x = tab.Max.X + u.dp(2)
	}
}

func (u *UI) drawDoc(p *core.Pane, d *doc, r rect, focused bool) {
	if d.err != "" && !d.loaded {
		u.para(r.Min.X+u.dp(14), r.Min.Y+u.dp(14), r.Dx()-u.dp(28), d.err, 12.5, sans, u.t.dim, 6)
		return
	}
	if u.takeGoto(d) {
		d.y = -1 << 20 // centered below
	}
	if d.conflict {
		r.Min.Y = u.conflictBar(d, r)
	}
	u.colorize(d)
	g := u.grid(float32(u.core.Config.FontSize))
	lineH := g.h + u.dp(2)
	gutter := (len(itoa(len(d.buf.Lines)))+2)*g.w + u.dp(4)
	x0 := r.Min.X + gutter
	cols := max(1, (r.Max.X-x0)/g.w-1)
	wrap := isMarkdown(d.path)
	if wrap {
		d.layout(cols)
		d.x = 0
	} else {
		d.layout(0)
	}
	if d.follow {
		d.follow, d.md.leads = false, false
		cy := d.rowOf(d.buf.Cur) * lineH
		if d.y < -1<<19 {
			d.y = cy - r.Dy()/2
		}
		d.y = min(max(d.y, cy+2*lineH-r.Dy()), cy)
		if at := column(d.buf.Lines[d.buf.Cur.Line], d.buf.Cur.Col); !wrap {
			d.x = min(max(d.x, at-cols), at)
		}
	}
	total := len(d.rows)*lineH + r.Dy()/2
	d.y = min(max(d.y, 0), max(0, total-r.Dy()))

	pos := func(e pointer.Event) edit.Pos {
		q := e.Position.Round()
		w := d.rows[min(max(floorDiv(q.Y-r.Min.Y+d.y, lineH), 0), len(d.rows)-1)]
		return edit.Pos{Line: w.line, Col: w.from + position(d.text(w), max(0, (q.X-x0+g.w/2)/g.w+d.x))}
	}
	u.hit(hit{
		r: r, id: "doc:" + p.ID, cursor: pointer.CursorText,
		press: func(e pointer.Event, clicks int) {
			u.focusPane(p.ID)
			d.md.leads = false
			d.buf.MoveTo(pos(e), e.Modifiers.Contain(key.ModShift))
			switch clicks {
			case 2:
				d.buf.SelectWord(d.buf.Cur)
			case 3:
				l := d.buf.Cur.Line
				d.buf.MoveTo(edit.Pos{Line: l}, false)
				d.buf.MoveTo(edit.Pos{Line: l, Col: 1 << 20}, true)
			}
		},
		menu: func(pointer.Event) {
			u.focusPane(p.ID)
			u.menu([]menuItem{
				{"Copy", func() { u.copy(d.buf.Selected()) }}, {"Paste", u.paste},
				{"Comment for the agent…", func() { u.comment(p) }},
				{"Copy the path", func() { u.copy(d.path) }},
				{"Show in Finder", func() { reveal(d.path) }},
			})
			if m, ok := u.overlay.(*menu); ok && isPicture(d.path) {
				m.items = append(m.items, menuItem{"Show the image", func() { delete(u.asText, d.path) }})
			}
		},
		drag: func(e pointer.Event) {
			d.buf.MoveTo(pos(e), true)
			if y := e.Position.Round().Y; y < r.Min.Y || y > r.Max.Y {
				d.follow = true
			}
		},
		scroll: func(e pointer.Event) {
			d.y += int(e.Scroll.Y)
			d.md.leads = false
			if dx := int(e.Scroll.X) / g.w; dx != 0 {
				d.x = max(0, d.x+dx)
			}
		},
	})
	from, to := d.buf.Selection()
	u.within(r, func() {
		current := d.rowOf(d.buf.Cur)
		for k := d.y / lineH; k < len(d.rows) && r.Min.Y+k*lineH-d.y < r.Max.Y; k++ {
			y := r.Min.Y + k*lineH - d.y
			w := d.rows[k]
			i, line := w.line, d.text(w)
			c := u.t.faint
			if i == d.buf.Cur.Line {
				if focused && from == to {
					u.fill(image.Rect(r.Min.X, y, r.Max.X, y+lineH), alpha(u.t.hover, 0.45))
				}
				c = u.t.dim
			}
			if u.commented(d.path, i+1) {
				u.fill(image.Rect(r.Min.X, y, r.Min.X+u.dp(3), y+lineH), u.t.accent)
			}
			if w.from == 0 {
				n := itoa(i + 1)
				u.cells(g, x0-(len(n)+1)*g.w-u.dp(4), y+u.dp(1), 0, []rune(n), mono, c)
			}
			u.within(image.Rect(x0, y, r.Max.X, y+lineH), func() {
				if from != to && i >= from.Line && i <= to.Line {
					a, b := 0, column(line, len(line))+1
					if i == from.Line {
						a = column(line, max(from.Col-w.from, 0))
					}
					if i == to.Line {
						b = min(b, column(line, max(to.Col-w.from, 0)))
					}
					if a < b {
						u.fill(image.Rect(x0+(a-d.x)*g.w, y, x0+(b-d.x)*g.w, y+lineH), u.t.selection)
					}
				}
				var spans []span
				if i < len(d.colors) {
					spans = shift(d.colors[i], w.from, w.to)
				}
				u.code(g, x0-d.x*g.w, y+u.dp(1), line, spans, u.t.text)
				if focused && k == current && u.input == nil && u.overlay == nil {
					x := x0 + (column(line, d.buf.Cur.Col-w.from)-d.x)*g.w
					if u.composing {
						x += u.cells(g, x, y, 0, []rune(u.typed), mono, u.t.accent) * g.w
					}
					u.caret = image.Rect(x, y, x+u.dp(1.8), y+lineH)
					u.fill(u.caret, u.t.accent)
				}
			})
		}
	})
	u.thumb(r, d.y, r.Dy(), total)
	u.drawDocFind(d, r)
}

func (u *UI) drawDocFind(d *doc, r rect) {
	if d.find != nil {
		u.drawFind(r, d.find, "", func(int) {}, func() { d.find, u.input = nil, nil })
		// In a file, Enter goes forward.
		d.find.enter = func(shift bool) { d.buf.Find(d.find.text(), shift); d.follow = true }
	}
}

// takeGoto moves to the line a file was opened at, if any.
func (u *UI) takeGoto(d *doc) bool {
	line, ok := u.gotos[d.path]
	if !ok || !d.loaded {
		return false
	}
	delete(u.gotos, d.path)
	if line > 0 {
		d.buf.MoveTo(edit.Pos{Line: line - 1}, false)
		d.follow = true
	}
	return line > 0
}

// conflictBar asks what to do with a file that something else changed, and
// returns where it ends.
func (u *UI) conflictBar(d *doc, r rect) int {
	bar := image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+u.dp(36))
	u.fill(bar, mix(u.t.term, u.t.attention, 0.14))
	y, right := bar.Min.Y+bar.Dy()/2, bar.Max.X-u.dp(8)
	right -= u.buttonWidth("Overwrite it")
	u.button("overwrite", right, y, "Overwrite it", false, func() {
		u.async(func() func() {
			f, err := files.Read(d.path)
			return func() {
				if err == nil {
					u.write(d, f.Version)
				}
			}
		})
	})
	right -= u.buttonWidth("Load it") + u.dp(6)
	u.button("reload", right, y, "Load it", true, func() {
		u.async(func() func() {
			f, err := files.Read(d.path)
			return func() { d.load(f, err) }
		})
	})
	u.str(bar.Min.X+u.dp(12), y, "The file changed on disk.", 12, sans, u.t.text, right-bar.Min.X-u.dp(20))
	return bar.Max.Y
}

// code draws a line with its syntax colors.
func (u *UI) code(g grid, x, y int, line []rune, spans []span, def rgba) {
	if len(line) > 2000 {
		line = line[:2000]
	}
	col, at := 0, 0
	for _, s := range spans {
		if s.from >= len(line) {
			break
		}
		col += u.cells(g, x, y, col, line[at:min(s.from, len(line))], mono, def)
		at = min(s.to, len(line))
		col += u.cells(g, x, y, col, line[s.from:at], mono, s.c)
	}
	u.cells(g, x, y, col, line[at:], mono, def)
}

func (u *UI) colorize(d *doc) {
	if d.coloring || !d.loaded || d.colored == d.buf.Version {
		return
	}
	d.coloring = true
	text, version, t := d.buf.Text(), d.buf.Version, u.t
	u.async(func() func() {
		colors := highlight(d.path, text, t)
		return func() { d.colors, d.colored, d.coloring = colors, version, false }
	})
}

// highlight returns the colored parts of each line.
func highlight(path, text string, t *theme) [][]span {
	lexer := lexers.Match(filepath.Base(path))
	if lexer == nil {
		return nil
	}
	return highlightWith(lexer, text, t)
}

func highlightWith(lexer chroma.Lexer, text string, t *theme) [][]span {
	if len(text) > maxColored {
		return nil
	}
	tokens, err := chroma.Coalesce(lexer).Tokenise(nil, text)
	if err != nil {
		return nil
	}
	out := [][]span{nil}
	col := 0
	for _, tok := range tokens.Tokens() {
		c, ok := tokenColor(tok.Type, t)
		for i, part := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				out, col = append(out, nil), 0
			}
			n := len([]rune(part))
			if ok && n > 0 {
				out[len(out)-1] = append(out[len(out)-1], span{col, col + n, c})
			}
			col += n
		}
	}
	return out
}

func tokenColor(k chroma.TokenType, t *theme) (rgba, bool) {
	switch {
	case k.InCategory(chroma.Comment):
		return t.comment, true
	case k == chroma.KeywordType || k == chroma.NameClass || k == chroma.NameBuiltin:
		return t.typ, true
	case k.InCategory(chroma.Keyword), k == chroma.OperatorWord:
		return t.keyword, true
	case k.InSubCategory(chroma.LiteralString):
		return t.str, true
	case k.InSubCategory(chroma.LiteralNumber), k == chroma.NameConstant:
		return t.number, true
	case k == chroma.NameFunction || k == chroma.NameAttribute || k == chroma.GenericHeading || k == chroma.GenericSubheading:
		return t.fn, true
	case k == chroma.NameTag:
		return t.tag, true
	}
	return rgba{}, false
}

/* Editing */

func (u *UI) activeDoc(p *core.Pane) *doc {
	if p.Active >= len(p.Files) || p.Files[p.Active].Diff() {
		return nil
	}
	if path := p.Files[p.Active].Path; isPicture(path) && !u.asText[path] {
		return nil
	}
	if d := u.docs[p.Files[p.Active].Path]; d != nil && d.loaded {
		return d
	}
	return nil
}

func (u *UI) editorText(p *core.Pane, s string, pasted bool) {
	if l := u.notesOf(p); l != nil {
		l.find.insert(strings.ReplaceAll(strings.TrimRight(s, "\r\n"), "\n", " "))
		return
	}
	if d := u.activeDoc(p); d != nil {
		if md := isMarkdown(d.path); md && d.view == mdPreview {
			return // typing out of sight
		} else if md && u.hasPage(d) {
			u.pageText(d, s, pasted)
			return
		} else if text := d.buf.Selected(); md && pasted && text != "" && webAddress.MatchString(s) {
			s = "[" + text + "](" + s + ")"
		}
		d.buf.Insert(s)
		d.follow = true
	}
}

func (u *UI) editorKey(p *core.Pane, chord string) {
	if l := u.notesOf(p); l != nil {
		u.notesKey(p, l, chord)
		return
	}
	d := u.activeDoc(p)
	if chord == "escape" && u.isNotes(p) && (d == nil || !d.buf.HasSelection() && d.page.slash == nil) {
		u.backToNotes(p)
		return
	}
	if d == nil {
		if v := u.diffs[p.Files[p.Active]]; v != nil {
			u.diffKey(p, v, chord)
		}
		return
	}
	md := isMarkdown(d.path)
	if md && d.view == mdPreview {
		u.previewKey(p, d, chord)
		return
	}
	if md && u.hasPage(d) {
		u.pageKey(p, d, chord)
		return
	}
	d.follow = true
	page := max(1, u.paneView(p.ID).content.Dy()/(u.grid(float32(u.core.Config.FontSize)).h+u.dp(2))-2)
	if md {
		extend := strings.HasPrefix(chord, "shift+")
		switch strings.TrimPrefix(chord, "shift+") {
		case "up":
			d.moveRows(-1, extend)
			return
		case "down":
			d.moveRows(1, extend)
			return
		case "pageup":
			d.moveRows(-page, extend)
			return
		case "pagedown":
			d.moveRows(page, extend)
			return
		}
		if chord == "enter" {
			d.buf.ContinueList()
			return
		}
		if chord == "tab" && d.buf.IndentItem() {
			return
		}
	}
	switch chord {
	case "enter", "shift+enter":
		d.buf.NewLine()
	case "tab":
		d.buf.Indent(false)
	case "shift+tab":
		d.buf.Indent(true)
	case "pageup", "shift+pageup":
		d.buf.Move(edit.Up, page, strings.HasPrefix(chord, "shift"))
	case "pagedown", "shift+pagedown":
		d.buf.Move(edit.Down, page, strings.HasPrefix(chord, "shift"))
	case "escape":
		d.buf.MoveTo(d.buf.Cur, false)
	default:
		u.editKey(d.buf, chord)
	}
}

func (u *UI) editorFind(p *core.Pane) {
	d := u.activeDoc(p)
	if d == nil {
		return
	}
	d.showSource()
	if d.find == nil {
		d.find = newField("Find")
		d.find.change = func() {
			from, _ := d.buf.Selection()
			d.buf.MoveTo(from, false)
			d.buf.Find(d.find.text(), false)
			d.follow = true
		}
	}
	if s := d.buf.Selected(); s != "" && !strings.Contains(s, "\n") {
		d.find.buf.Reset(s)
	}
	d.find.buf.SelectAll()
	u.input = d.find
}

/* Diffs */

func (u *UI) loadDiff(f core.File, v *diffView) {
	if f.Rev != "" {
		u.loadCommit(f, v)
		return
	}
	t := u.t
	u.async(func() func() {
		rel, err := filepath.Rel(f.Root, f.Path)
		if err != nil {
			rel = f.Path
		}
		before := git.Show(f.Root, f.Base, rel)
		now, err := files.Read(f.Path)
		if err != nil {
			return func() { v.err, v.loaded = err.Error(), true }
		}
		rows := edit.Diff(before, now.Content)
		oldColors, newColors := highlight(f.Path, before, t), highlight(f.Path, now.Content, t)
		colors := make([][]span, len(rows))
		for i, r := range rows {
			from, n := newColors, r.New
			if r.Kind == '-' {
				from, n = oldColors, r.Old
			}
			if n > 0 && n <= len(from) {
				colors[i] = from[n-1]
			}
		}
		return func() {
			if len(rows) != len(v.rows) {
				v.open, v.from, v.to = map[int]bool{}, -1, -1
			}
			v.rows, v.colors, v.loaded, v.err = rows, colors, true, ""
			v.digits = len(itoa(len(rows)))
			v.fold()
		}
	})
}

func (v *diffView) fold() {
	near := make([]bool, len(v.rows))
	for i, r := range v.rows {
		if r.Kind == ' ' {
			continue
		}
		for j := max(0, i-foldAround); j <= min(len(v.rows)-1, i+foldAround); j++ {
			near[j] = true
		}
	}
	v.items = v.items[:0]
	for i := 0; i < len(v.rows); {
		j := i
		for j < len(v.rows) && !near[j] {
			j++
		}
		if j-i > 2 && !v.open[i] {
			v.items = append(v.items, diffItem{i, j - 1, true})
			i = j
			continue
		}
		j = max(j, i+1)
		for ; i < j; i++ {
			v.items = append(v.items, diffItem{i, i, false})
		}
	}
}

func (u *UI) drawDiff(p *core.Pane, f core.File, r rect) {
	v := u.diffs[f]
	if v == nil {
		v = &diffView{open: map[int]bool{}, from: -1, to: -1}
		u.diffs[f] = v
		u.loadDiff(f, v)
	}
	switch {
	case v.err != "":
		u.para(r.Min.X+u.dp(14), r.Min.Y+u.dp(14), r.Dx()-u.dp(28), v.err, 12.5, sans, u.t.dim, 6)
		return
	case !v.loaded:
		return
	case !slices.ContainsFunc(v.rows, func(r edit.Row) bool { return r.Kind != ' ' }):
		u.str(r.Min.X+u.dp(14), r.Min.Y+u.dp(22), "No difference left", 12.5, sans, u.t.dim, 0)
		return
	}
	g := u.grid(float32(u.core.Config.FontSize))
	lineH := g.h + u.dp(2)
	digits := v.digits
	x0 := r.Min.X + (2*digits+4)*g.w
	total := len(v.items)*lineH + u.dp(40)
	v.y = min(max(v.y, 0), max(0, total-r.Dy()))
	item := func(e pointer.Event) int {
		return min(max(floorDiv(e.Position.Round().Y-r.Min.Y+v.y, lineH), 0), len(v.items)-1)
	}
	anchor := -1
	u.hit(hit{
		r: r, id: "diff:" + p.ID, cursor: pointer.CursorText,
		press: func(e pointer.Event, _ int) {
			u.focusPane(p.ID)
			it := v.items[item(e)]
			if it.fold {
				v.open[it.first] = true
				v.fold()
				return
			}
			anchor = it.first
			if e.Modifiers.Contain(key.ModShift) && v.from >= 0 {
				anchor = v.from
			}
			v.from, v.to = min(anchor, it.first), max(anchor, it.first)
		},
		drag: func(e pointer.Event) {
			if it := v.items[item(e)]; anchor >= 0 {
				v.from, v.to = min(anchor, it.first), max(anchor, it.last)
			}
		},
		menu: func(e pointer.Event) {
			if f.Rev != "" {
				u.commitMenu(p, f, v, v.items[item(e)].first)
				return
			}
			u.menu([]menuItem{
				{"Comment for the agent…", func() { u.comment(p) }},
				{"Open the file", func() { u.openFile(f.Path, 0) }},
			})
		},
		scroll: func(e pointer.Event) { v.y += int(e.Scroll.Y) },
	})
	u.within(r, func() {
		for i := v.y / lineH; i < len(v.items) && r.Min.Y+i*lineH-v.y < r.Max.Y; i++ {
			it := v.items[i]
			y := r.Min.Y + i*lineH - v.y
			full := image.Rect(r.Min.X, y, r.Max.X, y+lineH)
			if it.fold {
				u.fill(full, u.t.panel)
				u.str(x0, y+lineH/2, count(it.last-it.first+1, "unchanged line"), 11.5, sans, u.t.faint, 0)
				continue
			}
			row := v.rows[it.first]
			if u.commitRow(v, it.first, full, x0) {
				continue
			}
			sign := u.t.faint
			switch row.Kind {
			case '+':
				u.fill(full, alpha(u.t.added, 0.07))
				sign = u.t.added
			case '-':
				u.fill(full, alpha(u.t.failed, 0.07))
				sign = u.t.failed
			}
			if it.first >= v.from && it.first <= v.to {
				u.fill(full, u.t.selection)
			}
			if row.New > 0 && u.commented(f.Path, row.New) {
				u.fill(image.Rect(r.Min.X, y, r.Min.X+u.dp(3), y+lineH), u.t.accent)
			}
			num := func(n, col int) {
				if n > 0 {
					s := itoa(n)
					u.cells(g, r.Min.X+(col+digits-len(s))*g.w, y+u.dp(1), 0, []rune(s), mono, u.t.faint)
				}
			}
			num(row.Old, 1)
			num(row.New, digits+2)
			if row.Kind != ' ' {
				u.cells(g, x0-g.w-g.w/3, y+u.dp(1), 0, []rune{rune(row.Kind)}, mono, sign)
			}
			u.code(g, x0, y+u.dp(1), []rune(row.Text), v.colors[it.first], u.t.text)
		}
	})
	u.thumb(r, v.y, r.Dy(), total)
}

func (u *UI) diffKey(p *core.Pane, v *diffView, chord string) {
	line := u.grid(float32(u.core.Config.FontSize)).h + u.dp(2)
	page := u.paneView(p.ID).content.Dy() - 2*line
	switch chord {
	case "down":
		v.y += line
	case "up":
		v.y -= line
	case "pagedown", "space":
		v.y += page
	case "pageup":
		v.y -= page
	case "escape":
		v.from, v.to = -1, -1
	case "cmd+c":
		if v.from >= 0 {
			u.copy(v.selected())
		}
	}
}

func (v *diffView) selected() string {
	var b strings.Builder
	for _, r := range v.rows[v.from : v.to+1] {
		if r.Kind == rowText || r.Kind == rowFile || r.Kind == rowGap {
			b.WriteString(r.Text + "\n")
			continue
		}
		b.WriteString(string(rune(r.Kind)) + r.Text + "\n")
	}
	return b.String()
}

/* Review comments */

func (u *UI) commented(path string, line int) bool {
	return slices.ContainsFunc(u.comments, func(c comment) bool { return c.path == path && line >= c.from && line <= c.to })
}

// comment attaches a remark for the agent to the selected lines.
func (u *UI) comment(p *core.Pane) {
	if p.Active >= len(p.Files) {
		return
	}
	f := p.Files[p.Active]
	c := comment{path: f.Path}
	if f.Diff() {
		v := u.diffs[f]
		if v == nil || v.from < 0 {
			u.say("Select lines first")
			return
		}
		if f.Rev != "" {
			if c.path = v.within(f); c.path == "" {
				u.say("Select lines of a file first")
				return
			}
		}
		c.code = v.selected()
		for _, r := range v.rows[v.from : v.to+1] {
			if n := max(r.New, r.Old); n > 0 {
				if c.from == 0 {
					c.from = n
				}
				c.to = n
			}
		}
	} else if d := u.activeDoc(p); d != nil {
		if isMarkdown(d.path) && d.view == mdPreview {
			d.showSource()
			u.say("Select lines of the source first")
			return
		}
		from, to := d.buf.Selection()
		c.from, c.to = from.Line+1, to.Line+1
		for i := from.Line; i <= to.Line; i++ {
			c.code += string(d.buf.Lines[i]) + "\n"
		}
	}
	where := fmt.Sprintf("Comment on %s, line %d", filepath.Base(c.path), c.from)
	if c.to > c.from {
		where = fmt.Sprintf("Comment on %s, lines %d to %d", filepath.Base(c.path), c.from, c.to)
	}
	u.ask(where, "", func(s string) {
		if c.text = strings.TrimSpace(s); c.text != "" {
			u.comments = append(u.comments, c)
		}
	})
}

func (u *UI) commentsBar(r rect, n int) int {
	u.fill(r, u.t.panel)
	y, right := r.Min.Y+r.Dy()/2, r.Max.X-u.dp(8)
	label := u.relabel("Send to the agent  ⌘↩", "  ")
	right -= u.buttonWidth(label)
	u.button("comments-send", right, y, label, true, u.sendComments)
	right -= u.buttonWidth("Discard") + u.dp(6)
	u.button("comments-drop", right, y, "Discard", false, func() { u.comments = nil })
	u.str(r.Min.X+u.dp(12), y, count(n, "comment")+" ready", 12, sans, u.t.text, right-r.Min.X-u.dp(20))
	return r.Dy()
}

func (u *UI) sendComments() {
	if len(u.comments) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("Please address these review comments:\n")
	for i, c := range u.comments {
		path := c.path
		if rel, err := filepath.Rel(u.core.Root, path); err == nil && !strings.HasPrefix(rel, "..") {
			path = rel
		}
		fmt.Fprintf(&b, "\n%d. %s:%d", i+1, path, c.from)
		if c.to > c.from {
			fmt.Fprintf(&b, "-%d", c.to)
		}
		fmt.Fprintf(&b, "\n```\n%s```\n%s\n", c.code, c.text)
	}
	u.comments = nil
	u.toAgent(b.String())
}
