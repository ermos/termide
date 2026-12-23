package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/markdown"
)

// FirstNote is where an agent writes when it does not say.
const FirstNote = "Notes.md"

// NotesDir is the folder of the notes of a tab.
func (c *Core) NotesDir(t *Tab) string { return filepath.Join(c.Store.NotesDir(), t.noteDir()) }

func (t *Tab) noteDir() string {
	if t.NoteDir != "" {
		return t.NoteDir
	}
	return t.ID
}

// notePath finds a note of a tab by name, which never leads out of its folder.
func (c *Core) notePath(t *Tab, name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		name = FirstNote
	}
	if strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("%q is not the name of a note", name)
	}
	if !markdown.Is(name) {
		name += ".md"
	}
	path := filepath.Join(c.NotesDir(t), name)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", name)
	}
	return path, nil
}

// syncNote saves what the user just typed in a note, or shows what an agent
// wrote there.
func (c *Core) syncNote(path string) error {
	if c.OnNote == nil {
		return nil
	}
	return c.OnNote(path)
}

// Note is a note as shown in a list.
type Note struct {
	Path     string
	Title    string
	Excerpt  string
	Modified time.Time
}

// Untitled is how the notes that have no name yet are called.
const Untitled = "New note"

// ListNotes returns the notes of a folder, the last one written first. It does
// not need the lock.
func ListNotes(dir string) []Note {
	list, _ := os.ReadDir(dir)
	var out []Note
	for _, e := range list {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !markdown.Is(e.Name()) || e.Name()[0] == '.' {
			continue
		}
		n := Note{Path: filepath.Join(dir, e.Name()), Modified: info.ModTime()}
		n.Title, n.Excerpt = describeNote(n.Path)
		out = append(out, n)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out
}

// describeNote returns the heading of a note, or its name, and what follows.
func describeNote(path string) (title, excerpt string) {
	title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	f, err := os.Open(path)
	if err != nil {
		return title, ""
	}
	defer func() { _ = f.Close() }()
	head, _ := io.ReadAll(io.LimitReader(f, 2048)) // enough for two lines
	named := !strings.HasPrefix(title, Untitled)
	first := true
	for _, l := range strings.Split(strings.ToValidUTF8(string(head), ""), "\n") {
		l = strings.TrimSpace(l)
		text := strings.TrimSpace(markdown.Shown(strings.TrimLeft(noteMark.ReplaceAllString(l, ""), "#")))
		if text == "" || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "```") {
			continue
		}
		if first && (strings.HasPrefix(l, "#") || !named) {
			title, first = text, false
			continue
		}
		return title, text
	}
	return title, ""
}

var noteMark = regexp.MustCompile(`^(?:[-*+>]\s+)*(?:\[[ xX]\]\s+)?`)

func (c *Core) listNotes(t *Tab) agent.Response {
	out := agent.Response{Notes: []agent.Note{}}
	for _, n := range ListNotes(c.NotesDir(t)) {
		out.Notes = append(out.Notes, agent.Note{Name: filepath.Base(n.Path), Title: n.Title, Modified: n.Modified.Format(time.RFC3339)})
	}
	return out
}

// controlNote reads a note, or changes it if the request says so.
func (c *Core) controlNote(t *Tab, r agent.Request) (agent.Response, error) {
	path, err := c.notePath(t, r.Path)
	if err != nil {
		return agent.Response{}, err
	}
	if err := c.syncNote(path); err != nil {
		return agent.Response{}, err
	}
	f, err := files.Read(path)
	if err != nil {
		return agent.Response{}, err
	}
	name := filepath.Base(path)
	if !f.Exists && (r.Kind == "read_note" || r.Old != "") {
		return agent.Response{}, fmt.Errorf("there is no note %q", name)
	}
	if r.Kind == "read_note" {
		return agent.Response{Notes: []agent.Note{{Name: name, Text: f.Content}}}, nil
	}

	text := f.Content
	switch {
	case r.Old != "":
		if n := strings.Count(text, r.Old); n != 1 {
			return agent.Response{}, fmt.Errorf("old_text is %d times in %q, it must be there once", n, name)
		}
		text = strings.Replace(text, r.Old, r.Text, 1)
	case strings.TrimSpace(r.Text) == "":
		return agent.Response{}, errors.New("there is nothing to write")
	default:
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += strings.TrimRight(r.Text, "\n") + "\n"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return agent.Response{}, err
	}
	if _, err := files.Write(path, text, f.Version); err != nil {
		return agent.Response{}, err
	}
	if err := c.syncNote(path); err != nil {
		return agent.Response{}, err
	}
	if now := c.Tab(); slices.Contains(c.Subs(t), now) && !now.Root.Contains(now.Notes) {
		title, _ := describeNote(path)
		c.Say("“" + title + "” is in your notes  ⌘N")
	}
	c.Redraw()
	return agent.Response{Notes: []agent.Note{{Name: name}}}, nil
}

/* Folders */

// share gives the notes written before tabs had their own to a single tab: the
// one that shows them, or else the current one.
func (c *Core) share() {
	owner := c.Tab()
	for _, t := range c.Tabs {
		if p := c.Panes[t.Notes]; p != nil && len(p.Files) > 0 && (t == c.Tab() || c.Panes[owner.Notes] == nil) {
			owner = t
		}
	}
	if len(ListNotes(c.Store.NotesDir())) > 0 {
		owner.NoteDir = "." // they stay where they are, with their links
	}
}

// ownNotes closes what is not a note of a tab in the window of its notes.
func (c *Core) ownNotes(t *Tab) {
	if p := c.Panes[t.Notes]; p != nil {
		if p.Active < len(p.Files) && filepath.Dir(p.Files[p.Active].Path) == c.NotesDir(t) {
			p.Files = []File{p.Files[p.Active]}
		} else {
			p.Files = nil
		}
		p.Active = 0
	}
}

// LeftNotes returns the notes of the tabs that are closed for good, by folder.
func (c *Core) LeftNotes() map[string][]Note {
	used := map[string]bool{}
	for _, t := range c.Tabs {
		used[t.noteDir()] = true
	}
	for _, s := range c.Parked {
		used[s.Tab.noteDir()] = true
	}
	out := map[string][]Note{}
	list, _ := os.ReadDir(c.Store.NotesDir())
	names := []string{"."}
	for _, e := range list {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	for _, name := range names {
		if notes := ListNotes(filepath.Join(c.Store.NotesDir(), name)); !used[name] && len(notes) > 0 {
			out[name] = notes
		}
	}
	return out
}

// TakeNotes gives the notes of a closed tab to another one.
func (c *Core) TakeNotes(t *Tab, name string) error {
	dir := c.NotesDir(t)
	if len(ListNotes(dir)) == 0 {
		for _, s := range c.Subs(t) {
			s.NoteDir = name
		}
		return nil
	}
	from := filepath.Join(c.Store.NotesDir(), name)
	for _, n := range ListNotes(from) {
		to := FreeNote(dir, strings.TrimSuffix(filepath.Base(n.Path), filepath.Ext(n.Path)), filepath.Ext(n.Path))
		text, err := os.ReadFile(n.Path)
		if err != nil {
			return err
		}
		// Pasted images have an address from the folder of the note.
		moved := text
		if name == "." {
			moved = bytes.ReplaceAll(text, []byte("](../images/"), []byte("](../../images/"))
		} else if t.NoteDir == "." {
			moved = bytes.ReplaceAll(text, []byte("](../../images/"), []byte("](../images/"))
		}
		if err := os.Rename(n.Path, to); err != nil {
			return err
		}
		if !bytes.Equal(moved, text) {
			if err := os.WriteFile(to, moved, 0o600); err != nil {
				return err
			}
			_ = os.Chtimes(to, n.Modified, n.Modified)
		}
	}
	return nil
}

// FreeNote returns the path of a note that does not exist yet.
func FreeNote(dir, name, ext string) string {
	path := filepath.Join(dir, name+ext)
	for i := 2; ; i++ {
		if _, err := os.Lstat(path); err != nil {
			return path
		}
		path = filepath.Join(dir, fmt.Sprintf("%s %d%s", name, i, ext))
	}
}
