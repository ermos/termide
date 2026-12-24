package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/vt"
	"github.com/ermos/termide/internal/web"
)

const (
	defaultLines = 80
	maxLines     = 2000
	maxWait      = 10 * time.Minute
	// unrecorded starts the commands of agents, see shell.EnvUnrecorded.
	unrecorded = " "
)

// handleRequest serves the command line and the MCP server. Requests come from
// inside a terminal, which decides what they may see: the windows of its own
// tab, and only those it opened may be written to or closed.
func (c *Core) handleRequest(r agent.Request) (agent.Response, error) {
	c.Lock()
	defer c.Unlock()
	caller := c.Panes[r.Pane]
	if caller == nil {
		return agent.Response{}, errors.New("this terminal is closed")
	}
	switch r.Kind {
	case "notify":
		go c.Notify("Termide", r.Message)
	case "open":
		return c.controlOpen(caller, r)
	case "web":
		return c.controlWeb(caller, r)
	case "run":
		return c.controlRun(caller, r)
	case "list":
		out := agent.Response{Windows: []agent.Window{}}
		for _, t := range c.Tabs {
			for _, id := range t.Panes() {
				p := c.Panes[id]
				if p != nil && (p.Kind == Terminal || p.Kind == Web) && p != caller && (p.Owner == caller.ID || c.same(id, caller.ID)) {
					out.Windows = append(out.Windows, c.describe(p, caller, 0))
				}
			}
		}
		return out, nil
	case "notes":
		return c.listNotes(c.TabOf(caller.ID)), nil
	case "read_note", "write_note":
		return c.controlNote(c.TabOf(caller.ID), r)
	case "read", "wait":
		p, err := c.visible(caller, r.Window)
		if err != nil {
			return agent.Response{}, err
		}
		if p.Kind == Web {
			return c.readPage(p, caller, r.Lines)
		}
		if r.Kind == "wait" {
			if p, err = c.wait(p.ID, r.Text, r.Timeout); err != nil {
				return agent.Response{}, err
			}
		}
		return c.window(p, caller, r.Lines), nil
	case "send":
		p, err := c.owned(caller, r.Window)
		if err != nil {
			return agent.Response{}, err
		}
		if p.Kind == Web {
			return agent.Response{}, errors.New("this window shows a web page, it takes no text")
		}
		return c.controlSend(p, caller, r)
	case "move":
		p, err := c.owned(caller, r.Window)
		if err != nil {
			return agent.Response{}, err
		}
		return c.window(p, caller, 0), c.move(p, caller, Place(r.Place))
	case "close":
		p, err := c.owned(caller, r.Window)
		if err != nil {
			return agent.Response{}, err
		}
		if c.TabOf(p.ID).Fixed(p.ID) {
			return agent.Response{}, errLocked
		}
		c.Close(p.ID)
	default:
		return agent.Response{}, fmt.Errorf("unknown request %q", r.Kind)
	}
	return agent.Response{}, nil
}

func (c *Core) visible(caller *Pane, id string) (*Pane, error) {
	p := c.Panes[id]
	if p == nil || p.Kind != Terminal && p.Kind != Web || p.Owner != caller.ID && !c.same(id, caller.ID) {
		return nil, fmt.Errorf("there is no window %q in this tab", id)
	}
	return p, nil
}

func (c *Core) owned(caller *Pane, id string) (*Pane, error) {
	p, err := c.visible(caller, id)
	if err == nil && p.Owner != caller.ID {
		err = fmt.Errorf("window %q belongs to the user, it can only be read", id)
	}
	return p, err
}

func (c *Core) describe(p, caller *Pane, lines int) agent.Window {
	w := agent.Window{
		ID: p.ID, Title: c.Label(p), Command: p.Command, CWD: p.CWD,
		Yours: p.Owner == caller.ID, State: "idle", Place: "side",
	}
	if t := c.TabOf(p.ID); t != nil {
		if t.OnWall(p.ID) {
			w.Place = "wall"
		} else if t.float(p.ID) != nil {
			w.Place = "float"
		}
	}
	if p.Kind == Web {
		w.State, w.Command, w.CWD = "page", c.Address(p), p.Site
		return w
	}
	cmd := p.Screen.LastCommand()
	switch {
	case p.Exited:
		w.State, w.ExitCode = "exited", &p.ExitCode
	case cmd.Running || p.Command != "" && !p.Finished:
		w.State = "running"
	case cmd.Count > 0:
		w.State, w.ExitCode = "finished", &cmd.Code
	}
	if lines > 0 && !p.starting() {
		// The output of a command is more useful than the prompts around it.
		if !p.Screen.View(0, nil).Alt && (cmd.Running || cmd.Count > 0 && cmd.Text != "") {
			w.Output = p.Screen.CommandOutput(lines)
		} else {
			w.Output = p.Screen.Tail(lines)
		}
	}
	return w
}

func (c *Core) window(p, caller *Pane, lines int) agent.Response {
	if lines <= 0 {
		lines = defaultLines
	}
	if p.Owner == caller.ID && p.Finished {
		p.seen = true
	}
	return agent.Response{Windows: []agent.Window{c.describe(p, caller, min(lines, maxLines))}}
}

func (c *Core) controlOpen(caller *Pane, r agent.Request) (agent.Response, error) {
	path := r.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(caller.CWD, path)
	}
	if info, err := os.Stat(path); err != nil {
		return agent.Response{}, err
	} else if !info.Mode().IsRegular() {
		return agent.Response{}, fmt.Errorf("%s is not a file", path)
	}
	if web.IsPack(path) {
		c.OnPack(path)
		c.Redraw()
		return agent.Response{}, nil
	}
	t := c.TabOf(caller.ID)
	c.reveal(t, func() { c.OpenFile(t, File{Path: path}) })
	if c.OnOpen != nil {
		c.OnOpen(path, r.Line)
	}
	return agent.Response{}, nil
}

// reveal runs a change made by an agent without taking the user away from the
// tab and window they are using.
func (c *Core) reveal(t *Tab, fn func()) {
	active, focus := c.Tab(), t.Focus
	typing := active.Focus
	fn()
	if t.Root.Contains(t.Spot(focus)) || t.float(focus) != nil {
		t.Focus = focus
	}
	c.front(active)
	if active.Root.Contains(active.Spot(typing)) || active.float(typing) != nil {
		active.Focus = typing // it may be the notes, which went to t and back
	}
	c.updateRoot()
	c.Redraw()
}

func (c *Core) controlRun(caller *Pane, r agent.Request) (agent.Response, error) {
	if strings.TrimSpace(r.Command) == "" {
		return agent.Response{}, errors.New("the command is empty")
	}
	cwd := r.CWD
	if cwd == "" {
		if cwd = caller.CWD; caller.Agent != nil && caller.Agent.CWD != "" {
			cwd = caller.Agent.CWD
		}
	} else if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(caller.CWD, cwd)
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return agent.Response{}, fmt.Errorf("%s is not a directory", cwd)
	}
	var p *Pane
	running := false
	if r.Window != "" {
		var err error
		if p, err = c.owned(caller, r.Window); err != nil {
			return agent.Response{}, err
		}
		if p.Session == nil || p.Screen.LastCommand().Running || p.Command != "" && !p.Finished {
			return agent.Response{}, fmt.Errorf("window %q is busy, leave window empty", r.Window)
		}
		if r.CWD == "" {
			cwd = "" // where it is
		}
	} else if !r.New {
		p, running = c.windowFor(caller, r.Command, cwd, Place(r.Place))
	}
	switch {
	case running:
	case p != nil:
		if p.Command != strings.TrimSpace(r.Command) {
			p.Name = "" // it was that of the command before
		}
		c.rerun(p, r.Command, cwd)
	default:
		if err := c.makeRoom(caller); err != nil {
			return agent.Response{}, err
		}
		p = c.runFor(caller.ID, r.Command, cwd)
		place := Place(r.Place)
		if place == "" {
			place = OnWall
		}
		if err := c.move(p, caller, place); err != nil {
			c.Close(p.ID)
			return agent.Response{}, err
		}
	}
	if r.Message != "" && !running {
		p.Name = r.Message
	}
	if r.Timeout > 0 {
		var err error
		if p, err = c.wait(p.ID, "", r.Timeout); err != nil {
			return agent.Response{}, err
		}
	}
	res := c.window(p, caller, r.Lines)
	if running {
		res.Message = alreadyRuns
	}
	return res, nil
}

var errLocked = errors.New("the user locked this tab, its windows stay where they are")

// move places a window of an agent. A new window is not in any tab yet.
func (c *Core) move(p, caller *Pane, place Place) error {
	home := c.TabOf(caller.ID)
	from := c.TabOf(p.ID)
	if from.Fixed(p.ID) {
		return errLocked
	}
	if home.Locked && (place == Side || place == SplitD) {
		if place = OnWall; p.Kind == Web {
			place = NewTab
		}
	}
	take := func() {
		if from != nil {
			c.detach(from, p.ID)
			if len(from.Panes()) == 0 {
				c.Tabs = slices.DeleteFunc(c.Tabs, func(t *Tab) bool { return t == from })
				c.regroup()
			}
		}
	}
	switch place {
	case OnWall, "shelf": // which hid windows from the user
		if p.Kind == Web {
			return errors.New("a web page does not go in the wall, use side, down, float or tab")
		}
		if from != nil && from.OnWall(p.ID) && (from == home || from.Annex == home.ID) {
			return nil
		}
		c.reveal(home, func() {
			take()
			to := c.wallOf(home)
			c.toWall(to, p.ID, caller.ID)
		})
	case Side:
		c.reveal(home, func() { take(); c.attach(home, caller.ID, p.ID) })
	case SplitD:
		c.reveal(home, func() { take(); c.tile(home, p.ID, caller.ID, Col) })
	case Floating:
		c.reveal(home, func() {
			take()
			home.Floats = append(home.Floats, &Float{Pane: p.ID, Rect: home.cascade(Rect{0.42, 0.08, 0.54, 0.5})})
		})
	case NewTab:
		c.reveal(home, func() {
			take()
			c.Tabs = slices.Insert(c.Tabs, c.after(home), &Tab{ID: newID(), Root: leaf(p.ID), Focus: p.ID})
		})
	default:
		return fmt.Errorf("unknown place %q, use wall, side, down, float or tab", place)
	}
	return nil
}

// attach stacks a window in the column on the right of its agent.
func (c *Core) attach(t *Tab, agentPane, pane string) {
	t.Zoom = false
	var side []string
	for _, id := range t.Root.Panes() {
		if p := c.Panes[id]; p != nil && p.Owner == agentPane && p.Kind == Terminal {
			side = append(side, id)
		}
	}
	if len(side) >= maxSide {
		// Make room by moving the oldest one to the wall, a finished one if possible.
		old := side[0]
		for _, id := range side {
			if c.Panes[id].Finished {
				old = id
				break
			}
		}
		c.toWall(t, old, "")
		side = slices.DeleteFunc(side, func(id string) bool { return id == old })
	}
	if len(side) > 0 {
		t.Root.Split(side[len(side)-1], Col, pane)
		t.Root.even(pane)
		return
	}
	if !t.Root.Contains(agentPane) {
		c.tile(t, pane, "", Row) // the agent itself floats or is hidden
		return
	}
	t.Root.Split(agentPane, Row, pane)
	t.Root.weigh(agentPane, 0.55)
}

// even gives the same share to every tile of the split holding pane.
func (n *Node) even(pane string) {
	for i, k := range n.Kids {
		if k.Pane == pane {
			for j := range n.Weights {
				n.Weights[j] = 1
			}
			return
		}
		n.Kids[i].even(pane)
	}
}

// weigh gives pane a share of the room it splits with the tile after it.
func (n *Node) weigh(pane string, share float32) {
	for i, k := range n.Kids {
		if k.Pane == pane && i+1 < len(n.Kids) {
			both := n.Weights[i] + n.Weights[i+1]
			n.Weights[i], n.Weights[i+1] = both*share, both*(1-share)
			return
		}
		k.weigh(pane, share)
	}
}

var keyNames = map[string]vt.Key{
	"enter": vt.KeyEnter, "escape": vt.KeyEscape, "tab": vt.KeyTab, "backspace": vt.KeyBackspace,
	"up": vt.KeyUp, "down": vt.KeyDown, "left": vt.KeyLeft, "right": vt.KeyRight,
	"home": vt.KeyHome, "end": vt.KeyEnd, "pageup": vt.KeyPageUp, "pagedown": vt.KeyPageDown,
	"delete": vt.KeyDelete,
}

func (c *Core) controlSend(p, caller *Pane, r agent.Request) (agent.Response, error) {
	if p.Session == nil {
		return agent.Response{}, errors.New("the program has exited")
	}
	var keys strings.Builder
	for _, k := range r.Keys {
		name := strings.ToLower(k)
		if letter, ok := strings.CutPrefix(name, "ctrl+"); ok && len(letter) == 1 {
			keys.WriteString(p.Screen.EncodeCtrl(rune(letter[0]), 0))
		} else if key, ok := keyNames[name]; ok {
			keys.WriteString(p.Screen.EncodeKey(key, 0))
		} else {
			return agent.Response{}, fmt.Errorf("unknown key %q", k)
		}
	}
	text := r.Text
	if p.Screen.LastCommand().Running || !p.Session.AtShell() {
		p.typing = false
	} else if text != "" && !p.typing {
		text, p.typing = unrecorded+text, true
	}
	if text != "" {
		p.Session.Write(p.Screen.EncodePaste(text))
	}
	for _, k := range r.Keys {
		switch strings.ToLower(k) {
		case "enter", "ctrl+c", "ctrl+u", "ctrl+m", "ctrl+j":
			p.typing = false // the next text starts a line
		}
	}
	id := p.ID
	c.pause(submitDelay)
	if p = c.Panes[id]; p == nil || p.Session == nil {
		return agent.Response{}, errors.New("the window was closed")
	}
	p.Session.Write(keys.String())
	// Give the program a moment to react, so the reply shows the effect.
	c.pause(2 * submitDelay)
	if p = c.Panes[id]; p == nil {
		return agent.Response{}, errors.New("the window was closed")
	}
	return c.window(p, caller, r.Lines), nil
}

func (c *Core) pause(d time.Duration) {
	c.Unlock()
	time.Sleep(d)
	c.Lock()
}

// wait blocks until the command of a window ends, or until text appears in its
// output. Reaching the timeout is not an error: the state tells.
func (c *Core) wait(id, text string, seconds int) (*Pane, error) {
	timeout := min(time.Duration(max(seconds, 1))*time.Second, maxWait)
	deadline := time.Now().Add(timeout)
	for {
		p := c.Panes[id]
		if p == nil {
			return nil, errors.New("the window was closed")
		}
		cmd := p.Screen.LastCommand()
		over := p.Exited || !cmd.Running && (p.Command == "" || p.Finished)
		if over || text != "" && !p.starting() && strings.Contains(p.Screen.CommandOutput(maxLines), text) {
			return p, nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			return p, nil
		}
		changed := c.changed
		c.Unlock()
		// Output does not signal, so that a chatty program stays cheap.
		select {
		case <-changed:
		case <-time.After(min(left, 100*time.Millisecond)):
		}
		c.Lock()
	}
}
