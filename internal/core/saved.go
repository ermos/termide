package core

import (
	"encoding/json"
	"slices"
)

// SavedTab is a closed tab with everything needed to open it again. While it is
// open, the tab itself is what gets saved, so the two never disagree.
type SavedTab struct {
	Tab   *Tab             `json:"tab"`
	Panes map[string]*Pane `json:"panes"`
}

// SaveTab names a tab and keeps it once closed.
func (c *Core) SaveTab(t *Tab, name string) {
	t.Name, t.Saved = name, true
	c.Redraw()
}

// park records a saved tab which is about to close.
func (c *Core) park(t *Tab) {
	s := SavedTab{Tab: t, Panes: map[string]*Pane{}}
	for _, id := range t.Panes() {
		s.Panes[id] = c.Panes[id]
	}
	c.saveOutputs()
	// The windows change while they close, hence the copy.
	var copied SavedTab
	data, err := json.Marshal(s)
	if err != nil || json.Unmarshal(data, &copied) != nil {
		return
	}
	t.Saved = false
	c.Parked = append(c.Parked, &copied)
}

// OpenSaved opens a parked tab the way it was.
func (c *Core) OpenSaved(s *SavedTab) {
	i := slices.Index(c.Parked, s)
	if i < 0 {
		return
	}
	c.Parked = slices.Delete(c.Parked, i, i+1)
	t := s.Tab
	if !c.adopt(t, s.Panes) {
		p := c.newTerminal(c.Home, "")
		t.Root, t.Focus = leaf(p.ID), p.ID
	}
	if !slices.Contains(t.Panes(), t.Focus) || slices.Contains(t.Shelf, t.Focus) {
		t.Focus = c.tileFocus(t)
	}
	c.addTab(t)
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
