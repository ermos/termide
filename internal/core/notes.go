package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/markdown"
)

// FirstNote is the one that opens when none is asked for.
const FirstNote = "Notes.md"

// notePath finds a note by name, which never leads out of their folder.
func (c *Core) notePath(name string) (string, error) {
	if name = strings.TrimSpace(name); name == "" {
		name = FirstNote
	}
	if strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("%q is not the name of a note", name)
	}
	if !markdown.Is(name) {
		name += ".md"
	}
	path := filepath.Join(c.Store.NotesDir(), name)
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

func (c *Core) listNotes() (agent.Response, error) {
	list, err := os.ReadDir(c.Store.NotesDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return agent.Response{}, err
	}
	var out agent.Response
	for _, e := range list {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && markdown.Is(e.Name()) && e.Name()[0] != '.' {
			out.Notes = append(out.Notes, agent.Note{Name: e.Name(), Modified: info.ModTime().Format(time.RFC3339)})
		}
	}
	sort.SliceStable(out.Notes, func(i, j int) bool { return out.Notes[i].Modified > out.Notes[j].Modified })
	return out, nil
}

// controlNote reads a note, or changes it if the request says so.
func (c *Core) controlNote(r agent.Request) (agent.Response, error) {
	path, err := c.notePath(r.Path)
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
	c.Redraw()
	return agent.Response{Notes: []agent.Note{{Name: name}}}, c.syncNote(path)
}
