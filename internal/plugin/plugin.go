// Package plugin loads what extends Termide: Lua scripts and web pages.
package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/ermos/termide/internal/web"
)

const (
	// callTime bounds each call, as the interface waits for it.
	callTime  = 500 * time.Millisecond
	execTime  = 60 * time.Second
	maxOutput = 1 << 20
	maxFiles  = 3000 // looked at in a package to see changes
)

// Events that plugins can follow.
var Events = []string{"command_finished", "agent_status", "project_changed"}

// Window describes a terminal to plugins.
type Window struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	CWD     string `json:"cwd"`
	Command string `json:"command"`
	Agent   string `json:"agent"`
	Running bool   `json:"running"`
}

// RunOptions tells how to run a command in a window.
type RunOptions struct{ Command, Title, CWD, Place string }

// Host is what plugins act on. Its methods, and those of Manager, are called with
// the lock of the interface held.
type Host interface {
	Say(text string)
	Notify(text string)
	Ask(title, value string, then func(string))
	Run(o RunOptions) (id string, err error)
	Send(id, text string) error
	Output(id string, lines int) (string, error)
	Windows() []Window
	Focused() (Window, bool)
	Open(path string, line int)
	Show(p *web.Pack)                                      // a plugin made of web files
	Tell(p *web.Pack, event string, fields map[string]any) // the same
	Copy(text string)
	Root() string
	Chord(keys string) (string, error)
	// Async runs work without the lock, then what it returns with it.
	Async(work func() (apply func()))
}

// Command is an action added to the command palette.
type Command struct {
	Name, Keys, Plugin string
	Run                func()
}

type handler struct {
	event string
	fn    *lua.LFunction
}

// Plugin is a script and what it registered, or a package of web files.
type Plugin struct {
	Name, Path string
	Err        error // the last one
	commands   []Command
	handlers   []handler
	status     string
	state      *lua.LState
	m          *Manager
	closed     bool
	Off        bool // turned off by the user
	Pack       *web.Pack
	print      string // of the files of Pack
}

// Manager holds the plugins of a folder.
type Manager struct {
	Plugins []*Plugin
	host    Host
	dir     string
	print   string // of the files that are loaded
	off     []string
	Dirs    []string // of the plugins, to follow their changes
}

// New prepares the plugins of a folder. Refresh loads them.
func New(dir string, host Host) *Manager { return &Manager{dir: dir, host: host} }

// Fingerprint changes with the files of the folder. It does not need the lock.
func (m *Manager) Fingerprint() string {
	var b strings.Builder
	list, _ := filepath.Glob(filepath.Join(m.dir, "*.lua"))
	for _, path := range list {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			fmt.Fprintf(&b, "%s %d %d\n", path, info.ModTime().UnixNano(), info.Size())
		}
	}
	for _, path := range m.packs() {
		stamp, _ := survey(path)
		b.WriteString(stamp)
	}
	return b.String()
}

// packs lists the plugins made of web files.
func (m *Manager) packs() []string {
	entries, _ := os.ReadDir(m.dir)
	var out []string
	for _, e := range entries {
		if path := filepath.Join(m.dir, e.Name()); e.Name()[0] != '.' && e.Name() != "lib" && web.IsPack(path) {
			out = append(out, path)
		}
	}
	return out
}

// survey returns what changes with the files of a package, and its folders.
func survey(path string) (string, []string) {
	var b strings.Builder
	var dirs []string
	n := 0
	_ = filepath.WalkDir(path, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if file != path && (d.Name()[0] == '.' || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			dirs = append(dirs, file)
			return nil
		}
		if info, err := d.Info(); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", file, info.ModTime().UnixNano(), info.Size())
		}
		if n++; n > maxFiles {
			return fs.SkipAll
		}
		return nil
	})
	return b.String(), dirs
}

// Refresh loads the plugins again if their files changed.
func (m *Manager) Refresh(fingerprint string) {
	if fingerprint != m.print {
		m.print = fingerprint
		m.load()
	}
}

// TurnOff sets the plugins that must not run, by name.
func (m *Manager) TurnOff(names []string) {
	if !slices.Equal(names, m.off) {
		m.off = slices.Clone(names)
		if m.print != "" {
			m.load()
		}
	}
}

func (m *Manager) load() {
	old := map[string]*Plugin{}
	for _, p := range m.Plugins {
		if p.Pack != nil {
			old[p.Path] = p
		}
		p.closed = true
		if p.state != nil {
			p.state.Close()
		}
	}
	m.Plugins, m.Dirs = nil, nil
	list, _ := filepath.Glob(filepath.Join(m.dir, "*.lua"))
	sort.Strings(list)
	for _, path := range list {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		p := &Plugin{Name: strings.TrimSuffix(filepath.Base(path), ".lua"), Path: path, m: m}
		m.Plugins = append(m.Plugins, p)
		if p.Off = slices.Contains(m.off, p.Name); !p.Off {
			p.start()
		}
	}
	for _, path := range m.packs() {
		m.loadPack(path, old[path])
		delete(old, path)
	}
	for _, p := range old {
		p.Pack.Close()
	}
}

func (m *Manager) loadPack(path string, was *Plugin) {
	print, dirs := survey(path)
	m.Dirs = append(m.Dirs, dirs...)
	p := &Plugin{Name: strings.TrimSuffix(filepath.Base(path), web.PackExt), Path: path, m: m, print: print}
	m.Plugins = append(m.Plugins, p)
	if was != nil && was.print == print {
		p.Pack, p.status = was.Pack, was.status // or its windows would start over
	} else {
		if was != nil {
			was.Pack.Close()
		}
		if p.Pack, p.Err = web.OpenPack(path); p.Err != nil {
			p.fail(p.Err)
			return
		}
	}
	for _, o := range m.Plugins[:len(m.Plugins)-1] {
		if o.Pack != nil && o.Pack.ID() == p.Pack.ID() {
			p.Pack.Close()
			p.Pack = nil
			p.fail(fmt.Errorf("another plugin has the name %s", o.Name))
			return
		}
	}
	p.Name = p.Pack.Name
	if p.Off = slices.Contains(m.off, p.Name); p.Off {
		p.status = ""
		return
	}
	c := Command{Name: p.Name, Plugin: p.Pack.ID(), Run: func() { m.host.Show(p.Pack) }}
	if p.Pack.Key != "" {
		var err error
		if c.Keys, err = m.host.Chord(p.Pack.Key); err != nil {
			p.fail(err)
		}
	}
	p.commands = []Command{c}
}

// Pack returns a plugin made of web files that is on, or nil.
func (m *Manager) Pack(id string) *web.Pack {
	for _, p := range m.Plugins {
		if p.Pack != nil && !p.Off && p.Pack.ID() == id {
			return p.Pack
		}
	}
	return nil
}

// SetStatus shows a text of such a plugin in the status bar.
func (m *Manager) SetStatus(pack *web.Pack, text string) {
	for _, p := range m.Plugins {
		if p.Pack == pack {
			p.status, _, _ = strings.Cut(text, "\n")
		}
	}
}

// Commands lists what plugins added to the palette.
func (m *Manager) Commands() []Command {
	var out []Command
	for _, p := range m.Plugins {
		out = append(out, p.commands...)
	}
	return out
}

// Status lists the texts for the status bar.
func (m *Manager) Status() []string {
	var out []string
	for _, p := range m.Plugins {
		if p.status != "" {
			out = append(out, p.status)
		}
	}
	return out
}

// Emit tells the plugins that something happened.
func (m *Manager) Emit(event string, fields map[string]any) {
	for _, p := range m.Plugins {
		if p.Pack != nil && !p.Off && p.Pack.Can("windows") {
			m.host.Tell(p.Pack, event, fields)
		}
		for _, h := range slices.Clone(p.handlers) {
			if h.event == event {
				p.call(h.fn, p.table(fields))
			}
		}
	}
}

func (p *Plugin) start() {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	p.state = L
	for name, open := range map[string]lua.LGFunction{
		lua.LoadLibName: lua.OpenPackage, lua.BaseLibName: lua.OpenBase, lua.TabLibName: lua.OpenTable,
		lua.StringLibName: lua.OpenString, lua.MathLibName: lua.OpenMath, lua.OsLibName: lua.OpenOs, lua.IoLibName: lua.OpenIo,
	} {
		L.Push(L.NewFunction(open))
		L.Push(lua.LString(name))
		L.Call(1, 0)
	}
	// These would freeze or end the application: termide.exec does not.
	for lib, names := range map[string][]string{"os": {"execute", "exit"}, "io": {"popen", "read"}} {
		if t, ok := L.GetGlobal(lib).(*lua.LTable); ok {
			for _, n := range names {
				t.RawSetString(n, lua.LNil)
			}
		}
	}
	if t, ok := L.GetGlobal("package").(*lua.LTable); ok {
		t.RawSetString("path", lua.LString(filepath.Join(p.m.dir, "lib", "?.lua")))
	}
	L.SetGlobal("termide", L.SetFuncs(L.NewTable(), p.api()))
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		var parts []string
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, L.ToStringMeta(L.Get(i)).String())
		}
		p.m.host.Say(p.Name + ": " + strings.Join(parts, " "))
		return 0
	}))
	fn, err := L.LoadFile(p.Path)
	if err != nil {
		p.fail(err)
		return
	}
	p.call(fn)
}

// call runs a function of the plugin, for a limited time.
func (p *Plugin) call(fn *lua.LFunction, args ...lua.LValue) bool {
	if p.closed {
		return false
	}
	outer := p.state.Context()
	if outer == nil { // or it is already within a call
		ctx, cancel := context.WithTimeout(context.Background(), callTime)
		defer cancel()
		p.state.SetContext(ctx)
		defer p.state.RemoveContext()
	}
	err := p.state.CallByParam(lua.P{Fn: fn, Protect: true}, args...)
	if err != nil {
		if ctx := p.state.Context(); ctx != nil && ctx.Err() != nil {
			err = fmt.Errorf("stopped after %v", callTime)
		}
		p.fail(err)
	}
	return err == nil
}

func (p *Plugin) fail(err error) {
	var api *lua.ApiError
	if errors.As(err, &api) && api.Object != nil && api.Object != lua.LNil {
		err = errors.New(api.Object.String())
	}
	p.Err = err
	p.m.host.Say("Plugin " + p.Name + ": " + err.Error())
}

func (p *Plugin) table(fields map[string]any) *lua.LTable {
	t := p.state.NewTable()
	for k, v := range fields {
		switch v := v.(type) {
		case string:
			t.RawSetString(k, lua.LString(v))
		case int:
			t.RawSetString(k, lua.LNumber(v))
		case bool:
			t.RawSetString(k, lua.LBool(v))
		}
	}
	return t
}

func (p *Plugin) window(w Window) *lua.LTable {
	return p.table(map[string]any{
		"id": w.ID, "title": w.Title, "cwd": w.CWD, "command": w.Command, "agent": w.Agent, "running": w.Running,
	})
}

func text(t *lua.LTable, key string) string {
	if v, ok := t.RawGetString(key).(lua.LString); ok {
		return string(v)
	}
	return ""
}

func (p *Plugin) api() map[string]lua.LGFunction {
	h := p.m.host
	check := func(L *lua.LState, err error) {
		if err != nil {
			L.RaiseError("%s", err.Error())
		}
	}
	return map[string]lua.LGFunction{
		"command": func(L *lua.LState) int {
			t := L.CheckTable(1)
			fn, ok := t.RawGetString("run").(*lua.LFunction)
			c := Command{Name: text(t, "name"), Plugin: p.Name, Run: func() { p.call(fn) }}
			if !ok || c.Name == "" {
				L.RaiseError("a command needs a name and a run function")
			}
			if keys := text(t, "key"); keys != "" {
				var err error
				c.Keys, err = h.Chord(keys)
				check(L, err)
			}
			p.commands = append(p.commands, c)
			return 0
		},
		"on": func(L *lua.LState) int {
			event := L.CheckString(1)
			if !slices.Contains(Events, event) {
				L.RaiseError("unknown event %s, use %s", event, strings.Join(Events, ", "))
			}
			p.handlers = append(p.handlers, handler{event, L.CheckFunction(2)})
			return 0
		},
		"every": func(L *lua.LState) int {
			gap := time.Duration(max(float64(L.CheckNumber(1)), 1) * float64(time.Second))
			p.repeat(gap, L.CheckFunction(2))
			return 0
		},
		"say":    func(L *lua.LState) int { h.Say(L.CheckString(1)); return 0 },
		"notify": func(L *lua.LState) int { h.Notify(L.CheckString(1)); return 0 },
		"copy":   func(L *lua.LState) int { h.Copy(L.CheckString(1)); return 0 },
		"status": func(L *lua.LState) int {
			s, _, _ := strings.Cut(L.OptString(1, ""), "\n")
			p.status = s
			return 0
		},
		"ask": func(L *lua.LState) int {
			fn := L.CheckFunction(3)
			h.Ask(L.CheckString(1), L.CheckString(2), func(s string) { p.call(fn, lua.LString(s)) })
			return 0
		},
		"run": func(L *lua.LState) int {
			o := RunOptions{Command: L.CheckString(1)}
			if t := L.OptTable(2, nil); t != nil {
				o.Title, o.CWD, o.Place = text(t, "title"), text(t, "cwd"), text(t, "place")
			}
			id, err := h.Run(o)
			check(L, err)
			L.Push(lua.LString(id))
			return 1
		},
		"send": func(L *lua.LState) int { check(L, h.Send(L.CheckString(1), L.CheckString(2))); return 0 },
		"output": func(L *lua.LState) int {
			s, err := h.Output(L.CheckString(1), min(max(L.OptInt(2, 100), 1), 5000))
			check(L, err)
			L.Push(lua.LString(s))
			return 1
		},
		"windows": func(L *lua.LState) int {
			t := L.NewTable()
			for _, w := range h.Windows() {
				t.Append(p.window(w))
			}
			L.Push(t)
			return 1
		},
		"focused": func(L *lua.LState) int {
			w, ok := h.Focused()
			if !ok {
				L.Push(lua.LNil)
			} else {
				L.Push(p.window(w))
			}
			return 1
		},
		"open": func(L *lua.LState) int {
			path := L.CheckString(1)
			if !filepath.IsAbs(path) {
				path = filepath.Join(h.Root(), path)
			}
			h.Open(path, L.OptInt(2, 0))
			return 0
		},
		"root": func(L *lua.LState) int { L.Push(lua.LString(h.Root())); return 1 },
		"exec": p.exec,
	}
}

// repeat calls fn until it fails or the plugin is unloaded.
func (p *Plugin) repeat(gap time.Duration, fn *lua.LFunction) {
	p.m.host.Async(func() func() {
		time.Sleep(gap)
		return func() {
			if p.call(fn) {
				p.repeat(gap, fn)
			}
		}
	})
}

// exec runs a program out of sight and gives its result to a function. A list is a
// program and its arguments, a text goes through the shell.
func (p *Plugin) exec(L *lua.LState) int {
	var argv []string
	switch v := L.CheckAny(1).(type) {
	case *lua.LTable:
		v.ForEach(func(_, a lua.LValue) { argv = append(argv, a.String()) })
	default:
		argv = []string{"/bin/sh", "-c", L.CheckString(1)}
	}
	if len(argv) == 0 {
		L.RaiseError("there is nothing to run")
	}
	fn := L.OptFunction(2, nil)
	dir := p.m.host.Root()
	p.m.host.Async(func() func() {
		r := Exec(dir, argv)
		return func() {
			if fn != nil && !p.closed {
				p.call(fn, p.table(map[string]any{"code": r.Code, "out": r.Out, "err": r.Err}))
			}
		}
	})
	return 0
}

// Result is that of a program that ran out of sight.
type Result struct {
	Code int    `json:"code"`
	Out  string `json:"out"`
	Err  string `json:"err"`
}

// Exec runs a program out of sight, for a limited time.
func Exec(dir string, argv []string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), execTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, lookPath(argv[0]), argv[1:]...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, append(os.Environ(), "PATH="+searchPath()), time.Second
	var out, errs capped
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	code := cmd.ProcessState.ExitCode() // -1 if it did not start or was stopped
	if err != nil && code < 0 {
		errs.WriteString(err.Error())
	}
	return Result{code, out.String(), errs.String()}
}

// capped keeps the start of an output.
type capped struct{ bytes.Buffer }

func (c *capped) Write(b []byte) (int, error) {
	if left := maxOutput - c.Len(); left > 0 {
		c.Buffer.Write(b[:min(left, len(b))])
	}
	return len(b), nil
}

// searchPath adds the usual folders that applications started from the Finder do
// not get.
func searchPath() string {
	path := os.Getenv("PATH")
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		if !slices.Contains(filepath.SplitList(path), dir) {
			path += string(filepath.ListSeparator) + dir
		}
	}
	return path
}

func lookPath(name string) string {
	if strings.Contains(name, "/") {
		return name
	}
	for _, dir := range filepath.SplitList(searchPath()) {
		full := filepath.Join(dir, name)
		if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return full
		}
	}
	return name
}

// Template starts a new plugin.
const Template = `-- A Termide plugin, loaded again each time you save it.
-- Everything it can do: https://github.com/ermos/termide/blob/main/docs/plugins.md

termide.command {
  name = "Say hello",
  -- key = "ctrl+cmd+h",
  run = function()
    termide.say("Hello from " .. termide.root())
  end,
}

-- termide.on("command_finished", function(e)
--   if e.code ~= 0 then termide.notify(e.command .. " failed") end
-- end)
`
