package core

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ermos/termide/internal/agent"
)

func TestLock(t *testing.T) {
	c := newCore(t)
	c.Lock()
	first := c.OpenTab(c.Home, "")
	tab := c.Tab()
	right := c.Split(Row, "", "")
	c.Split(Col, "", "")
	low := tab.Focus
	c.Collapse(low)
	c.Focus(right.ID)
	c.LockTab(tab, true)
	shape := func() string {
		data, _ := json.Marshal(tab.Root)
		return string(data)
	}
	before := shape()
	same := func(what string) {
		t.Helper()
		if got := shape(); got != before {
			t.Errorf("%s changed the tiles: %s, not %s", what, got, before)
		}
	}

	if c.Split(Row, "", "") != nil || c.OpenSub("", "") != nil {
		t.Error("a window opened")
	}
	c.ToggleFloat()
	c.MoveWindow(Left)
	c.Collapse(right.ID)
	c.CollapseOthers(right.ID)
	tab.ExpandAll()
	c.ToWall(right.ID)
	c.NewCam()
	same("a command")

	// A collapsed tile opens while it is used.
	c.Focus(low)
	if tab.Root.find(low).Folded {
		t.Error("the tile in use is collapsed")
	}
	c.Focus(right.ID)
	same("a look at a collapsed tile")

	// What pops up comes and goes, and files float.
	c.ToggleScratch()
	c.ToggleScratch()
	c.ToggleNotes()
	c.ToggleNotes()
	same("the scratch terminal or the notes")
	file := c.OpenFile(tab, File{Path: filepath.Join(c.Home, "a.txt")})
	if f := tab.float(file.ID); f == nil || tab.Fixed(file.ID) {
		t.Fatal("the file does not float freely")
	}
	c.CloseFile(file, 0)
	if c.Panes[file.ID] != nil {
		t.Error("the file cannot be closed")
	}
	same("a file")
	c.Focus(first.ID)
	c.Unlock()

	// An agent works in a tab next to it, and still finds its windows.
	run := func(place string) string {
		t.Helper()
		res, err := c.handleRequest(agent.Request{Pane: first.ID, Kind: "run", Command: "true", Place: place, Timeout: 10})
		if err != nil {
			t.Fatal(err)
		}
		return res.Windows[0].ID
	}
	one, two := run(""), run("side")
	res, err := c.handleRequest(agent.Request{Pane: first.ID, Kind: "list"})
	if err != nil || len(res.Windows) != 5 { // with the scratch terminal
		t.Errorf("the agent sees %+v, %v", res.Windows, err)
	}
	c.Lock()
	if o := c.TabOf(one); c.Tab() != tab || o == tab || o != c.TabOf(two) || !o.OnWall(one) || !o.OnWall(two) {
		t.Error("the windows of the agent are not together in another wall")
	}
	same("an agent")

	// A shell that ends starts again in the same place.
	c.Focus(right.ID)
	c.Unlock()
	ready := func(id string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			c.Lock()
			p := c.Panes[id]
			ok := p != nil && p.Screen.LastCommand().Count > 0
			c.Unlock()
			if ok {
				return
			}
		}
		t.Fatal("the shell is not ready")
	}
	c.Input(right.ID, "true\r")
	ready(right.ID)
	c.Input(right.ID, "exit\r")
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		c.Lock()
		gone := c.Panes[right.ID] == nil
		c.Unlock()
		if gone {
			break
		}
	}
	c.Lock()
	defer c.Unlock()
	if p := c.FocusedPane(); p == nil || p.ID == right.ID || p.Session == nil || len(tab.Root.Panes()) != 3 {
		t.Errorf("after exit: %+v", p)
	}

	c.LockTab(tab, false)
	if c.Split(Row, "", "") == nil || len(tab.Root.Panes()) != 4 {
		t.Error("it is still locked")
	}
}
