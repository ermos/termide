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
	Folded  bool      `json:"folded,omitempty"` // a pane reduced to its title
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
		old := *n
		*n = Node{Dir: dir, Kids: []*Node{&old, leaf(pane)}, Weights: []float32{1, 1}}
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

// find returns the leaf of a pane.
func (n *Node) find(pane string) *Node {
	if n == nil || n.Pane == pane {
		return n
	}
	for _, k := range n.Kids {
		if f := k.find(pane); f != nil {
			return f
		}
	}
	return nil
}

func (n *Node) folded() bool {
	if n.Pane != "" {
		return n.Folded
	}
	return !slices.ContainsFunc(n.Kids, func(k *Node) bool { return !k.folded() })
}

// open lists the tiles that are not folded.
func (n *Node) open() []string {
	return slices.DeleteFunc(n.Panes(), func(id string) bool { return n.find(id).Folded })
}

// heir is the open tile that gets the room of a folded one: the closest in the
// same split, or else in the splits around it.
func (n *Node) heir(pane string) string {
	i := slices.IndexFunc(n.Kids, func(k *Node) bool { return k.Contains(pane) })
	if i < 0 {
		return ""
	}
	if h := n.Kids[i].heir(pane); h != "" {
		return h
	}
	for step := 1; step < len(n.Kids); step++ {
		for _, j := range []int{i - step, i + step} {
			if j >= 0 && j < len(n.Kids) {
				if list := n.Kids[j].open(); len(list) > 0 {
					return list[0]
				}
			}
		}
	}
	return ""
}

// layers is how many folded tiles are piled up in a direction.
func (n *Node) layers(dir Dir) int {
	if n.Pane != "" {
		return 1
	}
	total, most := 0, 0
	for _, k := range n.Kids {
		l := k.layers(dir)
		total, most = total+l, max(most, l)
	}
	if n.Dir == dir {
		return total
	}
	return most
}

// Divider separates two children of a split, with only folded ones in between.
type Divider struct {
	Node  *Node
	A, B  int     // the children it resizes
	Area  Rect    // of the whole split
	Pos   float32 // fraction of the split
	from  float32 // where A starts
	per   float32 // fraction of the split for a weight of 1
	total float32
}

// Size is the share of a tab taken by a folded tile, in each direction.
type Size struct{ W, H float32 }

type Layout struct {
	Rects    map[string]Rect
	Folded   map[string]Dir // the direction in which a tile is squeezed
	Dividers []Divider
}

// maxFolded bounds the room of folded tiles, so that the others stay usable.
const maxFolded = 0.7

// Layout computes where everything goes inside r. Folded tiles have a fixed
// size and the others share the rest.
func (n *Node) Layout(r Rect, fold Size) Layout {
	out := Layout{Rects: map[string]Rect{}, Folded: map[string]Dir{}}
	if n == nil {
		return out
	}
	ignore := n.folded() // nothing would be left to see
	var walk func(n *Node, r Rect, squeezed Dir)
	walk = func(n *Node, r Rect, squeezed Dir) {
		if n.Pane != "" {
			out.Rects[n.Pane] = r
			if squeezed != "" {
				out.Folded[n.Pane] = squeezed
			}
			return
		}
		extent, size := r.W, fold.W
		if n.Dir == Col {
			extent, size = r.H, fold.H
		}
		shares := make([]float32, len(n.Kids)) // of the folded children
		var fixed, total float32
		for i, k := range n.Kids {
			switch {
			case squeezed != "":
				shares[i] = float32(k.layers(n.Dir))
				fixed += shares[i]
			case !ignore && k.folded():
				shares[i] = float32(k.layers(n.Dir)) * max(size, 0.01) / extent
				fixed += shares[i]
			default:
				total += n.Weights[i]
			}
		}
		limit := float32(maxFolded)
		if squeezed != "" {
			limit = 1
		}
		if fixed > limit || squeezed != "" {
			for i := range shares {
				shares[i] *= limit / fixed
			}
			fixed = limit
		}
		per := (1 - fixed) / max(total, 1e-6)
		at, last := float32(0), -1
		var lastFrom, lastTo float32
		for i, k := range n.Kids {
			share, dir := shares[i], squeezed
			if share == 0 {
				share = n.Weights[i] * per
				if last >= 0 {
					out.Dividers = append(out.Dividers, Divider{Node: n, A: last, B: i, Area: r, Pos: lastTo, from: lastFrom, per: per, total: total})
				}
				last, lastFrom, lastTo = i, at, at+share
			} else if dir == "" {
				dir = n.Dir
			}
			if n.Dir == Row {
				walk(k, Rect{r.X + at*r.W, r.Y, share * r.W, r.H}, dir)
			} else {
				walk(k, Rect{r.X, r.Y + at*r.H, r.W, share * r.H}, dir)
			}
			at += share
		}
	}
	walk(n, r, "")
	return out
}

const minShare = 0.08

// Move puts the divider at pos, a fraction of the split.
func (d Divider) Move(pos float32) { d.set((pos - d.from) / d.per) }

// Even gives the same room to both sides.
func (d Divider) Even() { d.set((d.Node.Weights[d.A] + d.Node.Weights[d.B]) / 2) }

func (d Divider) set(first float32) {
	pair := d.Node.Weights[d.A] + d.Node.Weights[d.B]
	low := min(minShare*d.total, pair/2)
	first = min(max(first, low), pair-low)
	d.Node.Weights[d.A], d.Node.Weights[d.B] = first, pair-first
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
