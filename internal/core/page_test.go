package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/web"
)

func TestWebTarget(t *testing.T) {
	c := &Core{Home: t.TempDir()}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a b.html"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]Target{
		".": {Site: dir, URL: "/"}, "a b.html": {Site: dir, URL: "/a%20b.html"}, "~": {Site: c.Home, URL: "/"},
		"localhost:3000/x": {URL: "http://localhost:3000/x"}, "example.com": {URL: "https://example.com"}, "missing": {}, "file:///etc": {}, "": {},
	} {
		if got, err := c.WebTarget(in, dir); got != want || (err != nil) != (want == Target{}) {
			t.Errorf("%q: %+v %v, want %+v", in, got, err, want)
		}
	}
}

// An agent shows a page, reads its console, and shows it again after a change.
func TestAgentPage(t *testing.T) {
	if web.Find() == "" {
		t.Skip("Chrome is not installed")
	}
	c := newCore(t)
	c.Lock()
	t.Cleanup(func() { c.Unlock(); c.Stop() })
	caller := c.OpenTab(c.Home, "")
	dir := t.TempDir()
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call := func(r agent.Request) (agent.Response, error) {
		r.Pane = caller.ID
		c.Unlock()
		defer c.Lock()
		return c.handleRequest(r)
	}
	write("<p>One</p><script>nope()</script>")
	res, err := call(agent.Request{Kind: "web", Path: dir, Owned: true})
	if err != nil {
		t.Fatal(err)
	}
	w := res.Windows[0]
	if w.State != "page" || !w.Yours || !strings.HasPrefix(w.Output, "One") || !strings.Contains(w.Output, "[error] ReferenceError: nope") {
		t.Errorf("%+v", w)
	}
	if c.FocusedPane() != caller {
		t.Error("the keyboard moved")
	}
	write("<p>Two</p>")
	if res, err = call(agent.Request{Kind: "web", Path: dir, Owned: true}); err != nil || res.Windows[0].ID != w.ID || res.Windows[0].Output != "Two" {
		t.Errorf("again: %+v %v", res, err)
	}
	// Other pages take its place, unless both are needed.
	if err := os.WriteFile(filepath.Join(dir, "b.html"), []byte("<p>Three</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{filepath.Join(dir, "b.html"), strings.TrimSuffix(c.sites[dir].URL, "/"), filepath.Join(dir, "index.html")} {
		want := "Two"
		if strings.HasSuffix(page, "b.html") {
			want = "Three"
		}
		if res, err = call(agent.Request{Kind: "web", Path: page, Owned: true}); err != nil || res.Windows[0].ID != w.ID || res.Windows[0].Output != want {
			t.Errorf("%s: %+v %v", page, res, err)
		}
	}
	if res, err = call(agent.Request{Kind: "web", Path: filepath.Join(dir, "b.html"), Owned: true, New: true}); err != nil || res.Windows[0].ID == w.ID {
		t.Errorf("another: %+v %v", res, err)
	} else if _, err = call(agent.Request{Kind: "close", Window: res.Windows[0].ID}); err != nil {
		t.Error(err)
	}
	if _, err := call(agent.Request{Kind: "send", Window: w.ID, Text: "x"}); err == nil {
		t.Error("text was sent to a page")
	}
	if _, err := call(agent.Request{Kind: "move", Window: w.ID, Place: "wall"}); err == nil {
		t.Error("a page went in the wall")
	}
	if _, err := call(agent.Request{Kind: "close", Window: w.ID}); err != nil || c.Panes[w.ID] != nil {
		t.Errorf("close: %v", err)
	}
	c.Save()
	if len(c.pages) != 0 || len(c.sites) != 0 {
		t.Error("the page or its server is still there")
	}
}

func TestPlaceDown(t *testing.T) {
	c := newCore(t)
	c.Lock()
	defer c.Unlock()
	me := c.OpenTab(c.Home, "")
	tab := c.Tab()
	under := func(what, above, below string) {
		t.Helper()
		if k := tab.Root.Kids; tab.Root.Dir != Col || len(k) != 2 || k[0].Pane != above || k[1].Pane != below {
			t.Errorf("%s: %+v", what, tab.Root)
		}
		tab.Root = leaf(me.ID)
		c.Focus(me.ID)
	}

	p := c.ShowWeb(Target{App: "today"}, SplitD, Rect{})
	if tab.Focus != p.ID {
		t.Error("the plugin has no focus")
	}
	under("plugin", me.ID, p.ID)

	under("command", me.ID, c.RunNamed("dev", "true", c.Home, SplitD).ID)

	// That of an agent goes under it and leaves the keyboard where it is.
	c.Unlock()
	res, err := c.handleRequest(agent.Request{Pane: me.ID, Kind: "run", Command: "true", Place: "down"})
	c.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if tab.Focus != me.ID {
		t.Error("the keyboard moved")
	}
	under("agent", me.ID, res.Windows[0].ID)
}
