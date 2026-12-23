package ui

import (
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/config"
	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/plugin"
	"github.com/ermos/termide/internal/web"
)

// settings is the window of the settings. Every change is applied and saved at once.
type settings struct {
	section int
	sel     int  // row chosen with the keyboard, or -1
	follow  bool // scroll to it
	find    *field

	input *field // that replaces the value of a row
	at    string // the row
	then  func(string) error

	recording, wanted string // the row waiting for a shortcut, and one that is taken
	failed, why       string // the row whose last change was refused
}

// setting is a row. Everything it does with the mouse can be done with the keyboard.
type setting struct {
	head, id, title, note string
	run                   func()      // Enter or a click
	step                  func(n int) // the left and right arrows
	draw                  func(right, y int) int
	tall                  int // for a row that draws itself
	body                  func(r rect)
}

type settingsPage struct {
	title, about string
	rows         func(s *settings, u *UI) []setting
}

var settingsPages []settingsPage

func init() {
	settingsPages = []settingsPage{
		{"Appearance", "", (*settings).appearance},
		{"Colors", "They replace those of the theme.", (*settings).colors},
		{"Terminal", "Terminals that are already open keep their shell and history size.", (*settings).terminal},
		{"Agents", "", (*settings).agents},
		{"Shortcuts", "", (*settings).shortcuts},
		{"Plugins", "Lua files and web pages of ~/.termide/plugins, loaded again when they change.", (*settings).plugins},
		{"Project", "Settings that a project shares with everyone who opens it.", (*settings).project},
	}
}

func (u *UI) openSettings(page string) {
	s := &settings{sel: -1, find: newField("Find a command or a shortcut")}
	s.find.change = func() { s.sel = -1; u.scrolls["settings"] = 0 }
	s.section = slices.IndexFunc(settingsPages, func(p settingsPage) bool { return p.title == page })
	u.scrolls["settings"] = 0
	if u.families == nil {
		u.async(func() func() {
			list := installedFonts()
			return func() { u.families = list }
		})
	}
	u.toggle(s)
}

// configure changes the settings, shows the result and saves it.
func (u *UI) configure(change func(*config.Config)) {
	if err := u.core.Configure(change); err != nil {
		u.say("Settings not saved, config.json has a problem: " + err.Error())
		return
	}
	_ = u.applyConfig() // it says what is wrong
	u.stale.Store(true)
}

/* Keyboard */

func (s *settings) field() *field {
	switch {
	case s.recording != "":
		return nil
	case s.input != nil:
		return s.input
	case settingsPages[s.section].title == "Shortcuts":
		return s.find
	}
	return nil
}

func (s *settings) focus(f *field) {
	if f == s.find {
		s.input, s.recording = nil, ""
	}
}

func (s *settings) show(u *UI, section int) {
	s.commit(u)
	s.section, s.sel, s.recording, s.failed = section, -1, "", ""
	u.scrolls["settings"] = 0
}

func (s *settings) key(u *UI, chord string) bool {
	if s.recording != "" {
		s.record(u, chord)
		return true
	}
	if s.input != nil {
		switch chord {
		case "enter":
			s.commit(u)
		case "escape":
			s.input, s.failed = nil, ""
		default:
			return false
		}
		return true
	}
	rows := settingsPages[s.section].rows(s, u)
	n := len(settingsPages)
	switch chord {
	case "tab", "ctrl+tab":
		s.show(u, (s.section+1)%n)
	case "shift+tab", "ctrl+shift+tab":
		s.show(u, (s.section+n-1)%n)
	case "down":
		s.sel, s.follow = min(s.sel+1, len(rows)-1), true
	case "up":
		s.sel, s.follow = max(s.sel-1, 0), true
	case "enter", "left", "right":
		if s.sel < 0 || s.sel >= len(rows) {
			return chord == "enter"
		}
		if row := rows[s.sel]; chord == "enter" && row.run != nil {
			row.run()
		} else if chord == "left" && row.step != nil {
			row.step(-1)
		} else if chord == "right" && row.step != nil {
			row.step(1)
		} else {
			return chord == "enter"
		}
	case "escape":
		if s.field() == nil || s.find.text() == "" {
			return false
		}
		s.find.set("")
		s.find.change()
	default:
		return false
	}
	return true
}

// edit lets the user type the value of a row. then refuses it with an error.
func (s *settings) edit(u *UI, id, value string, then func(string) error) {
	s.commit(u)
	s.input, s.at, s.then, s.failed, s.recording = newField(""), id, then, "", ""
	s.input.set(value)
	s.input.buf.SelectAll()
}

func (s *settings) commit(u *UI) {
	if s.input == nil {
		return
	}
	if err := s.then(strings.TrimSpace(s.input.text())); err != nil {
		s.failed, s.why = s.at, err.Error()
		return
	}
	s.input, s.failed = nil, ""
}

/* Rows */

func (s *settings) toggle(u *UI, id, title, note string, on bool, set func(c *config.Config, on bool)) setting {
	flip := func() { u.configure(func(c *config.Config) { set(c, !on) }) }
	return setting{id: id, title: title, note: note, run: flip, step: func(int) { flip() }, draw: func(right, y int) int {
		return u.toggleSwitch(right, y, on)
	}}
}

func (u *UI) toggleSwitch(right, y int, on bool) int {
	r := image.Rect(right-u.dp(32), y-u.dp(9), right, y+u.dp(9))
	bg, knob, x := u.t.hover, u.t.dim, r.Min.X+u.dp(9)
	if on {
		bg, knob, x = u.t.accent, u.t.onAccent, r.Max.X-u.dp(9)
	}
	u.round(r, 9, bg)
	u.dot(x, y, 12, knob)
	return r.Min.X
}

// among offers the values of a list, one at a time.
func among[T comparable](u *UI, id, title, note string, list []T, now T, name func(T) string, set func(c *config.Config, v T)) setting {
	step := func(n int) {
		at := slices.Index(list, now)
		if at < 0 {
			at = 0
		} else {
			at = min(max(at+n, 0), len(list)-1)
		}
		if at < len(list) && list[at] != now {
			u.configure(func(c *config.Config) { set(c, list[at]) })
		}
	}
	return setting{id: id, title: title, note: note, step: step, draw: func(right, y int) int {
		b := u.dp(11)
		u.iconButton("set-next:"+id, iconChevron, image.Rect(right-2*b, y-b, right, y+b), "", func() { step(1) })
		right -= 2*b + u.dp(4)
		label := name(now)
		w := u.width(label, 13, sans)
		u.str(right-w, y, label, 13, sans, u.t.text, 0)
		right -= w + u.dp(4)
		u.iconButton("set-prev:"+id, iconBack, image.Rect(right-2*b, y-b, right, y+b), "", func() { step(-1) })
		return right - 2*b
	}}
}

// value shows a text that can be typed.
func (s *settings) value(u *UI, id, title, note, now, shown string, then func(string) error) setting {
	edit := func() { s.edit(u, id, now, then) }
	return setting{id: id, title: title, note: note, run: edit, draw: func(right, y int) int {
		if s.input != nil && s.at == id {
			return s.box(u, right, y, 300)
		}
		w := min(u.width(shown, 13, sans), u.dp(320))
		u.str(right-w, y, shown, 13, sans, u.t.dim, w)
		return right - w
	}}
}

func (s *settings) box(u *UI, right, y, width int) int {
	x := right - u.dp(float32(width))
	u.box(s.input, image.Rect(x, y-u.dp(15), right, y+u.dp(15)), 12.5)
	return x
}

func (s *settings) smallButton(u *UI, right, y int, id, label string, run func()) int {
	x := right - u.buttonWidth(label)
	u.button(id, x, y, label, false, run)
	return x - u.dp(6)
}

/* Pages */

func (s *settings) appearance(u *UI) []setting {
	c := &u.core.Config
	at := max(0, slices.IndexFunc(presets, func(p preset) bool { return p.name == c.Theme }))
	pick := func(i int) {
		if i = min(max(i, 0), len(presets)-1); i != at {
			u.configure(func(c *config.Config) { c.Theme = presets[i].name })
		}
	}
	const perRow, tileH = 4, 104
	rows := []setting{{
		head: "Theme", id: "theme", step: func(n int) { pick(at + n) }, tall: (len(presets)+perRow-1)/perRow*tileH + 4,
		body: func(r rect) {
			gap := u.dp(10)
			w := (r.Dx() - (perRow-1)*gap) / perRow
			for i, p := range presets {
				x, y := r.Min.X+i%perRow*(w+gap), r.Min.Y+i/perRow*u.dp(tileH)
				u.themeTile(p, image.Rect(x, y, x+w, y+u.dp(tileH)-gap), i == at, func() { pick(i) })
			}
		},
	}}
	font := func(c *config.Config, v string) { c.FontFamily = v }
	list := u.families
	if !slices.Contains(list, c.FontFamily) {
		list = append([]string{c.FontFamily}, list...)
	}
	family := among(u, "font", "Font", "", list, c.FontFamily, func(v string) string { return v }, font)
	family.head = "Text"
	family.note = "Press Enter or click to type the name of another one."
	family.run = func() {
		s.edit(u, "font", c.FontFamily, func(v string) error {
			if v == "" {
				v = "Menlo"
			}
			if v != "Menlo" {
				if fm := u.f.scan(); fm == nil {
					return fmt.Errorf("the installed fonts cannot be listed")
				} else if _, ok := fm.FindSystemFont(v); !ok {
					return fmt.Errorf("%s is not installed", v)
				}
			}
			u.configure(func(c *config.Config) { font(c, v) })
			return nil
		})
	}
	choose := family.draw
	family.draw = func(right, y int) int {
		if s.input != nil && s.at == "font" {
			return s.box(u, right, y, 240)
		}
		return choose(right, y)
	}
	var sizes []int
	for n := 8; n <= 40; n++ {
		sizes = append(sizes, n)
	}
	return append(rows, family,
		among(u, "font-size", "Font size", u.keysNow("cmd+=")+" and "+u.keysNow("cmd+-")+" change it until the next start.", sizes, c.FontSize, itoa, func(c *config.Config, v int) { c.FontSize = v }),
		s.toggle(u, "web-images", "Images of the web in Markdown", "Their servers can tell when you open the file.", c.WebImages, func(c *config.Config, on bool) { c.WebImages = on }),
	)
}

// themeTile shows a theme as a small terminal.
func (u *UI) themeTile(p preset, r rect, on bool, pick func()) {
	id := "theme:" + p.name
	pic := image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Max.Y-u.dp(24))
	u.round(pic, 7, p.bg)
	in := pic.Inset(u.dp(6))
	u.round(in, 4, p.term)
	x, y := in.Min.X+u.dp(8), in.Min.Y+u.dp(13)
	next := u.str(x, y, "❯ ", 10.5, monoBold, p.added, 0)
	next = u.str(next, y, "git ", 10.5, mono, p.text, 0)
	u.str(next, y, "diff", 10.5, mono, p.fn, 0)
	for i, c := range p.ansi[1:7] {
		a := x + i*u.dp(13)
		u.round(image.Rect(a, y+u.dp(15), a+u.dp(10), y+u.dp(25)), 2, c)
	}
	c, edge, width := u.t.dim, u.t.hover, float32(1)
	if on {
		c, edge, width = u.t.text, u.t.accent, 2
	} else if u.hovered(id) {
		c, edge = u.t.text, u.t.faint
	}
	u.outline(pic, 7, width, edge)
	u.str(r.Min.X+u.dp(2), r.Max.Y-u.dp(10), p.title, 12, sans, c, r.Dx())
	u.hit(hit{r: r, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { pick() }})
}

func (s *settings) colors(u *UI) []setting {
	base := presetOf(u.core.Config.Theme)
	var rows []setting
	for i, k := range colorNames {
		id := "color:" + k.name
		now := *k.of(u.t)
		_, own := u.core.Config.Colors[k.name]
		set := func(v string) {
			u.configure(func(c *config.Config) {
				c.Colors = maps.Clone(c.Colors)
				if v == "" {
					delete(c.Colors, k.name)
					return
				}
				if c.Colors == nil {
					c.Colors = map[string]string{}
				}
				c.Colors[k.name] = v
			})
		}
		row := s.value(u, id, k.title, "", hexOf(now), hexOf(now), func(v string) error {
			c, ok := parseColor(v)
			switch {
			case v == "":
				set("")
			case !ok:
				return fmt.Errorf("%q is not a color, write it like #1a2b3c", v)
			case c != now:
				set(hexOf(c))
			}
			return nil
		})
		switch i {
		case 0:
			row.head = "Interface"
		case 8:
			row.head = "Terminal"
		}
		show := row.draw
		row.draw = func(right, y int) int {
			b := u.dp(9)
			chip, c := image.Rect(right-2*b, y-b, right, y+b), now
			if s.input != nil && s.at == id {
				if v, ok := parseColor(s.input.text()); ok {
					c = v // as it is typed
				}
			}
			u.round(chip, 5, c)
			u.outline(chip, 5, 1, u.t.faint)
			x := show(chip.Min.X-u.dp(10), y)
			if own && (s.input == nil || s.at != id) {
				x = s.smallButton(u, x-u.dp(10), y, "reset:"+id, "Reset", func() { set("") })
			}
			return x
		}
		rows = append(rows, row)
	}
	if len(u.core.Config.Colors) > 0 {
		rows = append(rows, setting{id: "colors-reset", title: "Use every color of " + base.title, run: func() {
			u.configure(func(c *config.Config) { c.Colors = nil })
		}})
	}
	return rows
}

func (s *settings) terminal(u *UI) []setting {
	c := &u.core.Config
	shell := c.Shell
	if shell == "" {
		shell = "Default (" + filepath.Base(os.Getenv("SHELL")) + ")"
	}
	return []setting{
		s.value(u, "shell", "Shell", "Its full path. Leave it empty for that of your account.", c.Shell, shell, func(v string) error {
			if v != "" {
				if info, err := os.Stat(v); err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
					return fmt.Errorf("%s is not a program", v)
				}
			}
			u.configure(func(c *config.Config) { c.Shell = v })
			return nil
		}),
		among(u, "scrollback", "Lines of history", "", []int{1000, 5000, 10_000, 25_000, 50_000, 100_000}, c.Scrollback, itoa, func(c *config.Config, v int) { c.Scrollback = v }),
		s.toggle(u, "option", "Option key as Meta", "For the shortcuts of Emacs and shells. It no longer types accents and symbols.", c.OptionAsMeta, func(c *config.Config, on bool) { c.OptionAsMeta = on }),
		s.toggle(u, "restore", "Keep the text of terminals", "Their last 2000 lines come back at the next start. Turning it off deletes them.", c.RestoreOutput, func(c *config.Config, on bool) { c.RestoreOutput = on }),
	}
}

func (s *settings) agents(u *UI) []setting {
	c := &u.core.Config
	rows := []setting{
		s.toggle(u, "notifications", "Notifications", "When an agent needs you or a program asks for it.", c.Notifications, func(c *config.Config, on bool) { c.Notifications = on }),
		s.toggle(u, "resume", "Resume sessions at the start", "Otherwise the command is typed and waits for Enter.", c.ResumeAgents, func(c *config.Config, on bool) { c.ResumeAgents = on }),
	}
	for i, a := range c.Agents {
		id := fmt.Sprintf("agent:%d", i)
		change := func(fn func(list []config.Profile) []config.Profile) {
			u.configure(func(c *config.Config) {
				if i < len(c.Agents) && c.Agents[i] == a { // or the file was changed elsewhere
					c.Agents = fn(slices.Clone(c.Agents))
				}
			})
		}
		rename := func() {
			s.edit(u, id, a.Name, func(v string) error {
				if v == "" {
					return fmt.Errorf("give it a name")
				}
				change(func(list []config.Profile) []config.Profile { list[i].Name = v; return list })
				return nil
			})
		}
		row := s.value(u, id, a.Name, "", a.Command, a.Command, func(v string) error {
			if v == "" {
				return fmt.Errorf("give the command that starts it")
			}
			change(func(list []config.Profile) []config.Profile { list[i].Command = v; return list })
			return nil
		})
		if i == 0 {
			row.head = "Offered by “New agent”"
		}
		show := row.draw
		row.draw = func(right, y int) int {
			if s.input != nil && s.at == id {
				return s.box(u, right, y, 400)
			}
			b := u.dp(10)
			u.iconButton("remove:"+id, iconClose, image.Rect(right-2*b, y-b, right, y+b), "Remove", func() {
				change(func(list []config.Profile) []config.Profile { return slices.Delete(list, i, i+1) })
			})
			return show(s.smallButton(u, right-2*b-u.dp(6), y, "rename:"+id, "Rename", rename)-u.dp(8), y)
		}
		rows = append(rows, row)
	}
	return append(rows, setting{id: "agent-add", title: "Add an agent", run: func() {
		n := len(u.core.Config.Agents)
		u.configure(func(c *config.Config) {
			c.Agents = append(slices.Clone(c.Agents), config.Profile{Name: "New agent", Command: "claude"})
		})
		if len(u.core.Config.Agents) != n+1 {
			return
		}
		for i, row := range s.agents(u) {
			if row.id == fmt.Sprintf("agent:%d", n) {
				s.sel, s.follow = i, true
				row.run()
			}
		}
	}})
}

/* Shortcuts */

// bindings lists all that can have a shortcut.
func (u *UI) bindings() []paletteItem {
	var out []paletteItem
	for _, c := range commands {
		out = append(out, paletteItem{id: c.id(), title: c.title, def: c.keys, keys: u.bound(c.id(), c.keys)})
	}
	return append(out, u.extra()...)
}

func (s *settings) shortcuts(u *UI) []setting {
	var rows []setting
	q := strings.ToLower(s.find.text())
	for _, it := range u.bindings() {
		keys := pretty(it.keys)
		if q != "" && !strings.Contains(strings.ToLower(it.title+"\n"+it.detail+"\n"+keys+"\n"+it.keys), q) {
			continue
		}
		record := func() {
			s.commit(u)
			s.input = nil
			s.recording, s.wanted, s.failed = it.id, "", ""
		}
		_, own := u.core.Config.Keys[it.id]
		rows = append(rows, setting{id: it.id, title: it.title, run: record, draw: func(right, y int) int {
			label, c, size := keys, u.t.text, float32(12.5)
			if s.recording == it.id {
				label, c, size = "Press the keys", u.t.accent, 12
			} else if label == "" {
				label, c = "none", u.t.faint
			}
			w := max(u.width(label, size, sans)+u.dp(18), u.dp(44))
			r := image.Rect(right-w, y-u.dp(12), right, y+u.dp(12))
			u.round(r, 6, u.t.raised)
			if s.recording == it.id {
				u.outline(r, 6, 1, u.t.accent)
			}
			u.str(r.Min.X+(w-u.width(label, size, sans))/2, y, label, size, sans, c, 0)
			x := r.Min.X - u.dp(10)
			if s.recording == it.id {
				hint := "⌫ for none, Esc to keep"
				x -= u.width(hint, 12, sans)
				u.str(x, y, hint, 12, sans, u.t.faint, 0)
			} else if own {
				x = s.smallButton(u, x, y, "reset:"+it.id, "Reset", func() { s.resetKeys(u, it) })
			}
			if it.detail != "" {
				x -= u.width(it.detail, 12, sans) + u.dp(4)
				u.str(x, y, it.detail, 12, sans, u.t.faint, 0)
			}
			return x
		}})
	}
	if len(u.core.Config.Keys) > 0 && q == "" {
		rows = append(rows, setting{id: "keys-reset", title: "Reset every shortcut", run: func() {
			u.confirm("Reset every shortcut?", "Those you chose are replaced by those of Termide.", "Reset", func() {
				u.configure(func(c *config.Config) { c.Keys = nil })
				u.openSettings("Shortcuts")
			})
		}})
	}
	return rows
}

func (u *UI) setKeys(change func(m map[string]string)) {
	u.configure(func(c *config.Config) {
		m := maps.Clone(c.Keys)
		if m == nil {
			m = map[string]string{}
		}
		change(m)
		c.Keys = m
	})
}

// user returns what else uses a shortcut.
func (u *UI) user(chord, but string) *paletteItem {
	for _, it := range u.bindings() {
		if it.id != but && it.keys != "" && (it.keys == chord || it.keys == alias[chord]) {
			return &it
		}
	}
	return nil
}

func (s *settings) resetKeys(u *UI, it paletteItem) {
	if o := u.user(it.def, it.id); it.def != "" && o != nil {
		s.failed, s.why = it.id, pretty(it.def)+" is now used by “"+o.title+"”. Change that one first."
		return
	}
	s.failed = ""
	u.setKeys(func(m map[string]string) { delete(m, it.id) })
}

// reserved tells why a shortcut cannot be given to a command, if so.
func reserved(chord string) string {
	k, err := core.Chord(chord)
	if err != nil || k != chord {
		return "Use Ctrl or Cmd with another key."
	}
	if rest, ok := strings.CutPrefix(chord, "ctrl+"); ok && len([]rune(rest)) == 1 {
		return pretty(chord) + " belongs to the programs of terminals."
	}
	if rest, ok := strings.CutPrefix(chord, "cmd+"); ok {
		if slices.Contains([]string{"c", "v", "x", "a", "z", "shift+z"}, rest) {
			return pretty(chord) + " is needed to edit text."
		}
		if n, err := strconv.Atoi(rest); err == nil && n > 0 || slices.ContainsFunc(digitRow, func(r rune) bool { return rest == string(r) }) {
			return pretty(chord) + " goes to a tab."
		}
	}
	if chord == "shift+cmd+z" {
		return pretty(chord) + " is needed to edit text."
	}
	return ""
}

func (s *settings) record(u *UI, chord string) {
	id := s.recording
	switch chord {
	case "escape":
		s.recording, s.failed = "", ""
		return
	case "backspace", "delete":
		chord = ""
	default:
		if why := reserved(chord); why != "" {
			s.failed, s.why = id, why
			return
		}
	}
	other := u.user(chord, id)
	if other != nil && s.wanted != chord {
		s.wanted, s.failed, s.why = chord, id, pretty(chord)+" is used by “"+other.title+"”. Press it again to take it."
		return
	}
	s.recording, s.failed, s.wanted = "", "", ""
	u.setKeys(func(m map[string]string) {
		if other != nil {
			m[other.id] = ""
		}
		m[id] = chord
		for _, it := range u.bindings() {
			if it.id == id && it.def == chord {
				delete(m, id)
			}
		}
	})
}

/* Plugins and project */

func (s *settings) plugins(u *UI) []setting {
	var rows []setting
	for _, g := range u.plugins.Plugins {
		var names []string
		for _, k := range u.plugins.Commands() {
			if k.Plugin == g.Name {
				names = append(names, k.Name)
			}
		}
		note := strings.Join(names, ", ")
		switch {
		case g.Off:
			note = "Off"
		case g.Err != nil:
			note, _, _ = strings.Cut(g.Err.Error(), "\n")
		case g.Pack != nil:
			if note = strings.TrimSpace(g.Pack.Description + " " + g.Pack.Asks()); note == "" {
				note = "Web page, without access to your terminals"
			}
		case note == "":
			note = "No command"
		}
		label, open := "Edit", func() { u.closeOverlay(); u.openFile(g.Path, 0) }
		if info, err := os.Stat(g.Path); err == nil && info.IsDir() {
			open = func() { u.closeOverlay(); u.openFile(filepath.Join(g.Path, web.ManifestFile), 0) }
		} else if filepath.Ext(g.Path) == web.PackExt {
			label, open = "Show", func() { reveal(g.Path) }
		}
		flip := func() { s.flipPlugin(u, g) }
		rows = append(rows, setting{id: "plugin:" + g.Name, title: g.Name, note: note, run: flip, step: func(int) { flip() }, draw: func(right, y int) int {
			x := u.toggleSwitch(right, y, !g.Off)
			x = s.smallButton(u, x-u.dp(12), y, "plugin-open:"+g.Name, label, open)
			if g.Err != nil && !g.Off {
				u.dot(x-u.dp(8), y, 6, u.t.failed)
				x -= u.dp(16)
			}
			return x
		}})
	}
	if len(rows) == 0 {
		rows = append(rows, setting{id: "plugin-none", title: "No plugin yet", note: "One adds commands, shortcuts and texts in the status bar, in Lua or as a web page."})
	}
	return append(rows,
		setting{id: "plugin-new", title: "New plugin in Lua…", run: func() { u.closeOverlay(); u.newPlugin() }},
		setting{id: "plugin-new-web", title: "New plugin as a web page…", run: func() { u.closeOverlay(); u.newWebPlugin() }},
		setting{id: "plugin-folder", title: "Show the folder in the Finder", run: func() {
			dir := u.core.Store.PluginsDir()
			if err := os.MkdirAll(dir, 0o700); err != nil {
				u.say(err.Error())
				return
			}
			openExternal(dir)
		}},
	)
}

func (s *settings) flipPlugin(u *UI, g *plugin.Plugin) {
	u.configure(func(c *config.Config) {
		list := slices.DeleteFunc(slices.Clone(c.DisabledPlugins), func(n string) bool { return n == g.Name })
		if !g.Off {
			list = append(list, g.Name)
		}
		c.DisabledPlugins = list
	})
}

func (s *settings) project(u *UI) []setting {
	open := func() { u.closeOverlay(); u.projectSettings() }
	p := u.project
	if p == nil {
		return []setting{{
			id: "project-new", title: "Create " + core.ProjectFile, run: open,
			note: "In " + u.core.Short(u.core.Root) + ". It can add commands, shortcuts, agents and variables.",
		}}
	}
	rows := []setting{{id: "project-file", title: "Edit " + core.ProjectFile, note: u.core.Short(p.Path), run: open}}
	switch {
	case p.Err != nil:
		rows[0].note = p.Err.Error()
	case !p.Trusted:
		rows = append(rows, setting{id: "project-trust", title: "Trust this file", note: "Read it first: it can run commands and change the environment of terminals.", run: func() { u.trust(p) }})
	}
	for i, k := range p.Commands {
		row := setting{id: "project-command:" + k.Name, title: k.Name, note: k.Run}
		if i == 0 {
			row.head = "Commands"
		}
		rows = append(rows, row)
	}
	return rows
}

/* Drawing */

func (s *settings) draw(u *UI) {
	r := u.centered(u.dp(880), u.dp(620))
	u.dialog(r)
	side := image.Rect(r.Min.X, r.Min.Y, r.Min.X+u.dp(178), r.Max.Y)
	y := side.Min.Y + u.dp(30)
	u.str(side.Min.X+u.dp(22), y, "Settings", 14, sansBold, u.t.text, 0)
	y += u.dp(34)
	for i, p := range settingsPages {
		line := image.Rect(side.Min.X+u.dp(10), y-u.dp(15), side.Max.X-u.dp(10), y+u.dp(15))
		id, c := "page:"+p.title, u.t.dim
		if i == s.section {
			u.round(line, 6, u.t.hover)
			c = u.t.text
		} else if u.hovered(id) {
			c = u.t.text
		}
		u.str(line.Min.X+u.dp(12), y, p.title, 13, sans, c, 0)
		u.hit(hit{r: line, id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) { s.show(u, i) }})
		y += u.dp(32)
	}
	file := image.Rect(side.Min.X+u.dp(10), side.Max.Y-u.dp(42), side.Max.X-u.dp(10), side.Max.Y-u.dp(12))
	c := u.t.faint
	if u.hovered("config-file") {
		c = u.t.text
	}
	u.str(file.Min.X+u.dp(12), file.Min.Y+file.Dy()/2, "Open config.json", 12, sans, c, 0)
	u.hit(hit{r: file, id: "config-file", cursor: pointer.CursorPointer, press: func(pointer.Event, int) {
		u.closeOverlay()
		u.openFile(u.core.Store.Path(), 0)
	}})
	u.fill(image.Rect(side.Max.X, r.Min.Y+u.dp(1), side.Max.X+u.dp(1), r.Max.Y-u.dp(1)), u.t.border)

	page := settingsPages[s.section]
	left, right := side.Max.X+u.dp(28), r.Max.X-u.dp(28)
	y = r.Min.Y + u.dp(30)
	u.str(left, y, page.title, 16, sansBold, u.t.text, 0)
	if page.title == "Shortcuts" {
		u.box(s.find, image.Rect(right-u.dp(300), y-u.dp(16), right, y+u.dp(16)), 12.5)
	}
	y += u.dp(24)
	if page.about != "" {
		u.str(left, y, page.about, 12.5, sans, u.t.dim, right-left)
		y += u.dp(20)
	}
	area := image.Rect(side.Max.X+u.dp(14), y, r.Max.X-u.dp(4), r.Max.Y-u.dp(10))
	rows := page.rows(s, u)
	u.scrolled("settings", area, func(y int) int {
		for i := range rows {
			y = s.drawRow(u, &rows[i], i, left, right, y, area)
		}
		if len(rows) == 0 {
			u.str(left, y+u.dp(20), "Nothing found", 13, sans, u.t.dim, 0)
			y += u.dp(40)
		}
		return y + u.dp(8)
	})
}

func (s *settings) drawRow(u *UI, row *setting, i, left, right, y int, area rect) int {
	if row.head != "" {
		if i > 0 {
			y += u.dp(14)
		}
		u.str(left, y+u.dp(14), row.head, 12.5, sansBold, u.t.text, 0)
		y += u.dp(30)
	}
	note, noteColor := row.note, u.t.faint
	if s.failed == row.id {
		note, noteColor = s.why, u.t.attention
	}
	h := u.dp(38)
	if row.body != nil {
		h = u.dp(float32(row.tall))
	} else if note != "" {
		h = u.dp(52)
	}
	line := image.Rect(left-u.dp(10), y, right+u.dp(10), y+h)
	if i == s.sel && s.follow {
		s.follow = false
		if line.Min.Y < area.Min.Y {
			u.scrolls["settings"] -= area.Min.Y - line.Min.Y + u.dp(30)
			u.redraw()
		} else if line.Max.Y > area.Max.Y {
			u.scrolls["settings"] += line.Max.Y - area.Max.Y + u.dp(8)
			u.redraw()
		}
	}
	if !line.Overlaps(area) {
		return y + h
	}
	id := "set:" + row.id
	if i == s.sel {
		u.round(line, 7, alpha(u.t.hover, 0.55))
	}
	if row.body != nil {
		row.body(image.Rect(left, y, right, y+h))
		return y + h
	}
	if row.run != nil {
		if i != s.sel && u.hovered(id) {
			u.round(line, 7, alpha(u.t.hover, 0.3))
		}
		u.hit(hit{r: line.Intersect(area), id: id, cursor: pointer.CursorPointer, press: func(pointer.Event, int) {
			if s.input == nil || s.at != row.id {
				s.sel = -1
				row.run()
			}
		}})
	}
	mid, end := y+h/2, right
	if row.draw != nil {
		end = row.draw(right, mid)
	} else if row.run != nil {
		b := u.dp(9)
		u.icon(iconChevron, image.Rect(right-2*b, mid-b, right, mid+b), u.t.faint)
	}
	room := end - left - u.dp(16)
	if note == "" {
		u.str(left, mid, row.title, 13, sans, u.t.text, room)
		return y + h
	}
	u.str(left, y+u.dp(18), row.title, 13, sans, u.t.text, room)
	u.str(left, y+u.dp(35), note, 12, sans, noteColor, room)
	return y + h
}
