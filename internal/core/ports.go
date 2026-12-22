package core

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/ermos/termide/internal/ports"
	"github.com/ermos/termide/internal/term"
)

const (
	portsInterval = 3 * time.Second
	quietInterval = 20 * time.Second
	portsSettle   = 9 * time.Second // after the last output of a terminal
	stopTimeout   = 8 * time.Second

	firstRandomPort = 49152 // the system picks them from there
)

// Listener is a program that listens on a port, with its window if it has one.
type Listener struct {
	ports.Listener
	Pane string
}

// ownPorts lists the ports of the windows. It must not run under the lock, and
// nor must everyPort.
func (c *Core) ownPorts() []Listener {
	owners := c.terms.Processes()
	if len(owners) == 0 {
		return nil
	}
	return owned(ports.List(slices.Collect(maps.Keys(owners))...), owners)
}

// everyPort takes a second or more, as it looks at the whole machine.
func (c *Core) everyPort() []Listener { return owned(ports.List(), c.terms.Processes()) }

func owned(list []ports.Listener, owners map[int]string) []Listener {
	out := make([]Listener, len(list))
	for i, l := range list {
		out[i] = Listener{l, owners[l.PID]}
	}
	return out
}

// scanPorts refreshes the ports of the windows.
func (c *Core) scanPorts() {
	c.scan.Lock() // so that an old answer never replaces a newer one
	defer c.scan.Unlock()
	list := c.ownPorts()
	c.Lock()
	defer c.Unlock()
	if !slices.Equal(list, c.listeners) {
		c.listeners = list
		c.Redraw()
	}
}

// Ports returns the ports that the programs of a window listen on.
func (c *Core) Ports(pane string) []Listener {
	p := c.Panes[pane]
	var out []Listener
	for _, l := range c.listeners {
		// Agents open random ports for their own use.
		if l.Pane != pane || p != nil && p.Agent != nil && l.Port >= firstRandomPort {
			continue
		}
		if !slices.ContainsFunc(out, func(o Listener) bool { return o.Port == l.Port }) {
			out = append(out, l)
		}
	}
	return out
}

// AllPorts lists the ports in use under the lock: those of the windows at once,
// then all of them.
func (c *Core) AllPorts(then func(list []Listener, all bool)) {
	then(c.listeners, false)
	go func() {
		list := c.everyPort()
		c.Lock()
		defer c.Unlock()
		then(list, true)
		c.Redraw()
	}()
}

// findTaken looks for the program behind the failure of a command.
func (c *Core) findTaken(p *Pane) {
	port, hint := ports.Taken(p.Screen.CommandOutput(200)), p.Hint
	if port == 0 {
		return
	}
	go func() {
		for _, look := range []func() []Listener{c.ownPorts, c.everyPort} {
			list := look()
			i := slices.IndexFunc(list, func(l Listener) bool { return l.Port == port })
			if i < 0 {
				continue
			}
			c.Lock()
			defer c.Unlock()
			if p.Hint == hint {
				p.Taken = &list[i]
				c.Redraw()
			}
			return
		}
	}()
}

// FreePort stops the program behind a port. then runs under the lock.
func (c *Core) FreePort(l Listener, then func(error)) {
	p := c.Panes[l.Pane]
	alone := p == nil || p.Agent != nil // Ctrl+C would reach the agent as well
	go func() {
		err := c.freePort(l, alone)
		c.scanPorts()
		c.Lock()
		defer c.Unlock()
		then(err)
		c.Redraw()
	}()
}

func (c *Core) freePort(l Listener, alone bool) error {
	// The list may be old, and its process number used by another program.
	held := func() bool { return slices.Contains(ports.List(l.PID), l.Listener) }
	start, insisted := time.Now(), false
	for first := true; held(); first = false {
		switch waited := time.Since(start); {
		case first:
			if err := c.terms.Stop(l.PID, alone); err != nil {
				return fmt.Errorf("cannot stop %s: %w", l.Program, err)
			}
		case waited > stopTimeout:
			return fmt.Errorf("%s still holds port %d", l.Program, l.Port)
		case waited > stopTimeout/2 && !insisted:
			insisted = true
			_ = c.terms.Stop(l.PID, true)
		}
		time.Sleep(150 * time.Millisecond)
	}
	return nil
}

// Retry runs the last command of a window again.
func (c *Core) Retry(p *Pane) {
	cmd := p.Screen.LastCommand()
	text := cmd.Text
	if text == "" {
		text = p.Command
	}
	if cmd.Running || text == "" || p.Session == nil {
		return
	}
	p.Hint, p.Finished = nil, false
	c.Input(p.ID, "\x15"+term.CommandLine(text)) // Ctrl+U drops what was being typed
}
