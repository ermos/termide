package ui

import (
	"fmt"
	"image"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/git"
	"github.com/ermos/termide/internal/web"
)

type view int

const (
	viewAgents view = iota
	viewFiles
	viewChanges
	viewSearch
)

func sortedKey(list []string) string {
	list = slices.Clone(list)
	slices.Sort(list)
	return strings.Join(slices.Compact(list), "\x00")
}

func reveal(path string) { _ = exec.Command("open", "-R", path).Start() }

func (u *UI) drawSidebar(r rect) {
	u.fill(r, u.t.bg)
	x, y := r.Min.X+u.dp(10), r.Min.Y+u.dp(15)
	for i, name := range []string{"Agents", "Files", "Changes", "Search"} {
		v := view(i)
		c := u.t.faint
		if v == u.view {
			c = u.t.text
		}
		label := name
		if v == viewChanges && u.git != nil && len(u.git.Changes) > 0 {
			label += " " + itoa(len(u.git.Changes))
		}
		id := "view:" + name
		if u.hovered(id) {
			c = u.t.text
		}
		end := u.str(x, y, label, 12, sansBold, c, 0)
		u.hit(hit{r: image.Rect(x-u.dp(5), r.Min.Y, end+u.dp(5), y+u.dp(14)), id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) {
			u.view = v
			u.stale.Store(true)
		}})
		x = end + u.dp(16)
	}
	body := image.Rect(r.Min.X+u.dp(8), r.Min.Y+u.dp(36), r.Max.X-u.dp(2), r.Max.Y)
	switch u.view {
	case viewAgents:
		u.drawAgents(body)
	case viewFiles:
		u.drawFiles(body)
	case viewChanges:
		u.drawChanges(body)
	case viewSearch:
		u.drawSearch(body)
	}
}

/* Agents */

func (u *UI) drawAgents(r rect) {
	if len(u.core.Agents) == 0 {
		u.para(r.Min.X+u.dp(2), r.Min.Y+u.dp(2), r.Dx()-u.dp(16), "No agent yet. Start one with "+u.how("shift+cmd+a")+". Those started in a terminal show up here too.", 12.5, sans, u.t.faint, 6)
		return
	}
	u.scrolled("agents", r, func(y int) int {
		for i := range u.core.Agents {
			y = u.agentCard(&u.core.Agents[i], r.Min.X, y, r.Dx()-u.dp(6)) + u.dp(8)
		}
		return y
	})
}

func statusText(a *agent.Agent) string {
	since := ""
	if d := time.Since(time.UnixMilli(a.Since)); a.Since > 0 && d >= time.Minute {
		since = fmt.Sprintf(" %dm", int(d.Minutes()))
		if d >= time.Hour {
			since = fmt.Sprintf(" %dh%02d", int(d.Hours()), int(d.Minutes())%60)
		}
	}
	switch a.Status {
	case agent.Working:
		return "Working" + since
	case agent.Attention:
		return "Needs you" + since
	case agent.Done:
		return "Done" + since
	case agent.Failed:
		return "Error" + since
	}
	return "Idle"
}

func (u *UI) agentCard(a *agent.Agent, x, y, w int) int {
	id := "agent:" + a.Pane
	bg := u.t.bg
	if p := u.core.FocusedPane(); p != nil && p.ID == a.Pane || u.hovered(id) {
		bg = u.t.panel
	}
	if a.Status == agent.Attention {
		bg = mix(bg, u.t.attention, 0.1)
	}
	// The area of the card goes under its buttons, so it is registered first.
	at := len(u.hits)
	u.hits = append(u.hits, hit{})
	pad := u.dp(11)
	bottom := u.card(x, y, w, bg, rgba{}, func(y int) int {
		ix, iw := x+pad, w-2*pad
		line := y + u.dp(17)
		u.agentMark(a, ix+u.dp(4), line)
		st := statusText(a)
		sx := x + w - pad - u.width(st, 11.5, sans)
		u.str(sx, line, st, 11.5, sans, u.t.status(a.Status), 0)
		u.str(ix+u.dp(15), line, u.core.AgentName(a), 12.5, sansBold, u.t.text, sx-ix-u.dp(22))
		y += u.dp(29)
		if a.Task != "" {
			y = u.para(ix, y, iw, a.Task, 12, sans, u.t.dim, 2)
		}
		switch {
		case a.Status == agent.Working && a.Activity != "":
			u.str(ix, y+u.dp(10), a.Activity, 11.5, sans, u.t.faint, iw)
			y += u.dp(19)
		case (a.Status == agent.Done || a.Status == agent.Failed) && a.Message != "":
			y = u.para(ix, y+u.dp(2), iw, a.Message, 12, sans, u.t.text, 3)
		case a.Waiting != "" && len(a.Pending) == 0:
			y = u.para(ix, y+u.dp(2), iw, a.Waiting, 12, sansBold, u.t.attention, 2)
		}
		for _, p := range a.Pending {
			y = u.permission(p, ix, y+u.dp(6), iw)
		}
		y = u.children(a.Pane, ix, y, iw)
		if a.ContextTokens > 0 {
			size := max(a.ContextSize, a.ContextTokens)
			if a.ContextSize == 0 {
				size = max(200_000, a.ContextTokens)
			}
			bar := image.Rect(ix, y+u.dp(8), ix+iw, y+u.dp(11))
			u.round(bar, 1.5, u.t.hover)
			c := u.t.dim
			if a.ContextTokens*10 > size*8 {
				c = u.t.attention
			}
			bar.Max.X = bar.Min.X + max(u.dp(3), iw*a.ContextTokens/size)
			u.round(bar, 1.5, alpha(c, 0.7))
			info := fmt.Sprintf("%dk of %dk", (a.ContextTokens+500)/1000, size/1000)
			if a.Subagents > 0 {
				info += ", " + count(a.Subagents, "subagent")
			}
			u.str(ix, y+u.dp(21), info, 11, sans, u.t.faint, iw)
			m := strings.TrimPrefix(a.Model, "claude-")
			u.str(ix+iw-u.width(m, 11, sans), y+u.dp(21), m, 11, sans, u.t.faint, 0)
			y += u.dp(24)
		}
		return y + u.dp(9)
	})
	u.hits[at] = hit{r: image.Rect(x, y, x+w, bottom).Intersect(u.clip), id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { u.focusPane(a.Pane) }}
	return bottom
}

func (u *UI) permission(p agent.Permission, x, y, w int) int {
	y = u.card(x, y, w, u.t.term, rgba{}, func(y int) int {
		y = u.para(x+u.dp(8), y+u.dp(6), w-u.dp(16), agent.ToolLabel(p.Tool), 11.5, sansBold, u.t.attention, 1)
		if p.Detail != "" {
			g := u.grid(11)
			cols := max(1, (w-u.dp(16))/g.w)
			n := 0
			for _, l := range strings.Split(p.Detail, "\n") {
				for runes := []rune(l); n < 8; n++ {
					cut := min(len(runes), cols)
					u.cells(g, x+u.dp(8), y, 0, runes[:cut], mono, u.t.text)
					y += g.h
					if runes = runes[cut:]; len(runes) == 0 {
						n++
						break
					}
				}
			}
			if n >= 8 {
				u.str(x+u.dp(8), y+u.dp(6), "Open the agent to read it all", 11, sans, u.t.faint, 0)
				y += u.dp(14)
			}
		}
		return y + u.dp(6)
	})
	mid := y + u.dp(19)
	next := u.button("allow:"+p.ID, x, mid, "Allow", true, func() { u.decide(p.ID, true) })
	u.button("deny:"+p.ID, next+u.dp(6), mid, "Deny", false, func() { u.decide(p.ID, false) })
	return mid + u.dp(15)
}

// children lists the windows opened by an agent.
func (u *UI) children(owner string, x, y, w int) int {
	var list []*core.Pane
	for _, p := range u.core.Panes {
		if p.Owner == owner && p.Screen != nil {
			list = append(list, p)
		}
	}
	slices.SortFunc(list, func(a, b *core.Pane) int { return u.paneView(a.ID).born.Compare(u.paneView(b.ID).born) })
	if len(list) > 0 {
		y += u.dp(6)
	}
	for _, p := range list {
		r := image.Rect(x-u.dp(4), y, x+w+u.dp(4), y+u.dp(22))
		id := "child:" + p.ID
		if u.hovered(id) {
			u.round(r, 5, u.t.hover)
		}
		mid := y + u.dp(11)
		tx := u.stateMark(p, x, mid)
		u.str(tx, mid, u.core.Label(p), 12, sans, u.t.dim, x+w-tx)
		u.hit(hit{r: r, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { u.focusPane(p.ID) }})
		y = r.Max.Y
	}
	return y
}

/* Files */

func (u *UI) row(id string, r rect, on bool, press func(), menu func()) {
	if on {
		u.round(r, 5, u.t.raised)
	} else if u.hovered(id) {
		u.round(r, 5, u.t.panel)
	}
	h := hit{r: r, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { press() }}
	if menu != nil {
		h.menu = func(pointer.Event) { menu() }
	}
	u.hit(h)
}

func (u *UI) drawFiles(r rect) {
	head := image.Rect(r.Min.X, r.Min.Y, r.Max.X-u.dp(6), r.Min.Y+u.dp(24))
	u.str(r.Min.X+u.dp(4), r.Min.Y+u.dp(11), u.core.Short(u.root), 11.5, sans, u.t.faint, r.Dx()-u.dp(16))
	u.hit(hit{r: head, id: "files-root", menu: func(pointer.Event) { u.fileMenu(files.Entry{Path: u.root, Dir: true}, true) }})
	current := ""
	if p := u.core.FocusedPane(); p != nil && p.Kind == core.Editor && p.Active < len(p.Files) {
		current = p.Files[p.Active].Path
	}
	status := map[string]rgba{}
	if u.git != nil {
		for _, c := range u.git.Changes {
			status[filepath.Join(u.git.Root, c.Path)] = u.changeColor(c.Status)
		}
	}
	h := u.dp(23)
	r.Min.Y += u.dp(24)
	u.scrolled("files", r, func(y int) int {
		var walk func(dir string, depth int)
		walk = func(dir string, depth int) {
			for _, e := range u.tree[dir] {
				line := image.Rect(r.Min.X, y, r.Max.X-u.dp(6), y+h)
				y += h
				if line.Max.Y >= r.Min.Y && line.Min.Y <= r.Max.Y {
					u.fileRow(e, line, depth, e.Path == current, status)
				}
				if e.Dir && u.open[e.Path] {
					walk(e.Path, depth+1)
				}
			}
		}
		walk(u.root, 0)
		return y + u.dp(20)
	})
}

func (u *UI) fileRow(e files.Entry, r rect, depth int, on bool, status map[string]rgba) {
	u.row("path:"+e.Path, r, on, func() {
		if !e.Dir {
			u.openFile(e.Path, 0)
			return
		}
		u.open[e.Path] = !u.open[e.Path]
		u.refreshed = time.Time{}
		u.stale.Store(true)
	}, func() { u.fileMenu(e, false) })
	x, y := r.Min.X+u.dp(6)+depth*u.dp(13), r.Min.Y+r.Dy()/2
	c := u.t.dim
	if e.Dir {
		k := iconChevron
		if u.open[e.Path] {
			k = iconChevronDown
		}
		u.icon(k, image.Rect(x-u.dp(1), y-u.dp(6), x+u.dp(9), y+u.dp(6)), u.t.faint)
		c = u.t.text
		for path, s := range status {
			if strings.HasPrefix(path, e.Path+"/") {
				c = s
			}
		}
	} else if s, ok := status[e.Path]; ok {
		c = s
	}
	u.str(x+u.dp(14), y, e.Name, 12.5, sans, c, r.Max.X-x-u.dp(20))
}

func (u *UI) fileMenu(e files.Entry, root bool) {
	dir := e.Path
	if !e.Dir {
		dir = filepath.Dir(e.Path)
	}
	create := func(what string, isDir bool) func() {
		return func() {
			u.ask("Name of the "+what, "", func(name string) {
				if name == "" {
					return
				}
				path := filepath.Join(dir, name)
				u.async(func() func() {
					err := files.Create(path, isDir)
					return func() {
						u.open[dir] = true
						u.stale.Store(true)
						if err != nil {
							u.say(err.Error())
						} else if !isDir {
							u.openFile(path, 0)
						}
					}
				})
			})
		}
	}
	items := []menuItem{
		{"New file…", create("file", false)}, {"New folder…", create("folder", true)},
		{"Open a terminal here", func() { u.core.Split(core.Col, dir, "") }},
		{"Copy the path", func() { u.copy(e.Path) }}, {"Show in Finder", func() { reveal(e.Path) }},
	}
	if ext := strings.ToLower(filepath.Ext(e.Path)); e.Dir || ext == ".html" || ext == ".htm" {
		label := "Open as a web page"
		if e.Dir {
			label = "Start a web server here"
		}
		items = append(items, menuItem{label, func() { u.showWeb(e.Path) }})
	}
	if e.Dir && web.IsPack(e.Path) {
		items = append(items,
			menuItem{"Install as a plugin…", func() { u.installPack(e.Path) }},
			menuItem{"Pack as a plugin file", func() { u.packFolder(e.Path) }})
	}
	if !root {
		items = append(items,
			menuItem{"Rename…", func() {
				u.ask("New name", filepath.Base(e.Path), func(name string) {
					if name != "" {
						u.try(func() error { return files.Rename(e.Path, filepath.Join(filepath.Dir(e.Path), name)) })
					}
				})
			}},
			menuItem{"Move to the Trash", func() { u.try(func() error { return files.Trash(e.Path) }) }})
	}
	u.menu(items)
}

/* Changes */

func (u *UI) changeColor(status string) rgba {
	switch status {
	case "A", "?":
		return u.t.added
	case "D":
		return u.t.failed
	}
	return u.t.mod
}

func (u *UI) drawChanges(r rect) {
	x, w := r.Min.X+u.dp(4), r.Dx()-u.dp(12)
	st := u.git
	if st == nil {
		u.para(x, r.Min.Y+u.dp(4), w, "This folder is not in a Git repository.", 12.5, sans, u.t.dim, 3)
		return
	}
	y := r.Min.Y + u.dp(11)
	branch := st.Branch
	if st.Ahead > 0 {
		branch += fmt.Sprintf("  ↑%d", st.Ahead)
	}
	if st.Behind > 0 {
		branch += fmt.Sprintf("  ↓%d", st.Behind)
	}
	u.str(x, y, branch, 12.5, sansBold, u.t.text, w)
	y += u.dp(12)
	bx := x
	for i, label := range []string{"Uncommitted", "Whole branch"} {
		since := i == 1
		bx = u.choice("since:"+label, bx, y+u.dp(14), label, u.sinceBase == since, func() { u.sinceBase = since; u.refreshed = time.Time{}; u.stale.Store(true) }) + u.dp(6)
	}
	y += u.dp(34)
	staged := 0
	for _, c := range st.Changes {
		if c.Staged {
			staged++
		}
	}
	if len(st.Changes) == 0 {
		u.str(x, y+u.dp(12), "Nothing changed", 12.5, sans, u.t.dim, 0)
		return
	}
	bottom := r.Max.Y - u.dp(8)
	if !u.sinceBase {
		label := fmt.Sprintf("Commit %s", count(staged, "file"))
		if staged == 0 {
			label = "Commit everything"
		}
		u.button("commit", x, bottom-u.dp(14), label, true, u.commit)
		bottom -= u.dp(34)
		u.message.enter = func(bool) { u.commit() }
		u.box(u.message, image.Rect(x, bottom-u.dp(32), x+w, bottom), 12)
		bottom -= u.dp(40)
	}
	list := image.Rect(r.Min.X, y, r.Max.X, bottom)
	h := u.dp(24)
	u.scrolled("changes", list, func(y int) int {
		for _, c := range st.Changes {
			u.changeRow(st, c, image.Rect(list.Min.X, y, list.Max.X-u.dp(6), y+h))
			y += h
		}
		return y
	})
}

func (u *UI) changeRow(st *git.Status, c git.Change, r rect) {
	f := core.File{Path: filepath.Join(st.Root, c.Path), Root: st.Root, Base: st.Base}
	on := false
	if p := u.core.FocusedPane(); p != nil && p.Kind == core.Editor && p.Active < len(p.Files) {
		on = p.Files[p.Active] == f
	}
	u.row("change:"+c.Path, r, on, func() { u.input = nil; u.core.OpenFile(u.core.Tab(), f) }, func() {
		u.menu([]menuItem{{"Open the file", func() { u.openFile(f.Path, 0) }}, {"Copy the path", func() { u.copy(f.Path) }}})
	})
	x, y := r.Min.X+u.dp(6), r.Min.Y+r.Dy()/2
	if !u.sinceBase && !c.Committed {
		s := u.dp(13)
		box := image.Rect(x, y-s/2, x+s, y-s/2+s)
		if c.Staged {
			u.round(box, 3, u.t.accent)
			if c.Partial {
				u.fill(image.Rect(x+u.dp(3), y-u.dp(1), box.Max.X-u.dp(3), y+u.dp(1)), u.t.onAccent)
			} else {
				u.stroke(u.t.onAccent, 1.6, pt(x+u.dp(3), y), pt(x+u.dp(5.5), y+u.dp(2.5)), pt(x+u.dp(10), y-u.dp(3)))
			}
		} else {
			u.outline(box, 3, 1, u.t.faint)
		}
		tip := "Stage"
		if c.Staged && !c.Partial {
			tip = "Unstage"
		}
		u.hit(hit{r: box.Inset(-u.dp(4)), id: "stage:" + c.Path, tip: tip, cursor: pointer.CursorPointer, press: func(pointer.Event, int) {
			u.try(func() error {
				if c.Staged && !c.Partial {
					return git.Unstage(st.Root, []string{c.Path})
				}
				return git.Stage(st.Root, []string{c.Path})
			})
			u.refreshed = time.Time{}
		}})
		x += u.dp(20)
	}
	right := r.Max.X - u.dp(6)
	num := func(n int, sign string, col rgba) {
		if n > 0 {
			s := sign + itoa(n)
			right -= u.width(s, 11, sans)
			u.str(right, y, s, 11, sans, col, 0)
			right -= u.dp(5)
		}
	}
	num(c.Removed, "-", u.t.failed)
	num(c.Added, "+", u.t.added)
	name, dir := filepath.Base(c.Path), filepath.Dir(c.Path)
	col := u.t.text
	if c.Status != "M" {
		col = u.changeColor(c.Status)
	}
	if c.Conflict {
		col = u.t.failed
		name += "  conflict"
	}
	x = u.str(x, y, name, 12.5, sans, col, right-x-u.dp(6)) + u.dp(6)
	if dir != "." && right-x > u.dp(24) {
		u.str(x, y, dir, 11, sans, u.t.faint, right-x)
	}
}

func (u *UI) commit() {
	msg, st := strings.TrimSpace(u.message.text()), u.git
	if st == nil {
		return
	}
	if msg == "" {
		u.say("Write a commit message first")
		u.input = u.message
		return
	}
	var all []string
	staged := false
	for _, c := range st.Changes {
		staged = staged || c.Staged
		all = append(all, c.Path)
	}
	u.async(func() func() {
		var err error
		if !staged {
			err = git.Stage(st.Root, all)
		}
		if err == nil {
			err = git.Commit(st.Root, msg)
		}
		return func() {
			if err != nil {
				u.say(err.Error())
			} else {
				u.message.set("")
				u.input = nil
				u.say("Committed")
			}
			u.stale.Store(true)
		}
	})
}

/* Search */

// grep looks for the text of the search field in the files of the project.
func (u *UI) grep() {
	q, root := u.query.text(), u.root
	if len(q) < 2 {
		u.matches, u.searched = nil, ""
		return
	}
	u.async(func() func() {
		time.Sleep(150 * time.Millisecond)
		u.core.Lock()
		current := u.query.text() == q
		u.core.Unlock()
		if !current {
			return nil
		}
		list, err := files.Search(root, q)
		return func() {
			if u.query.text() != q || u.root != root {
				return
			}
			if u.matches, u.searched = list, q; err != nil {
				u.say(err.Error())
			}
		}
	})
}

func (u *UI) drawSearch(r rect) {
	u.query.change = u.grep
	u.box(u.query, image.Rect(r.Min.X+u.dp(2), r.Min.Y, r.Max.X-u.dp(8), r.Min.Y+u.dp(32)), 12.5)
	r.Min.Y += u.dp(40)
	if u.searched != "" && len(u.matches) == 0 {
		u.str(r.Min.X+u.dp(4), r.Min.Y+u.dp(10), "No result", 12.5, sans, u.t.dim, 0)
		return
	}
	h := u.dp(22)
	u.scrolled("search", r, func(y int) int {
		last := ""
		for i, m := range u.matches {
			if m.Path != last {
				last = m.Path
				if y > r.Min.Y-2*h && y < r.Max.Y {
					u.str(r.Min.X+u.dp(4), y+u.dp(14), m.Path, 11.5, sansBold, u.t.dim, r.Dx()-u.dp(14))
				}
				y += u.dp(25)
			}
			if y > r.Min.Y-h && y < r.Max.Y {
				line := image.Rect(r.Min.X, y, r.Max.X-u.dp(6), y+h)
				path := m.Path
				if !filepath.IsAbs(path) {
					path = filepath.Join(u.root, path)
				}
				u.row(fmt.Sprintf("match:%d", i), line, false, func() { u.openFile(path, m.Line) }, nil)
				x := u.str(r.Min.X+u.dp(10), y+h/2, itoa(m.Line), 11, sans, u.t.faint, 0) + u.dp(8)
				u.str(x, y+h/2, strings.TrimSpace(m.Text), 11.5, mono, u.t.text, r.Max.X-x-u.dp(10))
			}
			y += h
		}
		return y + u.dp(20)
	})
}
