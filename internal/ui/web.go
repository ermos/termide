package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/plugin"
	"github.com/ermos/termide/internal/web"
)

// webView is what the interface keeps of a web window.
type webView struct {
	image   paint.ImageOp
	ready   bool
	area    rect    // of the page
	scale   float32 // pixels of the screen for one of CSS
	address *field  // while it is edited
	answer  *field  // to a question of the page
	asked   *web.Dialog
	console bool
	focused bool
	held    int // mouse buttons
	button  string
	clicks  int
}

// devices are sizes to try a page in.
var devices = []struct {
	name string
	size image.Point
}{{"Phone", image.Pt(390, 844)}, {"Tablet", image.Pt(820, 1180)}}

func (u *UI) webTheme() (dark bool, colors map[string]string) {
	t := u.t
	colors = map[string]string{}
	for name, c := range map[string]rgba{
		"background": t.term, "panel": t.panel, "raised": t.raised, "hover": t.hover, "border": t.border,
		"text": t.text, "dim": t.dim, "faint": t.faint, "accent": t.accent, "on-accent": t.onAccent,
		"attention": t.attention, "failed": t.failed, "done": t.done, "added": t.added,
	} {
		colors[name] = hexOf(c)
	}
	return !t.light(), colors
}

/* Opening */

// openWeb asks what to show in a web window.
func (u *UI) openWeb() {
	u.ask("Address, folder or HTML file to show", u.core.Short(u.core.Root), func(s string) {
		if strings.TrimSpace(s) != "" {
			u.showWeb(s)
		}
	})
}

func (u *UI) showWeb(s string) {
	w, err := u.core.WebTarget(s, u.core.Root)
	if err != nil {
		u.say(err.Error())
		return
	}
	u.input = nil
	u.core.ShowWeb(w, core.Side, core.Rect{})
}

// serveFrom serves the folder of a terminal and shows it.
func (u *UI) serveFrom(p *core.Pane) {
	dir := p.CWD
	if p.Agent != nil && p.Agent.CWD != "" {
		dir = p.Agent.CWD
	}
	u.showWeb(dir)
}

// showPack opens the window of a plugin.
func (u *UI) showPack(p *web.Pack) {
	place := map[string]core.Place{"side": core.Side, "down": core.SplitD, "tab": core.NewTab}[p.Place]
	var r core.Rect
	if place == "" {
		place = core.Floating
		w, h := p.Width, p.Height
		if w <= 0 {
			w = 480
		}
		if h <= 0 {
			h = 560
		}
		size := u.main.Size()
		if size.X > 0 && size.Y > 0 {
			r.W = min(float32(u.dp(float32(w)))/float32(size.X), 0.96)
			r.H = min(float32(u.dp(float32(h)+headHeight))/float32(size.Y), 0.96)
			r.X, r.Y = (1-r.W)/2, (1-r.H)/3
		}
	}
	u.input = nil
	u.core.ShowWeb(core.Target{App: p.ID()}, place, r)
}

/* Drawing */

func (u *UI) drawWeb(p *core.Pane, pv *paneView, body rect, focused bool) {
	w := &pv.web
	if err := u.core.StartPage(p); err != nil {
		u.webMessage(p, body, err.Error(), "")
		return
	}
	page := p.Page
	info := page.Info()
	if w.focused && (!focused || u.input != nil || u.overlay != nil) {
		page.ReleaseAll()
	}
	w.focused = focused && u.input == nil && u.overlay == nil
	if info.Err != "" {
		w.ready = false
		action := "Reload"
		if info.Err == web.ErrNoChrome.Error() {
			action = "Try again"
		}
		u.webMessage(p, body, info.Err, action)
		return
	}
	if w.console {
		h := min(u.dp(190), body.Dy()/2)
		u.drawConsole(p, page, image.Rect(body.Min.X, body.Max.Y-h, body.Max.X, body.Max.Y))
		body.Max.Y -= h
	}

	area, size, scale, mobile := body, image.Point{}, u.scale, false
	for _, d := range devices {
		if d.name == p.Device {
			room := body.Inset(u.dp(10))
			size, mobile = d.size, true
			scale = min(u.scale, float32(room.Dx())/float32(size.X), float32(room.Dy())/float32(size.Y))
			s := image.Pt(int(float32(size.X)*scale), int(float32(size.Y)*scale))
			at := room.Min.Add(room.Size().Sub(s).Div(2))
			area = rect{Min: at, Max: at.Add(s)}
		}
	}
	if !mobile {
		size = image.Pt(int(float32(area.Dx())/scale), int(float32(area.Dy())/scale))
	}
	if scale <= 0 || area.Empty() {
		return
	}
	page.Resize(size, mobile)
	if img := page.Frame(); img != nil {
		w.image, w.ready = paint.NewImageOp(img), true
	}
	w.area, w.scale = area, scale
	if w.ready {
		u.within(area, func() {
			s := scale / web.Scale
			defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(s, s)).Offset(pt(area.Min.X, area.Min.Y))).Push(u.ops).Pop()
			defer clip.Rect{Max: w.image.Size()}.Push(u.ops).Pop()
			w.image.Add(u.ops)
			paint.PaintOp{}.Add(u.ops)
		})
	}
	if mobile {
		u.outline(area.Inset(-1), 0, 1, u.t.border)
	}
	u.webHits(p, w, page, info)
	if info.Files != nil {
		u.chooseFiles(page)
	}
	if info.Dialog != nil {
		u.drawDialog(p, w, page, info.Dialog, area)
	} else {
		w.asked = nil
	}
}

func (u *UI) webMessage(p *core.Pane, body rect, text, action string) {
	u.hit(hit{r: body, id: "web:" + p.ID, press: func(pointer.Event, int) { u.focusPane(p.ID) }})
	x, y := body.Min.X+u.dp(20), body.Min.Y+u.dp(28)
	u.str(x, y, text, 13, sans, u.t.dim, body.Dx()-u.dp(40))
	if action != "" {
		u.button("web-reload:"+p.ID, x, y+u.dp(32), action, true, func() { p.Page.Reload() })
	}
}

func webMods(m key.Modifiers) int {
	out := 0
	for from, to := range map[key.Modifiers]int{key.ModAlt: web.Alt, key.ModCtrl: web.Ctrl, key.ModCommand: web.Meta, key.ModShift: web.Shift} {
		if m.Contain(from) {
			out |= to
		}
	}
	return out
}

var webCursors = map[string]pointer.Cursor{
	"pointer": pointer.CursorPointer, "text": pointer.CursorText, "grab": pointer.CursorGrab, "grabbing": pointer.CursorGrabbing,
	"crosshair": pointer.CursorCrosshair, "not-allowed": pointer.CursorNotAllowed, "none": pointer.CursorNone,
	"col-resize": pointer.CursorColResize, "ew-resize": pointer.CursorColResize, "row-resize": pointer.CursorRowResize, "ns-resize": pointer.CursorRowResize,
}

func (u *UI) webHits(p *core.Pane, w *webView, page *web.Page, info web.Info) {
	send := func(kind string, e pointer.Event) {
		m := web.Mouse{
			Type: kind, Button: w.button, Held: w.held, Clicks: w.clicks, Mods: webMods(e.Modifiers),
			X: float64((e.Position.X - float32(w.area.Min.X)) / w.scale), Y: float64((e.Position.Y - float32(w.area.Min.Y)) / w.scale),
			DX: float64(e.Scroll.X / w.scale), DY: float64(e.Scroll.Y / w.scale),
		}
		page.Mouse(m)
	}
	u.hit(hit{
		r: w.area, id: "web:" + p.ID, cursor: webCursors[info.Cursor],
		press: func(e pointer.Event, clicks int) {
			u.focusPane(p.ID)
			w.held, w.button, w.clicks = 1, "left", clicks
			if e.Buttons.Contain(pointer.ButtonTertiary) {
				w.held, w.button = 4, "middle"
			}
			send("mousePressed", e)
		},
		drag: func(e pointer.Event) { send("mouseMoved", e) },
		release: func(e pointer.Event) {
			w.held = 0
			send("mouseReleased", e)
			w.button = ""
		},
		move:   func(e pointer.Event) { send("mouseMoved", e) },
		scroll: func(e pointer.Event) { send("mouseWheel", e) },
		menu:   func(pointer.Event) { u.focusPane(p.ID); u.menu(u.webMenu(p, info)) },
	})
}

func (u *UI) webMenu(p *core.Pane, info web.Info) []menuItem {
	page, w := p.Page, &u.paneView(p.ID).web
	var items []menuItem
	if link := info.Link; onWeb(link) && p.App == "" {
		items = append(items,
			menuItem{"Open the link next to it", func() { u.showWeb(link) }},
			menuItem{"Copy the link", func() { u.copy(link) }})
	}
	if p.App == "" {
		if info.Back {
			items = append(items, menuItem{"Back\t⌘[", func() { page.Move(-1) }})
		}
		if info.Forward {
			items = append(items, menuItem{"Forward\t⌘]", func() { page.Move(1) }})
		}
	}
	console := "Show the console"
	if w.console {
		console = "Hide the console"
	}
	items = append(items,
		menuItem{"Reload\t⌘R", page.Reload},
		menuItem{"Copy the selection\t⌘C", func() { u.copyFrom(page, nil) }},
		menuItem{console, func() { w.console = !w.console }})
	if p.App != "" {
		return items
	}
	for _, d := range devices {
		if p.Device != d.name {
			items = append(items, menuItem{fmt.Sprintf("%s size, %d × %d", d.name, d.size.X, d.size.Y), func() { p.Device = d.name }})
		}
	}
	if p.Device != "" {
		items = append(items, menuItem{"Fill the window", func() { p.Device = "" }})
	}
	return append(items,
		menuItem{"Copy the address", func() { u.copy(info.URL) }},
		menuItem{"Open in the browser", func() {
			if onWeb(info.URL) {
				openExternal(info.URL)
			}
		}})
}

// drawAddress draws the title of a web window: where it is and how to go elsewhere.
func (u *UI) drawAddress(p *core.Pane, x, right, y int, focused bool) {
	w := &u.paneView(p.ID).web
	var info web.Info
	if p.Page != nil {
		info = p.Page.Info()
	}
	bs := u.dp(22)
	x -= u.dp(4)
	btn := func(name string, k icon, on bool, tip string, run func()) {
		r := image.Rect(x, y-bs/2, x+bs, y+bs/2)
		if on {
			u.iconButton(name+":"+p.ID, k, r, tip, func() { u.focusPane(p.ID); run() })
		} else {
			u.icon(k, r, u.t.hover)
		}
		x += bs
	}
	btn("web-back", iconBack, info.Back, "Back  ⌘[", func() { p.Page.Move(-1) })
	btn("web-forward", iconForward, info.Forward, "Forward  ⌘]", func() { p.Page.Move(1) })
	if info.Loading {
		u.spinner(x+bs/2, y, u.t.dim)
		x += bs
	} else {
		btn("web-again", iconReload, p.Page != nil, "Reload  ⌘R", func() { p.Page.Reload() })
	}
	x += u.dp(6)
	if w.address != nil {
		if u.input != w.address {
			w.address = nil
		} else {
			u.drawField(w.address, image.Rect(x, y-u.dp(8), right, y+u.dp(9)), 12)
			return
		}
	}
	address := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(u.core.Address(p), "https://"), "http://"), "/")
	c := u.t.dim
	if focused {
		c = u.t.text
	}
	from := x
	x = u.str(x, y, address, 12, sansBold, c, max(right-x, 1)) + u.dp(10)
	u.hit(hit{r: image.Rect(from-u.dp(4), y-bs/2, min(x, right), y+bs/2), id: "web-address:" + p.ID, tip: "Go elsewhere  ⌘L", cursor: pointer.CursorText,
		press: func(pointer.Event, int) { u.focusPane(p.ID); u.editAddress(p) }})
	if n := info.Errors; n > 0 {
		label := count(n, "error")
		if end := x + u.width(label, 11.5, sans); end < right {
			u.str(x, y, label, 11.5, sans, u.t.failed, 0)
			u.hit(hit{r: image.Rect(x-u.dp(4), y-bs/2, end+u.dp(4), y+bs/2), id: "web-errors:" + p.ID, tip: "Console", cursor: pointer.CursorPointer,
				press: func(pointer.Event, int) { u.focusPane(p.ID); w.console = !w.console }})
			x = end + u.dp(10)
		}
	}
	detail := info.Title
	if p.Site != "" && (detail == "" || detail[0] == '/') { // the list of a folder
		detail = u.core.Short(p.Site) + strings.TrimSuffix(detail, "/")
	}
	if info.Link != "" && u.hovered("web:"+p.ID) {
		detail = info.Link
	}
	if right-x > u.dp(30) {
		u.str(x, y, detail, 11.5, sans, u.t.faint, right-x)
	}
}

func (u *UI) editAddress(p *core.Pane) {
	w := &u.paneView(p.ID).web
	f := newField("Address, folder or HTML file")
	f.set(u.core.Address(p))
	f.buf.SelectAll()
	f.escape = func() { u.input, w.address = nil, nil }
	f.enter = func(bool) {
		t, err := u.core.WebTarget(f.text(), u.core.Root)
		if err != nil {
			u.say(err.Error())
			return
		}
		f.escape()
		u.core.GoWeb(p, t)
	}
	u.input, w.address = f, f
}

func (u *UI) drawConsole(p *core.Pane, page *web.Page, r rect) {
	u.fill(r, u.t.panel)
	u.fill(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+u.dp(1)), u.t.border)
	logs := page.Logs()
	id := "web-console:" + p.ID
	if len(logs) == 0 {
		u.str(r.Min.X+u.dp(12), r.Min.Y+u.dp(18), "The console is empty", 12, sans, u.t.faint, 0)
	}
	list := r.Inset(u.dp(6))
	u.scrolled(id, list, func(y int) int {
		for _, l := range logs {
			c := u.t.dim
			switch l.Level {
			case "error", "assert":
				c = u.t.failed
			case "warning":
				c = u.t.attention
			}
			y = u.para(list.Min.X+u.dp(6), y+u.dp(3), list.Dx()-u.dp(20), l.Text, 12, sans, c, 12)
		}
		return y
	})
	bs := u.dp(22)
	u.iconButton("web-console-close:"+p.ID, iconClose, image.Rect(r.Max.X-bs-u.dp(6), r.Min.Y+u.dp(5), r.Max.X-u.dp(6), r.Min.Y+u.dp(5)+bs), "Hide the console", func() { u.paneView(p.ID).web.console = false })
}

/* Questions of pages */

func (u *UI) drawDialog(p *core.Pane, w *webView, page *web.Page, d *web.Dialog, area rect) {
	if w.asked != d {
		w.asked, w.answer = d, nil
		if d.Type == "prompt" {
			w.answer = newField("")
			w.answer.set(d.Default)
			w.answer.buf.SelectAll()
			w.answer.enter = func(bool) { u.reply(p, true) }
			w.answer.escape = func() { u.reply(p, false) }
			if u.core.FocusedPane() == p {
				u.input = w.answer
			}
		}
	}
	u.fill(area, rgba{A: 120})
	u.hit(hit{r: area, id: "web-dialog:" + p.ID, press: func(pointer.Event, int) {
		if u.focusPane(p.ID); w.answer != nil {
			u.input = w.answer
		}
	}, scroll: func(pointer.Event) {}})
	text := d.Message
	if d.Type == "beforeunload" {
		text = "Leave this page? What you changed may not be saved."
	}
	width := min(u.dp(360), area.Dx()-u.dp(24))
	x, y := area.Min.X+(area.Dx()-width)/2, area.Min.Y+max(u.dp(12), area.Dy()/6)
	height := u.dp(74) + min(len(u.wrap(text, 13, sans, width-u.dp(32))), 12)*u.dp(13*1.45)
	if w.answer != nil {
		height += u.dp(42)
	}
	r := image.Rect(x, y, x+width, y+height)
	u.shadow(r, 10)
	u.round(r, 10, u.t.panel)
	u.outline(r, 10, 1, u.t.hover)
	y = u.para(x+u.dp(16), y+u.dp(14), width-u.dp(32), text, 13, sans, u.t.text, 12)
	if w.answer != nil {
		y += u.dp(8)
		u.hit(hit{r: image.Rect(x+u.dp(16), y, r.Max.X-u.dp(16), y+u.dp(32)), id: "web-answer:" + p.ID, press: func(pointer.Event, int) { u.focusPane(p.ID); u.input = w.answer }})
		u.box(w.answer, image.Rect(x+u.dp(16), y, r.Max.X-u.dp(16), y+u.dp(32)), 12.5)
	}
	by := r.Max.Y - u.dp(24)
	right := r.Max.X - u.dp(16) - u.buttonWidth("OK")
	u.button("web-ok:"+p.ID, right, by, "OK", true, func() { u.reply(p, true) })
	if d.Type != "alert" {
		u.button("web-cancel:"+p.ID, right-u.dp(8)-u.buttonWidth("Cancel"), by, "Cancel", false, func() { u.reply(p, false) })
	}
}

// reply answers the question of a page.
func (u *UI) reply(p *core.Pane, ok bool) {
	w := &u.paneView(p.ID).web
	text := ""
	if w.answer != nil {
		text = w.answer.text()
		if u.input == w.answer {
			u.input = nil
		}
	}
	w.asked, w.answer = nil, nil
	p.Page.Answer(ok, text)
}

// pickFiles asks for files with the panel of the system. It is changed by tests.
var pickFiles = func(many bool) []string {
	script := `POSIX path of (choose file)`
	if many {
		script = `set out to ""
repeat with f in (choose file with multiple selections allowed)
set out to out & POSIX path of f & linefeed
end repeat
out`
	}
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return nil // nothing was chosen
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' })
}

func (u *UI) chooseFiles(page *web.Page) {
	give, many := page.Choose()
	if give == nil {
		return
	}
	u.async(func() func() {
		give(pickFiles(many))
		return func() {}
	})
}

/* Keyboard */

// webKey handles the shortcuts of web windows, before those of Termide.
func (u *UI) webKey(chord string) bool {
	p := u.core.FocusedPane()
	if p == nil || p.Kind != core.Web || p.Page == nil {
		return false
	}
	switch chord {
	case "cmd+r":
		p.Page.Reload()
		return true
	case "cmd+l", "cmd+[", "cmd+]":
		if p.App != "" {
			return false
		}
		switch chord {
		case "cmd+l":
			u.editAddress(p)
		case "cmd+[":
			p.Page.Move(-1)
		default:
			p.Page.Move(1)
		}
		return true
	}
	return false
}

// webPress gives a key to a page. Text comes on its own, see webText.
func (u *UI) webPress(p *core.Pane, e key.Event, chord string) {
	page := p.Page
	if page == nil {
		return
	}
	name := webName(e)
	if d := page.Info().Dialog; d != nil {
		switch name {
		case "enter":
			u.reply(p, true)
		case "escape":
			u.reply(p, false)
		}
		return
	}
	command := e.Modifiers.Contain(key.ModCommand) || e.Modifiers.Contain(key.ModCtrl)
	if !command && (name == "space" || utf8.RuneCountInString(name) == 1) {
		return
	}
	press := func() {
		page.Press(web.Key{Name: name, Mods: webMods(e.Modifiers)}, chord)
		if command {
			page.Release(name) // macOS does not tell when these are released
		}
	}
	switch chord {
	case "cmd+v":
		u.paste()
	case "cmd+c", "cmd+x":
		u.copyFrom(page, press)
	default:
		press()
	}
}

func webName(e key.Event) string {
	e.Modifiers = 0
	return chordOf(e)
}

// webText gives typed text to a page: as keys, that scripts can follow, unless it is
// longer than one.
func (u *UI) webText(p *core.Pane, s string, pasted bool) {
	if p.Page == nil || p.Page.Info().Dialog != nil {
		return
	}
	if pasted || utf8.RuneCountInString(s) != 1 {
		p.Page.Type(s)
		return
	}
	name := strings.ToLower(s)
	if s == " " {
		name = "space"
	}
	p.Page.Press(web.Key{Name: name, Text: s, Mods: webMods(u.mods) &^ (web.Ctrl | web.Meta | web.Alt)}, "")
}

// webRelease lets a key go. One that wrote another character, with Shift for
// example, is not known by its name.
func (u *UI) webRelease(e key.Event) {
	if p := u.core.FocusedPane(); p != nil && p.Kind == core.Web && p.Page != nil {
		if !p.Page.Release(webName(e)) {
			p.Page.ReleaseAll()
		}
	}
}

// copyFrom puts the selection of a page in the clipboard, then runs next.
func (u *UI) copyFrom(page *web.Page, next func()) {
	u.async(func() func() {
		s := page.Selection()
		if next != nil {
			next()
		}
		return func() {
			if s != "" {
				u.copied = s
			}
		}
	})
}

/* Plugins made of web files */

func (h pluginHost) Show(p *web.Pack) { h.u.showPack(p) }

func (h pluginHost) Tell(pack *web.Pack, event string, fields map[string]any) {
	for _, p := range h.u.core.Panes {
		if p.Page != nil && p.Pack == pack {
			p.Page.Emit(event, fields)
		}
	}
}

// needs tells which permission each function of plugins takes. Those that are not
// there do not exist.
var needs = map[string]string{
	"say": "", "notify": "", "status": "", "copy": "", "close": "",
	"root": "windows", "windows": "windows", "focused": "windows", "output": "windows", "open": "windows",
	"run": "run", "send": "run", "exec": "run",
}

// packCall runs a function that a plugin calls. It takes the lock.
func (u *UI) packCall(p *core.Pane, method string, raw json.RawMessage) (any, error) {
	var args []json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	arg := func(i int, to any) error {
		if i >= len(args) || string(args[i]) == "null" {
			return nil
		}
		if err := json.Unmarshal(args[i], to); err != nil {
			return fmt.Errorf("argument %d of %s has the wrong type", i+1, method)
		}
		return nil
	}
	u.core.Lock()
	unlock := func() { u.core.Unlock(); u.redraw() }
	pack := p.Pack
	if pack == nil || u.core.Panes[p.ID] != p || u.plugins.Pack(p.App) != pack {
		unlock()
		return nil, errors.New("this plugin is not running anymore")
	}
	need, known := needs[method]
	if !known || need != "" && !pack.Can(need) {
		unlock()
		if !known {
			return nil, fmt.Errorf("there is no function %s", method)
		}
		return nil, fmt.Errorf("%s needs the permission %q in %s", method, need, web.ManifestFile)
	}
	h := pluginHost{u}
	if method == "exec" { // it waits for the program
		dir := h.Root()
		unlock()
		var argv []string
		if err := arg(0, &argv); err != nil {
			var line string
			if err := arg(0, &line); err != nil {
				return nil, err
			}
			argv = []string{"/bin/sh", "-c", line}
		}
		if len(argv) == 0 {
			return nil, errors.New("there is nothing to run")
		}
		return plugin.Exec(dir, argv), nil
	}
	defer unlock()
	var text, more string
	switch method {
	case "say", "notify", "status", "copy", "open", "output", "send", "run":
		if err := arg(0, &text); err != nil {
			return nil, err
		}
	}
	switch method {
	case "say":
		h.Say(pack.Name + ": " + text)
	case "notify":
		go u.core.Notify(pack.Name, text)
	case "status":
		u.plugins.SetStatus(pack, text)
	case "copy":
		h.Copy(text)
	case "close":
		if t := u.core.TabOf(p.ID); !t.Fixed(p.ID) || !u.core.Refuse(t) {
			u.core.Close(p.ID)
		}
	case "root":
		return h.Root(), nil
	case "windows":
		return append([]plugin.Window{}, h.Windows()...), nil
	case "focused":
		if w, ok := h.Focused(); ok {
			return w, nil
		}
	case "open":
		line := 0
		if err := arg(1, &line); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(text) {
			text = filepath.Join(h.Root(), text)
		}
		h.Open(text, line)
	case "output":
		lines := 100
		if err := arg(1, &lines); err != nil {
			return nil, err
		}
		return h.Output(text, min(max(lines, 1), 5000))
	case "send":
		if err := arg(1, &more); err != nil {
			return nil, err
		}
		return nil, h.Send(text, more)
	case "run":
		o := plugin.RunOptions{}
		if err := arg(1, &o); err != nil {
			return nil, err
		}
		o.Command = text
		return h.Run(o)
	}
	return nil, nil
}

// installPack asks to add a plugin, from its folder or its file.
func (u *UI) installPack(path string) {
	pack, err := web.OpenPack(path)
	if err != nil {
		u.say(filepath.Base(path) + ": " + err.Error())
		return
	}
	m := pack.Manifest
	pack.Close()
	dir := u.core.Store.PluginsDir()
	if filepath.Dir(path) == dir {
		if on := u.plugins.Pack(m.ID()); on != nil {
			u.showPack(on)
		}
		return
	}
	title, action := "Install "+m.Name+"?", "Install"
	old := ""
	for _, g := range u.plugins.Plugins {
		if g.Pack != nil && g.Pack.ID() == m.ID() {
			title, action, old = "Replace "+m.Name+"?", "Replace", g.Path
		}
	}
	if info, err := os.Stat(old); err == nil && info.IsDir() {
		u.say(m.Name + " is already a folder in " + u.core.Short(dir))
		return
	}
	body := m.Asks()
	if body == "" {
		body = "It has no access to your terminals, your files or the network."
	}
	u.confirm(title, strings.TrimSpace(m.Description+" "+body), action, func() {
		u.async(func() func() {
			err := os.MkdirAll(dir, 0o700)
			if err == nil {
				err = web.Install(path, dir)
			}
			return func() {
				if err != nil {
					u.say(err.Error())
					return
				}
				if old != "" && old != filepath.Join(dir, m.ID()+web.PackExt) {
					_ = files.Trash(old)
				}
				u.plugins.Refresh(u.plugins.Fingerprint())
				if on := u.plugins.Pack(m.ID()); on != nil {
					u.showPack(on)
				}
			}
		})
	})
}

func (u *UI) packFolder(dir string) {
	u.async(func() func() {
		path, err := web.Build(dir, filepath.Dir(dir))
		return func() {
			if err != nil {
				u.say(err.Error())
				return
			}
			u.stale.Store(true)
			u.say("Made " + u.core.Short(path))
		}
	})
}

// newWebPlugin starts a plugin made of web files.
func (u *UI) newWebPlugin() {
	u.ask("Name of the plugin", "", func(s string) {
		m := web.Manifest{Name: strings.TrimSpace(s), Width: 420, Height: 320, Permissions: []string{}}
		if m.ID() == "" {
			return
		}
		dir := filepath.Join(u.core.Store.PluginsDir(), m.ID())
		if _, err := os.Stat(dir); err == nil {
			u.say(m.ID() + " is already there")
			return
		}
		if err := web.Create(dir, m); err != nil {
			u.say(err.Error())
			return
		}
		u.plugins.Refresh(u.plugins.Fingerprint())
		if on := u.plugins.Pack(m.ID()); on != nil {
			u.showPack(on)
		}
		u.openFile(filepath.Join(dir, "index.html"), 0)
	})
}
