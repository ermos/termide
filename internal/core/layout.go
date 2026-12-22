package core

import "slices"

type Dir string

const (
	Row Dir = "row" // side by side
	Col Dir = "col" // stacked
)

// Node is a tile: either a pane or a split with weighted children.
type Node struct {
	Pane    string    `json:"pane,omitempty"`
	Dir     Dir       `json:"dir,omitempty"`
	Kids    []*Node   `json:"kids,omitempty"`
	Weights []float32 `json:"weights,omitempty"`
}

type Rect struct{ X, Y, W, H float32 }

func (r Rect) center() (x, y float32) { return r.X + r.W/2, r.Y + r.H/2 }

func leaf(pane string) *Node { return &Node{Pane: pane} }

func (n *Node) Panes() []string {
	if n == nil {
		return nil
	}
	if n.Pane != "" {
		return []string{n.Pane}
	}
	var out []string
	for _, k := range n.Kids {
		out = append(out, k.Panes()...)
	}
	return out
}

func (n *Node) Contains(pane string) bool { return slices.Contains(n.Panes(), pane) }

// Split places pane right after the tile at. The new tile takes half of its
// room, or joins a split that already goes in that direction.
func (n *Node) Split(at string, dir Dir, pane string) bool {
	if n.Pane == at {
		*n = Node{Dir: dir, Kids: []*Node{leaf(at), leaf(pane)}, Weights: []float32{1, 1}}
		return true
	}
	for i, k := range n.Kids {
		if k.Pane == at && n.Dir == dir {
			n.Kids = slices.Insert(n.Kids, i+1, leaf(pane))
			half := n.Weights[i] / 2
			n.Weights[i] = half
			n.Weights = slices.Insert(n.Weights, i+1, half)
			return true
		}
		if k.Split(at, dir, pane) {
			return true
		}
	}
	return false
}

// Remove drops a pane and gives its room to its siblings. It returns the new
// root, nil when nothing is left.
func (n *Node) Remove(pane string) *Node {
	if n == nil || n.Pane == pane {
		return nil
	}
	for i, k := range n.Kids {
		if !k.Contains(pane) {
			continue
		}
		if k = k.Remove(pane); k != nil {
			n.Kids[i] = k
			break
		}
		n.Kids = slices.Delete(n.Kids, i, i+1)
		n.Weights = slices.Delete(n.Weights, i, i+1)
		break
	}
	if len(n.Kids) == 1 {
		return n.Kids[0]
	}
	return n
}

func (n *Node) swap(a, b string) {
	switch n.Pane {
	case "":
		for _, k := range n.Kids {
			k.swap(a, b)
		}
	case a:
		n.Pane = b
	case b:
		n.Pane = a
	}
}

// Divider separates two consecutive children of a split.
type Divider struct {
	Node  *Node
	Index int  // of the child before the divider
	Area  Rect // of the whole split
	Pos   float32
}

// Layout computes where everything goes inside r.
func (n *Node) Layout(r Rect) (map[string]Rect, []Divider) {
	rects := map[string]Rect{}
	var dividers []Divider
	var walk func(n *Node, r Rect)
	walk = func(n *Node, r Rect) {
		if n.Pane != "" {
			rects[n.Pane] = r
			return
		}
		var total float32
		for _, w := range n.Weights {
			total += w
		}
		at := float32(0)
		for i, k := range n.Kids {
			share := n.Weights[i] / total
			if n.Dir == Row {
				walk(k, Rect{r.X + at*r.W, r.Y, share * r.W, r.H})
			} else {
				walk(k, Rect{r.X, r.Y + at*r.H, r.W, share * r.H})
			}
			if at += share; i < len(n.Kids)-1 {
				dividers = append(dividers, Divider{n, i, r, at})
			}
		}
	}
	if n != nil {
		walk(n, r)
	}
	return rects, dividers
}

const minShare = 0.08

// Move puts the divider at pos, a fraction of the split.
func (d Divider) Move(pos float32) {
	var total, before float32
	for i, w := range d.Node.Weights {
		total += w
		if i < d.Index {
			before += w
		}
	}
	pair := d.Node.Weights[d.Index] + d.Node.Weights[d.Index+1]
	low := min(minShare*total, pair/2)
	first := min(max(pos*total-before, low), pair-low)
	d.Node.Weights[d.Index], d.Node.Weights[d.Index+1] = first, pair-first
}

type Direction int

const (
	Left Direction = iota
	Right
	Up
	Down
)

// neighbour returns the closest rectangle in a direction, or "".
func neighbour(rects map[string]Rect, from string, to Direction) string {
	c, ok := rects[from]
	if !ok {
		return ""
	}
	cx, cy := c.center()
	best, score := "", float32(1e9)
	for id, r := range rects {
		if id == from {
			continue
		}
		var gap, cross float32
		x, y := r.center()
		switch to {
		case Left:
			gap, cross = c.X-(r.X+r.W), y-cy
		case Right:
			gap, cross = r.X-(c.X+c.W), y-cy
		case Up:
			gap, cross = c.Y-(r.Y+r.H), x-cx
		case Down:
			gap, cross = r.Y-(c.Y+c.H), x-cx
		}
		if gap < -1e-4 {
			continue
		}
		if s := gap*10 + max(cross, -cross); s < score || s == score && id < best {
			best, score = id, s
		}
	}
	return best
}
