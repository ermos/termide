package ui

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
)

const noteDelay = 600 * time.Millisecond // after the last key

func (u *UI) isNote(path string) bool {
	rel, err := filepath.Rel(u.core.Store.NotesDir(), path)
	return err == nil && !strings.HasPrefix(rel, "..") && isMarkdown(path)
}

func (u *UI) notePath(name string) (string, error) {
	dir := u.core.Store.NotesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func (u *UI) toggleNotes() {
	path, err := u.notePath(core.FirstNote)
	if err != nil {
		u.say(err.Error())
		return
	}
	u.input = nil
	u.core.ToggleNotes(path)
}

func (u *UI) newNote() {
	u.ask("Name of the note", u.now.Format("2006-01-02"), func(s string) {
		if s = strings.ReplaceAll(strings.TrimSpace(s), "/", "-"); s == "" {
			return
		}
		if !isMarkdown(s) {
			s += ".md"
		}
		path, err := u.notePath(s)
		if err != nil {
			u.say(err.Error())
			return
		}
		u.openFile(path, 0)
	})
}

// pickNote lists the notes, the last one written first.
func (u *UI) pickNote() {
	dir := u.core.Store.NotesDir()
	list, _ := os.ReadDir(dir)
	p := &palette{input: newField("Open a note")}
	when := map[string]time.Time{}
	for _, e := range list {
		path := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !isMarkdown(path) {
			continue
		}
		title := strings.TrimSuffix(e.Name(), filepath.Ext(path))
		when[title] = info.ModTime()
		p.all = append(p.all, paletteItem{
			title: title, detail: info.ModTime().Format("2 Jan 2006"), tip: "Move to the trash",
			run: func(u *UI) { u.openFile(path, 0) },
			remove: func(u *UI) {
				u.confirm("Move "+title+" to the trash?", "You can put it back from the Finder.", "Move", func() {
					u.dropNote(path)
				})
			},
		})
	}
	if len(p.all) == 0 {
		u.say("There is no note yet. ⌘N starts one")
		return
	}
	sort.Slice(p.all, func(i, j int) bool { return when[p.all[i].title].After(when[p.all[j].title]) })
	p.input.change = p.filter
	p.filter()
	u.toggle(p)
}

func (u *UI) dropNote(path string) {
	if err := files.Trash(path); err != nil {
		u.say(err.Error())
		return
	}
	delete(u.docs, path) // or it would be saved again
	for _, p := range u.core.Panes {
		for i := len(p.Files) - 1; i >= 0; i-- {
			if p.Files[i].Path == path {
				u.core.CloseFile(p, i)
			}
		}
	}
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
