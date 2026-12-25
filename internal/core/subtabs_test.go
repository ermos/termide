package core

import (
	"slices"
	"testing"

	"github.com/ermos/termide/internal/agent"
)

func TestSubTabs(t *testing.T) {
	c := newCore(t)
	c.Lock()
	c.OpenTab(c.Home, "")
	one := c.Tab()
	c.Rename(one, "work")
	c.ToggleNotes()
	notes := one.Notes
	me := c.OpenSub(c.Home, "")
	two := c.Tab()
	c.OpenSub("/usr", "")
	three := c.Tab()
	c.OpenTab(c.Home, "")
	last := c.Tab()

	// They count as one tab, which shows the last one used.
	if f := c.Fronts(); !slices.Equal(f, []*Tab{three, last}) || !slices.Equal(c.Subs(one), []*Tab{one, two, three}) {
		t.Fatalf("fronts %+v", f)
	}
	c.Focus(me.ID)
	c.CycleTab(1)
	c.CycleTab(1)
	if c.Tab() != two {
		t.Error("the tab did not come back on the same sub tab")
	}
	// The notes are those of the whole, and their window follows.
	if two.Notes != notes || !two.Root.Contains(notes) || one.Notes != "" || one.Root.Contains(notes) || c.NotesDir(one) != c.NotesDir(three) {
		t.Errorf("notes in %q %q", one.Notes, two.Notes)
	}

	// What an agent opens goes to its own sub tab, without moving the user, who types
	// in the notes.
	c.Focus(one.Focus)
	c.Focus(notes)
	c.Unlock()
	res, err := c.handleRequest(agent.Request{Pane: me.ID, Kind: "run", Command: "true", Timeout: 10})
	if err != nil {
		t.Fatal(err)
	}
	c.Lock()
	if c.Tab() != one || one.Focus != notes || !two.OnWall(res.Windows[0].ID) || !one.Root.Contains(notes) {
		t.Errorf("the user is on %+v", c.Tab())
	}
	c.Unlock()
	res, err = c.handleRequest(agent.Request{Pane: me.ID, Kind: "list"})
	if err != nil || len(res.Windows) != 3 {
		t.Errorf("the agent sees %+v", res.Windows)
	}
	c.Lock()
	defer c.Unlock()

	// Saved and opened again as a whole.
	c.Focus(three.Focus)
	c.SaveTab(one, "project")
	c.CloseTab(two)
	if len(c.Tabs) != 1 || len(c.Parked) != 1 || c.Parked[0].Name() != "project" {
		t.Fatalf("%d tabs, saved %+v", len(c.Tabs), c.Parked)
	}
	c.OpenSaved(c.Parked[0])
	subs := c.Subs(c.Tab())
	if len(subs) != 3 || c.Tab() != subs[2] || c.FocusedPane().CWD != "/usr" || !c.Tab().Root.Contains(notes) || !c.Tab().Saved {
		t.Fatalf("opened %+v", subs)
	}

	// Closing the last terminal of a sub tab goes to the next one, with the notes. The
	// one that stays alone is a regular tab again.
	c.Close(subs[2].Focus)
	if c.Tab() != subs[1] || !subs[1].Root.Contains(notes) || len(c.Parked) != 0 {
		t.Fatalf("on %+v", c.Tab())
	}
	c.CloseSub(subs[0])
	if c.Tab() != subs[1] || subs[1].Group != "" || subs[1].Name != "project" || len(c.Tabs) != 2 {
		t.Errorf("left %+v", c.Tab())
	}
}

func TestMoveTab(t *testing.T) {
	c := newCore(t)
	c.Lock()
	defer c.Unlock()
	c.OpenTab(c.Home, "")
	a := c.Tab()
	c.OpenSub(c.Home, "")
	a2 := c.Tab()
	c.OpenTab(c.Home, "")
	b := c.Tab()
	c.Focus(a.Focus)
	c.OpenTab(c.Home, "") // after all the others, not after the current one
	d := c.Tab()
	is := func(want ...*Tab) {
		t.Helper()
		if !slices.Equal(c.Tabs, want) || c.Tab() != d {
			t.Errorf("tabs %v, want %v", c.Tabs, want)
		}
	}
	is(a, a2, b, d)
	c.MoveTab(d, 0)
	is(d, a, a2, b)
	c.MoveTab(a2, 2)
	is(d, b, a, a2)
	c.MoveSub(a2, 0)
	is(d, b, a2, a)
	c.MoveTab(d, 9)
	is(b, a2, a, d)
}

func TestNewTabFolder(t *testing.T) {
	c := newCore(t)
	c.Lock()
	defer c.Unlock()
	dir := t.TempDir()
	c.OpenTab(dir, "")
	if p := c.OpenSub("", ""); p.CWD != dir {
		t.Errorf("sub tab in %s", p.CWD)
	}
	if p := c.OpenTab("", ""); p.CWD != c.Home {
		t.Errorf("tab in %s", p.CWD)
	}
}
