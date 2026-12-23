package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/web"
)

// loadTime is how long an agent waits for a page.
const loadTime = 10 * time.Second

// Target is what a web window shows: an address, a folder or a plugin.
type Target struct {
	URL  string // only the path if Site is set
	Site string
	App  string
}

// WebTarget reads what the user or an agent asks to see: an address, or the path of
// a folder or a file.
func (c *Core) WebTarget(s, cwd string) (Target, error) {
	s = strings.TrimSpace(s)
	address, bad := web.Address(s)
	if bad == nil && strings.Contains(s, "://") {
		return Target{URL: address}, nil
	}
	path := s
	if rest, ok := strings.CutPrefix(s, "~"); ok && (rest == "" || rest[0] == '/') {
		path = c.Home + rest
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	if info, err := os.Stat(path); err == nil && s != "" {
		if info.IsDir() {
			return Target{Site: filepath.Clean(path), URL: "/"}, nil
		}
		return Target{Site: filepath.Dir(path), URL: "/" + url.PathEscape(filepath.Base(path))}, nil
	}
	if bad != nil {
		return Target{}, fmt.Errorf("%q is neither an address nor a file", s)
	}
	return Target{URL: address}, nil
}

// ShowWeb opens a web window in the current tab, or shows the one that has the same
// target. A floating window takes the place r, if it is not empty.
func (c *Core) ShowWeb(w Target, place Place, r Rect) *Pane {
	t := c.Tab()
	if t == nil {
		return nil
	}
	for _, id := range t.Panes() {
		if p := c.Panes[id]; p != nil && p.Kind == Web && p.shows(w) {
			c.Focus(id)
			return p
		}
	}
	p := c.newWeb(w, "")
	switch place {
	case Floating:
		if r == (Rect{}) {
			r = floatRect
		}
		t.Floats = append(t.Floats, &Float{Pane: p.ID, Rect: t.cascade(r)})
	case NewTab:
		c.addTab(&Tab{ID: newID(), Root: leaf(p.ID), Focus: p.ID})
	case SplitD:
		c.tile(t, p.ID, c.tileFocus(t), Col)
	default:
		c.tile(t, p.ID, c.tileFocus(t), Row)
	}
	c.Focus(p.ID)
	return p
}

func (p *Pane) shows(w Target) bool {
	if w.App != "" || p.App != "" {
		return p.App == w.App
	}
	return p.Site == w.Site && p.URL == w.URL
}

func (c *Core) newWeb(w Target, owner string) *Pane {
	p := &Pane{ID: newID(), Kind: Web, URL: w.URL, Site: w.Site, App: w.App, Owner: owner}
	c.Panes[p.ID] = p
	return p
}

// GoWeb shows something else in a web window. Its folder stays served, so that the
// way back works.
func (c *Core) GoWeb(p *Pane, w Target) {
	if p.URL = w.URL; w.Site != "" {
		p.Site = w.Site
	}
	if p.Page == nil {
		return // it starts when it is drawn
	}
	address, err := c.locate(p)
	if err != nil {
		c.Say(err.Error())
		return
	}
	p.Page.Go(address)
}

// locate returns the address of a window, starting the server of its folder.
func (c *Core) locate(p *Pane) (string, error) {
	if p.Site == "" || !strings.HasPrefix(p.URL, "/") {
		return p.URL, nil
	}
	s := c.sites[p.Site]
	if s == nil {
		dir := p.Site
		var err error
		if s, err = web.Serve(dir, func() { c.siteChanged(dir) }); err != nil {
			return "", err
		}
		c.sites[dir], c.packNames[dir] = s, web.PackName(dir)
	}
	return s.URL + strings.TrimPrefix(p.URL, "/"), nil
}

// siteChanged loads the pages of a folder again. It takes the lock.
func (c *Core) siteChanged(dir string) {
	c.Lock()
	defer c.Unlock()
	s := c.sites[dir]
	if s != nil {
		c.packNames[dir] = web.PackName(dir)
	}
	for _, p := range c.Panes {
		if s != nil && p.Page != nil && strings.HasPrefix(p.Page.Info().URL, s.URL) {
			p.Page.Reload()
		}
	}
}

// StartPage loads what a web window shows, if it is not there yet.
func (c *Core) StartPage(p *Pane) error {
	var pack *web.Pack
	if p.App != "" {
		if pack = c.Packs(p.App); pack == nil {
			c.dropPage(p)
			return fmt.Errorf("the plugin %s is off or was removed", p.App)
		}
		if pack != p.Pack {
			c.dropPage(p) // its files changed
		}
	}
	if p.Page != nil {
		return nil
	}
	o := web.Options{
		Dark: c.dark, Theme: c.palette, Changed: func() { c.Redraw() },
		Say: func(s string) { c.Lock(); c.Say(s); c.Unlock() },
		Open: func(address string) {
			c.Lock()
			defer c.Unlock()
			if c.TabOf(p.ID) == c.Tab() {
				c.ShowWeb(Target{URL: address}, Side, Rect{})
			}
		},
	}
	if pack != nil {
		o.URL, o.Files, o.Origin, o.Online = pack.URL(), pack.Files, pack.Origin(), pack.Can("network")
		o.Call = func(method string, args json.RawMessage) (any, error) { return c.PackCall(p, method, args) }
	} else {
		var err error
		if o.URL, err = c.locate(p); err != nil {
			return err
		}
	}
	p.Page, p.Pack = c.browser.Open(o), pack
	c.pages[p.ID] = p.Page
	return nil
}

func (c *Core) dropPage(p *Pane) {
	if p.Page != nil {
		p.Page.Close()
		delete(c.pages, p.ID)
		p.Page, p.Pack = nil, nil
	}
}

// Address is where a web window is now.
func (c *Core) Address(p *Pane) string {
	if p.Page != nil {
		return p.Page.Info().URL
	}
	if s := c.sites[p.Site]; s != nil && strings.HasPrefix(p.URL, "/") {
		return s.URL + p.URL[1:]
	}
	return p.URL
}

// PluginName is the name of the plugin that a web window shows, installed or served
// from its folder, or nothing if it shows something else.
func (c *Core) PluginName(p *Pane) string {
	if p.Pack != nil {
		return p.Pack.Name
	}
	if p.App != "" {
		return p.App
	}
	if s := c.sites[p.Site]; s != nil {
		if at := c.Address(p); !strings.HasPrefix(at, "http") || strings.HasPrefix(at, s.URL) {
			return c.packNames[p.Site]
		}
	}
	return ""
}

func (c *Core) webLabel(p *Pane) string {
	if name := c.PluginName(p); name != "" {
		return name
	}
	if p.Page != nil {
		if t := p.Page.Info().Title; t != "" && t != "about:blank" {
			return t
		}
	}
	if p.Site != "" {
		return filepath.Base(p.Site)
	}
	if u, err := url.Parse(p.URL); err == nil && u.Host != "" {
		return u.Host
	}
	return "Web page"
}

// syncPages keeps the addresses of web windows for the next start, and ends what
// closed windows leave.
func (c *Core) syncPages() {
	used := map[string]bool{}
	for _, p := range c.Panes {
		if p.Kind != Web {
			continue
		}
		used[p.Site] = true
		if p.Page == nil || p.App != "" {
			continue
		}
		at := p.Page.Info().URL
		if s := c.sites[p.Site]; s != nil && strings.HasPrefix(at, s.URL) {
			p.URL = "/" + strings.TrimPrefix(at, s.URL)
		} else if strings.HasPrefix(at, "http") {
			p.URL = at
		}
	}
	for id, page := range c.pages {
		if p := c.Panes[id]; p == nil || p.Page != page {
			page.Close()
			delete(c.pages, id)
		}
	}
	for dir, s := range c.sites {
		if !used[dir] {
			s.Close()
			delete(c.sites, dir)
			delete(c.packNames, dir)
		}
	}
}

// SetPageTheme gives the colors of the theme to web pages.
func (c *Core) SetPageTheme(dark bool, colors map[string]string) {
	c.dark, c.palette = dark, colors
	for _, page := range c.pages {
		page.SetTheme(dark, colors)
	}
}

/* Agents and the command line */

func (c *Core) controlWeb(caller *Pane, r agent.Request) (agent.Response, error) {
	cwd := r.CWD
	if cwd == "" {
		if cwd = caller.CWD; caller.Agent != nil && caller.Agent.CWD != "" {
			cwd = caller.Agent.CWD
		}
	}
	w, err := c.WebTarget(r.Path, cwd)
	if err != nil {
		return agent.Response{}, err
	}
	if web.Find() == "" {
		return agent.Response{}, web.ErrNoChrome
	}
	if !r.Owned { // typed by the user
		if c.TabOf(caller.ID) != c.Tab() {
			c.Focus(caller.ID)
		}
		p := c.ShowWeb(w, Place(r.Place), Rect{})
		return agent.Response{}, c.StartPage(p)
	}
	c.syncPages()
	for _, p := range c.Panes {
		if p.Kind == Web && p.Owner == caller.ID && p.shows(w) && p.Page != nil {
			p.Page.Reload()
			return c.readPage(p, caller, r.Lines)
		}
	}
	p := c.newWeb(w, caller.ID)
	place := Place(r.Place)
	if place == "" {
		place = Side
	}
	if err = c.move(p, caller, place); err == nil {
		err = c.StartPage(p)
	}
	if err != nil {
		c.Close(p.ID)
		return agent.Response{}, err
	}
	return c.readPage(p, caller, r.Lines)
}

// readPage returns what a page says once it is loaded, with its console.
func (c *Core) readPage(p, caller *Pane, lines int) (agent.Response, error) {
	if err := c.StartPage(p); err != nil {
		return agent.Response{}, err
	}
	page := p.Page
	c.Unlock()
	page.Settle(loadTime)
	text, err := page.Text()
	info, logs := page.Info(), page.Logs()
	c.Lock()
	if c.Panes[p.ID] != p {
		return agent.Response{}, errors.New("the window was closed")
	}
	if info.Err != "" {
		err = errors.New(info.Err)
	}
	if err != nil {
		return agent.Response{}, err
	}
	if lines <= 0 {
		lines = defaultLines
	}
	lines = min(lines, maxLines)
	out := strings.Split(strings.TrimSpace(text), "\n")
	if len(out) > lines {
		out = append(out[:lines], "…")
	}
	if len(logs) > 0 {
		out = append(out, "", "Console:")
		for _, l := range logs[max(0, len(logs)-lines):] {
			out = append(out, "["+l.Level+"] "+l.Text)
		}
	}
	if d := info.Dialog; d != nil {
		out = append(out, "", "The page waits for the user to answer: "+d.Message)
	}
	w := c.describe(p, caller, 0)
	w.Output = strings.Join(out, "\n")
	return agent.Response{Windows: []agent.Window{w}}, nil
}
