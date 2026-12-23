package ui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
)

func pt(x, y int) f32.Point { return f32.Pt(float32(x), float32(y)) }

// overlay is a panel above everything, which takes the whole keyboard.
type overlay interface {
	draw(u *UI)
	key(u *UI, chord string) bool // false lets the field handle it
	field() *field
}

func (u *UI) closeOverlay() {
	if s, ok := u.overlay.(*settings); ok {
		s.commit(u)
	}
	u.overlay, u.openedBy = nil, ""
}

func (u *UI) overlayKey(chord string) {
	o := u.overlay
	if o.key(u, chord) {
		return
	}
	if c := u.commandFor(chord); c != nil && c.id() == u.openedBy {
		u.closeOverlay()
		return
	}
	if chord == "escape" {
		u.closeOverlay()
		return
	}
	if f := o.field(); f != nil {
		u.fieldKey(f, chord)
	}
}

// toggle opens a panel, or closes it if it is already open.
func (u *UI) toggle(o overlay) {
	if u.overlay != nil && fmt.Sprintf("%T", u.overlay) == fmt.Sprintf("%T", o) {
		u.closeOverlay()
		return
	}
	u.overlay = o
}

func (u *UI) dialog(r rect) {
	u.shadow(r, 12)
	u.round(r, 12, u.t.panel)
	u.outline(r, 12, 1, u.t.hover)
	u.hit(hit{r: r, id: "dialog", press: func(pointer.Event, int) {}, scroll: func(pointer.Event) {}})
}

func (u *UI) centered(w, h int) rect {
	w, h = min(w, u.size.X-u.dp(24)), min(h, u.size.Y-u.dp(24))
	x, y := (u.size.X-w)/2, max(u.dp(12), (u.size.Y-h)*2/5)
	return image.Rect(x, y, x+w, y+h)
}

/* Menu */

type menuItem struct {
	title string // with its shortcut after a tab
	run   func()
}

type menu struct {
	items []menuItem
	at    image.Point
	sel   int
}

func (u *UI) menu(items []menuItem) { u.overlay = &menu{items: items, at: u.mouse, sel: -1} }

func (m *menu) field() *field { return nil }

func (m *menu) pick(u *UI, i int) {
	u.closeOverlay()
	if i >= 0 && i < len(m.items) {
		m.items[i].run()
	}
}

func (m *menu) key(u *UI, chord string) bool {
	switch n := len(m.items); chord {
	case "down":
		m.sel = (m.sel + 1) % n
	case "up":
		m.sel = (max(m.sel, 0) - 1 + n) % n
	case "enter":
		m.pick(u, m.sel)
	default:
		return false
	}
	return true
}

func (m *menu) draw(u *UI) {
	w := 0
	for _, it := range m.items {
		title, keys, _ := strings.Cut(u.relabel(it.title, "\t"), "\t")
		n := u.width(title, 12.5, sans)
		if keys != "" {
			n += u.width(keys, 12, sans) + u.dp(28)
		}
		w = max(w, n)
	}
	w += u.dp(36)
	h := u.dp(26)
	p := image.Pt(min(m.at.X, u.size.X-w-u.dp(6)), min(m.at.Y, u.size.Y-h*len(m.items)-u.dp(16)))
	r := rect{Min: p, Max: p.Add(image.Pt(w, h*len(m.items)+u.dp(10)))}
	u.dialog(r)
	for i, it := range m.items {
		line := image.Rect(r.Min.X+u.dp(5), r.Min.Y+u.dp(5)+i*h, r.Max.X-u.dp(5), r.Min.Y+u.dp(5)+(i+1)*h)
		id := fmt.Sprintf("menu:%d", i)
		if u.hovered(id) || i == m.sel {
			u.round(line, 6, u.t.hover)
		}
		title, keys, _ := strings.Cut(u.relabel(it.title, "\t"), "\t")
		u.str(line.Min.X+u.dp(11), line.Min.Y+h/2, title, 12.5, sans, u.t.text, 0)
		u.str(line.Max.X-u.dp(11)-u.width(keys, 12, sans), line.Min.Y+h/2, keys, 12, sans, u.t.faint, 0)
		u.hit(hit{r: line, id: id, press: func(pointer.Event, int) { m.pick(u, i) }})
	}
}

/* Questions */

type question struct {
	title, body, action string
	input               *field
	run                 func(string)
}

func (u *UI) confirm(title, body, action string, run func()) {
	u.overlay = &question{title: title, body: body, action: action, run: func(string) { run() }}
}

func (u *UI) ask(title, value string, run func(string)) {
	f := newField("")
	f.set(value)
	f.buf.SelectAll()
	u.overlay = &question{title: title, input: f, action: "OK", run: run}
}

func (q *question) field() *field { return q.input }

func (q *question) done(u *UI) {
	u.closeOverlay()
	s := ""
	if q.input != nil {
		s = q.input.text()
	}
	q.run(s)
}

func (q *question) key(u *UI, chord string) bool {
	if chord != "enter" {
		return false
	}
	q.done(u)
	return true
}

func (q *question) draw(u *UI) {
	w := u.dp(430)
	body := len(u.wrap(q.body, 12.5, sans, w-u.dp(36))) * u.dp(18)
	if q.input != nil {
		body = u.dp(34)
	}
	r := u.centered(w, body+u.dp(92))
	u.dialog(r)
	x, y := r.Min.X+u.dp(18), r.Min.Y+u.dp(24)
	u.str(x, y, q.title, 13.5, sansBold, u.t.text, w-u.dp(36))
	y += u.dp(16)
	if q.input != nil {
		u.box(q.input, image.Rect(x, y, r.Max.X-u.dp(18), y+u.dp(34)), 13)
	} else {
		u.para(x, y, w-u.dp(36), q.body, 12.5, sans, u.t.dim, 8)
	}
	y = r.Max.Y - u.dp(26)
	right := r.Max.X - u.dp(18) - u.buttonWidth(q.action)
	u.button("question-ok", right, y, q.action, true, func() { q.done(u) })
	u.button("question-cancel", right-u.dp(8)-u.buttonWidth("Cancel"), y, "Cancel", false, u.closeOverlay)
}

/* Palette */

type paletteItem struct {
	title, detail, keys string
	id, def             string // of a command: its name in the settings and first shortcut
	run, remove         func(u *UI)
	tip                 string // of the button that removes it
}

type palette struct {
	input *field
	all   []paletteItem
	shown []paletteItem
	sel   int
	top   int
}

func newPalette(u *UI, onlyFiles bool) *palette {
	p := &palette{input: newField("Search commands and windows")}
	p.input.change = p.filter
	if onlyFiles {
		p.input.hint = "Open a file"
		root := u.core.Root
		u.async(func() func() {
			list := files.All(root)
			return func() {
				for _, path := range list {
					full := path
					if !filepath.IsAbs(full) {
						full = filepath.Join(root, path)
					}
					p.all = append(p.all, paletteItem{title: path, run: func(u *UI) { u.openFile(full, 0) }})
				}
				p.filter()
			}
		})
		return p
	}
	for _, c := range commands {
		p.all = append(p.all, paletteItem{title: c.title, keys: pretty(u.bound(c.id(), c.keys)), run: c.run})
	}
	for _, it := range u.extra() {
		if it.keys != "" {
			it.keys = pretty(it.keys) + "  "
		}
		p.all = append(p.all, it)
	}
	for _, it := range u.savedTabs() {
		p.all = append(p.all, paletteItem{title: "Open " + it.title, detail: "saved tab", run: it.run})
	}
	for i, t := range u.core.Tabs {
		for _, id := range t.Panes() {
			w := u.core.Panes[id]
			p.all = append(p.all, paletteItem{
				title: u.core.Label(w), detail: fmt.Sprintf("window in tab %d", i+1),
				run: func(u *UI) { u.focusPane(id) },
			})
		}
	}
	p.filter()
	return p
}

func (p *palette) field() *field { return p.input }

func (p *palette) filter() {
	type scored struct {
		paletteItem
		score int
	}
	var list []scored
	q := strings.ToLower(strings.ReplaceAll(p.input.text(), " ", ""))
	for _, it := range p.all {
		if s, ok := fuzzy(q, it.title); ok {
			list = append(list, scored{it, s})
		}
	}
	if q != "" {
		sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	}
	p.shown, p.sel, p.top = p.shown[:0:0], 0, 0
	for _, s := range list[:min(len(list), 200)] {
		p.shown = append(p.shown, s.paletteItem)
	}
}

// fuzzy tells whether the characters of q appear in order in s. Matches at the
// start of words, in a row and near the end of a path are better.
func fuzzy(q, s string) (score int, ok bool) {
	if i := strings.LastIndex(strings.ToLower(s), q); i >= 0 && q != "" {
		score = 100 - len(s)/8
		if i == 0 || !isLetter(s[i-1]) {
			score += 60
		}
		if i > strings.LastIndexByte(s, '/') {
			score += 40
		}
		return score, true
	}
	at, last := 0, -2
	lower := strings.ToLower(s)
	for i := 0; i < len(lower) && at < len(q); i++ {
		if lower[i] != q[at] {
			continue
		}
		score++
		if i == last+1 {
			score += 4
		}
		if i == 0 || !isLetter(lower[i-1]) {
			score += 6
		}
		last, at = i, at+1
	}
	return score - len(s)/16, at == len(q)
}

func isLetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func (p *palette) key(u *UI, chord string) bool {
	n := len(p.shown)
	switch chord {
	case "down", "tab":
		p.sel = min(p.sel+1, max(n-1, 0))
	case "up", "shift+tab":
		p.sel = max(p.sel-1, 0)
	case "enter":
		p.pick(u, p.sel)
	case "cmd+p", "shift+cmd+p":
		u.closeOverlay()
	default:
		return false
	}
	return true
}

func (p *palette) pick(u *UI, i int) {
	if i < len(p.shown) {
		u.closeOverlay()
		p.shown[i].run(u)
	}
}

func (p *palette) draw(u *UI) {
	const rows = 12
	h := u.dp(29)
	r := u.centered(u.dp(600), u.dp(58)+rows*h)
	u.dialog(r)
	u.drawField(p.input, image.Rect(r.Min.X+u.dp(18), r.Min.Y+u.dp(8), r.Max.X-u.dp(18), r.Min.Y+u.dp(42)), 14)
	u.fill(image.Rect(r.Min.X, r.Min.Y+u.dp(46), r.Max.X, r.Min.Y+u.dp(47)), u.t.border)
	list := image.Rect(r.Min.X+u.dp(6), r.Min.Y+u.dp(52), r.Max.X-u.dp(6), r.Max.Y-u.dp(6))
	if p.sel < p.top {
		p.top = p.sel
	} else if p.sel >= p.top+rows {
		p.top = p.sel - rows + 1
	}
	u.hit(hit{r: list, id: "palette", scroll: func(e pointer.Event) {
		if e.Scroll.Y > 0 {
			p.top = min(p.top+1, max(0, len(p.shown)-rows))
		} else {
			p.top = max(p.top-1, 0)
		}
		p.sel = min(max(p.sel, p.top), p.top+rows-1)
	}})
	for i := p.top; i < min(len(p.shown), p.top+rows); i++ {
		it := p.shown[i]
		line := image.Rect(list.Min.X, list.Min.Y+(i-p.top)*h, list.Max.X, list.Min.Y+(i-p.top+1)*h)
		id := fmt.Sprintf("palette:%d", i)
		if i == p.sel {
			u.round(line, 6, u.t.hover)
		} else if u.hovered(id) {
			u.round(line, 6, u.t.raised)
		}
		y, right := line.Min.Y+h/2, line.Max.X-u.dp(12)
		if it.remove != nil {
			right -= u.dp(20)
		}
		side := it.keys + it.detail
		right -= u.width(side, 12, sans)
		u.str(right, y, side, 12, sans, u.t.faint, 0)
		u.str(line.Min.X+u.dp(12), y, it.title, 13, sans, u.t.text, right-line.Min.X-u.dp(24))
		u.hit(hit{r: line, id: id, press: func(pointer.Event, int) { p.pick(u, i) }})
		if it.remove != nil {
			b := u.dp(10)
			x := line.Max.X - u.dp(18)
			u.iconButton(fmt.Sprintf("forget:%d", i), iconClose, image.Rect(x-b, y-b, x+b, y+b), it.tip, func() { it.remove(u) })
		}
	}
	if len(p.shown) == 0 {
		u.str(list.Min.X+u.dp(12), list.Min.Y+u.dp(16), "Nothing found", 13, sans, u.t.dim, 0)
	}
}

/* Quick command */

type quick struct {
	input *field
	at    int // position in the history
}

func (u *UI) openQuick() {
	u.toggle(&quick{input: newField("npm test, git log, htop…"), at: len(u.history)})
}

func (q *quick) field() *field { return q.input }

func (q *quick) key(u *UI, chord string) bool {
	switch chord {
	case "enter":
		cmd := strings.TrimSpace(q.input.text())
		u.closeOverlay()
		if cmd != "" {
			u.history = append(slices.DeleteFunc(u.history, func(s string) bool { return s == cmd }), cmd)
			u.core.Quick(cmd)
		}
	case "up", "down":
		step := 1
		if chord == "up" {
			step = -1
		}
		q.at = min(max(q.at+step, 0), len(u.history))
		if q.at < len(u.history) {
			q.input.set(u.history[q.at])
		} else {
			q.input.set("")
		}
	case "cmd+r":
		u.closeOverlay()
	default:
		return false
	}
	return true
}

func (q *quick) draw(u *UI) {
	r := u.centered(u.dp(600), u.dp(84))
	u.dialog(r)
	x := u.str(r.Min.X+u.dp(18), r.Min.Y+u.dp(28), "❯", 15, monoBold, u.t.accent, 0) + u.dp(10)
	u.drawField(q.input, image.Rect(x, r.Min.Y+u.dp(10), r.Max.X-u.dp(18), r.Min.Y+u.dp(46)), 14.5)
	hint := "Runs in a floating window in " + u.core.Short(u.quickDir()) + ". Enter closes it when it is done."
	u.str(r.Min.X+u.dp(18), r.Max.Y-u.dp(20), hint, 11.5, sans, u.t.faint, r.Dx()-u.dp(36))
}

func (u *UI) quickDir() string {
	if p := u.core.FocusedPane(); p != nil && p.Kind == core.Terminal {
		return p.CWD
	}
	return u.core.Root
}

/* New agent */

type agentDialog struct {
	prompt, dir, branch *field
	active              *field
	profile, count      int
	worktree            bool
	err                 string
	busy                bool
}

func (u *UI) agentDialog() *agentDialog {
	d := &agentDialog{prompt: newField("What should it do? Leave empty to start without a task."), dir: newField("Folder"), branch: newField("Branch name"), count: 1}
	d.prompt.multi = true
	d.dir.set(u.core.Short(u.core.Root))
	d.active = d.prompt
	return d
}

func (u *UI) newAgent() { u.toggle(u.agentDialog()) }

func (d *agentDialog) field() *field  { return d.active }
func (d *agentDialog) focus(f *field) { d.active = f }

func (d *agentDialog) key(u *UI, chord string) bool {
	switch chord {
	case "cmd+enter":
		d.start(u)
	case "enter":
		if d.active == d.prompt {
			return false
		}
		d.start(u)
	case "tab", "shift+tab":
		order := []*field{d.prompt, d.dir}
		if d.worktree {
			order = append(order, d.branch)
		}
		step := 1
		if chord != "tab" {
			step = len(order) - 1
		}
		d.active = order[(slices.Index(order, d.active)+step)%len(order)]
	case "shift+cmd+a":
		u.closeOverlay()
	default:
		return false
	}
	return true
}

func (d *agentDialog) start(u *UI) {
	if d.busy {
		return
	}
	dir := strings.TrimSpace(d.dir.text())
	if rest, ok := strings.CutPrefix(dir, "~"); ok {
		dir = u.core.Home + rest
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		d.err = "This folder does not exist"
		return
	}
	list := u.agents()
	d.profile = min(d.profile, len(list)-1) // the project may have changed
	l := core.Launch{CWD: dir, Command: list[d.profile].Command, Prompt: d.prompt.text(), Count: d.count, In: u.agentsIn}
	if d.worktree {
		if l.Branch = strings.TrimSpace(d.branch.text()); l.Branch == "" {
			d.err = "Name the branch of the worktree"
			d.active = d.branch
			return
		}
	}
	d.busy, d.err = true, ""
	u.async(func() func() {
		err := u.core.StartAgents(l)
		return func() {
			if d.busy = false; err != nil {
				d.err = err.Error()
			} else if u.overlay == d {
				u.closeOverlay()
			}
		}
	})
}

func (d *agentDialog) draw(u *UI) {
	r := u.centered(u.dp(620), u.dp(map[bool]float32{false: 396, true: 432}[d.worktree]))
	u.dialog(r)
	x, right := r.Min.X+u.dp(20), r.Max.X-u.dp(20)
	y := r.Min.Y + u.dp(24)
	u.str(x, y, "New agent", 14, sansBold, u.t.text, 0)
	y += u.dp(18)
	u.box(d.prompt, image.Rect(x, y, right, y+u.dp(124)), 13)
	y += u.dp(146)
	label := func(s string) { u.str(x, y, s, 12, sans, u.t.dim, 0) }
	left := x + u.dp(92)

	label("Account")
	bx := left
	for i, p := range u.agents() {
		if bx+u.buttonWidth(p.Name) > right {
			break
		}
		bx = u.choice("profile:"+p.Name, bx, y, p.Name, i == d.profile, func() { d.profile = i }) + u.dp(6)
	}
	y += u.dp(36)
	label("Folder")
	u.box(d.dir, image.Rect(left, y-u.dp(15), right, y+u.dp(15)), 12)
	y += u.dp(36)
	label("Workspace")
	bx = u.choice("ws-same", left, y, "This folder", !d.worktree, func() { d.worktree, d.count = false, 1 }) + u.dp(6)
	bx = u.choice("ws-tree", bx, y, "Its own worktree", d.worktree, func() { d.worktree = true; d.active = d.branch }) + u.dp(10)
	if d.worktree {
		u.box(d.branch, image.Rect(bx, y-u.dp(15), right, y+u.dp(15)), 12)
	} else {
		u.str(bx, y, "A worktree keeps its changes apart from yours", 11.5, sans, u.t.faint, right-bx)
	}
	y += u.dp(36)
	if d.worktree {
		label("Attempts")
		bx = left
		for n := 1; n <= 4; n++ {
			bx = u.choice(fmt.Sprintf("count:%d", n), bx, y, itoa(n), n == d.count, func() { d.count = n }) + u.dp(6)
		}
		u.str(bx+u.dp(4), y, "Several agents on the same task, to keep the best", 11.5, sans, u.t.faint, right-bx)
		y += u.dp(36)
	}
	label("Open in")
	sub := "Sub tab"
	if d.count > 1 {
		sub = "A sub tab each"
	}
	bx = u.choice("in-tab", left, y, "New tab", u.agentsIn == core.NewTab || d.count > 1 && u.agentsIn == core.SplitR, func() { u.agentsIn = core.NewTab }) + u.dp(6)
	bx = u.choice("in-sub", bx, y, sub, u.agentsIn == core.SubTab, func() { u.agentsIn = core.SubTab }) + u.dp(6)
	if d.count == 1 {
		u.choice("in-split", bx, y, "Next to this window", u.agentsIn == core.SplitR, func() { u.agentsIn = core.SplitR })
	}
	y = r.Max.Y - u.dp(26)
	action := "Start  ⌘↩"
	if d.busy {
		action = "Starting…"
	}
	bx = right - u.buttonWidth(action)
	u.button("agent-start", bx, y, action, true, func() { d.start(u) })
	bx -= u.buttonWidth("Cancel") + u.dp(8)
	u.button("agent-cancel", bx, y, "Cancel", false, u.closeOverlay)
	u.str(x, y, d.err, 12, sans, u.t.failed, bx-x-u.dp(10))
}

/* Overview */

type overview struct{ message *field }

func (o *overview) field() *field { return o.message }

func (o *overview) key(u *UI, chord string) bool {
	switch chord {
	case "shift+cmd+m":
		u.closeOverlay()
	case "enter":
		o.send(u)
	default:
		return false
	}
	return true
}

func (o *overview) send(u *UI) {
	text := strings.TrimSpace(o.message.text())
	if text == "" {
		return
	}
	n := 0
	for _, a := range u.core.Agents {
		if a.Status != agent.Working && a.Status != agent.Attention {
			n++
			u.try(func() error { return u.core.Prompt(a.Pane, text) })
		}
	}
	if n == 0 {
		u.say("Every agent is busy")
		return
	}
	o.message.set("")
	u.say("Sent to " + count(n, "agent"))
}

func (o *overview) draw(u *UI) {
	r := rect{Max: u.size}.Inset(u.dp(36))
	u.dialog(r)
	x, y := r.Min.X+u.dp(20), r.Min.Y+u.dp(26)
	u.str(x, y, "Agents", 14, sansBold, u.t.text, 0)
	u.box(o.message, image.Rect(r.Max.X-u.dp(420), y-u.dp(16), r.Max.X-u.dp(20), y+u.dp(16)), 12.5)
	area := image.Rect(x, r.Min.Y+u.dp(56), r.Max.X-u.dp(20), r.Max.Y-u.dp(20))
	list := u.core.Agents
	if len(list) == 0 {
		u.str(x, area.Min.Y+u.dp(12), "No agent is running. Start one with "+u.how("shift+cmd+a")+".", 13, sans, u.t.dim, 0)
		return
	}
	cols := 1
	for cols*cols < len(list) {
		cols++
	}
	rows := (len(list) + cols - 1) / cols
	g := u.dp(12)
	w, h := (area.Dx()-g*(cols-1))/cols, (area.Dy()-g*(rows-1))/rows
	for i := range list {
		a := &list[i]
		p := u.core.Panes[a.Pane]
		if p == nil || p.Screen == nil {
			continue
		}
		at := image.Pt(area.Min.X+i%cols*(w+g), area.Min.Y+i/cols*(h+g))
		c := rect{Min: at, Max: at.Add(image.Pt(w, h))}
		border := u.t.border
		if a.Status == agent.Attention {
			border = u.t.attention
		} else if u.hovered("over:" + a.Pane) {
			border = u.t.dim
		}
		u.round(c, 9, u.t.term)
		u.hit(hit{r: c, id: "over:" + a.Pane, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { u.closeOverlay(); u.focusPane(a.Pane) }})
		mid := c.Min.Y + u.dp(18)
		tx := u.stateMark(p, c.Min.X+u.dp(12), mid)
		st := statusText(a)
		sx := c.Max.X - u.dp(12) - u.width(st, 11.5, sans)
		u.str(sx, mid, st, 11.5, sans, u.t.status(a.Status), 0)
		tx = u.str(tx, mid, u.core.AgentName(a), 12.5, sansBold, u.t.text, sx-tx-u.dp(8)) + u.dp(8)
		u.str(tx, mid, a.Task, 11.5, sans, u.t.faint, sx-tx-u.dp(8))
		inner := image.Rect(c.Min.X+u.dp(12), c.Min.Y+u.dp(34), c.Max.X-u.dp(8), c.Max.Y-u.dp(8))
		if len(a.Pending) > 0 {
			ask := a.Pending[0]
			by := inner.Max.Y - u.dp(14)
			bx := u.button("over-allow:"+ask.ID, inner.Min.X, by, "Allow", true, func() { u.decide(ask.ID, true) }) + u.dp(6)
			bx = u.button("over-deny:"+ask.ID, bx, by, "Deny", false, func() { u.decide(ask.ID, false) }) + u.dp(10)
			u.str(bx, by, ask.Summary, 12, sans, u.t.text, inner.Max.X-bx)
			inner.Max.Y -= u.dp(34)
		}
		u.preview(p, inner, 9.5)
		u.outline(c, 9, 1, border)
	}
}
