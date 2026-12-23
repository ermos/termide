package core

import "slices"

// A locked tab keeps its tiles: none is opened, closed, moved or resized until it is
// unlocked. What opens meanwhile floats above them, or goes to a wall in another tab.

// LockTab locks or unlocks a tab, with its sub tabs.
func (c *Core) LockTab(t *Tab, on bool) {
	for _, s := range c.Subs(t) {
		s.Locked, s.peeked = on, ""
		for _, f := range s.Floats {
			f.Pinned = on && !s.pops(f.Pane)
		}
	}
	c.Redraw()
}

// Fixed tells whether a window has to stay where it is. Those of the wall, and what
// was opened since the tab is locked, do not.
func (t *Tab) Fixed(id string) bool {
	if t == nil || !t.Locked || t.pops(id) {
		return false
	}
	if f := t.float(id); f != nil {
		return f.Pinned
	}
	return t.Root.Contains(id)
}

// Refuse says why nothing happens in a locked tab.
func (c *Core) Refuse(t *Tab) bool {
	if t != nil && t.Locked {
		c.Say("This tab is locked. Right click its name to unlock it")
		return true
	}
	return false
}

// refold closes again the collapsed tile that was only looked at in a locked tab.
func (t *Tab) refold(next string) {
	if t.peeked != "" && t.peeked != next {
		if n := t.Root.find(t.peeked); n != nil {
			n.Folded = true
		}
		t.peeked = ""
	}
	if n := t.Root.find(next); t.Locked && n != nil && n.Folded {
		t.peeked = next
	}
}

// End closes a terminal whose shell exited, or starts a new one in its place if the
// tab is locked.
func (c *Core) End(id string) {
	t, p := c.TabOf(id), c.Panes[id]
	if p == nil || !t.Fixed(id) {
		c.Close(id)
		return
	}
	next := c.newTerminal(p.CWD, "")
	next.Name = p.Name
	if n := t.Root.find(id); n != nil {
		n.Pane = next.ID
	} else {
		t.float(id).Pane = next.ID
	}
	for _, at := range []*string{&t.Focus, &t.last, &t.peeked} {
		if *at == id {
			*at = next.ID
		}
	}
	c.Close(id)
	if c.Tab() == t && t.Focus == next.ID {
		c.Focus(next.ID)
	}
	c.Redraw()
}

// wallOf returns the tab whose wall takes the windows of t: another one if t is
// locked without a wall. It has to be called within reveal.
func (c *Core) wallOf(t *Tab) *Tab {
	if !t.Locked || t.Wall != nil {
		return t
	}
	for _, o := range c.Tabs {
		if o.Annex == t.ID && !o.Locked {
			return o
		}
	}
	name := t.Title
	if name == "" {
		name = t.Name
	}
	if p := c.Panes[t.Focus]; name == "" && p != nil {
		name = c.Label(p)
	}
	o := &Tab{ID: newID(), Name: name + " wall", Annex: t.ID}
	c.Tabs = slices.Insert(c.Tabs, c.after(t), o)
	return o
}
