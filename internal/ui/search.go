package ui

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
)

// This file is about the search in everything: files, windows, plugins, notes, tabs
// and commands. Only commands are left after a ">".

const (
	searchID   = "search-everything"
	commandsID = "command-palette"

	maxRecent = 20
)

// Kinds of results, in their order when nothing is typed. Other lists have none.
const (
	kindNone = iota
	kindRecent
	kindWindow
	kindPlugin
	kindNote
	kindTab
	kindFile
	kindProject
	kindCommand
)

var kindNames = [...]string{"", "recent", "window", "plugin", "note", "tab", "file", "project", "command"}

// kindBonus puts what is close at hand before files that match as well.
var kindBonus = [...]int{0, 15, 10, 10, 5, 10, 0, 5, 0}

var lineSuffix = regexp.MustCompile(`^(.*[^:]):(\d*)$`)

// newSearch searches in everything, or only in commands if start is ">".
func newSearch(u *UI, start string) *palette {
	p := &palette{input: newField("Search files, plugins, notes, windows and commands"), everything: true}
	p.all = u.searchable(p)
	p.input.change = func() {
		if !p.loaded && !p.onlyCommands() {
			p.loaded = true
			u.findFiles(p)
		}
		p.filter()
	}
	p.search = u.searchText
	p.input.set(start)
	return p
}

func (u *UI) openSearch() { u.toggle(newSearch(u, "")) }

func (p *palette) onlyCommands() bool { return strings.HasPrefix(p.input.text(), ">") }

// scope handles the shortcuts of the two searches while one is open: that of the
// other switches to it.
func (p *palette) scope(u *UI, chord string) bool {
	c := u.commandFor(chord)
	if c == nil || c.id() != searchID && c.id() != commandsID {
		return false
	}
	if commands := c.id() == commandsID; !p.everything || p.onlyCommands() == commands {
		u.closeOverlay()
	} else if commands {
		p.input.set(">" + p.input.text())
	} else {
		p.input.set(strings.TrimSpace(p.input.text()[1:]))
	}
	return true
}

// searchable lists what is known without reading the disk.
func (u *UI) searchable(p *palette) []paletteItem {
	var out []paletteItem
	shown := ""
	if w := u.core.FocusedPane(); w != nil && w.Kind == core.Editor && w.Active < len(w.Files) {
		shown = w.Files[w.Active].Path
	}
	for _, path := range u.recent {
		it := u.fileItem(p, u.core.Root, path)
		if it.kind = kindRecent; path == shown {
			it.kind = kindFile
		}
		out = append(out, it)
	}

	for _, t := range u.core.Tabs {
		for _, id := range t.Panes() {
			w := u.core.Panes[id]
			if w == nil || id == t.Notes || t == u.core.Tab() && id == t.Focus {
				continue
			}
			where := ""
			if t != u.core.Tab() {
				where = "in " + u.topName(t)
			}
			if w.CWD != "" {
				where = strings.TrimSpace(u.core.Short(w.CWD) + "  " + where)
			}
			out = append(out, paletteItem{kind: kindWindow, title: u.core.Label(w), where: where, run: func(u *UI) { u.focusPane(id) }})
		}
	}
	if fronts := u.core.Fronts(); len(fronts) > 1 {
		for _, t := range fronts {
			if t != u.core.Tab() {
				out = append(out, paletteItem{kind: kindTab, title: u.topName(t), where: count(len(t.Panes()), "window"), run: func(u *UI) { u.focusPane(t.Focus) }})
			}
		}
	}
	for _, it := range u.savedTabs() {
		it.kind, it.where, it.detail = kindTab, it.detail, "saved tab"
		out = append(out, it)
	}

	active := map[string]bool{}
	for _, it := range u.extra() {
		owner, _, _ := strings.Cut(it.id, "/")
		active[owner] = true
		it.kind, it.where, it.detail = kindPlugin, it.detail, ""
		if owner == "project" {
			it.kind = kindProject
		} else if pack := u.plugins.Pack(owner); pack != nil {
			it.where = pack.Description
		}
		it.keys = pretty(it.keys)
		out = append(out, it)
	}
	for _, g := range u.plugins.Plugins { // those that cannot be run
		if active[g.Name] || g.Pack != nil && active[g.Pack.ID()] {
			continue
		}
		where := "No command"
		if g.Off {
			where = "Off"
		} else if g.Err != nil {
			where, _, _ = strings.Cut(g.Err.Error(), "\n")
		}
		out = append(out, paletteItem{kind: kindPlugin, title: g.Name, where: where, run: func(u *UI) { u.openSettings("Plugins") }})
	}
	for _, c := range commands {
		if c.id() != searchID && c.id() != commandsID {
			out = append(out, paletteItem{kind: kindCommand, title: c.title, keys: pretty(u.bound(c.id(), c.keys)), run: c.run})
		}
	}
	return out
}

func (u *UI) fileItem(p *palette, root, path string) paletteItem {
	name := path
	if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
		name = rel
	} else {
		name = u.core.Short(name)
	}
	it := paletteItem{kind: kindFile, title: filepath.Base(path), path: name, run: func(u *UI) { u.openFile(path, p.line) }}
	if dir := filepath.Dir(name); dir != "." {
		it.where = dir
	}
	return it
}

// findFiles adds the files of the project and the notes of the tab.
func (u *UI) findFiles(p *palette) {
	root, notes := u.core.Root, ""
	if t := u.core.Tab(); t != nil {
		notes = u.core.NotesDir(t)
	}
	known := slices.Clone(u.recent)
	add := func(items []paletteItem) {
		sel := p.sel
		p.all = append(p.all, items...)
		if p.filter(); p.input.text() == "" {
			p.sel = sel // these come after what was shown
		}
	}
	u.async(func() func() {
		list := core.ListNotes(notes)
		return func() {
			var items []paletteItem
			for _, n := range list {
				items = append(items, paletteItem{kind: kindNote, title: n.Title, where: n.Excerpt, run: func(u *UI) { u.openNote(n.Path) }})
			}
			add(items)
		}
	})
	u.async(func() func() {
		list := files.All(root)
		return func() {
			var items []paletteItem
			for _, path := range list {
				if !filepath.IsAbs(path) {
					path = filepath.Join(root, path)
				}
				if !slices.Contains(known, path) {
					items = append(items, u.fileItem(p, root, path))
				}
			}
			add(items)
		}
	})
}

// searchText looks for a text inside the files of the project, in the sidebar.
func (u *UI) searchText(s string) {
	u.sidebar, u.view, u.input = true, viewSearch, u.query
	u.query.set(s)
	u.stale.Store(true)
	u.grep()
}

// opened remembers a file for the next search.
func (u *UI) opened(path string) {
	u.recent = append([]string{path}, slices.DeleteFunc(u.recent, func(s string) bool { return s == path })...)
	u.recent = u.recent[:min(len(u.recent), maxRecent)]
}

// query reads what is typed: the words, and the line of a file as in main.go:42.
func (p *palette) query() string {
	q := p.input.text()
	if p.line = 0; !p.everything {
		return strings.TrimSpace(q)
	}
	if p.onlyCommands() {
		return strings.TrimSpace(q[1:])
	}
	if m := lineSuffix.FindStringSubmatch(strings.TrimSpace(q)); m != nil {
		q = m[1]
		p.line, _ = strconv.Atoi(m[2])
	}
	return strings.TrimSpace(q)
}

// score tells how well an item matches words in lower case.
func (it *paletteItem) score(q string) (int, bool) {
	name := it.title
	if it.path != "" {
		name = it.path
	}
	best, ok := fuzzy(q, name)
	if short := strings.ReplaceAll(q, " ", ""); short != q {
		if s, found := fuzzy(short, name); found && (!ok || s > best) {
			best, ok = s, true
		}
	}
	if !ok && len(q) > 2 && it.path == "" {
		if best = 40; it.where != "" && strings.Contains(strings.ToLower(it.where), q) {
			ok = true
		} else if it.kind != kindNone && strings.TrimSuffix(q, "s") == kindNames[it.kind] {
			ok = true // every plugin, every note
		}
	}
	return best + kindBonus[it.kind], ok
}
