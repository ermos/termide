package ui

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/op"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/core"
)

const (
	barHeight  = 38
	subHeight  = 32
	headHeight = 30
	glowTime   = 1400 * time.Millisecond
)

// place turns fractions of the window area into pixels. Each tile ends with the
// line that separates it from the next one, which is out of sight on the edges.
func (u *UI) place(r core.Rect) rect {
	area := u.main
	area.Max = area.Max.Add(image.Pt(u.dp(1), u.dp(1)))
	w, h := float32(area.Dx()), float32(area.Dy())
	return image.Rect(
		area.Min.X+int(r.X*w), area.Min.Y+int(r.Y*h),
		area.Min.X+int((r.X+r.W)*w), area.Min.Y+int((r.Y+r.H)*h),
	)
}

func (u *UI) placeTile(r core.Rect) rect {
	out := u.place(r)
	out.Max = out.Max.Sub(image.Pt(u.dp(1), u.dp(1)))
	return out
}

func (u *UI) drawWindows() {
	t := u.core.Tab()
	if t == nil {
		return
	}
	u.forget()
	u.within(u.main, func() {
		u.fill(u.main, u.t.border)
		strip := float32(u.dp(headHeight + 1))
		u.core.Fold = core.Size{W: strip / float32(max(u.main.Dx(), 1)), H: strip / float32(max(u.main.Dy(), 1))}
		l := t.Rects(u.core.Fold)
		for _, id := range t.Root.Panes() {
			if r, ok := l.Rects[id]; ok {
				if to := u.placeTile(r); l.Folded[id] != "" {
					u.drawFolded(id, to, l.Folded[id])
				} else {
					u.drawWindow(t, id, to, nil)
				}
			}
		}
		if !t.Locked {
			for i, d := range l.Dividers {
				u.divider(i, d)
			}
		}
		for _, f := range slices.Clone(t.Floats) {
			u.drawWindow(t, f.Pane, u.place(f.Rect), f)
		}
	})
}

// forget drops the state of closed windows.
func (u *UI) forget() {
	for id := range u.panes {
		if u.core.Panes[id] == nil {
			delete(u.panes, id)
			delete(u.notes, id)
		}
	}
	used := map[string]bool{}
	diffs := map[core.File]bool{}
	for _, p := range u.core.Panes {
		for _, f := range p.Files {
			used[f.Path] = used[f.Path] || !f.Diff()
			diffs[f] = f.Diff()
		}
	}
	for path, d := range u.docs {
		if !used[path] && !d.modified() {
			delete(u.docs, path)
		}
	}
	for f := range u.diffs {
		if !diffs[f] {
			delete(u.diffs, f)
		}
	}
}

// animate moves what is shown towards the place of a window.
func (u *UI) animate(p *core.Pane, pv *paneView, target rect) rect {
	goal := [4]float32{float32(target.Min.X), float32(target.Min.Y), float32(target.Max.X), float32(target.Max.Y)}
	if !pv.placed {
		pv.placed = true
		pv.shown = goal
		if owner := u.panes[p.Owner]; owner != nil && owner.placed {
			pv.shown = owner.shown // it comes out of the agent that opened it
		} else {
			c := target.Min.Add(target.Max).Div(2)
			s := target.Size().Mul(47).Div(100)
			pv.shown = [4]float32{float32(c.X - s.X), float32(c.Y - s.Y), float32(c.X + s.X), float32(c.Y + s.Y)}
		}
	}
	moving := false
	for i := range goal {
		d := goal[i] - pv.shown[i]
		if abs(d) < 1 || u.captured != nil {
			pv.shown[i] = goal[i]
			continue
		}
		pv.shown[i] += d * 0.32
		moving = true
	}
	if moving {
		u.after(0)
	}
	s := pv.shown
	return image.Rect(int(s[0]), int(s[1]), int(s[2]), int(s[3]))
}

func (u *UI) focusPane(id string) {
	u.input = nil
	if u.core.Tab() == nil || u.core.Tab().Focus != id {
		u.core.Focus(id)
	}
}

func (u *UI) drawWindow(t *core.Tab, id string, target rect, f *core.Float) {
	p := u.core.Panes[id]
	if p == nil {
		return
	}
	pv := u.paneView(id)
	r := u.animate(p, pv, target)
	focused := t.Spot(t.Focus) == id
	radius, bg := float32(0), u.t.bg
	if f != nil {
		radius = 10
		u.shadow(r, radius)
	}
	if focused || f != nil {
		bg = u.t.term
	}
	u.round(r, radius, bg)
	u.hit(hit{r: r, id: "win:" + id, press: func(pointer.Event, int) { u.focusPane(id) }, scroll: func(pointer.Event) {}})

	head := u.dp(headHeight)
	u.rounded(r, radius, func() {
		u.drawHeader(t, p, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+head), focused, f)
		body := image.Rect(r.Min.X, r.Min.Y+head, r.Min.X+target.Dx(), r.Min.Y+target.Dy())
		if p.Kind == core.Editor {
			u.drawEditor(p, pv, body, focused)
			return
		}
		if p.Kind == core.WallKind {
			u.drawWall(t, pv, body, focused)
			return
		}
		if p.Kind == core.Web {
			u.drawWeb(p, pv, body, focused)
			return
		}
		if h := u.footer(p, body); h > 0 {
			body.Max.Y -= h
		}
		u.drawTerminalWindow(p, pv, body, focused)
	})
	border, width := rgba{}, float32(1)
	if f != nil {
		border = u.t.hover
	}
	if age := u.now.Sub(pv.born); p.Owner != "" && age < glowTime {
		border, width = alpha(u.t.accent, 1-float32(age)/float32(glowTime)), 2
		u.after(30 * time.Millisecond)
	}
	if border.A > 0 {
		u.outline(r.Inset(u.dp(width/2)), radius, width, border)
	}
	if f != nil && !f.Pinned {
		u.resizeHandles(id, r, f)
	}
}

// drawTerminalWindow draws a terminal with its search.
func (u *UI) drawTerminalWindow(p *core.Pane, pv *paneView, body rect, focused bool) {
	u.drawTerminal(p, pv, body, focused)
	if pv.find != nil {
		status := "none"
		if n := len(pv.matches); n > 0 {
			status = fmt.Sprintf("%d of %d", pv.match+1, n)
		} else if pv.find.text() == "" {
			status = ""
		}
		pv.find.change = func() { u.updateFind(p, pv) }
		u.drawFind(body, pv.find, status, func(step int) { u.nextMatch(p, pv, step) }, func() { pv.find, u.input = nil, nil })
	}
}

// peek is what a collapsed window has to say in one line.
func (u *UI) peek(p *core.Pane) string {
	if p.Agent != nil {
		if p.Agent.Status == agent.Working && p.Agent.Activity != "" {
			return p.Agent.Activity
		}
		return statusText(p.Agent)
	}
	if p.Kind == core.WallKind {
		return count(len(u.core.TabOf(p.ID).Wall.Cams), "window")
	}
	if p.Kind != core.Terminal {
		return ""
	}
	if cmd := p.Screen.LastCommand(); !cmd.Running && p.Command == "" {
		return cmd.Text
	}
	out := p.Screen.Tail(1)
	return strings.TrimSpace(out[strings.LastIndexByte(out, '\n')+1:])
}

// drawFolded draws the part of a collapsed tile that stays in sight, with its
// title and what it is doing: a bar among stacked tiles, a strip that reads
// from top to bottom among tiles side by side.
func (u *UI) drawFolded(id string, target rect, dir core.Dir) {
	p := u.core.Panes[id]
	if p == nil {
		return
	}
	r := u.animate(p, u.paneView(id), target)
	bg, c, soft := u.t.bg, u.t.dim, u.t.faint
	if u.hovered("fold:" + id) {
		bg, c = u.t.raised, u.t.text
	}
	if p.Agent != nil && p.Agent.Status == agent.Attention {
		bg, c, soft = mix(bg, u.t.attention, 0.16), u.t.text, u.t.text
	}
	u.fill(r, bg)
	line := func(x, y, end int) {
		u.icon(iconExpand, image.Rect(end-u.dp(14), y-u.dp(7), end, y+u.dp(7)), soft)
		end -= u.dp(22)
		x = u.stateMark(p, x, y)
		x = u.str(x, y, u.core.Label(p), 12, sansBold, c, max(end-x, 1)) + u.dp(10)
		if end-x > u.dp(30) {
			u.str(x, y, u.peek(p), 11.5, sans, soft, end-x)
		}
	}
	u.within(r, func() {
		if dir == core.Col {
			line(r.Min.X+u.dp(8), r.Min.Y+r.Dy()/2, r.Max.X-u.dp(8))
			return
		}
		// Turning around this corner sends the right side down.
		corner := f32.Pt(float32(r.Max.X), float32(r.Min.Y))
		turn := f32.AffineId().Rotate(corner, math.Pi/2)
		defer op.Affine(turn).Push(u.ops).Pop()
		line(r.Max.X+u.dp(8), r.Min.Y+r.Dx()/2, r.Max.X+r.Dy()-u.dp(8))
	})
	u.hit(hit{
		r: r, id: "fold:" + id, tip: "Expand", cursor: pointer.CursorPointer,
		press: func(_ pointer.Event, clicks int) {
			if clicks > 1 {
				return // the end of the double click that collapsed it
			}
			u.focusPane(id)
			u.clickAt = time.Time{} // or a second click would collapse it again
		},
		menu: func(pointer.Event) {
			items := []menuItem{{"Expand", func() { u.focusPane(id) }}}
			if t := u.core.Tab(); !t.Locked {
				items = append(items, menuItem{"Expand every window", t.ExpandAll}, menuItem{"Close", func() { u.closePane(p) }})
			}
			u.menu(items)
		},
	})
}

func (u *UI) collapse(id string) {
	if !u.core.Collapse(id) {
		u.say("This is the only open tile")
	}
}

func (u *UI) drawHeader(t *core.Tab, p *core.Pane, r rect, focused bool, f *core.Float) {
	id := p.ID
	if p.Agent != nil && p.Agent.Status == agent.Attention {
		u.fill(r, mix(u.t.bg, u.t.attention, 0.16))
	}
	y := r.Min.Y + r.Dy()/2
	h := hit{r: r, id: "head:" + id, press: func(_ pointer.Event, clicks int) {
		u.focusPane(id)
		switch {
		case clicks != 2:
		case f != nil:
			u.core.Tile(id)
		case t.Zoom:
			u.toggleZoom()
		default:
			u.collapse(id)
		}
	}}
	if f != nil && !f.Pinned {
		h.cursor = pointer.CursorGrab
		var from core.Rect
		var start pointer.Event
		press := h.press
		h.press = func(e pointer.Event, clicks int) { from, start = f.Rect, e; press(e, clicks) }
		h.drag = func(e pointer.Event) {
			dx, dy := u.fraction(e, start)
			f.Place(core.Rect{X: from.X + dx, Y: from.Y + dy, W: from.W, H: from.H})
		}
	}
	more := func() { u.focusPane(id); u.windowMenu(p, f != nil) }
	wall := p.Kind == core.WallKind
	if wall {
		more = func() { u.focusPane(id); u.wallMenu(t) }
	}
	h.menu = func(pointer.Event) { more() }
	u.hit(h)

	x := r.Min.X + u.dp(8)
	bs := u.dp(22)
	right := r.Max.X - u.dp(5)
	if u.mouse.In(r) && u.captured == nil {
		btn := func(name string, k icon, tip string, run func()) {
			right -= bs
			u.iconButton(name+":"+id, k, image.Rect(right, y-bs/2, right+bs, y+bs/2), tip, run)
		}
		if big := u.big(t); wall && big != nil {
			btn("close", iconClose, "Close this window  ⌘W", func() { u.closePane(big) })
		} else if !t.Fixed(id) {
			btn("close", iconClose, "Close  ⌘W", func() { u.closePane(p) })
		}
		btn("more", iconMore, "More", more)
		if f == nil && !t.Locked {
			btn("fold", iconCollapse, "Collapse  ⌥⌘M", func() { u.collapse(id) })
		}
		if wall {
			btn("add", iconPlus, "New terminal in the wall  ⇧⌘G", u.core.NewCam)
		}
	} else if a := p.Agent; a != nil {
		right = u.agentGauge(a, right-u.dp(5), y)
	}
	right -= u.dp(8)
	if wall {
		u.drawWallTitle(t, x, right, y, focused)
		return
	}

	if p.Kind == core.Web && p.App == "" && (u.core.PluginName(p) == "" || u.paneView(id).web.address != nil) {
		u.drawAddress(p, x, right, y, focused)
		return
	}
	x = u.stateMark(p, x, y)
	name := u.core.Label(p)
	if u.isNotes(p) && p.Name == "" {
		if name = "Notes"; len(p.Files) > 0 {
			u.iconButton("note-back", iconBack, image.Rect(x-u.dp(4), y-bs/2, x-u.dp(4)+bs, y+bs/2), "Back to the notes  Esc", func() { u.backToNotes(p) })
			x += bs
			name = strings.TrimSuffix(filepath.Base(p.Files[0].Path), ".md")
		}
	}
	c := u.t.dim
	if focused {
		c = u.t.text
	}
	x = u.str(x, y, name, 12, sansBold, c, max(right-x, 1)) + u.dp(10)
	x = u.portChips(p, x, right, y)
	x = u.viewChoices(p, x, right, y)
	detail := ""
	switch {
	case p.Owner != "" && u.core.Panes[p.Owner] != nil:
		detail = "opened by the agent"
	case t.Scratch == id:
		detail = "scratch"
	case p.Kind == core.Terminal && p.Name+p.Command == "" && p.Agent == nil:
		if cmd := p.Screen.LastCommand(); cmd.Running {
			detail = cmd.Text
		}
	case p.Agent != nil:
		detail = p.Agent.Activity
	}
	if t.Zoom && focused {
		detail = strings.TrimSpace(detail + "  maximized")
	}
	if right-x > u.dp(30) {
		u.str(x, y, detail, 11.5, sans, u.t.faint, right-x)
	}
}

// stateMark draws what a window is doing and returns where the text goes.
func (u *UI) stateMark(p *core.Pane, x, y int) int {
	mid := x + u.dp(4)
	switch {
	case p.Kind == core.WallKind, p.Kind == core.Web:
		return x
	case p.Kind == core.Editor:
		if p.Active < len(p.Files) {
			// Notes are saved as they are written, unless something is wrong.
			if d := u.docs[p.Files[p.Active].Path]; d != nil && d.modified() && (d.conflict || !u.isNote(d.path)) {
				u.dot(mid, y, 7, u.t.mod)
				return x + u.dp(15)
			}
		}
		return x
	case p.Agent != nil:
		u.agentMark(p.Agent, mid, y)
	case p.Exited || p.Finished:
		code := p.Code
		if p.Exited {
			code = p.ExitCode
		}
		c := u.t.added
		if code != 0 {
			c = u.t.failed
		}
		u.dot(mid, y, 8, c)
	case p.Screen.LastCommand().Running || p.Command != "":
		u.spinner(mid, y, u.t.dim)
	default:
		return x
	}
	return x + u.dp(15)
}

const swingTime = 1800 * time.Millisecond

// agentMark draws the status of an agent. The one that needs the user is a bell,
// which swings for a moment when it starts to call.
func (u *UI) agentMark(a *agent.Agent, x, y int) {
	switch a.Status {
	case agent.Working:
		u.spinner(x, y, u.t.accent)
	case agent.Attention:
		angle := 0.0
		if t := u.now.Sub(time.UnixMilli(a.Since)); t >= 0 && t < swingTime && !u.Still {
			s := t.Seconds()
			angle = 0.6 * math.Exp(-2*s) * math.Sin(15*s)
			u.after(16 * time.Millisecond)
		}
		u.bell(x, y, angle, u.t.attention)
	default:
		u.dot(x, y, 8, u.t.status(a.Status))
	}
}

// spinner is slow on purpose: redrawing costs power, and it runs for hours.
func (u *UI) spinner(x, y int, c rgba) {
	const steps = 8
	at := int(u.now.UnixMilli()/125) % steps
	u.after(125 * time.Millisecond)
	for i := range 3 {
		a := float64(at-i) * 2 * math.Pi / steps
		r := 3.4 * float64(u.scale)
		u.dot(x+int(math.Round(math.Cos(a)*r)), y+int(math.Round(math.Sin(a)*r)), 3.2, alpha(c, 1-0.3*float32(i)))
	}
}

// agentGauge shows how full the context of an agent is.
func (u *UI) agentGauge(a *agent.Agent, right, y int) int {
	if a.ContextTokens == 0 {
		return right
	}
	size := a.ContextSize
	if size == 0 {
		size = 200_000
	}
	share := min(float32(a.ContextTokens)/float32(size), 1)
	c := u.t.dim
	if share > 0.8 {
		c = u.t.attention
	}
	text := fmt.Sprintf("%d%% context", int(share*100+0.5))
	x := right - u.width(text, 11, sans)
	u.str(x, y, text, 11, sans, c, 0)
	return x
}

// footer draws the bar under a terminal, if there is something to say, and
// returns its height.
func (u *UI) footer(p *core.Pane, r rect) int {
	h := u.dp(34)
	bar := image.Rect(r.Min.X, r.Max.Y-h, r.Max.X, r.Max.Y)
	y := bar.Min.Y + h/2
	x := bar.Min.X + u.dp(8)
	buttons := func(c rgba, msg string, add func(right int) int) int {
		if c.A > 0 {
			u.fill(bar, mix(u.t.term, c, 0.14))
		}
		right := add(bar.Max.X - u.dp(8))
		u.str(x, y, msg, 12, sans, u.t.text, right-x-u.dp(8))
		u.hit(hit{r: rect{Min: bar.Min, Max: image.Pt(right, bar.Max.Y)}, id: "foot:" + p.ID, press: func(pointer.Event, int) { u.focusPane(p.ID) }})
		return h
	}
	button := func(right int, name, label string, primary bool, run func()) int {
		left := right - u.buttonWidth(label)
		u.button(name+":"+p.ID, left, y, label, primary, run)
		return left - u.dp(6)
	}
	switch {
	case p.Exited:
		return buttons(u.t.failed, fmt.Sprintf("The shell exited with code %d", p.ExitCode), func(right int) int {
			label := "Close"
			if u.core.TabOf(p.ID).Fixed(p.ID) {
				label = "Restart"
			}
			return button(right, "gone", label, false, func() { u.core.End(p.ID) })
		})
	case p.Agent != nil && len(p.Agent.Pending) > 0:
		ask := p.Agent.Pending[0]
		return buttons(u.t.attention, ask.Summary, func(right int) int {
			right = button(right, "deny", "Deny", false, func() { u.decide(ask.ID, false) })
			return button(right, "allow", "Allow", true, func() { u.decide(ask.ID, true) })
		})
	case p.Hint != nil && p.Taken != nil:
		l := *p.Taken
		return buttons(u.t.attention, fmt.Sprintf("Port %d is held by %s%s", l.Port, l.Program, u.whereabouts(l)), func(right int) int {
			right = button(right, "dismiss", "Dismiss", false, func() { p.Hint = nil })
			if l.Pane != p.ID && u.core.Panes[l.Pane] != nil {
				right = button(right, "holder", "Go to it", false, func() { u.goTo(l.Pane) })
			}
			return button(right, "free", "Stop it and retry", true, func() {
				u.stopPort(l, func() {
					if u.core.Panes[p.ID] == p {
						u.core.Retry(p)
					}
				})
			})
		})
	case p.Quick && p.Finished:
		c, msg := u.t.added, "Done. Enter closes this window."
		if p.Code != 0 {
			c, msg = u.t.failed, fmt.Sprintf("Failed with code %d. Enter closes this window.", p.Code)
		}
		return buttons(c, msg, func(right int) int {
			right = button(right, "keep", "Keep", false, func() { p.Quick = false; p.Hint = nil })
			if p.Code != 0 {
				right = button(right, "fix", "Fix with an agent", true, func() { u.fix(p) })
			}
			return right
		})
	case p.Hint != nil && !p.Screen.View(0, nil).Alt:
		return buttons(rgba{}, fmt.Sprintf("Exit code %d from %s", p.Hint.Code, p.Hint.Text), func(right int) int {
			right = button(right, "dismiss", "Dismiss", false, func() { p.Hint = nil })
			return button(right, "fix", "Fix with an agent  ⇧⌘E", false, func() { u.fix(p) })
		})
	}
	return 0
}

func (u *UI) decide(id string, allow bool) {
	if err := u.core.Decide(id, allow); err != nil {
		u.say(err.Error())
	}
}

// fraction converts a move of the pointer into fractions of the window area.
func (u *UI) fraction(e, start pointer.Event) (dx, dy float32) {
	return (e.Position.X - start.Position.X) / float32(u.main.Dx()), (e.Position.Y - start.Position.Y) / float32(u.main.Dy())
}

func (u *UI) resizeHandles(id string, r rect, f *core.Float) {
	m := u.dp(5)
	for _, h := range []struct {
		name       string
		r          rect
		l, t, w, b float32 // how much each edge follows the pointer
		cursor     pointer.Cursor
	}{
		{"l", image.Rect(r.Min.X-m, r.Min.Y, r.Min.X+m, r.Max.Y), 1, 0, 0, 0, pointer.CursorColResize},
		{"r", image.Rect(r.Max.X-m, r.Min.Y, r.Max.X+m, r.Max.Y), 0, 0, 1, 0, pointer.CursorColResize},
		{"b", image.Rect(r.Min.X, r.Max.Y-m, r.Max.X, r.Max.Y+m), 0, 0, 0, 1, pointer.CursorRowResize},
		{"t", image.Rect(r.Min.X, r.Min.Y-m, r.Max.X, r.Min.Y+m/2), 0, 1, 0, 0, pointer.CursorRowResize},
		{"br", image.Rect(r.Max.X-2*m, r.Max.Y-2*m, r.Max.X+m, r.Max.Y+m), 0, 0, 1, 1, pointer.CursorSouthEastResize},
		{"bl", image.Rect(r.Min.X-m, r.Max.Y-2*m, r.Min.X+2*m, r.Max.Y+m), 1, 0, 0, 1, pointer.CursorSouthWestResize},
	} {
		var from core.Rect
		var start pointer.Event
		u.hit(hit{
			r: h.r, id: "size-" + h.name + ":" + id, cursor: h.cursor,
			press: func(e pointer.Event, _ int) { from, start = f.Rect, e; u.focusPane(id) },
			drag: func(e pointer.Event) {
				dx, dy := u.fraction(e, start)
				f.Place(core.Rect{
					X: from.X + dx*h.l, Y: from.Y + dy*h.t,
					W: from.W + dx*(h.w-h.l), H: from.H + dy*(h.b-h.t),
				})
			},
		})
	}
}

func (u *UI) divider(i int, d core.Divider) {
	id := fmt.Sprintf("divider:%d", i)
	area := u.place(d.Area)
	m := u.dp(4)
	var r, line rect
	h := hit{id: id}
	if d.Node.Dir == core.Row {
		x := area.Min.X + int(d.Pos*float32(area.Dx()))
		r, line = image.Rect(x-m, area.Min.Y, x+m, area.Max.Y), image.Rect(x-u.dp(2), area.Min.Y, x+u.dp(1), area.Max.Y)
		h.cursor = pointer.CursorColResize
		h.drag = func(e pointer.Event) { d.Move((e.Position.X - float32(area.Min.X)) / float32(area.Dx())) }
	} else {
		y := area.Min.Y + int(d.Pos*float32(area.Dy()))
		r, line = image.Rect(area.Min.X, y-m, area.Max.X, y+m), image.Rect(area.Min.X, y-u.dp(2), area.Max.X, y+u.dp(1))
		h.cursor = pointer.CursorRowResize
		h.drag = func(e pointer.Event) { d.Move((e.Position.Y - float32(area.Min.Y)) / float32(area.Dy())) }
	}
	if u.hovered(id) || u.captured != nil && u.captured.id == id {
		u.fill(line, u.t.faint)
	}
	h.r = r
	h.press = func(_ pointer.Event, clicks int) {
		if clicks == 2 {
			d.Even()
		}
	}
	u.hit(h)
}

func (u *UI) toggleZoom() {
	if t := u.core.Tab(); t != nil && t.Root.Contains(t.Spot(t.Focus)) {
		t.Zoom = !t.Zoom
	}
}

// closePane closes a window after making sure that nothing of value is lost.
func (u *UI) closePane(p *core.Pane) {
	if t := u.core.TabOf(p.ID); t.Fixed(p.ID) && u.core.Refuse(t) {
		return
	}
	if p.Kind == core.WallKind {
		u.closeWall(p)
		return
	}
	if p.Kind == core.Editor {
		for _, f := range p.Files {
			if d := u.docs[f.Path]; !f.Diff() && u.unsaved(d) {
				u.confirmDiscard(d, func() { u.closePane(p) })
				return
			}
		}
	} else if u.core.Busy([]string{p.ID}) > 0 {
		u.confirm("Stop this agent?", u.core.Label(p)+" is still at work.", "Stop", func() { u.core.Close(p.ID) })
		return
	}
	u.core.Close(p.ID)
}

func (u *UI) closeTab(t *core.Tab) {
	if u.core.Refuse(t) {
		return
	}
	u.closing(u.core.Subs(t), "Close this tab?", func() {
		if t.Saved {
			u.say(u.topName(t) + " is saved. Open it again with " + u.how("shift+cmd+t"))
		}
		u.core.CloseTab(t)
	})
}

func (u *UI) closeSub(t *core.Tab) {
	if len(u.core.Subs(t)) == 1 || t.Locked { // which refuses
		u.closeTab(t)
		return
	}
	u.closing([]*core.Tab{t}, "Close this sub tab?", func() { u.core.CloseSub(t) })
}

// closing makes sure that nothing of value is lost with some tabs.
func (u *UI) closing(tabs []*core.Tab, title string, done func()) {
	var ids []string
	for _, t := range tabs {
		ids = append(ids, t.Panes()...)
	}
	if n := u.core.Busy(ids); n > 0 {
		u.confirm(title, count(n, "agent")+" still at work will be stopped.", "Close", done)
		return
	}
	for _, id := range ids {
		if p := u.core.Panes[id]; p.Kind == core.Editor {
			for _, f := range p.Files {
				if d := u.docs[f.Path]; !f.Diff() && u.unsaved(d) {
					u.confirmDiscard(d, func() { u.closing(tabs, title, done) })
					return
				}
			}
		}
	}
	done()
}

func (u *UI) windowMenu(p *core.Pane, floating bool) {
	items := []menuItem{{"Rename…", func() { u.ask("Window name", p.Name, func(s string) { p.Name = s }) }}}
	locked := u.core.TabOf(p.ID).Locked
	if locked && !floating {
		items = append(items, menuItem{"Maximize or restore\t⇧⌘↩", func() { u.focusPane(p.ID); u.toggleZoom() }})
	} else if floating && !locked {
		items = append(items, menuItem{"Put with the tiles\t⌘G", func() { u.core.Tile(p.ID) }})
	} else if !floating {
		items = append(items, menuItem{"Collapse\t⌥⌘M", func() { u.collapse(p.ID) }})
		items = append(items, menuItem{"Collapse the others", func() { u.core.CollapseOthers(p.ID) }})
		items = append(items, menuItem{"Maximize or restore\t⇧⌘↩", func() { u.focusPane(p.ID); u.toggleZoom() }})
		items = append(items, menuItem{"Float\t⌘G", func() { u.core.Float(p.ID); u.core.Focus(p.ID) }})
	}
	if p.Kind == core.Terminal {
		if !locked {
			items = append(items, menuItem{"Put in the wall\t⌘M", func() { u.core.ToWall(p.ID) }})
		}
		items = append(items, menuItem{"Start a web server here", func() { u.serveFrom(p) }})
	}
	if p.Kind == core.Web && p.Page != nil {
		items = append(u.webMenu(p, p.Page.Info()), items...)
	}
	if u.core.TabOf(p.ID).Fixed(p.ID) {
		items = append(items, menuItem{"Unlock the tab\t⌥⌘L", u.toggleLock})
	} else {
		items = append(items, menuItem{"Close\t⌘W", func() { u.closePane(p) }})
	}
	u.menu(items)
}

/* Tabs */

func (u *UI) tabName(t *core.Tab) string {
	if t.Name != "" {
		return t.Name
	}
	for _, id := range append([]string{t.Focus}, t.Panes()...) {
		if p := u.core.Panes[id]; p != nil && p.Kind == core.Terminal && p.Owner == "" {
			return u.core.Label(p)
		}
	}
	for _, id := range t.Panes() {
		if p := u.core.Panes[id]; p != nil && p.Kind == core.Web {
			return u.core.Label(p)
		}
	}
	return "Tab"
}

// topName is the name of the tab that holds t.
func (u *UI) topName(t *core.Tab) string {
	if t.Title != "" {
		return t.Title
	}
	return u.tabName(t)
}

// tabChip is a tab in one of the two bars.
type tabChip struct {
	id, name, tip string
	tabs          []*core.Tab // what it stands for
	active, saved bool
	locked, fixed bool // fixed: it cannot be closed
	count         int  // of sub tabs, if it has some
	press, rename func()
	move          func(to int) // to another place in its bar
	close         func()
	menu          []menuItem
}

// tabDrag is the tab under the button of the mouse.
type tabDrag struct {
	id    string
	grab  int // where it is held, from its left
	moved bool
}

func (u *UI) drawTabs(r rect) {
	x := r.Min.X + u.dp(82)
	if u.Fullscreen {
		x = r.Min.X + u.dp(10)
	}
	y := r.Min.Y + r.Dy()/2
	var chips []tabChip
	for _, t := range u.core.Fronts() {
		subs := u.core.Subs(t)
		show := func() { u.focusPane(t.Focus) }
		save := menuItem{"Save the tab…", u.saveTab}
		if t.Saved {
			save = menuItem{"Stop saving the tab", func() { u.core.Unsave(t) }}
		}
		c := tabChip{
			id: "tab:" + subs[0].ID, name: u.topName(t), tip: "Close tab  ⇧⌘W", tabs: subs, active: t == u.core.Tab(), saved: t.Saved,
			press: show, rename: u.renameTab, move: func(to int) { u.core.MoveTab(t, to) }, close: func() { u.closeTab(t) },
			menu:   []menuItem{{"New sub tab\t⌥⌘T", u.newSub}, {"Rename…", u.renameTab}, save, {"Lock the tab\t⌥⌘L", u.toggleLock}, {"Close tab\t⇧⌘W", func() { u.closeTab(t) }}},
			locked: t.Locked, fixed: t.Locked,
		}
		if t.Locked {
			c.menu = []menuItem{{"Unlock the tab\t⌥⌘L", u.toggleLock}, save}
		}
		if len(subs) > 1 {
			c.count = len(subs)
		}
		chips = append(chips, c)
	}
	x = u.drawChips(chips, x, r.Max.X-u.dp(198), r.Inset(u.dp(7)))
	x += u.dp(4)
	b := u.dp(12)
	u.iconButton("tab-new", iconPlus, image.Rect(x, y-b, x+2*b, y+b), "New tab  ⌘T", func() { u.core.OpenTab("", "") })
	if len(u.core.Parked) > 0 {
		x += 2 * b
		u.iconButton("tab-saved", iconSaved, image.Rect(x, y-b, x+2*b, y+b), "Saved tabs  ⇧⌘T", u.openSaved)
	}
	label := "New agent"
	bx := r.Max.X - u.buttonWidth(label) - u.dp(10)
	u.button("agent-new", bx, y, label, false, u.newAgent)
	bx -= u.dp(6)
	u.iconButton("sidebar", iconSidebar, image.Rect(bx-2*b, y-b, bx, y+b), "Sidebar  ⌘B", u.toggleSidebar)
	bx -= 2 * b
	u.iconButton("settings", iconSettings, image.Rect(bx-2*b, y-b, bx, y+b), "Settings  ⌘,", func() { u.openSettings("Appearance") })
	bx -= 2 * b
	u.iconButton("search", iconSearch, image.Rect(bx-2*b, y-b, bx, y+b), "Search everything  ⌘P", u.openSearch)
}

// drawSubs draws the sub tabs of the current tab, under the tabs.
func (u *UI) drawSubs(r rect) {
	u.fill(r, u.t.bg)
	y := r.Min.Y + r.Dy()/2
	var chips []tabChip
	for _, t := range u.core.Subs(u.core.Tab()) {
		rename := func() { u.renameSub(t) }
		k := tabChip{
			id: "sub:" + t.ID, name: u.tabName(t), tip: "Close sub tab  ⌥⌘W", tabs: []*core.Tab{t}, active: t == u.core.Tab(),
			press: func() { u.focusPane(t.Focus) }, rename: rename, move: func(to int) { u.core.MoveSub(t, to) }, close: func() { u.closeSub(t) },
			menu:  []menuItem{{"New sub tab\t⌥⌘T", u.newSub}, {"Rename…", rename}, {"Close sub tab\t⌥⌘W", func() { u.closeSub(t) }}},
			fixed: t.Locked,
		}
		if t.Locked {
			k.menu = []menuItem{{"Unlock the tab\t⌥⌘L", u.toggleLock}}
		}
		chips = append(chips, k)
	}
	b := u.dp(11)
	x := u.drawChips(chips, r.Min.X+u.dp(6), r.Max.X-u.dp(40), image.Rect(r.Min.X, r.Min.Y+u.dp(4), r.Max.X, r.Max.Y-u.dp(4))) + u.dp(4)
	if u.core.Tab().Locked {
		return
	}
	u.iconButton("sub-new", iconPlus, image.Rect(x, y-b, x+2*b, y+b), "New sub tab  ⌥⌘T", u.newSub)
}

// drawChips draws tabs between x and right, and returns where they end.
func (u *UI) drawChips(chips []tabChip, x, right int, r rect) int {
	y := r.Min.Y + r.Dy()/2
	most := min(u.dp(220), max(u.dp(60), (right-x)/max(len(chips), 1)-u.dp(2)))
	at, wide, held := make([]int, len(chips)), make([]int, len(chips)), -1
	for i, k := range chips {
		_, busy := u.tabStatus(k.tabs)
		w := u.width(k.name, 12, sansBold) + u.dp(38)
		if busy {
			w += u.dp(14)
		}
		if k.saved {
			w += u.dp(15)
		}
		if k.count > 0 {
			w += u.width(itoa(k.count), 11, sans) + u.dp(7)
		}
		if at[i], wide[i] = x, min(w, most); u.tabDrag.moved && u.tabDrag.id == k.id {
			held = i
		}
		x += wide[i] + u.dp(2)
	}
	if held >= 0 { // it follows the mouse, and changes place with those it covers by half
		left := min(max(u.mouse.X-u.tabDrag.grab, at[0]), x-u.dp(2)-wide[held])
		to := held
		for to > 0 && left < at[to-1]+wide[to-1]/2 {
			to--
		}
		for to+1 < len(chips) && left+wide[held] > at[to+1]+wide[to+1]/2 {
			to++
		}
		at[held] = left
		if to != held {
			chips[held].move(to)
		}
	}
	draw := func(i int) {
		k, tr := chips[i], image.Rect(at[i], r.Min.Y, at[i]+wide[i], r.Max.Y)
		s, busy := u.tabStatus(k.tabs)
		number := ""
		if k.count > 0 {
			number = itoa(k.count)
		}
		c := u.t.dim
		over := u.mouse.In(tr) && held < 0
		if i == held {
			u.round(tr, 6, u.t.hover)
			c = u.t.text
		} else if k.active {
			u.round(tr, 6, u.t.raised)
			c = u.t.text
		} else if over {
			c = u.t.text
		}
		u.hit(hit{r: tr, id: k.id, press: func(e pointer.Event, clicks int) {
			u.tabDrag = tabDrag{id: k.id, grab: int(e.Position.X) - tr.Min.X}
			if k.press(); clicks == 2 {
				k.rename()
			}
		}, drag: func(e pointer.Event) {
			u.tabDrag.moved = u.tabDrag.moved || dist(e.Position.Round(), u.clickPos) >= u.dp(4)
		}, release: func(pointer.Event) { u.tabDrag = tabDrag{} }, menu: func(pointer.Event) {
			k.press()
			u.menu(k.menu)
		}})
		tx := tr.Min.X + u.dp(12)
		if busy {
			u.agentMark(&agent.Agent{Status: s}, tx+u.dp(2), y)
			tx += u.dp(14)
		}
		end := tr.Max.X - u.dp(24)
		if k.locked { // always in sight, where the button that closes is on the others
			u.iconButton("unlock-"+k.id, iconLock, image.Rect(tr.Max.X-u.dp(25), y-u.dp(9), tr.Max.X-u.dp(7), y+u.dp(9)), "Unlock the tab  ⌥⌘L", func() { k.press(); u.toggleLock() })
		} else if over && !k.fixed {
			u.iconButton("close-"+k.id, iconClose, image.Rect(tr.Max.X-u.dp(25), y-u.dp(9), tr.Max.X-u.dp(7), y+u.dp(9)), k.tip, k.close)
		}
		if k.saved {
			u.icon(iconSaved, image.Rect(end-u.dp(10), y-u.dp(8), end, y+u.dp(8)), u.t.dim)
			end -= u.dp(15)
		}
		if number != "" {
			nw := u.width(number, 11, sans)
			u.str(end-nw, y, number, 11, sans, u.t.faint, 0)
			end -= nw + u.dp(7)
		}
		u.str(tx, y, k.name, 12, sansBold, c, end-tx)
	}
	for i := range chips {
		if i != held {
			draw(i)
		}
	}
	if held >= 0 {
		draw(held) // above the others
	}
	return x
}

func (u *UI) newSub() { u.input = nil; u.core.OpenSub("", "") }

// toggleLock locks the tiles of the tab, or lets them change again.
func (u *UI) toggleLock() {
	t := u.core.Tab()
	if t == nil {
		return
	}
	u.core.LockTab(t, !t.Locked)
	if t.Locked {
		u.say("Tab locked. Its tiles stay as they are until you unlock it with " + u.how("alt+cmd+l"))
	} else {
		u.say("Tab unlocked")
	}
}

func (u *UI) renameSub(t *core.Tab) {
	if u.core.Refuse(t) {
		return
	}
	if len(u.core.Subs(t)) == 1 {
		u.renameTab()
		return
	}
	u.ask("Sub tab name", t.Name, func(s string) { t.Name = s })
}

// tabStatus is the most pressing status among the agents of some tabs.
func (u *UI) tabStatus(tabs []*core.Tab) (agent.Status, bool) {
	order := []agent.Status{agent.Attention, agent.Failed, agent.Done, agent.Working, agent.Idle}
	best := len(order)
	for _, t := range tabs {
		for _, id := range t.Panes() {
			if p := u.core.Panes[id]; p != nil && p.Agent != nil {
				best = min(best, slices.Index(order, p.Agent.Status))
			}
		}
	}
	if best == len(order) {
		return "", false
	}
	return order[best], true
}

func (u *UI) renameTab() {
	if t := u.core.Tab(); t != nil && !u.core.Refuse(t) {
		name := t.Name
		if t.Group != "" {
			name = t.Title
		}
		u.ask("Tab name", name, func(s string) { u.core.Rename(t, s) })
	}
}

// saveTab names the tab and keeps it, with all it contains, once closed.
func (u *UI) saveTab() {
	t := u.core.Tab()
	if t == nil {
		return
	}
	u.ask("Save the tab as", u.topName(t), func(s string) {
		if s = strings.TrimSpace(s); s == "" {
			s = u.topName(t)
		}
		u.core.SaveTab(t, s)
		u.say(s + " is saved and stays up to date")
	})
}

func (u *UI) openSaved() {
	if len(u.core.Parked) == 0 {
		u.say("No closed tab is saved. Save the current one with " + u.how("alt+cmd+s"))
		return
	}
	p := &palette{input: newField("Open a saved tab"), all: u.savedTabs()}
	p.input.change = p.filter
	p.filter()
	u.toggle(p)
}

func (u *UI) savedTabs() []paletteItem {
	var list []paletteItem
	for _, s := range slices.Backward(u.core.Parked) {
		detail := count(len(s.Panes), "window")
		if p := s.Panes[s.Tab.Focus]; p != nil && p.CWD != "" {
			detail += " in " + u.core.Short(p.CWD)
		}
		list = append(list, paletteItem{
			title: s.Name(), detail: detail, tip: "Forget",
			run: func(u *UI) { u.input = nil; u.core.OpenSaved(s) },
			remove: func(u *UI) {
				u.confirm("Forget "+s.Name()+"?", "Its windows and their text are deleted.", "Forget", func() { u.core.Forget(s) })
			},
		})
	}
	return list
}

/* Status */

// board shows every agent of every tab, like the bells of a house: always in the
// same order, so that a place becomes a name. The one that calls says what it
// wants. It returns where it ends and how many calls did not fit.
func (u *UI) board(r rect, limit int) (x, hidden int) {
	x = r.Min.X + u.dp(6)
	y := r.Min.Y + r.Dy()/2
	full, first := false, true
	for i := range u.core.Agents {
		a := &u.core.Agents[i]
		p := u.core.Panes[a.Pane]
		if p == nil {
			continue
		}
		calls := a.Status == agent.Attention
		name := u.core.AgentName(a)
		if p.Name != "" {
			name = p.Name
		}
		ask, keys := "", ""
		if calls {
			if ask = a.Waiting; len(a.Pending) > 0 {
				ask = a.Pending[0].Summary
			}
			if first {
				keys, first = u.keysNow("cmd+j"), false
			}
		}
		pad, mark := u.dp(9), u.dp(15)
		nameW := min(u.width(name, 12, sansBold), u.dp(130))
		w := 2*pad + mark + nameW
		askW := 0
		if ask != "" {
			askW = min(u.width(ask, 12, sans), u.dp(280))
			w += askW + u.dp(8)
		}
		if keys != "" {
			w += u.width(keys, 11.5, sans) + u.dp(10)
		}
		if full = full || x+w > limit; full {
			if calls {
				hidden++
			}
			continue
		}
		id := "bell:" + a.Pane
		c := image.Rect(x, r.Min.Y+u.dp(5), x+w, r.Max.Y-u.dp(4))
		color := u.t.dim
		if f := u.core.FocusedPane(); f == p {
			color = u.t.text
		}
		if calls {
			color = u.t.text
			u.round(c, 6, mix(u.t.bg, u.t.attention, 0.2))
		}
		if u.hovered(id) {
			color = u.t.text
			if !calls {
				u.round(c, 6, u.t.raised)
			}
			if t := u.core.Tab(); t != nil && !slices.Contains(shown(t), p.ID) {
				defer u.chipPreview(p, c)
			}
		}
		u.agentMark(a, x+pad+u.dp(4), y)
		tx := u.str(x+pad+mark, y, name, 12, sansBold, color, nameW+1)
		if ask != "" {
			tx = u.str(tx+u.dp(8), y, ask, 12, sans, u.t.text, askW+1)
		}
		u.str(tx+u.dp(10), y, keys, 11.5, sans, u.t.attention, 0)
		u.hit(hit{
			r: c, id: id, tip: a.Task, cursor: pointer.CursorPointer,
			press: func(pointer.Event, int) { u.focusPane(p.ID) },
			menu: func(pointer.Event) {
				u.menu([]menuItem{{"Show", func() { u.focusPane(p.ID) }}, {"Close", func() { u.closePane(p) }}})
			},
		})
		x = c.Max.X + u.dp(4)
	}
	return x, hidden
}

func (u *UI) drawStatus(r rect) {
	t := u.core.Tab()
	y := r.Min.Y + r.Dy()/2
	right := r.Max.X - u.dp(12)
	text := func(s string, c rgba) {
		right -= u.width(s, 11.5, sans)
		u.str(right, y, s, 11.5, sans, c, 0)
		right -= u.dp(14)
	}
	place := u.core.Short(u.core.Root)
	if u.git != nil {
		place += "  " + u.git.Branch
	}
	text(place, u.t.faint)
	right = u.projectChip(right, y, r)
	for _, s := range u.plugins.Status() {
		text(u.cut(s, 11.5, sans, u.dp(220)), u.t.dim)
	}
	if u.broadcast {
		text("Typing in every terminal", u.t.attention)
	}
	x, waiting := u.board(r, right-u.dp(150))
	if waiting > 0 {
		s := u.relabel(itoa(waiting)+" more waiting  ⌘J", "  ")
		w := u.width(s, 11.5, sansBold)
		right -= w
		u.str(right, y, s, 11.5, sansBold, u.t.attention, 0)
		u.hit(hit{r: image.Rect(right, r.Min.Y, right+w, r.Max.Y), id: "waiting", cursor: pointer.CursorPointer, press: func(pointer.Event, int) { u.core.NextAttention() }})
		right -= u.dp(14)
	}
	if t == nil {
		return
	}
	chip := func(p *core.Pane, name string) {
		id := "chip:" + p.ID
		w := min(u.width(name, 11.5, sans)+u.dp(18), u.dp(190))
		c := image.Rect(x, r.Min.Y+u.dp(5), x+w+u.dp(15), r.Max.Y-u.dp(4))
		if c.Max.X > right {
			return
		}
		bg := u.t.panel
		if u.hovered(id) {
			bg = u.t.hover
			defer u.chipPreview(p, c)
		}
		u.round(c, 6, bg)
		tx := u.stateMark(p, x+u.dp(9), y)
		u.str(tx, y, name, 11.5, sans, u.t.dim, c.Max.X-tx-u.dp(6))
		u.hit(hit{r: c, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { u.input = nil; u.core.Focus(p.ID) }, menu: func(pointer.Event) {
			u.menu([]menuItem{{"Show", func() { u.core.Focus(p.ID) }}, {"Put with the tiles", func() { u.core.Tile(p.ID) }}, {"Close", func() { u.closePane(p) }}})
		}})
		x = c.Max.X + u.dp(5)
	}
	if p := u.core.Panes[t.Scratch]; p != nil && !slices.Contains(shown(t), p.ID) {
		chip(p, u.relabel("scratch  ⌘E", "  "))
	}
	if p := u.core.Panes[t.Notes]; p != nil && !slices.Contains(shown(t), p.ID) {
		chip(p, u.relabel("notes  ⌘N", "  "))
	}
}

func shown(t *core.Tab) []string {
	out := t.Root.Panes()
	for _, f := range t.Floats {
		out = append(out, f.Pane)
	}
	if t.Wall != nil {
		out = append(out, t.Wall.Cams...)
	}
	return out
}

// chipPreview shows what a hidden window is doing without opening it.
func (u *UI) chipPreview(p *core.Pane, chip rect) {
	if p.Kind != core.Terminal || u.overlay != nil {
		return
	}
	w, h := min(u.dp(520), u.size.X*2/3), u.dp(210)
	x := min(chip.Min.X, u.size.X-w-u.dp(8))
	r := image.Rect(x, chip.Min.Y-h-u.dp(8), x+w, chip.Min.Y-u.dp(8))
	u.shadow(r, 10)
	u.round(r, 10, u.t.term)
	u.preview(p, r.Inset(u.dp(10)), 10.5)
	u.outline(r, 10, 1, u.t.hover)
}
