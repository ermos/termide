package core

import "slices"

// A tab may hold several sub tabs. Each is a Tab with its own windows, next to the
// others in the list, and they share a name, their notes and whether they are saved.

// Subs returns the sub tabs of the tab that holds t, which is alone if it has none.
func (c *Core) Subs(t *Tab) []*Tab {
	if t == nil || t.Group == "" {
		return []*Tab{t}
	}
	var out []*Tab
	for _, o := range c.Tabs {
		if o.Group == t.Group {
			out = append(out, o)
		}
	}
	return out
}

// Fronts returns what each tab shows: its current sub tab, or itself.
func (c *Core) Fronts() []*Tab {
	var out []*Tab
	current := c.Tab()
	for i := 0; i < len(c.Tabs); {
		subs := c.Subs(c.Tabs[i])
		front := subs[max(0, slices.IndexFunc(subs, func(t *Tab) bool { return t.Front }))]
		if slices.Contains(subs, current) {
			front = current
		}
		out = append(out, front)
		i += len(subs)
	}
	return out
}

// same tells whether two windows are in the same tab, whatever the sub tab.
func (c *Core) same(a, b string) bool {
	t, o := c.TabOf(a), c.TabOf(b)
	return t != nil && (t == o || o != nil && t.Group != "" && t.Group == o.Group)
}

// after returns where a new tab goes to be next to the one that holds t.
func (c *Core) after(t *Tab) int {
	subs := c.Subs(t)
	return slices.Index(c.Tabs, subs[len(subs)-1]) + 1
}

// OpenSub opens a sub tab with one terminal in the current tab, unless it is locked.
func (c *Core) OpenSub(cwd, input string) *Pane {
	t := c.Tab()
	if t == nil {
		return c.OpenTab(cwd, input)
	}
	if c.Refuse(t) {
		return nil
	}
	if cwd == "" {
		cwd = c.cwd()
	}
	p := c.newTerminal(cwd, input)
	if t.Group == "" {
		// Its name is now that of the whole.
		t.Group, t.Title, t.Name = newID(), t.Name, ""
	}
	at := c.after(t)
	c.Tabs = slices.Insert(c.Tabs, at, &Tab{
		ID: newID(), Root: leaf(p.ID), Focus: p.ID,
		Group: t.Group, Title: t.Title, Saved: t.Saved, NoteDir: t.noteDir(),
	})
	c.Focus(p.ID)
	return p
}

// regroup makes the sub tabs that are left alone regular tabs.
func (c *Core) regroup() {
	for _, t := range c.Tabs {
		if t.Group != "" && len(c.Subs(t)) == 1 {
			if t.Title != "" {
				t.Name = t.Title
			}
			t.Group, t.Title, t.Front = "", "", false
		}
	}
}

// Rename names the tab that holds t.
func (c *Core) Rename(t *Tab, name string) {
	for _, s := range c.Subs(t) {
		if s.Group != "" {
			s.Title = name
		} else {
			s.Name = name
		}
	}
}

// CloseSub closes a sub tab and leaves the others.
func (c *Core) CloseSub(t *Tab) {
	if len(c.Subs(t)) == 1 {
		c.CloseTab(t)
		return
	}
	c.leaveSub(t)
	for _, id := range t.Panes() {
		c.Close(id)
	}
}

// leaveSub goes from a sub tab that is about to close to the one next to it.
func (c *Core) leaveSub(t *Tab) {
	subs := c.Subs(t)
	i := slices.Index(subs, t)
	next := subs[max(i-1, 0)]
	if i+1 < len(subs) {
		next = subs[i+1]
	}
	c.moveNotes(t, next)
	if c.Tab() == t {
		c.Focus(next.Focus)
	}
}

// CycleSub goes to another sub tab.
func (c *Core) CycleSub(step int) {
	if t := c.Tab(); t != nil {
		subs := c.Subs(t)
		c.Focus(subs[(slices.Index(subs, t)+step+len(subs))%len(subs)].Focus)
	}
}

// front makes a tab the current one. The window of the notes goes with the user from
// one sub tab to another, since they have the same.
func (c *Core) front(t *Tab) {
	c.Active = max(0, slices.Index(c.Tabs, t))
	if t.Group == "" {
		return
	}
	for _, s := range c.Subs(t) {
		s.Front = s == t
		if s.Root == nil || s.Root.Pane != s.Notes || len(s.Floats) > 0 { // or nothing would be left
			c.moveNotes(s, t)
		}
	}
}

func (c *Core) moveNotes(from, to *Tab) {
	id := from.Notes
	if from == to || id == "" || to.Notes != "" {
		return
	}
	zoom := from.Zoom && from.Focus != id
	shows := from.Root.Contains(id) || from.float(id) != nil
	from.keepWidth(c.Fold)
	c.detach(from, id)
	from.Zoom = zoom
	from.Notes, to.Notes, to.NotesW = "", id, from.NotesW
	if shows {
		zoom = to.Zoom
		c.dock(to, id, to.notesWidth())
		to.Zoom = zoom
	}
	if from.Focus == id {
		from.Focus = c.tileFocus(from)
	}
}

// keepWidth remembers the share of the tab that the notes take.
func (t *Tab) keepWidth(fold Size) {
	if r, ok := t.Root.Layout(Rect{0, 0, 1, 1}, fold).Rects[t.Notes]; ok && r.W < 1 {
		t.NotesW = r.W
	}
}

func (t *Tab) notesWidth() float32 { return min(max(t.NotesW, 0.15), 0.7) }

// MoveTab puts a tab, with its sub tabs, at a place among the others.
func (c *Core) MoveTab(t *Tab, to int) {
	current := c.Tab()
	moved := c.Subs(t)
	var groups [][]*Tab
	for _, f := range c.Fronts() {
		if subs := c.Subs(f); subs[0] != moved[0] {
			groups = append(groups, subs)
		}
	}
	groups = slices.Insert(groups, min(max(to, 0), len(groups)), moved)
	c.Tabs = slices.Concat(groups...)
	c.Active = max(0, slices.Index(c.Tabs, current))
	c.Redraw()
}

// MoveSub puts a sub tab at a place among those of its tab.
func (c *Core) MoveSub(t *Tab, to int) {
	if t.Locked {
		return
	}
	current := c.Tab()
	subs := c.Subs(t)
	first := slices.Index(c.Tabs, subs[0])
	rest := slices.DeleteFunc(slices.Clone(subs), func(s *Tab) bool { return s == t })
	copy(c.Tabs[first:], slices.Insert(rest, min(max(to, 0), len(rest)), t))
	c.Active = max(0, slices.Index(c.Tabs, current))
	c.Redraw()
}
