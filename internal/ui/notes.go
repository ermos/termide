package ui

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
)

const noteDelay = 600 * time.Millisecond // after the last key

func (u *UI) isNote(path string) bool {
	rel, err := filepath.Rel(u.core.Store.NotesDir(), path)
	return err == nil && !strings.HasPrefix(rel, "..") && isMarkdown(path)
}

// noteList is what the window of the notes shows when none is open.
type noteList struct {
	find   *field
	all    []core.Note
	shown  []core.Note
	dir    string
	at     time.Time // when it was read
	busy   bool
	path   string // selected, "" for the row that adds one
	picked bool   // by the user, or else the first one is
	y      int
	follow bool
}

const noteCheck = 2 * time.Second // agents write notes at any time

// notesOf returns the list of notes a window shows, or nil.
func (u *UI) notesOf(p *core.Pane) *noteList {
	if !u.isNotes(p) || len(p.Files) > 0 {
		return nil
	}
	l, dir := u.notes[p.ID], u.core.NotesDir(u.core.TabOf(p.ID))
	if l == nil || l.dir != dir {
		l = &noteList{find: newField("Find or add a note"), dir: dir}
		l.find.change = func() { l.picked = false; l.filter() }
		u.notes[p.ID] = l
	}
	return l
}

// isNotes tells whether a window is the one of the notes of its tab.
func (u *UI) isNotes(p *core.Pane) bool {
	if p == nil || p.Kind != core.Editor {
		return false
	}
	t := u.core.TabOf(p.ID)
	return t != nil && t.Notes == p.ID
}

func (u *UI) toggleNotes() {
	u.input = nil
	t := u.core.Tab()
	if t == nil {
		return
	}
	u.keepNotes(u.core.Panes[t.Notes])
	u.core.ToggleNotes()
}

// keepNotes saves the note a window shows before it goes away, and makes the
// list ready to be read again.
func (u *UI) keepNotes(p *core.Pane) {
	if p == nil {
		return
	}
	for _, f := range p.Files {
		u.unsaved(u.docs[f.Path])
	}
	if l := u.notes[p.ID]; l != nil {
		l.at = time.Time{}
	}
}

// backToNotes goes from a note to the list.
func (u *UI) backToNotes(p *core.Pane) {
	u.keepNotes(p)
	u.input = nil
	path := ""
	if len(p.Files) > 0 {
		path = p.Files[0].Path
	}
	p.Files, p.Active = nil, 0
	if l := u.notesOf(p); l != nil && path != "" {
		l.path, l.picked, l.follow = path, true, true
		if l.find.text() != "" {
			l.find.buf.Reset("")
		}
	}
	u.core.Focus(p.ID)
}

func (u *UI) openNote(path string) {
	if t := u.core.Tab(); t != nil {
		u.keepNotes(u.core.Panes[t.Notes])
		u.input = nil
		u.core.ShowNotes(path)
	}
}

// addNote starts a note. One without a name only becomes a file once something
// is written in it.
func (u *UI) addNote(name string) {
	t := u.core.Tab()
	if t == nil {
		return
	}
	dir := u.core.NotesDir(t)
	name = strings.TrimLeft(strings.TrimSpace(strings.NewReplacer("/", "-", "\\", "-", "\x00", "").Replace(name)), ".")
	if name == "" {
		u.openNote(core.FreeNote(dir, core.Untitled, ".md"))
		return
	}
	path := core.FreeNote(dir, name, ".md")
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte("# "+name+"\n\n"), 0o600)
	}
	if err != nil {
		u.say(err.Error())
		return
	}
	u.gotos[path] = 3
	u.openNote(path)
}

func (u *UI) renameNote(n core.Note) {
	ext := filepath.Ext(n.Path)
	old := strings.TrimSuffix(filepath.Base(n.Path), ext)
	u.ask("Name of the note", old, func(s string) {
		s = strings.TrimLeft(strings.TrimSpace(strings.ReplaceAll(s, "/", "-")), ".")
		if s == "" || s == old {
			return
		}
		to := core.FreeNote(filepath.Dir(n.Path), s, ext)
		if err := os.Rename(n.Path, to); err != nil {
			u.say(err.Error())
			return
		}
		delete(u.docs, n.Path)
		if l := u.notes[u.core.Tab().Notes]; l != nil {
			l.path, l.picked, l.at = to, true, time.Time{}
		}
	})
}

func (u *UI) deleteNote(n core.Note) {
	u.confirm("Move “"+n.Title+"” to the trash?", "You can put it back from the Finder.", "Move", func() {
		if err := files.Trash(n.Path); err != nil {
			u.say(err.Error())
			return
		}
		delete(u.docs, n.Path) // or it would be saved again
		for id, l := range u.notes {
			l.at, l.picked = time.Time{}, false
			if p := u.core.Panes[id]; p != nil && len(p.Files) > 0 && p.Files[0].Path == n.Path {
				p.Files = nil
			}
		}
	})
}

// leftNotes lists the notes of the tabs that are closed for good.
func (u *UI) leftNotes() {
	p := &palette{input: newField("Bring back the notes of a closed tab")}
	when := map[string]time.Time{}
	for name, notes := range u.core.LeftNotes() {
		titles := make([]string, len(notes))
		for i, n := range notes {
			titles[i] = n.Title
		}
		title := strings.Join(titles, ", ")
		when[title] = notes[0].Modified
		p.all = append(p.all, paletteItem{title: title, detail: u.noteDate(notes[0].Modified), run: func(u *UI) {
			t := u.core.Tab()
			if t == nil {
				return
			}
			if err := u.core.TakeNotes(t, name); err != nil {
				u.say(err.Error())
			}
			u.openNote("")
		}})
	}
	if len(p.all) == 0 {
		u.say("No closed tab left notes")
		return
	}
	sort.Slice(p.all, func(i, j int) bool { return when[p.all[i].title].After(when[p.all[j].title]) })
	p.input.change = p.filter
	p.filter()
	u.toggle(p)
}

func (l *noteList) filter() {
	q := strings.ToLower(strings.TrimSpace(l.find.text()))
	l.shown = l.shown[:0]
	for _, n := range l.all {
		if strings.Contains(strings.ToLower(n.Title+"\n"+filepath.Base(n.Path)+"\n"+n.Excerpt), q) {
			l.shown = append(l.shown, n)
		}
	}
	if l.selected() < 0 && l.path != "" || !l.picked {
		if l.path = ""; len(l.shown) > 0 {
			l.path = l.shown[0].Path
		}
	}
}

// selected returns the place of the selected note, -1 for the row that adds one.
func (l *noteList) selected() int {
	return slices.IndexFunc(l.shown, func(n core.Note) bool { return n.Path == l.path })
}

func (l *noteList) read(u *UI) {
	if wait := noteCheck - u.now.Sub(l.at); wait > 0 {
		u.after(wait)
		return
	}
	if l.busy {
		return
	}
	l.busy, l.at = true, u.now
	dir := l.dir
	u.async(func() func() {
		all := core.ListNotes(dir)
		return func() { l.busy, l.all = false, all; l.filter() }
	})
}

func (u *UI) notesKey(p *core.Pane, l *noteList, chord string) {
	i := l.selected()
	pick := func(i int) {
		l.picked, l.follow = true, true
		if i = min(i, len(l.shown)-1); i < 0 {
			l.path = ""
		} else {
			l.path = l.shown[i].Path
		}
	}
	page := max(1, u.paneView(p.ID).content.Dy()/u.dp(noteRow)-2)
	switch chord {
	case "down":
		pick(i + 1)
	case "up":
		pick(i - 1)
	case "pagedown":
		pick(i + page)
	case "pageup":
		pick(max(i-page, 0))
	case "enter":
		if i < 0 {
			u.addNoteFrom(l)
		} else {
			u.openNote(l.shown[i].Path)
		}
	case "cmd+backspace":
		if i >= 0 && l.find.text() == "" {
			u.deleteNote(l.shown[i])
		}
	case "escape":
		if l.find.text() == "" {
			u.toggleNotes()
		} else {
			l.find.set("")
		}
	default:
		u.fieldKey(l.find, chord)
	}
}

func (u *UI) addNoteFrom(l *noteList) {
	name := l.find.text()
	l.find.set("")
	u.addNote(name)
}

const noteRow = 52

func (u *UI) drawNotes(p *core.Pane, l *noteList, r rect, focused bool) {
	if u.input == l.find { // the arrows go to the list
		u.input = nil
	}
	l.read(u)
	side := u.dp(8)
	h := hit{r: r, id: "notes:" + p.ID, press: func(pointer.Event, int) { u.focusPane(p.ID) }}
	h.scroll = func(e pointer.Event) { l.y += int(e.Scroll.Y) }
	u.hit(h)
	box := image.Rect(r.Min.X+side, r.Min.Y+u.dp(4), r.Max.X-side, r.Min.Y+u.dp(38))
	l.find.on = focused && u.overlay == nil
	u.box(l.find, box, 12.5)
	if u.input == l.find {
		u.input = nil
	}
	view := image.Rect(r.Min.X, box.Max.Y+u.dp(6), r.Max.X, r.Max.Y)
	add, high := u.dp(34), u.dp(noteRow)
	sel := l.selected()
	total := add + len(l.shown)*high + u.dp(12)
	if l.follow {
		l.follow = false
		top, end := 0, add
		if sel >= 0 {
			top, end = add+sel*high, add+(sel+1)*high
		}
		if sel == 0 {
			top = 0
		}
		l.y = min(max(l.y, end-view.Dy()), top)
	}
	l.y = min(max(l.y, 0), max(0, total-view.Dy()))
	u.within(view, func() {
		y := view.Min.Y - l.y
		row := func(id string, high int, on bool, press func(), menu func(pointer.Event)) rect {
			it := image.Rect(view.Min.X+side, y, view.Max.X-side, y+high)
			if on && focused {
				u.round(it, 7, u.t.hover)
			} else if on || u.hovered(id) {
				u.round(it, 7, alpha(u.t.hover, 0.5))
			}
			u.hit(hit{r: it, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { u.focusPane(p.ID); press() }, menu: menu, scroll: h.scroll})
			y += high
			return it
		}
		it := row("note-add:"+p.ID, add, sel < 0, func() { u.addNoteFrom(l) }, nil)
		mid := it.Min.Y + it.Dy()/2
		b := u.dp(18)
		u.icon(iconPlus, image.Rect(it.Min.X+u.dp(7), mid-b/2, it.Min.X+u.dp(7)+b, mid+b/2), u.t.dim)
		label := "New note"
		if s := strings.TrimSpace(l.find.text()); s != "" {
			label = "New note “" + s + "”"
		}
		u.str(it.Min.X+u.dp(31), mid, label, 12.5, sans, u.t.dim, it.Dx()-u.dp(40))
		for i, n := range l.shown {
			if y > view.Max.Y {
				break
			}
			if y+high < view.Min.Y {
				y += high
				continue
			}
			it := row("note:"+n.Path, high, i == sel, func() { u.openNote(n.Path) }, func(pointer.Event) {
				u.focusPane(p.ID)
				l.path, l.picked = n.Path, true
				u.menu([]menuItem{
					{"Open\t↩", func() { u.openNote(n.Path) }},
					{"Rename…", func() { u.renameNote(n) }},
					{"Copy the path", func() { u.copy(n.Path) }},
					{"Show in Finder", func() { reveal(n.Path) }},
					{"Move to the trash…\t⌘⌫", func() { u.deleteNote(n) }},
				})
			})
			x, w := it.Min.X+u.dp(10), it.Dx()-u.dp(20)
			u.str(x, it.Min.Y+u.dp(18), n.Title, 13, sansBold, u.t.text, w)
			end := u.str(x, it.Min.Y+u.dp(36), u.noteDate(n.Modified), 11.5, sans, u.t.faint, w)
			u.str(end+u.dp(8), it.Min.Y+u.dp(36), n.Excerpt, 11.5, sans, u.t.dim, it.Max.X-u.dp(10)-end-u.dp(8))
		}
	})
	u.thumb(view, l.y, view.Dy(), total)
}

func (u *UI) noteDate(t time.Time) string {
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	switch {
	case day(t) == day(u.now):
		return t.Format("15:04")
	case day(t) == day(u.now.AddDate(0, 0, -1)):
		return "Yesterday"
	case t.Year() == u.now.Year():
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

// saveNotes writes the notes shortly after they change, without being asked.
func (u *UI) saveNotes() {
	for _, d := range u.docs {
		if !d.modified() || d.conflict || !u.isNote(d.path) {
			continue
		}
		if d.edited != d.buf.Version {
			d.edited, d.editedAt = d.buf.Version, u.now
		}
		if wait := noteDelay - u.now.Sub(d.editedAt); wait > 0 {
			u.after(wait)
		} else {
			u.saveNote(d)
		}
	}
}

// saveNote does not wait for a goroutine: a note is small, and may be about to
// close.
func (u *UI) saveNote(d *doc) {
	if err := os.MkdirAll(d.dir(), 0o700); err != nil {
		u.say(err.Error())
		return
	}
	disk, err := files.Write(d.path, d.buf.Text(), d.disk)
	if err != nil {
		d.conflict = true
		u.say(err.Error())
		return
	}
	d.disk, d.saved = disk, d.buf.Version
}

// syncNote makes an open note and its file the same, around what an agent does.
func (u *UI) syncNote(path string) error {
	d := u.docs[path]
	if d == nil || !d.loaded {
		return nil
	}
	if d.conflict {
		return errors.New("the user has to settle a conflict in this note first")
	}
	if d.modified() {
		if u.saveNote(d); d.modified() {
			return errors.New("what the user typed in this note cannot be saved")
		}
		return nil
	}
	f, err := files.Read(path)
	if err == nil && f.Version != d.disk {
		d.load(f, nil)
	}
	return err
}

// unsaved tells whether closing a file would lose something. Notes are saved
// instead of asking.
func (u *UI) unsaved(d *doc) bool {
	if d != nil && d.modified() && !d.conflict && u.isNote(d.path) {
		u.saveNote(d)
	}
	return d != nil && d.modified()
}
