package core

import (
	"slices"
)

// maxCams is how many windows a wall holds before the finished ones of agents
// make room for new ones.
const maxCams = 9

// Wall is a tile that shows many terminals at once, like the screens of a control
// room. One of them can take all of it.
type Wall struct {
	Pane string   `json:"pane"` // the tile
	Cams []string `json:"cams"`
	Big  string   `json:"big,omitempty"`
}

// OnWall tells whether a window is in the wall of the tab.
func (t *Tab) OnWall(id string) bool { return t.Wall != nil && slices.Contains(t.Wall.Cams, id) }

// Spot is the tile where a window shows: the wall, for those in it.
func (t *Tab) Spot(id string) string {
	if t.OnWall(id) {
		return t.Wall.Pane
	}
	return id
}

// toWall puts a window in the wall of a tab, which opens next to the tile at, or
// on the right, if there is none.
func (c *Core) toWall(t *Tab, id, at string) {
	c.detach(t, id)
	t.settle(id)
	if t.Wall == nil {
		w := &Pane{ID: newID(), Kind: WallKind}
		c.Panes[w.ID] = w
		t.Wall = &Wall{Pane: w.ID}
		if t.Root.Contains(at) {
			t.Zoom = false
			t.Root.Split(at, Row, w.ID)
		} else {
			c.dock(t, w.ID, 0.5)
		}
	}
	t.Wall.Cams = append(t.Wall.Cams, id)
	if t.Focus == "" {
		t.Focus = t.Wall.Pane
	}
}

// leaveWall takes a window out of the wall, which goes away with the last one.
func (c *Core) leaveWall(t *Tab, id string) {
	if !t.OnWall(id) {
		return
	}
	w := t.Wall
	w.Cams = slices.DeleteFunc(w.Cams, func(o string) bool { return o == id })
	if w.Big == id {
		w.Big = ""
	}
	if t.Focus == id {
		t.Focus = w.Pane
	}
	if len(w.Cams) == 0 {
		t.Wall = nil
		delete(c.Panes, w.Pane)
		t.Root = t.Root.Remove(w.Pane)
		t.Zoom = false
	}
}

// dock puts a tile along the right side of a tab.
func (c *Core) dock(t *Tab, id string, share float32) {
	t.Zoom = false
	switch {
	case t.Root == nil:
		t.Root = leaf(id)
	case t.Root.Dir == Row:
		var total float32
		for _, w := range t.Root.Weights {
			total += w
		}
		t.Root.Kids = append(t.Root.Kids, leaf(id))
		t.Root.Weights = append(t.Root.Weights, total*share/(1-share))
	default:
		t.Root = &Node{Dir: Row, Kids: []*Node{t.Root, leaf(id)}, Weights: []float32{1 - share, share}}
	}
}

// ToWall moves a terminal to the wall of its tab. It returns false for the
// windows that a wall cannot show.
func (c *Core) ToWall(id string) bool {
	t, p := c.TabOf(id), c.Panes[id]
	if t == nil || p == nil || p.Kind != Terminal {
		return false
	}
	if t.OnWall(id) {
		c.Shrink()
		return true
	}
	if c.Refuse(t) {
		return true
	}
	c.toWall(t, id, "")
	if t.Focus == id {
		t.Focus = ""
		c.refocus(t)
	}
	c.Redraw()
	return true
}

// NewCam opens a terminal in the wall, ready to type.
func (c *Core) NewCam() {
	t := c.Tab()
	if t == nil || t.Wall == nil && c.Refuse(t) {
		return
	}
	p := c.newTerminal(c.cwd(), "")
	c.toWall(t, p.ID, "")
	c.Focus(p.ID)
}

// Enlarge shows a window of the wall in all of it. The keyboard stays with the
// wall, so that Escape puts it back.
func (c *Core) Enlarge(id string) {
	if t := c.TabOf(id); t != nil && t.OnWall(id) {
		t.Wall.Big = id
		c.Focus(t.Wall.Pane)
	}
}

// Shrink shows the whole wall again.
func (c *Core) Shrink() {
	t := c.Tab()
	if t == nil || t.Wall == nil {
		return
	}
	t.Wall.Big = ""
	c.Focus(t.Wall.Pane)
}

// ClearWall closes the windows of the wall whose command is over.
func (c *Core) ClearWall() {
	t := c.Tab()
	if t == nil || t.Wall == nil {
		return
	}
	for _, id := range slices.Clone(t.Wall.Cams) {
		if p := c.Panes[id]; p.Finished || p.Exited {
			c.Close(id)
		}
	}
}

// makeRoom closes the oldest finished windows of agents when the wall is full.
// Failures and what the user touched stay.
func (c *Core) makeRoom(t *Tab) {
	if t.Wall == nil {
		return
	}
	for _, id := range slices.Clone(t.Wall.Cams) {
		if t.Wall == nil || len(t.Wall.Cams) < maxCams {
			return
		}
		if p := c.Panes[id]; p.Owner != "" && p.Finished && p.Code == 0 && !p.kept && t.Wall.Big != id {
			c.Close(id)
		}
	}
}
