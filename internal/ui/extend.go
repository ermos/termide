package ui

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/config"
	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/files"
	"github.com/ermos/termide/internal/plugin"
	"github.com/ermos/termide/internal/vt"
)

// This file is about what comes from outside of Termide: the settings of projects
// and plugins.

// extra lists the commands of the project, then those of plugins.
func (u *UI) extra() []paletteItem {
	var out []paletteItem
	if p := u.project; p != nil {
		if len(p.Start) > 0 {
			out = append(out, paletteItem{title: "Start the project", keys: "", detail: filepath.Base(p.Dir), run: func(u *UI) { u.startProject(p) }})
		}
		for _, k := range p.Commands {
			out = append(out, paletteItem{title: k.Name, keys: k.Key, detail: filepath.Base(p.Dir), run: func(u *UI) { u.runNamed(k) }})
		}
	}
	for _, k := range u.plugins.Commands() {
		out = append(out, paletteItem{title: k.Name, keys: k.Keys, detail: k.Plugin, run: func(*UI) { k.Run() }})
	}
	return out
}

// extraKey runs the command that has a shortcut. Those of Termide come first.
func (u *UI) extraKey(chord string) bool {
	for _, it := range u.extra() {
		if it.keys != "" && it.keys == chord {
			it.run(u)
			return true
		}
	}
	return false
}

/* Project */

func (u *UI) runNamed(k core.ProjectCommand) {
	u.input = nil
	u.core.RunNamed(k.Name, k.Run, k.CWD, k.Place)
}

func (u *UI) startProject(p *core.Project) {
	for _, k := range p.Start {
		u.runNamed(k)
	}
}

// agents lists the agents of the settings and those of the project.
func (u *UI) agents() []config.Profile {
	out := slices.Clone(u.core.Config.Agents)
	if u.project != nil {
		out = append(out, u.project.Agents...)
	}
	return out
}

func (u *UI) setProject(p *core.Project) {
	if p != nil && p.Err != nil && (u.project == nil || u.project.Err == nil || u.project.Err.Error() != p.Err.Error()) {
		u.say(core.ProjectFile + ": " + p.Err.Error())
	}
	u.project = p
}

func (u *UI) trust(p *core.Project) {
	if err := u.core.Trust(p); err != nil {
		u.say(err.Error())
		return
	}
	u.stale.Store(true)
	u.setProject(u.core.FindProject(p.Dir))
}

// projectChip asks for a decision about a project, or shows its mistake.
func (u *UI) projectChip(right, y int, r rect) int {
	p := u.project
	if p == nil || p.Trusted && p.Err == nil {
		return right
	}
	s, c := "Trust "+core.ProjectFile+"?", u.t.attention
	if p.Err != nil {
		s, c = "Mistake in "+core.ProjectFile, u.t.failed
	}
	w := u.width(s, 11.5, sansBold)
	right -= w
	u.str(right, y, s, 11.5, sansBold, c, 0)
	u.hit(hit{
		r: image.Rect(right, r.Min.Y, right+w, r.Max.Y), id: "project", cursor: pointer.CursorPointer,
		press: func(pointer.Event, int) {
			if p.Err != nil {
				u.openFile(p.Path, 0)
				return
			}
			u.menu([]menuItem{
				{"Read it first", func() { u.openFile(p.Path, 0) }},
				{"Trust it", func() {
					u.confirm("Trust the settings of "+filepath.Base(p.Dir)+"?", "They can add commands, shortcuts and agents, and change the environment of the terminals opened here. You are asked again when the file changes.", "Trust", func() { u.trust(p) })
				}},
			})
		},
	})
	return right - u.dp(14)
}

// projectSettings opens the file of the project, starting it if there is none.
func (u *UI) projectSettings() {
	if u.project != nil {
		u.openFile(u.project.Path, 0)
		return
	}
	path := filepath.Join(u.core.Root, core.ProjectFile)
	if err := files.Create(path, false); err == nil {
		if err = os.WriteFile(path, []byte(core.ProjectTemplate), 0o644); err != nil {
			u.say(err.Error())
			return
		}
		u.trust(u.core.FindProject(u.core.Root))
	} else if !errors.Is(err, os.ErrExist) {
		u.say(err.Error())
		return
	}
	u.openFile(path, 0)
}

// projectSaved keeps the trust given to a file that the user edits here.
func (u *UI) projectSaved(path string) {
	if u.project != nil && u.project.Path == path && u.project.Trusted {
		if p := u.core.FindProject(filepath.Dir(path)); p != nil {
			u.trust(p)
		}
	}
}

/* Plugins */

func (u *UI) startPlugins() {
	u.plugins = plugin.New(u.core.Store.PluginsDir(), pluginHost{u})
	later := func(event string, fields map[string]any) {
		// These come in the middle of a change, which plugins must not disturb.
		u.async(func() func() { return func() { u.plugins.Emit(event, fields) } })
	}
	u.core.OnCommand = func(pane string, cmd vt.Command) {
		if cmd.Text != "" {
			later("command_finished", map[string]any{"window": pane, "command": cmd.Text, "code": cmd.Code})
		}
	}
	u.core.OnAgent = func(a agent.Agent) {
		later("agent_status", map[string]any{"window": a.Pane, "status": string(a.Status), "agent": a.Kind, "task": a.Task, "message": a.Message})
	}
}

func (u *UI) openPlugins() {
	p := &palette{input: newField("Open a plugin")}
	for _, g := range u.plugins.Plugins {
		detail := count(len(slices.DeleteFunc(u.plugins.Commands(), func(k plugin.Command) bool { return k.Plugin != g.Name })), "command")
		if g.Err != nil {
			detail, _, _ = strings.Cut(g.Err.Error(), "\n")
			detail = u.cut(detail, 12, sans, u.dp(340))
		}
		p.all = append(p.all, paletteItem{title: g.Name, detail: detail, run: func(u *UI) { u.openFile(g.Path, 0) }})
	}
	p.all = append(p.all, paletteItem{title: "New plugin…", run: (*UI).newPlugin})
	p.input.change = p.filter
	p.filter()
	u.toggle(p)
}

func (u *UI) newPlugin() {
	u.ask("Name of the plugin", "", func(s string) {
		s = strings.TrimSuffix(strings.TrimSpace(s), ".lua")
		if s == "" || strings.ContainsAny(s, "/\\") || s[0] == '.' {
			return
		}
		path := filepath.Join(u.core.Store.PluginsDir(), s+".lua")
		err := files.Create(path, false)
		if err == nil {
			err = os.WriteFile(path, []byte(plugin.Template), 0o644)
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			u.say(err.Error())
			return
		}
		u.stale.Store(true)
		u.openFile(path, 0)
	})
}

// pluginHost is what plugins see of the interface.
type pluginHost struct{ u *UI }

func (h pluginHost) Say(s string)    { h.u.say(s) }
func (h pluginHost) Notify(s string) { go h.u.core.Alert("Termide", s) }
func (h pluginHost) Copy(s string)   { h.u.copied = s; h.u.redraw() }
func (h pluginHost) Root() string    { return h.u.core.Root }

func (h pluginHost) Ask(title, value string, then func(string)) { h.u.ask(title, value, then) }
func (h pluginHost) Chord(keys string) (string, error)          { return core.Chord(keys) }
func (h pluginHost) Async(work func() func())                   { h.u.async(work) }
func (h pluginHost) Open(path string, line int)                 { h.u.openFile(path, line) }

func (h pluginHost) Run(o plugin.RunOptions) (string, error) {
	place := core.Place(o.Place)
	switch place {
	case "":
		place = core.OnWall
	case core.OnWall, core.Side, core.Floating, core.Quick, core.NewTab:
	default:
		return "", fmt.Errorf("unknown place %q, use wall, side, float, quick or tab", o.Place)
	}
	if o.CWD == "" {
		o.CWD = h.Root()
	} else if !filepath.IsAbs(o.CWD) {
		o.CWD = filepath.Join(h.Root(), o.CWD)
	}
	h.u.input = nil
	p := h.u.core.RunNamed(o.Title, o.Command, o.CWD, place)
	if p == nil {
		return "", errors.New("the command is empty")
	}
	return p.ID, nil
}

func (h pluginHost) terminal(id string) (*core.Pane, error) {
	p := h.u.core.Panes[id]
	if p == nil || p.Kind != core.Terminal {
		return nil, fmt.Errorf("there is no window %q", id)
	}
	return p, nil
}

func (h pluginHost) Send(id, text string) error {
	p, err := h.terminal(id)
	if err == nil {
		h.u.core.Input(p.ID, text)
	}
	return err
}

func (h pluginHost) Output(id string, lines int) (string, error) {
	p, err := h.terminal(id)
	if err != nil {
		return "", err
	}
	return p.Screen.Tail(lines), nil
}

func (h pluginHost) describe(p *core.Pane) plugin.Window {
	last := p.Screen.LastCommand()
	w := plugin.Window{ID: p.ID, Title: h.u.core.Label(p), CWD: p.CWD, Command: last.Text, Running: last.Running}
	if p.Agent != nil {
		w.Agent = p.Agent.Kind
	}
	return w
}

func (h pluginHost) Windows() []plugin.Window {
	var out []plugin.Window
	for _, p := range h.u.core.Windows() {
		out = append(out, h.describe(p))
	}
	return out
}

func (h pluginHost) Focused() (plugin.Window, bool) {
	p := h.u.core.FocusedPane()
	if p == nil || p.Kind != core.Terminal {
		return plugin.Window{}, false
	}
	return h.describe(p), true
}
