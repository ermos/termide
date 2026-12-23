package ui

import (
	"fmt"
	"image"
	"slices"
	"strings"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
)

const (
	camHead = 24
	camGap  = 8
	minCam  = 6.5 // font size under which a line is cut rather than reduced
)

// big is the window that takes all the wall of the tab, or nil.
func (u *UI) big(t *core.Tab) *core.Pane {
	if t == nil || t.Wall == nil {
		return nil
	}
	return u.core.Panes[t.Wall.Big]
}

// drawWall shows every terminal of the wall, or the one that was enlarged.
func (u *UI) drawWall(t *core.Tab, pv *paneView, r rect, focused bool) {
	if p := u.big(t); p != nil {
		if h := u.footer(p, r); h > 0 {
			r.Max.Y -= h
		}
		u.drawTerminalWindow(p, u.paneView(p.ID), r, t.Focus == p.ID)
		return
	}
	u.fill(r, u.t.bg)
	gap := u.dp(camGap)
	area := rect{Min: r.Min.Add(image.Pt(gap, gap/2)), Max: r.Max.Sub(image.Pt(gap, gap))}
	cams := slices.Clone(t.Wall.Cams)
	pv.wall = wallColumns(len(cams), area.Size(), gap)
	pv.cam = min(max(pv.cam, 0), len(cams)-1)
	cols, rows := pv.wall, (len(cams)+pv.wall-1)/pv.wall
	for i, id := range cams {
		p := u.core.Panes[id]
		if p == nil {
			continue
		}
		// Programs see the size that they have once enlarged, so that nothing
		// moves on the way.
		cv := u.paneView(id)
		g := u.grid(float32(u.core.Config.FontSize))
		u.fitTerminal(p, cv, (r.Dx()-2*u.dp(8))/g.w, (r.Dy()-u.dp(6))/g.h)
		x, y := i%cols, i/cols
		u.drawCam(p, cv, image.Rect(
			area.Min.X+x*(area.Dx()+gap)/cols, area.Min.Y+y*(area.Dy()+gap)/rows,
			area.Min.X+(x+1)*(area.Dx()+gap)/cols-gap, area.Min.Y+(y+1)*(area.Dy()+gap)/rows-gap,
		), focused && i == pv.cam, func() { pv.cam = i })
	}
}

// wallColumns gives the screens the largest size, close to the shape of a
// terminal.
func wallColumns(n int, size image.Point, gap int) int {
	best, score := 1, float32(0)
	for cols := 1; cols <= n; cols++ {
		rows := (n + cols - 1) / cols
		w := float32((size.X+gap)/cols - gap)
		h := float32((size.Y+gap)/rows - gap)
		if s := min(w/16, h/10); s > score {
			best, score = cols, s
		}
	}
	return best
}

func (u *UI) drawCam(p *core.Pane, pv *paneView, r rect, selected bool, pick func()) {
	id := "cam:" + p.ID
	over := u.mouse.In(r) && u.captured == nil && u.overlay == nil
	failed := p.Exited && p.ExitCode != 0 || p.Finished && p.Code != 0
	border := u.t.border
	switch {
	case p.Agent != nil && len(p.Agent.Pending) > 0:
		border = u.t.attention
	case failed:
		border = u.t.failed
	case selected || over:
		border = u.t.dim
	}
	u.round(r, 7, u.t.term)
	u.hit(hit{
		r: r, id: id, cursor: pointer.CursorPointer,
		press:  func(pointer.Event, int) { u.input = nil; pick(); u.core.Enlarge(p.ID) },
		scroll: func(pointer.Event) {},
		menu: func(pointer.Event) {
			pick()
			u.menu([]menuItem{
				{"Enlarge", func() { u.core.Enlarge(p.ID) }},
				{"Take out of the wall", func() { u.core.Tile(p.ID) }},
				{"Rename…", func() { u.ask("Window name", p.Name, func(s string) { p.Name = s }) }},
				{"Close", func() { u.closePane(p) }},
			})
		},
	})
	y := r.Min.Y + u.dp(camHead)/2 + u.dp(1)
	right := r.Max.X - u.dp(9)
	state, c := "", u.t.faint
	switch {
	case p.Agent != nil:
		state, c = statusText(p.Agent), u.t.status(p.Agent.Status)
	case p.Exited:
		state, c = fmt.Sprintf("exit %d", p.ExitCode), u.t.failed
	case failed:
		state, c = fmt.Sprintf("exit %d", p.Code), u.t.failed
	case p.Finished:
		state = "done"
	}
	if over {
		b := u.dp(18)
		u.iconButton("cam-close:"+p.ID, iconClose, image.Rect(right-b+u.dp(4), y-b/2, right+u.dp(4), y+b/2), "Close", func() { u.closePane(p) })
		right -= b + u.dp(2)
	}
	if w := u.width(state, 11, sans); state != "" && w < r.Dx()/2 {
		right -= w
		u.str(right, y, state, 11, sans, c, 0)
		right -= u.dp(8)
	}
	x := u.stateMark(p, r.Min.X+u.dp(9), y)
	name := u.t.dim
	if over || selected {
		name = u.t.text
	}
	u.str(x, y, u.core.Label(p), 11.5, sansBold, name, max(right-x, 1))

	inner := image.Rect(r.Min.X+u.dp(9), r.Min.Y+u.dp(camHead), r.Max.X-u.dp(6), r.Max.Y-u.dp(6))
	size, least := float32(u.core.Config.FontSize), float32(minCam)
	if p.Screen.View(0, nil).Alt {
		least = 3 // the whole screen of a program makes sense, half of it does not
	}
	for size > least && u.grid(size).w*pv.cols > inner.Dx() {
		size -= 0.5
	}
	u.preview(p, inner, size)
	u.outline(r, 7, 1, border)
}

// drawWallTitle fills the title of the wall.
func (u *UI) drawWallTitle(t *core.Tab, x, right, y int, focused bool) {
	c := u.t.dim
	if focused {
		c = u.t.text
	}
	p := u.big(t)
	if p == nil {
		running := 0
		for _, id := range t.Wall.Cams {
			if o := u.core.Panes[id]; o != nil && !o.Exited && o.Screen.LastCommand().Running {
				running++
			}
		}
		x = u.str(x, y, "Wall", 12, sansBold, c, max(right-x, 1)) + u.dp(10)
		detail := count(len(t.Wall.Cams), "window")
		if running > 0 {
			detail += ", " + itoa(running) + " running"
		}
		u.str(x, y, detail, 11.5, sans, u.t.faint, max(right-x, 1))
		return
	}
	b := u.dp(22)
	u.iconButton("wall-back", iconBack, image.Rect(x-u.dp(4), y-b/2, x-u.dp(4)+b, y+b/2), "Back to the wall", u.core.Shrink)
	x += b
	x = u.stateMark(p, x, y)
	x = u.str(x, y, u.core.Label(p), 12, sansBold, c, max(right-x, 1)) + u.dp(10)
	x = u.portChips(p, x, right, y)
	hint := "Esc to go back"
	if t.Focus == p.ID && !idle(p) {
		hint = "⇧Esc to go back" // Escape belongs to the program
	}
	if focused && right-x > u.dp(30) {
		u.str(x, y, hint, 11.5, sans, u.t.faint, right-x)
	}
}

// idle tells that no program is there to use the keys.
func idle(p *core.Pane) bool {
	return p.Exited || p.Agent == nil && !p.Screen.LastCommand().Running && !p.Screen.View(0, nil).Alt
}

// wallKey handles the keys of the wall. It returns false for those that belong to
// the enlarged terminal.
func (u *UI) wallKey(t *core.Tab, p *core.Pane, chord string) bool {
	if t == nil || t.Wall == nil {
		return false
	}
	big := u.big(t)
	if t.OnWall(p.ID) {
		if chord == "shift+escape" || chord == "escape" && idle(p) {
			u.core.Shrink()
			return true
		}
		return false
	}
	if p.Kind != core.WallKind {
		return false
	}
	pv := u.paneView(p.ID)
	if big != nil {
		if chord == "escape" || chord == "shift+escape" {
			u.core.Shrink()
			return true
		}
		return false
	}
	n := len(t.Wall.Cams)
	step := map[string]int{"left": -1, "right": 1, "up": -pv.wall, "down": pv.wall}[chord]
	switch {
	case step != 0:
		if at := pv.cam + step; at >= 0 && at < n {
			pv.cam = at
		}
	case chord == "enter" && pv.cam < n:
		u.core.Enlarge(t.Wall.Cams[pv.cam])
	}
	return true
}

// typist is the window that gets the keys: writing over an enlarged window gives
// it the keyboard.
func (u *UI) typist() *core.Pane {
	p := u.core.FocusedPane()
	if p != nil && p.Kind == core.WallKind {
		if big := u.big(u.core.Tab()); big != nil {
			u.core.Focus(big.ID)
			return big
		}
	}
	return p
}

func (u *UI) toWall() {
	if t := u.core.Tab(); t != nil && !u.core.ToWall(t.Focus) {
		u.say("Only terminals go in the wall")
	}
}

func (u *UI) outOfWall() {
	t := u.core.Tab()
	if t == nil || t.Wall == nil {
		u.say("There is no wall in this tab. Start one with " + u.how("cmd+m"))
		return
	}
	id := t.Wall.Big
	if id == "" {
		id = t.Wall.Cams[min(max(u.paneView(t.Wall.Pane).cam, 0), len(t.Wall.Cams)-1)]
	}
	u.core.Tile(id)
}

func (u *UI) wallMenu(t *core.Tab) {
	items := []menuItem{{"New terminal in the wall\t⇧⌘G", u.core.NewCam}}
	if p := u.big(t); p != nil {
		items = append(items,
			menuItem{"Back to the wall", u.core.Shrink},
			menuItem{"Take out of the wall\t⌘U", func() { u.core.Tile(p.ID) }},
			menuItem{"Rename…", func() { u.ask("Window name", p.Name, func(s string) { p.Name = s }) }},
		)
	}
	wall := u.core.Panes[t.Wall.Pane]
	if t.Locked {
		items = slices.DeleteFunc(items, func(it menuItem) bool { return strings.HasPrefix(it.title, "Take out") })
		u.menu(append(items,
			menuItem{"Close the finished windows", u.core.ClearWall},
			menuItem{"Maximize or restore\t⇧⌘↩", func() { u.focusPane(wall.ID); u.toggleZoom() }},
			menuItem{"Unlock the tab\t⌥⌘L", u.toggleLock},
		))
		return
	}
	u.menu(append(items,
		menuItem{"Close the finished windows", u.core.ClearWall},
		menuItem{"Maximize or restore\t⇧⌘↩", func() { u.focusPane(wall.ID); u.toggleZoom() }},
		menuItem{"Collapse\t⌥⌘M", func() { u.collapse(wall.ID) }},
		menuItem{"Close the wall", func() { u.closeWall(wall) }},
	))
}

// closeWall asks first if it would stop something.
func (u *UI) closeWall(p *core.Pane) {
	t := u.core.TabOf(p.ID)
	if t == nil || t.Wall == nil {
		return
	}
	n := 0
	for _, id := range t.Wall.Cams {
		if o := u.core.Panes[id]; o != nil && !idle(o) {
			n++
		}
	}
	if n == 0 {
		u.core.Close(p.ID)
		return
	}
	u.confirm("Close the wall?", count(n, "program")+" still running will be stopped.", "Close", func() { u.core.Close(p.ID) })
}
