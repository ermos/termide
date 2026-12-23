package ui

import (
	"strings"
	"unicode"

	"gioui.org/io/key"

	"github.com/ermos/termide/internal/config"
	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/git"
)

type command struct {
	title string
	keys  string // modifiers in the order ctrl alt shift cmd, then the key
	run   func(u *UI)
}

// id names the command in the settings.
func (c *command) id() string { return slug(c.title) }

var commands []command

func init() {
	focus := func(d core.Direction) func(*UI) { return func(u *UI) { u.input = nil; u.core.MoveFocus(d) } }
	move := func(d core.Direction) func(*UI) { return func(u *UI) { u.core.MoveWindow(d) } }
	onTab := func(fn func(u *UI, t *core.Tab)) func(*UI) {
		return func(u *UI) {
			if t := u.core.Tab(); t != nil {
				u.input = nil
				fn(u, t)
			}
		}
	}
	commands = []command{
		{"Scratch terminal", "cmd+e", onTab(func(u *UI, _ *core.Tab) { u.core.ToggleScratch() })},
		{"Notes", "cmd+n", (*UI).toggleNotes},
		{"New note", "shift+cmd+n", func(u *UI) { u.addNote("") }},
		{"Notes of closed tabs…", "", (*UI).leftNotes},
		{"Run a command in a temporary window…", "cmd+r", (*UI).openQuick},
		{"Float or tile the window", "cmd+g", onTab(func(u *UI, _ *core.Tab) { u.core.ToggleFloat() })},
		{"Put the terminal in the wall", "cmd+m", onTab(func(u *UI, _ *core.Tab) { u.toWall() })},
		{"Take a terminal out of the wall", "cmd+u", onTab(func(u *UI, _ *core.Tab) { u.outOfWall() })},
		{"New terminal in the wall", "shift+cmd+g", onTab(func(u *UI, _ *core.Tab) { u.core.NewCam() })},
		{"Close the finished windows of the wall", "", onTab(func(u *UI, _ *core.Tab) { u.core.ClearWall() })},
		{"Maximize the window", "shift+cmd+enter", (*UI).toggleZoom},
		{"Collapse the window", "alt+cmd+m", onTab(func(u *UI, t *core.Tab) { u.collapse(t.Focus) })},
		{"Collapse the other windows", "", onTab(func(u *UI, t *core.Tab) { u.core.CollapseOthers(t.Focus) })},
		{"Expand every window", "alt+shift+cmd+m", onTab(func(_ *UI, t *core.Tab) { t.ExpandAll() })},

		{"New agent…", "shift+cmd+a", (*UI).newAgent},
		{"Go to the next agent that needs you", "cmd+j", func(u *UI) {
			if u.input = nil; !u.core.NextAttention() {
				u.say("No agent needs you")
			}
		}},
		{"Agent overview", "shift+cmd+m", func(u *UI) { u.toggle(&overview{message: newField("Send to every idle agent")}) }},
		{"Ask an agent about the selection…", "cmd+l", (*UI).askSelection},
		{"Send the review comments to the agent", "cmd+enter", (*UI).sendComments},
		{"Fix the last failed command with an agent", "shift+cmd+e", func(u *UI) {
			if p := u.core.FocusedPane(); p != nil && p.Kind == core.Terminal {
				u.fix(p)
			}
		}},

		{"Command palette", "shift+cmd+p", func(u *UI) { u.toggle(newSearch(u, ">")) }},
		{"Search everything", "cmd+p", (*UI).openSearch},
		{"Ports in use…", "", (*UI).openPorts},
		{"Open a web page or a folder…", "cmd+o", (*UI).openWeb},
		{"Markdown: page or source", "shift+cmd+v", (*UI).cycleMarkdown},
		{"New Markdown file…", "", (*UI).newMarkdown},
		{"New tab", "cmd+t", func(u *UI) { u.input = nil; u.core.OpenTab("", "") }},
		{"New sub tab", "alt+cmd+t", (*UI).newSub},
		{"Split right", "cmd+d", func(u *UI) { u.input = nil; u.core.Split(core.Row, "", "") }},
		{"Split down", "shift+cmd+d", func(u *UI) { u.input = nil; u.core.Split(core.Col, "", "") }},
		{"Close the file or window", "cmd+w", (*UI).closeCurrent},
		{"Close the tab", "shift+cmd+w", onTab(func(u *UI, t *core.Tab) { u.closeTab(t) })},
		{"Close the sub tab", "alt+cmd+w", onTab(func(u *UI, t *core.Tab) { u.closeSub(t) })},
		{"Focus the window on the left", "alt+cmd+left", focus(core.Left)},
		{"Focus the window on the right", "alt+cmd+right", focus(core.Right)},
		{"Focus the window above", "alt+cmd+up", focus(core.Up)},
		{"Focus the window below", "alt+cmd+down", focus(core.Down)},
		{"Move the window left", "alt+shift+cmd+left", move(core.Left)},
		{"Move the window right", "alt+shift+cmd+right", move(core.Right)},
		{"Move the window up", "alt+shift+cmd+up", move(core.Up)},
		{"Move the window down", "alt+shift+cmd+down", move(core.Down)},
		{"Next tab", "ctrl+tab", func(u *UI) { u.input = nil; u.core.CycleTab(1) }},
		{"Previous tab", "ctrl+shift+tab", func(u *UI) { u.input = nil; u.core.CycleTab(-1) }},
		{"Next sub tab", "ctrl+cmd+right", func(u *UI) { u.input = nil; u.core.CycleSub(1) }},
		{"Previous sub tab", "ctrl+cmd+left", func(u *UI) { u.input = nil; u.core.CycleSub(-1) }},
		{"Rename the sub tab…", "", onTab(func(u *UI, t *core.Tab) { u.renameSub(t) })},
		{"Rename the tab…", "", (*UI).renameTab},
		{"Lock or unlock the tab", "alt+cmd+l", (*UI).toggleLock},
		{"Save the tab…", "alt+cmd+s", (*UI).saveTab},
		{"Open a saved tab…", "shift+cmd+t", (*UI).openSaved},
		{"Type in every terminal of the tab", "alt+cmd+i", func(u *UI) { u.broadcast = !u.broadcast }},

		{"Find", "cmd+f", (*UI).openFind},
		{"Clear the terminal", "cmd+k", func(u *UI) {
			if p := u.core.FocusedPane(); p != nil && p.Screen != nil {
				p.Screen.Clear()
			}
		}},
		{"Save the file", "cmd+s", (*UI).save},
		{"Increase the font size", "cmd+=", func(u *UI) { u.fontSize(1) }},
		{"Decrease the font size", "cmd+-", func(u *UI) { u.fontSize(-1) }},
		{"Reset the font size", "cmd+0", func(u *UI) { u.fontSize(0) }},

		{"Toggle the sidebar", "cmd+b", (*UI).toggleSidebar},
		{"Show agents", "ctrl+shift+a", func(u *UI) { u.show(viewAgents) }},
		{"Show files", "shift+cmd+x", func(u *UI) { u.show(viewFiles) }},
		{"Show changes", "ctrl+shift+g", func(u *UI) { u.show(viewChanges) }},
		{"Search in the project", "shift+cmd+f", func(u *UI) {
			u.show(viewSearch)
			if u.sidebar {
				u.input = u.query
				u.query.buf.SelectAll()
			}
		}},
		{"Toggle full screen", "ctrl+cmd+f", func(u *UI) { u.win.ToggleFullscreen() }},
		{"Switch between the dark and light themes", "", (*UI).switchTheme},
		{"Settings…", "cmd+,", func(u *UI) { u.openSettings("Appearance") }},
		{"Keyboard shortcuts…", "", func(u *UI) { u.openSettings("Shortcuts") }},
		{"Open the settings file (config.json)", "", func(u *UI) { u.openFile(u.core.Store.Path(), 0) }},
		{"Project settings (.termide.yaml)", "", (*UI).projectSettings},
		{"Plugins…", "", func(u *UI) { u.openSettings("Plugins") }},
		{"New plugin…", "", (*UI).newPlugin},
		{"New web plugin…", "", (*UI).newWebPlugin},
		{"Remove this worktree…", "", (*UI).removeWorktree},
		{"Quit", "cmd+q", (*UI).Quit},
	}
}

// slug makes a name from a title: "New agent…" is new-agent.
func slug(title string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
}

// bound returns the shortcut of a command, that of the user first.
func (u *UI) bound(id, def string) string {
	if k, ok := u.core.Config.Keys[id]; ok {
		return k
	}
	return def
}

// commandFor finds the command of Termide that a shortcut runs.
func (u *UI) commandFor(chord string) *command {
	var found *command
	for i := range commands {
		c := &commands[i]
		k, own := u.core.Config.Keys[c.id()]
		if own && k == chord && chord != "" {
			return c
		}
		if !own && c.keys == chord && chord != "" && found == nil {
			found = c
		}
	}
	return found
}

// alias gives other ways to type some shortcuts, which depend on the keyboard.
var alias = map[string]string{"shift+cmd++": "cmd+=", "shift+cmd+=": "cmd+=", "cmd++": "cmd+=", "cmd+à": "cmd+0", "shift+cmd+]": "ctrl+tab", "shift+cmd+[": "ctrl+shift+tab"}

// keysNow returns what a command answers to now, from its first shortcut.
func (u *UI) keysNow(def string) string {
	for _, c := range commands {
		if c.keys == def {
			return pretty(u.bound(c.id(), def))
		}
	}
	return pretty(def)
}

// how tells in a sentence what to press for a command, from its first shortcut.
func (u *UI) how(def string) string {
	if k := u.keysNow(def); k != "" {
		return k
	}
	for _, c := range commands {
		if c.keys == def {
			return "“" + c.title + "” in the command palette"
		}
	}
	return ""
}

// relabel updates the shortcut that ends a label, after sep.
func (u *UI) relabel(s, sep string) string {
	i := strings.LastIndex(s, sep)
	if i < 0 || len(u.core.Config.Keys) == 0 {
		return s
	}
	for _, c := range commands {
		if c.keys != "" && pretty(c.keys) == s[i+len(sep):] {
			if k := pretty(u.bound(c.id(), c.keys)); k != "" {
				return s[:i+len(sep)] + k
			}
			return s[:i]
		}
	}
	return s
}

var keyWords = map[key.Name]string{
	key.NameReturn: "enter", key.NameEnter: "enter", key.NameEscape: "escape", key.NameTab: "tab", key.NameSpace: "space",
	key.NameLeftArrow: "left", key.NameRightArrow: "right", key.NameUpArrow: "up", key.NameDownArrow: "down",
	key.NameHome: "home", key.NameEnd: "end", key.NamePageUp: "pageup", key.NamePageDown: "pagedown",
	key.NameDeleteBackward: "backspace", key.NameDeleteForward: "delete",
}

func chordOf(e key.Event) string {
	var b strings.Builder
	for _, m := range []struct {
		mod  key.Modifiers
		name string
	}{{key.ModCtrl, "ctrl+"}, {key.ModAlt, "alt+"}, {key.ModShift, "shift+"}, {key.ModCommand, "cmd+"}} {
		if e.Modifiers.Contain(m.mod) {
			b.WriteString(m.name)
		}
	}
	name, ok := keyWords[e.Name]
	if !ok {
		name = strings.ToLower(string(e.Name))
	}
	return b.String() + name
}

// digitRow holds what the keys 1 to 9 give without Shift on a French keyboard.
var digitRow = []rune("&é\"'(§è!ç")

func (u *UI) key(e key.Event) {
	switch e.Name {
	case key.NameAlt, key.NameCommand, key.NameCtrl, key.NameShift:
		m := map[key.Name]key.Modifiers{key.NameAlt: key.ModAlt, key.NameCommand: key.ModCommand, key.NameCtrl: key.ModCtrl, key.NameShift: key.ModShift}[e.Name]
		if u.mods &^= m; e.State == key.Press {
			u.mods |= m
		}
		return
	}
	if e.State != key.Press {
		u.flushText()
		u.webRelease(e)
		return
	}
	u.flushText()
	if u.composing {
		return
	}
	chord := chordOf(e)
	if u.overlay != nil {
		u.overlayKey(chord)
		return
	}
	if u.markdownKey(chord) || u.webKey(chord) {
		return
	}
	c := u.commandFor(chord)
	if c == nil && u.extraKey(chord) {
		return
	}
	if c == nil {
		c = u.commandFor(alias[chord])
	}
	if c != nil {
		if c.run(u); u.overlay != nil {
			u.openedBy = c.id()
		}
		return
	}
	if rest, ok := strings.CutPrefix(chord, "cmd+"); ok {
		for i, r := range digitRow {
			if rest == string(r) || rest == string(rune('1'+i)) {
				if list := u.core.Fronts(); i == 8 && len(list) > 0 {
					u.focusPane(list[len(list)-1].Focus)
				} else if i < len(list) {
					u.focusPane(list[i].Focus)
				}
				return
			}
		}
	}
	if u.input != nil {
		u.fieldKey(u.input, chord)
		return
	}
	p := u.core.FocusedPane()
	if p == nil || u.wallKey(u.core.Tab(), p, chord) {
		return
	}
	if p = u.typist(); p.Kind == core.Editor {
		u.editorKey(p, chord)
	} else if p.Kind == core.Web {
		u.webPress(p, e, chord)
	} else if p.Kind == core.Terminal {
		u.terminalKey(p, e, chord)
	}
}

// text delivers typed or pasted text to whatever has the keyboard.
func (u *UI) text(s string, pasted bool) {
	f := u.input
	if u.overlay != nil {
		f = u.overlay.field()
		if f == nil {
			return
		}
	}
	if f != nil {
		if !f.multi {
			s = strings.ReplaceAll(strings.TrimRight(s, "\r\n"), "\n", " ")
		}
		f.insert(s)
		return
	}
	p := u.typist()
	switch {
	case p == nil:
	case p.Kind == core.Editor:
		u.editorText(p, s, pasted)
	case p.Kind == core.Web:
		u.webText(p, s, pasted)
	case p.Session == nil:
	case pasted:
		u.send(p, p.Screen.EncodePaste(s))
	default:
		u.send(p, s)
	}
}

var symbols = strings.NewReplacer(
	"ctrl+", "⌃", "alt+", "⌥", "shift+", "⇧", "cmd+", "⌘", "enter", "↩", "left", "←", "right", "→", "up", "↑", "down", "↓", "tab", "⇥",
)

func pretty(keys string) string {
	out := symbols.Replace(keys)
	return strings.ToUpper(out)
}

/* Actions */

func (u *UI) toggleSidebar() {
	u.sidebar = !u.sidebar
	if u.input == u.query || u.input == u.message {
		u.input = nil // or it would take the keyboard out of sight
	}
	u.stale.Store(true)
}

func (u *UI) show(v view) {
	if u.sidebar && u.view == v {
		u.toggleSidebar()
		return
	}
	u.sidebar, u.view = true, v
	u.stale.Store(true)
}

func (u *UI) fontSize(step int) {
	size := &u.core.Config.FontSize
	if *size += step; step == 0 {
		*size = 13
	}
	*size = min(max(*size, 8), 40)
}

func (u *UI) switchTheme() {
	next := "light"
	if u.t.light() {
		next = "dark"
	}
	u.configure(func(c *config.Config) { c.Theme = next })
}

func (u *UI) closeCurrent() {
	p := u.core.FocusedPane()
	if p == nil {
		return
	}
	u.input = nil
	if big := u.big(u.core.Tab()); big != nil && p.Kind == core.WallKind {
		p = big
	}
	if p.Kind == core.Editor && len(p.Files) > 0 {
		u.closeFile(p, p.Active)
		return
	}
	u.closePane(p)
}

// fix hands a failed command over to an agent.
func (u *UI) fix(p *core.Pane) {
	cmd := p.Screen.LastCommand()
	if cmd.Code == 0 || cmd.Running {
		u.say("The last command did not fail")
		return
	}
	text := cmd.Text
	if text == "" {
		text = p.Command
	}
	p.Hint = nil
	prompt := "The command `" + text + "` failed with exit code " + itoa(cmd.Code) + " in " + p.CWD +
		". Find the cause and fix it.\n\nEnd of its output:\n```\n" + p.Screen.CommandOutput(150) + "\n```"
	u.toAgent(prompt)
}

// toAgent sends a prompt to the current agent, or offers to start one.
func (u *UI) toAgent(prompt string) {
	id := u.core.TargetAgent()
	if id == "" {
		d := u.agentDialog()
		d.prompt.set(prompt)
		u.overlay = d
		return
	}
	u.try(func() error { return u.core.Prompt(id, prompt) })
	u.focusPane(id)
}

func (u *UI) askSelection() {
	p := u.core.FocusedPane()
	if p == nil {
		return
	}
	if p.Kind == core.Editor {
		u.comment(p)
		return
	}
	text := ""
	if p.Kind == core.Terminal {
		text = u.selected(p)
	}
	if text != "" {
		u.askAbout(text)
	} else {
		u.say("Select text in a terminal or a file first")
	}
}

func (u *UI) askAbout(text string) {
	u.ask("What should the agent do with this selection?", "", func(q string) {
		u.toAgent(strings.TrimSpace(q + "\n\n```\n" + text + "\n```"))
	})
}

func (u *UI) removeWorktree() {
	root := u.core.Root
	u.async(func() func() {
		list, err := git.Worktrees(root)
		return func() {
			main := ""
			linked := false
			for _, w := range list {
				if w.Main {
					main = w.Path
				}
				linked = linked || w.Path == root && !w.Main
			}
			if err != nil || !linked || main == "" {
				u.say("The current project is not a linked worktree")
				return
			}
			u.confirm("Remove this worktree?", u.core.Short(root)+" is deleted from the disk. Its branch is kept. Git refuses if there are changes that are not committed.", "Remove", func() {
				u.try(func() error { return git.RemoveWorktree(main, root, false) })
			})
		}
	})
}
