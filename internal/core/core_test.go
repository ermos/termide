package core

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ermos/termide/internal/agent"
)

func newCore(t *testing.T) *Core {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	c, err := New(filepath.Join(home, ".termide"), home, "/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	c.Config.Shell = "/bin/zsh"
	t.Cleanup(func() { c.terms.CloseAll() })
	return c
}

func eventually(t *testing.T, c *Core, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		c.Lock()
		done := ok()
		c.Unlock()
		if done {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func TestLayout(t *testing.T) {
	n := leaf("a")
	n.Split("a", Row, "b")
	n.Split("b", Col, "c")
	n.Split("a", Row, "d") // a d | b / c
	rects, dividers := n.Layout(Rect{0, 0, 1, 1})
	if rects["a"].W != 0.25 || rects["d"].X != 0.25 || rects["c"] != (Rect{0.5, 0.5, 0.5, 0.5}) || len(dividers) != 3 {
		t.Fatalf("%+v %+v", rects, dividers)
	}
	for _, tt := range []struct {
		from string
		to   Direction
		want string
	}{{"a", Right, "d"}, {"d", Right, "b"}, {"c", Up, "b"}, {"c", Left, "d"}, {"a", Left, ""}} {
		if got := neighbour(rects, tt.from, tt.to); got != tt.want {
			t.Errorf("from %s towards %d: %q, want %q", tt.from, tt.to, got, tt.want)
		}
	}
	dividers[0].Move(0.4)
	if rects, _ = n.Layout(Rect{0, 0, 1, 1}); math.Abs(float64(rects["a"].W-0.4)) > 1e-5 || math.Abs(float64(rects["b"].X-0.5)) > 1e-5 {
		t.Errorf("after moving a divider: %+v", rects)
	}
	n = n.Remove("b")
	if got := strings.Join(n.Panes(), ""); got != "adc" || len(n.Kids) != 3 {
		t.Errorf("after removal: %s", got)
	}
}

func TestTemporaryWindows(t *testing.T) {
	c := newCore(t)
	c.Lock()
	first := c.OpenTab(c.Home, "").ID
	tab := c.Tab()

	c.ToggleScratch()
	scratch := tab.Focus
	if scratch == first || tab.float(scratch) == nil {
		t.Fatal("no scratch terminal")
	}
	c.ToggleScratch()
	if tab.Focus != first || len(tab.Floats) != 0 {
		t.Fatal("the scratch terminal did not hide")
	}
	c.ToggleScratch()
	if tab.Focus != scratch {
		t.Fatal("the same scratch terminal must come back")
	}
	c.ToggleFloat()
	if !tab.Root.Contains(scratch) || tab.Scratch != "" {
		t.Fatal("tiling must make it a regular window")
	}
	c.Shelve(scratch)
	c.Shelve(first)
	if len(tab.Shelf) != 2 || len(tab.Root.Panes()) != 1 {
		t.Fatalf("shelf %v, tiles %v", tab.Shelf, tab.Root.Panes())
	}
	c.Unshelve()
	if tab.Focus != first || tab.float(first) == nil {
		t.Fatal("the last window put away must come back")
	}

	quick := c.Quick("echo hi; false")
	if c.Dismiss() {
		t.Fatal("dismissed while running")
	}
	c.Unlock()
	eventually(t, c, "the quick command", func() bool { return quick.Finished })
	c.Lock()
	defer c.Unlock()
	if quick.Code != 1 || quick.Screen.CommandOutput(5) != "hi" {
		t.Errorf("code %d, output %q", quick.Code, quick.Screen.CommandOutput(5))
	}
	if !c.Dismiss() || c.Panes[quick.ID] != nil {
		t.Error("a finished quick command must go away")
	}
}

func TestAgentWindows(t *testing.T) {
	c := newCore(t)
	c.Lock()
	me := c.OpenTab(c.Home, "").ID
	mine := c.Tab()
	user := c.Split(Col, "", "").ID
	other := c.OpenTab(c.Home, "").ID // the user is looking at another tab
	c.Unlock()
	call := func(r agent.Request) (agent.Window, error) {
		r.Pane = me
		res, err := c.handleRequest(r)
		if len(res.Windows) == 0 {
			return agent.Window{}, err
		}
		return res.Windows[0], err
	}

	w, err := call(agent.Request{Kind: "run", Command: "echo one\necho two; exit_code() { return 3 }; exit_code", Timeout: 10})
	if err != nil || w.State != "finished" || w.ExitCode == nil || *w.ExitCode != 3 || w.Output != "one\ntwo" {
		t.Fatalf("%v %+v", err, w)
	}
	again, err := call(agent.Request{Kind: "run", Window: w.ID, Command: "cat", Timeout: 1})
	if err != nil || again.ID != w.ID || again.State != "running" {
		t.Fatalf("reuse: %v %+v", err, again)
	}
	if _, err = call(agent.Request{Kind: "run", Window: w.ID, Command: "ls"}); err == nil {
		t.Error("typed a command into a running program")
	}
	if got, err := call(agent.Request{Kind: "send", Window: w.ID, Text: "ping", Keys: []string{"enter"}}); err != nil || !strings.HasPrefix(got.Output, "ping") {
		t.Errorf("send: %v %+v", err, got)
	}
	if got, err := call(agent.Request{Kind: "send", Window: w.ID, Keys: []string{"ctrl+c"}}); err != nil || got.State == "running" {
		t.Errorf("interrupt: %v %+v", err, got)
	}

	// The user's windows can be read but not touched, other tabs not even read.
	if _, err := call(agent.Request{Kind: "read", Window: user}); err != nil {
		t.Error(err)
	}
	for _, r := range []agent.Request{
		{Kind: "send", Window: user, Text: "rm"}, {Kind: "close", Window: user},
		{Kind: "run", Window: user, Command: "ls"}, {Kind: "read", Window: other},
	} {
		if _, err := call(r); err == nil {
			t.Errorf("%s allowed on %s", r.Kind, r.Window)
		}
	}

	for range 3 {
		if _, err := call(agent.Request{Kind: "run", Command: "sleep 60"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := call(agent.Request{Kind: "run", Command: "ls", Place: "nowhere"}); err == nil {
		t.Error("unknown place accepted")
	}
	c.Lock()
	defer c.Unlock()
	if len(mine.Root.Panes()) != 5 || !slices.Equal(mine.Shelf, []string{w.ID}) {
		t.Errorf("tiles %v, shelf %v", mine.Root.Panes(), mine.Shelf)
	}
	if c.Tab() == mine || c.Tab().Focus != other || mine.Focus != user {
		t.Error("an agent must not move the user's focus")
	}
	c.Close(me)
	if c.Panes[w.ID] != nil || len(mine.Root.Panes()) != 4 {
		t.Errorf("only finished windows leave with their agent: %v", mine.Panes())
	}
}

func TestRestore(t *testing.T) {
	c := newCore(t)
	c.Lock()
	first := c.OpenTab(c.Home, "")
	first.Resume = "echo resumed"
	c.Split(Row, "", "").Owner = first.ID
	c.OpenFile(c.Tab(), File{Path: "/etc/hosts"})
	c.Shelve(c.Split(Row, "", "").ID)
	c.Save()
	c.Unlock()

	d, err := New(c.dataDir, c.Home, "/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.terms.CloseAll)
	d.Lock()
	if !d.restore() || len(d.Tabs) != 1 || len(d.Panes) != 2 {
		t.Fatalf("restored %+v", d.Panes)
	}
	d.Unlock()
	eventually(t, d, "the resume command to be typed", func() bool {
		return strings.Contains(d.Panes[first.ID].Screen.Tail(5), "echo resumed")
	})
}
