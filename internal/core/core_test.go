package core

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ermos/termide/internal/agent"
)

func newCore(t *testing.T) *Core {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("HISTFILE", "/dev/null") // of bash, for the same reason as below
	// A shell that writes its history while it ends would disturb TempDir.
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("unset HISTFILE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	all := Rect{0, 0, 1, 1}
	l := n.Layout(all, Size{})
	rects, dividers := l.Rects, l.Dividers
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
	if rects = n.Layout(all, Size{}).Rects; math.Abs(float64(rects["a"].W-0.4)) > 1e-5 || math.Abs(float64(rects["b"].X-0.5)) > 1e-5 {
		t.Errorf("after moving a divider: %+v", rects)
	}
	// Folded tiles keep a fixed size, and dragging works across them.
	n.Weights = []float32{1, 1, 2} // a d | b / c
	n.find("d").Folded, n.find("b").Folded = true, true
	l = n.Layout(all, Size{W: 0.1, H: 0.2})
	near := func(got, want float32) bool { return math.Abs(float64(got-want)) < 1e-5 }
	if !near(l.Rects["d"].W, 0.1) || !near(l.Rects["a"].W, 0.3) || !near(l.Rects["b"].H, 0.2) || !near(l.Rects["c"].H, 0.8) {
		t.Errorf("folded: %+v", l.Rects)
	}
	if l.Folded["d"] != Row || l.Folded["b"] != Col || len(l.Dividers) != 1 {
		t.Fatalf("folded: %+v", l)
	}
	l.Dividers[0].Move(0.5)
	if l = n.Layout(all, Size{W: 0.1, H: 0.2}); !near(l.Rects["a"].W, 0.5) || !near(l.Rects["d"].X, 0.5) {
		t.Errorf("after moving a divider next to a folded tile: %+v", l.Rects)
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
	c.ToWall(scratch)
	wall := tab.Wall.Pane
	if tab.Focus != first || !tab.Root.Contains(wall) {
		t.Fatalf("focus on %s, tiles %v", tab.Focus, tab.Root.Panes())
	}
	c.ToWall(first)
	if len(tab.Wall.Cams) != 2 || len(tab.Root.Panes()) != 1 || tab.Focus != wall {
		t.Fatalf("wall %+v, tiles %v", tab.Wall, tab.Root.Panes())
	}
	c.Enlarge(first)
	if tab.Wall.Big != first || tab.Focus != wall {
		t.Fatal("looking at a window must leave the keyboard to the wall")
	}
	c.Focus(first)
	c.Shrink()
	if tab.Wall.Big != "" || tab.Focus != wall {
		t.Fatal("the wall did not come back")
	}
	c.Tile(first)
	c.Close(scratch)
	if tab.Wall != nil || c.Panes[wall] != nil || tab.Focus != first {
		t.Fatal("an empty wall must go away")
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

	// Everything goes to the wall, and stays there once finished.
	for range 2 {
		if _, err := call(agent.Request{Kind: "run", Command: "sleep 60", New: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := call(agent.Request{Kind: "run", Command: "ls", Place: "nowhere"}); err == nil {
		t.Error("unknown place accepted")
	}
	c.Lock()
	defer c.Unlock()
	if len(mine.Root.Panes()) != 3 || len(mine.Wall.Cams) != 3 || mine.Wall.Cams[0] != w.ID {
		t.Errorf("tiles %v, wall %+v", mine.Root.Panes(), mine.Wall)
	}
	if c.Tab() == mine || c.Tab().Focus != other || mine.Focus != user {
		t.Error("an agent must not move the user's focus")
	}
	c.Close(me)
	if c.Panes[w.ID] != nil || len(mine.Wall.Cams) != 2 {
		t.Errorf("only finished windows leave with their agent: %v", mine.Panes())
	}
}

// What an agent runs stays out of the history of the user's shell, unlike what the
// user types in the same window.
func TestAgentHistory(t *testing.T) {
	for _, sh := range []string{"zsh", "bash"} {
		t.Run(sh, func(t *testing.T) {
			c := newCore(t)
			c.Config.Shell = "/bin/" + sh
			c.Lock()
			me := c.OpenTab(c.Home, "").ID
			c.Unlock()
			call := func(r agent.Request, output string) string {
				t.Helper()
				r.Pane = me
				res, err := c.handleRequest(r)
				if err != nil {
					t.Fatal(err)
				}
				id := res.Windows[0].ID
				eventually(t, c, output, func() bool {
					p := c.Panes[id]
					return strings.Contains(p.Screen.Tail(50), "\n"+output) && p.Finished && p.Session.AtShell()
				})
				time.Sleep(200 * time.Millisecond) // the line editor comes back after the prompt
				return id
			}
			id := call(agent.Request{Kind: "run", Command: "echo agent-$((1+0))"}, "agent-1")
			call(agent.Request{Kind: "run", Window: id, Command: "echo agent-$((1+1))\necho agent-$((1+2))"}, "agent-3")
			call(agent.Request{Kind: "send", Window: id, Text: "echo age"}, "agent-3")
			call(agent.Request{Kind: "send", Window: id, Text: "nt-$((2+2))", Keys: []string{"enter"}}, "agent-4")
			c.Lock()
			c.Input(id, "echo user-1\rfc -l 1 >~/hist\r")
			c.Unlock()
			var hist string
			eventually(t, c, "the command of the user in the history", func() bool {
				data, _ := os.ReadFile(filepath.Join(c.Home, "hist"))
				hist = string(data)
				return strings.Contains(hist, "echo user-1")
			})
			if strings.Contains(hist, "age") {
				t.Errorf("history:\n%s", hist)
			}
		})
	}
}

func TestRestore(t *testing.T) {
	c := newCore(t)
	c.Lock()
	first := c.OpenTab(c.Home, "")
	first.Resume = "echo resumed"
	c.Split(Row, "", "").Owner = first.ID
	c.OpenFile(c.Tab(), File{Path: "/etc/hosts"})
	c.ToWall(c.Split(Row, "", "").ID)
	old := c.Split(Row, "", "").ID // put away by an older version
	c.detach(c.Tab(), old)
	c.Tab().Shelf = []string{old}
	c.Collapse(first.ID)
	c.Save()
	c.Unlock()

	d, err := New(c.dataDir, c.Home, "/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.terms.CloseAll)
	d.Lock()
	if !d.restore() || len(d.Tabs) != 1 || len(d.Panes) != 5 || len(d.Tab().Wall.Cams) != 2 || !d.Tab().Root.find(first.ID).Folded {
		t.Fatalf("restored %+v", d.Panes)
	}
	d.Unlock()
	eventually(t, d, "the resume command to be typed", func() bool {
		return strings.Contains(d.Panes[first.ID].Screen.Tail(5), "echo resumed")
	})
}

func TestSavedTab(t *testing.T) {
	c := newCore(t)
	c.Lock()
	c.OpenTab(c.Home, "")
	left := c.OpenTab(c.Home, "echo kept-$((40+2))\r")
	right := c.Split(Row, "/usr", "")
	tab := c.Tab()
	c.SaveTab(tab, "work")
	c.Unlock()
	eventually(t, c, "the output", func() bool { return strings.Contains(left.Screen.Tail(5), "\nkept-42") })

	c.Lock()
	c.Collapse(right.ID)
	c.CloseTab(tab)
	if len(c.Tabs) != 1 || len(c.Parked) != 1 || c.Panes[left.ID] != nil {
		t.Fatalf("closing: %d tabs, %d saved", len(c.Tabs), len(c.Parked))
	}
	c.Save()
	c.Unlock()

	d, err := New(c.dataDir, c.Home, "/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.terms.CloseAll)
	d.Config.Shell = "/bin/zsh"
	d.Lock()
	defer d.Unlock()
	if !d.restore() || len(d.Parked) != 1 {
		t.Fatal("the saved tab did not survive a restart")
	}
	d.OpenSaved(d.Parked[0])
	got := d.Tab()
	if got.Name != "work" || !got.Saved || len(d.Parked) != 0 || !got.Root.find(right.ID).Folded || d.Panes[right.ID].CWD != "/usr" {
		t.Errorf("opened %+v", got)
	}
	if text := d.Panes[left.ID].Screen.Tail(50); !strings.Contains(text, "\nkept-42") {
		t.Errorf("the text is gone: %q", text)
	}

	// Closing the windows one by one keeps the tab too, until it is forgotten.
	d.Close(right.ID)
	d.Close(left.ID)
	if len(d.Parked) != 1 || d.Store.LoadOutput(left.ID) == "" {
		t.Fatal("lost with its last window")
	}
	d.Forget(d.Parked[0])
	if len(d.Parked) != 0 || d.Store.LoadOutput(left.ID) != "" {
		t.Error("forgetting must delete the text")
	}
}

func TestAgentNotes(t *testing.T) {
	c := newCore(t)
	c.Lock()
	me := c.OpenTab(c.Home, "").ID
	c.Unlock()
	call := func(kind, name, text, old string) (string, error) {
		res, err := c.handleRequest(agent.Request{Pane: me, Kind: kind, Path: name, Text: text, Old: old})
		if err != nil || len(res.Notes) == 0 {
			return "", err
		}
		return res.Notes[0].Text, nil
	}
	for _, w := range [][2]string{{"- [ ] one", ""}, {"- [ ] two\n", ""}, {"- [x] one", "- [ ] one"}} {
		if _, err := call("write_note", "", w[0], w[1]); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := call("read_note", "Notes", "", ""); err != nil || got != "- [x] one\n- [ ] two\n" {
		t.Errorf("%v %q", err, got)
	}
	if err := os.Symlink(filepath.Join(c.Home, ".zshrc"), filepath.Join(c.NotesDir(c.Tab()), "link.md")); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][4]string{
		{"read_note", "../config.json"}, {"read_note", "link"}, {"read_note", "missing"},
		{"write_note", "../../x", "text"}, {"write_note", "", "x", "- ["}, {"write_note", "", " "},
	} {
		if _, err := call(r[0], r[1], r[2], r[3]); err == nil {
			t.Errorf("%q accepted", r)
		}
	}
	if res, err := c.handleRequest(agent.Request{Pane: me, Kind: "notes"}); err != nil || len(res.Notes) != 1 || res.Notes[0].Name != FirstNote {
		t.Errorf("%v %+v", err, res)
	}
	c.Lock()
	other := c.OpenTab(c.Home, "").ID
	c.Unlock()
	if res, err := c.handleRequest(agent.Request{Pane: other, Kind: "notes"}); err != nil || len(res.Notes) != 0 {
		t.Errorf("another tab sees %+v %v", res, err)
	}
}

// TestSharedNotes starts with the notes of a version where all tabs had the same.
func TestSharedNotes(t *testing.T) {
	c := newCore(t)
	dir := c.Store.NotesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "Ideas.md")
	if err := os.WriteFile(note, []byte("# Mine\n![x](../images/x.png)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Lock()
	defer c.Unlock()
	c.OpenTab(c.Home, "")
	c.OpenTab(c.Home, "")
	second := c.Tab()
	c.ShowNotes(note)
	c.Focus(c.Tabs[0].Focus)
	c.share()
	if len(ListNotes(c.NotesDir(second))) != 1 || len(ListNotes(c.NotesDir(c.Tabs[0]))) != 0 {
		t.Fatal("the notes went to the wrong tab")
	}
	// Moved to a tab that has some, they keep their images.
	c.CloseTab(second)
	first := c.Tab()
	mine := c.NotesDir(first)
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "Ideas.md"), []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.TakeNotes(first, "."); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(mine, "Ideas 2.md"))
	if string(got) != "# Mine\n![x](../../images/x.png)\n" || len(c.LeftNotes()) != 0 {
		t.Errorf("moved %q, left %v", got, c.LeftNotes())
	}
}
