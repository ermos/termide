package core

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/ermos/termide/internal/term"
)

// maxWindows is how many terminals the agents of a tab may have open.
const maxWindows = 4

// alreadyRuns is what an agent reads when it starts something twice.
const alreadyRuns = `This command already runs in this window, so no other one was opened. To start it again, press ctrl+c there with "send" first.`

// windowFor finds the window where an agent runs a command rather than in a new one:
// the one where it already runs, even if the user started it, or one of its own that is
// done. An output that the agent has not read yet stays, and so does what the user uses.
func (c *Core) windowFor(caller *Pane, command, cwd string, place Place) (p *Pane, running bool) {
	command = strings.TrimSpace(command)
	best := 0
	for _, t := range c.Tabs {
		for _, id := range t.Panes() {
			o := c.Panes[id]
			if o == nil || o == caller || o.Kind != Terminal || o.Exited || o.Session == nil || o.Agent != nil {
				continue
			}
			if _, err := c.visible(caller, id); err != nil {
				continue
			}
			last := o.Screen.LastCommand()
			if last.Running || o.Command != "" && !o.Finished {
				text, dir := o.Command, o.ranIn
				if text == "" || o.Finished { // typed there
					text, dir = strings.TrimSpace(last.Text), o.CWD
				}
				if text == command && sameDir(dir, cwd) {
					return o, true
				}
				continue
			}
			if o.Owner != caller.ID || !o.Finished || o.kept || o.typing || !o.Session.AtShell() ||
				t.Wall != nil && t.Wall.Big == id || t == c.Tab() && t.Focus == id ||
				place != "" && string(place) != c.describe(o, caller, 0).Place {
				continue
			}
			rank := 0
			switch {
			case o.Command == command && sameDir(o.ranIn, cwd):
				rank = 3
			case o.seen && o.Code == 0:
				rank = 2
			case o.seen:
				rank = 1
			}
			if rank > best {
				p, best = o, rank
			}
		}
	}
	return p, false
}

// makeRoom makes sure that an agent may open one more terminal, by closing a finished
// one if there are too many. Those that the user typed in are theirs and do not count.
func (c *Core) makeRoom(caller *Pane) error {
	home := c.TabOf(caller.ID)
	for {
		var open []string
		var old *Pane
		best := 0
		for _, t := range c.Tabs {
			for _, id := range t.Panes() {
				o := c.Panes[id]
				if o == nil || o.Kind != Terminal || o.Owner == "" || o.kept ||
					o.Owner != caller.ID && t != home && t.Annex != home.ID {
					continue
				}
				open = append(open, fmt.Sprintf("%s (%s)", id, c.Label(o)))
				if !o.Finished && !o.Exited || o.Screen.LastCommand().Running || t.Fixed(id) ||
					t.Wall != nil && t.Wall.Big == id || t == c.Tab() && t.Focus == id {
					continue
				}
				rank := 1
				if o.seen {
					rank += 2
				}
				if o.Code == 0 {
					rank++
				}
				if rank > best {
					old, best = o, rank
				}
			}
		}
		if len(open) < maxWindows {
			return nil
		}
		if old == nil {
			return fmt.Errorf("%d windows are open already, which is the most: %s. Run this in your built-in shell, or close one that the user no longer needs",
				len(open), strings.Join(open, ", "))
		}
		c.Close(old.ID)
	}
}

// rerun runs a command of an agent in a window that is done, from the folder cwd if it
// is not empty.
func (c *Core) rerun(p *Pane, command, cwd string) {
	line := strings.TrimSpace(command)
	if cwd == "" {
		cwd = p.CWD
	} else if !sameDir(p.CWD, cwd) {
		line = "cd '" + strings.ReplaceAll(cwd, "'", `'\''`) + "' && " + line
	}
	p.Command, p.ranIn = strings.TrimSpace(command), cwd
	p.Finished, p.kept, p.seen = false, false, false
	p.Session.Write(unrecorded + term.CommandLine(line))
}

// starting tells whether the shell has not started the command of a window yet, whose
// last output is then that of the command before.
func (p *Pane) starting() bool {
	cmd := p.Screen.LastCommand()
	return p.Command != "" && !p.Finished && !cmd.Running && cmd.Count > 0 && p.Screen.StartsCommands()
}

func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// pageFor finds the web window where an agent shows something: the one that shows it
// already, even if the user opened it, or else the last one it opened, unless it asks
// for another.
func (c *Core) pageFor(caller *Pane, w Target, another bool) (p *Pane, same bool) {
	for _, t := range c.Tabs {
		for _, id := range t.Panes() {
			o := c.Panes[id]
			if o == nil || o.Kind != Web {
				continue
			}
			if _, err := c.visible(caller, id); err != nil {
				continue
			}
			if c.shows(o, w) {
				return o, true
			}
			if o.Owner == caller.ID && !another {
				p = o
			}
		}
	}
	return p, false
}

// shows tells whether a web window has a target, however its address is written.
func (c *Core) shows(p *Pane, w Target) bool {
	if w.App != "" || p.App != "" {
		return p.App == w.App
	}
	if p.Site == w.Site && p.URL == w.URL {
		return true
	}
	at := c.Address(&Pane{Site: w.Site, URL: w.URL})
	return sameAddress(c.Address(p), at) && (p.Site == w.Site || strings.HasPrefix(at, "http"))
}

func sameAddress(a, b string) bool {
	x, err := url.Parse(a)
	if err != nil {
		return false
	}
	y, err := url.Parse(b)
	return err == nil && plain(x) == plain(y)
}

// plain writes an address in one way only.
func plain(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		host = "localhost"
	}
	if u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
		port = ""
	}
	path := strings.TrimSuffix(strings.TrimSuffix(u.EscapedPath(), "index.html"), "/")
	return u.Scheme + "://" + host + ":" + port + path + "?" + u.RawQuery + "#" + u.EscapedFragment()
}
