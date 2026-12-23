package core

import (
	"encoding/json"
	"slices"
)

// SavedTab is a closed tab with everything needed to open it again. While it is
// open, the tab itself is what gets saved, so the two never disagree.
type SavedTab struct {
	Tab   *Tab             `json:"tab"`
	Subs  []*Tab           `json:"subs,omitempty"` // the other sub tabs
	Panes map[string]*Pane `json:"panes"`
}

// Name is the name the tab was saved with.
func (s *SavedTab) Name() string {
	if s.Tab.Title != "" {
		return s.Tab.Title
	}
	return s.Tab.Name
}

// SaveTab names a tab and keeps it once closed.
func (c *Core) SaveTab(t *Tab, name string) {
	c.Rename(t, name)
	c.keep(t, true)
	c.Redraw()
}

// Unsave lets a tab go once closed.
func (c *Core) Unsave(t *Tab) { c.keep(t, false) }

func (c *Core) keep(t *Tab, saved bool) {
	for _, s := range c.Subs(t) {
		s.Saved = saved
	}
}

// park records a saved tab which is about to close.
func (c *Core) park(t *Tab) {
	subs := c.Subs(t)
	s := SavedTab{Tab: subs[0], Subs: subs[1:], Panes: map[string]*Pane{}}
	for _, sub := range subs {
		for _, id := range sub.Panes() {
			s.Panes[id] = c.Panes[id]
		}
	}
	c.saveOutputs()
	// The windows change while they close, hence the copy.
	var copied SavedTab
	data, err := json.Marshal(s)
	if err != nil || json.Unmarshal(data, &copied) != nil {
		return
	}
	c.keep(t, false)
	c.Parked = append(c.Parked, &copied)
}

// OpenSaved opens a parked tab the way it was.
func (c *Core) OpenSaved(s *SavedTab) {
	i := slices.Index(c.Parked, s)
	if i < 0 {
		return
	}
	c.Parked = slices.Delete(c.Parked, i, i+1)
	var tabs []*Tab
	for _, t := range append([]*Tab{s.Tab}, s.Subs...) {
		if c.adopt(t, s.Panes) {
			tabs = append(tabs, t)
		}
	}
	if len(tabs) == 0 {
		p := c.newTerminal(c.Home, "")
		s.Tab.Root, s.Tab.Focus = leaf(p.ID), p.ID
		tabs = []*Tab{s.Tab}
	}
	at := 0
	if now := c.Tab(); now != nil {
		at = c.after(now)
	}
	c.Tabs = slices.Insert(c.Tabs, at, tabs...)
	c.regroup()
	front := tabs[0]
	for _, t := range tabs {
		c.ownNotes(t)
		if !slices.Contains(t.Panes(), t.Focus) {
			t.Focus = c.tileFocus(t)
		}
		if t.Front {
			front = t
		}
	}
	c.Focus(front.Focus)
}

// Forget drops a parked tab for good.
func (c *Core) Forget(s *SavedTab) {
	c.Parked = slices.DeleteFunc(c.Parked, func(o *SavedTab) bool { return o == s })
	c.Store.PruneOutput(c.known)
}

// known tells whether the output of a terminal may still be needed.
func (c *Core) known(id string) bool {
	return c.Config.RestoreOutput && (c.Panes[id] != nil ||
		slices.ContainsFunc(c.Parked, func(s *SavedTab) bool { return s.Panes[id] != nil }))
}

// saveOutputs writes the text of the terminals that printed something.
func (c *Core) saveOutputs() {
	if c.Config.RestoreOutput {
		for id, p := range c.Panes {
			if p.Kind != Terminal || p.Owner != "" || p.Screen == nil {
				continue
			}
			if text := p.Screen.Dump(outputLines); text != c.outputs[id] && c.Store.SaveOutput(id, text) == nil {
				c.outputs[id] = text
			}
		}
	}
	c.Store.PruneOutput(c.known)
}
