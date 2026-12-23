// Package ui draws Termide and turns what the user does into actions. Everything
// is drawn from scratch on each frame, on one surface.
package ui

import (
	"fmt"
	"image"
	"io"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/git"
	"github.com/ermos/termide/internal/plugin"
)

const (
	doubleClick = 350 * time.Millisecond
	tipDelay    = 600 * time.Millisecond
	toastTime   = 5 * time.Second
	refreshGap  = 400 * time.Millisecond
)

// Window is what the interface needs from the system window.
type Window interface {
	Invalidate()
	ToggleFullscreen()
	Close()
	OverTitleBar(over bool) // over a part that moves the window
}

type UI struct {
	core     *core.Core
	win      Window
	t        *theme
	family   string   // of the fonts in use
	families []string // fonts for terminals that are installed
	openedBy string   // the command that opened the overlay
	f        *fonts

	// Valid during a frame.
	gtx   layout.Context
	ops   *op.Ops
	scale float32
	size  image.Point
	now   time.Time
	clip  rect

	hits     []hit
	hover    string
	hoverAt  time.Time
	mouse    image.Point
	captured *hit
	tabDrag  tabDrag
	clicks   int
	clickAt  time.Time
	clickPos image.Point
	mods     key.Modifiers
	cursor   pointer.Cursor

	typed     string // text received but not delivered yet
	mark      int    // where the text being composed starts in typed
	composing bool
	ime       key.Snippet // the last text of the input method, as it knows it
	imeSel    key.Range
	notes     map[string]*noteList // by window
	caret     rect                 // where typed text goes on screen

	input    *field // focused field outside overlays
	overlay  overlay
	panes    map[string]*paneView
	scrolls  map[string]int
	docs     map[string]*doc
	diffs    map[core.File]*diffView
	gotos    map[string]int
	agentsIn core.Place // where the last agent was opened
	known    map[string]lookup
	images   map[string]*mdPicture
	pictures int             // grows when images change
	asText   map[string]bool // SVG files whose source is shown
	comments []comment
	main     rect // area of the windows

	sidebar   bool
	view      view
	broadcast bool
	toast     string
	toastAt   time.Time
	history   []string // quick commands
	recent    []string // files, the last one opened first

	tree      map[string][]files.Entry
	open      map[string]bool
	git       *git.Status
	sinceBase bool
	message   *field
	query     *field
	matches   []files.Match
	searched  string

	moved   bool          // to another project, which plugins do not know yet
	project *core.Project // settings of the current project, or nil
	plugins *plugin.Manager
	copied  string // for the clipboard, in the next frame

	watcher    *files.Watcher
	watched    string
	stale      atomic.Bool // files or git state may have changed
	busy       bool
	refreshed  time.Time
	root       string
	Fullscreen bool
	Still      bool // the user prefers less motion
}

// New prepares the interface of a core that is not started yet.
func New(c *core.Core, win Window) (*UI, error) {
	u := &UI{
		core: c, win: win, clip: rect{Max: image.Pt(1<<20, 1<<20)},
		panes: map[string]*paneView{}, scrolls: map[string]int{}, docs: map[string]*doc{}, diffs: map[core.File]*diffView{},
		agentsIn: core.NewTab, gotos: map[string]int{}, known: map[string]lookup{}, images: map[string]*mdPicture{}, asText: map[string]bool{}, notes: map[string]*noteList{}, tree: map[string][]files.Entry{}, open: map[string]bool{},
		message: newField("Commit message"), query: newField("Search in project"),
	}
	c.Redraw = win.Invalidate
	c.OnActivity = func() { u.stale.Store(true); win.Invalidate() }
	c.OnNote, c.Say = u.syncNote, func(s string) { u.say(u.relabel(s, "  ")) }
	u.startPlugins()
	c.OnOpen = func(path string, line int) { u.gotos[path] = line }
	if err := u.applyConfig(); err != nil && u.f == nil {
		return nil, err
	}
	var err error
	if u.watcher, err = files.NewWatcher(func([]string) { c.OnActivity() }); err != nil {
		u.watcher = nil // changes show up on the next command instead
	}
	return u, nil
}

// applyConfig shows the settings as they are now.
func (u *UI) applyConfig() error {
	c := &u.core.Config
	u.t = presetOf(c.Theme).with(c.Colors)
	u.core.SetColors(rgb(u.t.text), rgb(u.t.term))
	u.core.SetPageTheme(u.webTheme())
	for _, d := range u.docs {
		d.colored = -1
	}
	clear(u.diffs)
	u.plugins.TurnOff(c.DisabledPlugins)
	if u.f != nil && u.family == c.FontFamily {
		return nil
	}
	u.family = c.FontFamily
	f, err := newFonts(u.core.Config.FontFamily)
	if f != nil {
		u.f = f
	}
	if err != nil {
		u.say(err.Error())
	}
	return err
}

func rgb(c rgba) [3]uint8 { return [3]uint8{c.R, c.G, c.B} }

func (u *UI) say(msg string) { u.toast, u.toastAt = msg, time.Now(); u.redraw() }

func (u *UI) redraw() { u.win.Invalidate() }

// after asks for a new frame once some time has passed.
func (u *UI) after(d time.Duration) { u.gtx.Execute(op.InvalidateCmd{At: u.now.Add(d)}) }

// async runs slow work outside of the lock, then applies its result.
func (u *UI) async(work func() (apply func())) {
	go func() {
		apply := work()
		if apply == nil {
			return
		}
		u.core.Lock()
		apply()
		u.core.Unlock()
		u.redraw()
	}()
}

// try runs an operation in the background and reports its failure.
func (u *UI) try(work func() error) {
	u.async(func() func() {
		err := work()
		return func() {
			if err != nil {
				u.say(err.Error())
			}
			u.stale.Store(true)
		}
	})
}

// Frame handles pending events and draws the window.
func (u *UI) Frame(gtx layout.Context) {
	u.core.Lock()
	defer u.core.Unlock()
	u.gtx, u.ops, u.size, u.now = gtx, gtx.Ops, gtx.Constraints.Max, time.Now()
	u.scale = gtx.Metric.PxPerDp
	u.events()
	u.copy(u.copied)
	u.copied = ""

	u.hits = u.hits[:0]
	u.clip = rect{Max: u.size}
	u.draw()

	area := clip.Rect{Max: u.size}.Push(u.ops)
	event.Op(u.ops, u)
	u.cursor.Add(u.ops)
	area.Pop()
	u.gtx.Execute(key.FocusCmd{Tag: u})
	u.echoInput()
	u.dragArea()
	u.point()
	u.saveNotes()
	u.refresh()
}

// dragArea lets the window move with the empty part of the top bar.
func (u *UI) dragArea() {
	bar := rect{Max: image.Pt(u.size.X, u.dp(barHeight))}
	over := u.overlay == nil && u.mouse.In(bar) && u.hover == ""
	u.win.OverTitleBar(over)
	if !over {
		return
	}
	defer clip.Rect(bar).Push(u.ops).Pop()
	system.ActionInputOp(system.ActionMove).Add(u.ops)
}

func (u *UI) at(p image.Point, ok func(*hit) bool) *hit {
	for i := len(u.hits) - 1; i >= 0; i-- {
		if h := &u.hits[i]; p.In(h.r) && ok(h) {
			return h
		}
	}
	return nil
}

func anyHit(*hit) bool { return true }

// point updates what is under the pointer after the areas moved.
func (u *UI) point() {
	id, c := "", pointer.CursorDefault
	if h := u.at(u.mouse, anyHit); h != nil {
		id, c = h.id, h.cursor
	}
	if u.captured != nil {
		c = u.captured.cursor
	}
	if id != u.hover || c != u.cursor {
		if id != u.hover {
			u.hoverAt = u.now
		}
		u.hover, u.cursor = id, c
		u.redraw()
	}
}

const allMods = key.ModAlt | key.ModCommand | key.ModCtrl | key.ModShift

func (u *UI) events() {
	filters := []event.Filter{
		pointer.Filter{
			Target:  u,
			Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll | pointer.Leave | pointer.Cancel,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		},
		key.FocusFilter{Target: u},
		key.Filter{Focus: u, Optional: allMods},
		key.Filter{Focus: u, Optional: allMods, Name: key.NameTab},
		transfer.TargetFilter{Target: u, Type: "application/text"},
	}
	for _, n := range []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow} {
		filters = append(filters, key.Filter{Focus: u, Optional: allMods, Name: n})
	}
	for {
		ev, ok := u.gtx.Event(filters...)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			u.flushText()
			u.pointer(e)
		case key.EditEvent:
			if u.mods.Contain(key.ModAlt) && u.core.Config.OptionAsMeta && u.typingInTerminal() {
				continue // sent when the key itself is reported
			}
			if !u.composing {
				u.mark = len(u.typed)
			}
			u.typed = u.typed[:u.mark] + e.Text
			start := min(e.Range.Start, e.Range.End)
			u.ime = key.Snippet{Range: key.Range{Start: start, End: start + utf8.RuneCountInString(e.Text)}, Text: e.Text}
		case key.SelectionEvent:
			u.imeSel = key.Range(e)
		case key.CompositionEvent:
			u.composing = e.Start != e.End
		case key.Event:
			u.key(e)
		case transfer.DataEvent:
			data := e.Open()
			b, err := io.ReadAll(data)
			_ = data.Close()
			if err == nil {
				u.text(string(b), true)
			}
		}
	}
	u.flushText()
}

// echoInput tells the input method that its text is where it left it. Gio
// compares this on each frame, and drops the accent being composed if it differs.
func (u *UI) echoInput() {
	c := u.caret
	h := float32(c.Dy())
	u.gtx.Execute(key.SnippetCmd{Tag: u, Snippet: u.ime})
	u.gtx.Execute(key.SelectionCmd{Tag: u, Range: u.imeSel, Caret: key.Caret{
		Pos: f32.Pt(float32(c.Min.X), float32(c.Min.Y)+h*0.8), Ascent: h * 0.8, Descent: h * 0.2,
	}})
}

// endInput delivers what is being composed as it is, for example before a click
// moves the keyboard elsewhere.
func (u *UI) endInput() {
	if !u.composing {
		return
	}
	u.composing = false
	u.flushText()
	u.imeSel.End++ // makes the input method start over
	u.imeSel.Start = u.imeSel.End
}

// flushText delivers typed text, unless an input method is still at it.
func (u *UI) flushText() {
	if u.composing || u.typed == "" {
		return
	}
	s := u.typed
	u.typed = ""
	u.text(s, false)
}

func (u *UI) copy(s string) {
	if s != "" {
		u.gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
	}
}

func (u *UI) paste() {
	if !u.pasteImages() {
		u.gtx.Execute(clipboard.ReadCmd{Tag: u})
	}
}

func (u *UI) pointer(e pointer.Event) {
	p := e.Position.Round()
	u.mouse = p
	u.mods = e.Modifiers
	switch e.Kind {
	case pointer.Press:
		u.endInput()
		if u.now.Sub(u.clickAt) < doubleClick && dist(p, u.clickPos) < u.dp(4) {
			u.clicks++
		} else {
			u.clicks = 1
		}
		u.clickAt, u.clickPos = u.now, p
		h := u.at(p, anyHit)
		if h == nil {
			return
		}
		c := *h
		if e.Buttons.Contain(pointer.ButtonSecondary) && c.menu != nil {
			c.menu(e)
		} else if c.press != nil {
			u.captured = &c
			c.press(e, u.clicks)
		}
	case pointer.Drag:
		if u.captured != nil && u.captured.drag != nil {
			u.captured.drag(e)
		}
	case pointer.Release, pointer.Cancel:
		if h := u.captured; h != nil {
			u.captured = nil
			if h.release != nil {
				h.release(e)
			}
		}
	case pointer.Move:
		if h := u.at(p, anyHit); h != nil && h.move != nil {
			h.move(e)
		}
	case pointer.Scroll:
		if h := u.at(p, func(h *hit) bool { return h.scroll != nil }); h != nil {
			h.scroll(e)
		}
	case pointer.Leave:
		u.mouse = image.Pt(-1, -1)
	}
}

func dist(a, b image.Point) int {
	d := a.Sub(b)
	return max(d.X, -d.X) + max(d.Y, -d.Y)
}

func (u *UI) draw() {
	t := u.t
	u.fill(rect{Max: u.size}, t.bg)
	bar, status := u.dp(barHeight), u.dp(32)
	side := 0
	if u.sidebar {
		side = min(u.dp(268), u.size.X/2)
	}
	u.main = image.Rect(side, bar, u.size.X, u.size.Y-status)
	if len(u.core.Subs(u.core.Tab())) > 1 {
		u.main.Min.Y += u.dp(subHeight)
	}
	u.drawWindows()
	if u.main.Min.Y > bar {
		u.drawSubs(image.Rect(side, bar, u.size.X, u.main.Min.Y-u.dp(1)))
		u.fill(image.Rect(side, u.main.Min.Y-u.dp(1), u.size.X, u.main.Min.Y), t.border)
	}
	if u.sidebar {
		u.drawSidebar(image.Rect(0, bar, side-u.dp(1), u.size.Y-status))
		u.fill(image.Rect(side-u.dp(1), bar, side, u.size.Y-status), t.border)
	}
	u.fill(image.Rect(0, bar-u.dp(1), u.size.X, bar), t.border)
	u.fill(image.Rect(0, u.size.Y-status, u.size.X, u.size.Y-status+u.dp(1)), t.border)
	u.drawTabs(image.Rect(0, 0, u.size.X, bar))
	u.drawStatus(image.Rect(0, u.size.Y-status, u.size.X, u.size.Y))
	if u.overlay != nil {
		all := rect{Max: u.size}
		if _, small := u.overlay.(*menu); !small {
			u.fill(all, rgba{A: 90})
		}
		u.hit(hit{r: all, id: "backdrop", press: func(pointer.Event, int) { u.closeOverlay() }, scroll: func(pointer.Event) {}})
		u.overlay.draw(u)
	}
	u.drawToast()
	u.drawTip()
}

func (u *UI) drawToast() {
	left := toastTime - u.now.Sub(u.toastAt)
	if u.toast == "" || left <= 0 {
		return
	}
	u.after(left)
	w := min(u.width(u.toast, 12.5, sans)+u.dp(28), u.size.X*2/3)
	x, y := (u.size.X-w)/2, u.size.Y-u.dp(76)
	r := image.Rect(x, y, x+w, y+u.dp(34))
	u.shadow(r, 9)
	u.round(r, 9, u.t.raised)
	u.outline(r, 9, 1, u.t.hover)
	u.str(x+u.dp(14), y+r.Dy()/2, u.toast, 12.5, sans, u.t.text, w-u.dp(28))
	u.hit(hit{r: r, id: "toast", press: func(pointer.Event, int) { u.toast = "" }})
}

func (u *UI) drawTip() {
	h := u.at(u.mouse, anyHit)
	if h == nil || h.tip == "" || u.captured != nil {
		return
	}
	if wait := tipDelay - u.now.Sub(u.hoverAt); wait > 0 || h.id != u.hover {
		u.after(max(wait, 10*time.Millisecond))
		return
	}
	tip := u.relabel(h.tip, "  ")
	w, ht := u.width(tip, 11.5, sans)+u.dp(16), u.dp(24)
	x := min(max(h.r.Min.X+(h.r.Dx()-w)/2, u.dp(4)), u.size.X-w-u.dp(4))
	y := h.r.Max.Y + u.dp(5)
	if y+ht > u.size.Y {
		y = h.r.Min.Y - ht - u.dp(5)
	}
	r := image.Rect(x, y, x+w, y+ht)
	u.round(r, 6, u.t.raised)
	u.outline(r, 6, 1, u.t.hover)
	u.str(x+u.dp(8), y+ht/2, tip, 11.5, sans, u.t.text, 0)
}

// refresh reloads what depends on the disk, at most once at a time.
func (u *UI) refresh() {
	root := u.core.Root
	if root != u.root {
		u.root, u.git, u.project, u.matches, u.searched = root, nil, nil, nil, ""
		u.grep() // again, for what is still in the search field
		u.moved = true
		u.tree = map[string][]files.Entry{}
		u.stale.Store(true)
	}
	u.watch()
	if !u.stale.Load() || u.busy {
		return
	}
	if wait := refreshGap - u.now.Sub(u.refreshed); wait > 0 {
		u.after(wait)
		return
	}
	u.stale.Store(false)
	u.busy, u.refreshed = true, u.now
	dirs, since := u.openDirs(), u.sinceBase
	u.reloadDocs()
	u.async(func() func() {
		st, err := git.GetStatus(root, since)
		if err != nil {
			st = nil
		}
		tree := map[string][]files.Entry{}
		for _, d := range dirs {
			if list, err := files.List(d); err == nil {
				tree[d] = list
			}
		}
		project, scripts := u.core.FindProject(root), u.plugins.Fingerprint()
		return func() {
			u.busy = false
			u.plugins.Refresh(scripts)
			if u.root == root {
				u.git, u.tree = st, tree
				if u.setProject(project); u.moved {
					u.moved = false
					u.plugins.Emit("project_changed", map[string]any{"root": root})
				}
			}
		}
	})
}

func (u *UI) openDirs() []string {
	dirs := []string{u.root}
	for d, on := range u.open {
		if on && strings.HasPrefix(d, u.root+"/") {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func (u *UI) watch() {
	if u.watcher == nil {
		return
	}
	dirs := append(u.openDirs(), u.core.Store.PluginsDir())
	dirs = append(dirs, u.plugins.Dirs...)
	if u.project != nil {
		dirs = append(dirs, u.project.Dir)
	}
	for _, d := range u.docs {
		dirs = append(dirs, d.dir())
	}
	if k := sortedKey(dirs); k != u.watched {
		u.watched = k
		go u.watcher.Set(dirs)
	}
}

// Quit asks for a confirmation when agents are still working.
func (u *UI) Quit() {
	n := 0
	for _, t := range u.core.Tabs {
		n += u.core.Busy(t.Panes())
	}
	for _, d := range u.docs {
		if u.unsaved(d) {
			u.confirm("Quit without saving?", u.core.Short(d.path)+" has changes that are not saved.", "Quit", u.win.Close)
			return
		}
	}
	if n == 0 {
		u.win.Close()
		return
	}
	u.confirm("Quit Termide?", fmt.Sprintf("%s still at work will be stopped. Claude sessions can be resumed at the next start.", count(n, "agent")), "Quit", u.win.Close)
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func openExternal(target string) { _ = exec.Command("open", target).Start() }
