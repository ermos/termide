package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/config"
	"github.com/ermos/termide/internal/core"
)

type fakeWindow struct{ closed bool }

func (*fakeWindow) Invalidate()         {}
func (*fakeWindow) ToggleFullscreen()   {}
func (w *fakeWindow) OverTitleBar(bool) {}
func (w *fakeWindow) Close()            { w.closed = true }

// driver uses the interface like a person would, without a window. It holds the
// lock of core except during its steps, so that tests can look at the state.
type driver struct {
	*UI
	t      *testing.T
	home   string
	win    *fakeWindow
	router input.Router
	frame  op.Ops
	size   image.Point
	gpu    *headless.Window
}

func newDriver(t *testing.T, home string) *driver {
	t.Helper()
	if home == "" {
		home, _ = filepath.EvalSymlinks(t.TempDir())
		t.Setenv("HOME", home)
		// A shell that writes its history while it ends would disturb TempDir.
		if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("unset HISTFILE\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data := os.Getenv("TERMIDE_HOME")
	if data == "" {
		data = filepath.Join(home, ".termide")
	}
	c, err := core.New(data, home, os.Getenv("TERMIDE_TEST_BIN"))
	if err != nil {
		t.Fatal(err)
	}
	c.Config.Shell = "/bin/zsh"
	d := &driver{t: t, home: home, win: &fakeWindow{}, size: image.Pt(1440*2, 900*2)}
	if d.UI, err = New(c, d.win); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.Lock()
	t.Cleanup(func() {
		c.Unlock()
		c.Stop()
	})
	d.step()
	d.wait("the shell", func() bool { return strings.TrimSpace(d.focused().Screen.Tail(3)) != "" })
	return d
}

func (d *driver) focused() *core.Pane { return d.core.FocusedPane() }

func (d *driver) sleep(t time.Duration) {
	d.core.Unlock()
	defer d.core.Lock()
	time.Sleep(t)
}

// settle lets animations end.
func (d *driver) settle() {
	for range 30 {
		d.sleep(15 * time.Millisecond)
		d.step()
	}
}

func (d *driver) step(events ...event.Event) {
	d.core.Unlock()
	defer d.core.Lock()
	d.router.Queue(events...)
	for range 2 { // the second frame shows the effect of the events
		d.draw()
	}
}

// draw makes a single frame. It takes the lock.
func (d *driver) draw() {
	d.frame.Reset()
	d.Frame(layout.Context{
		Constraints: layout.Exact(d.size), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2},
		Now: time.Now(), Source: d.router.Source(), Ops: &d.frame,
	})
	d.router.Frame(&d.frame)
}

func (d *driver) wait(what string, ok func() bool) {
	d.t.Helper()
	d.within(10*time.Second, what, ok)
}

func (d *driver) within(limit time.Duration, what string, ok func() bool) {
	d.t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); d.sleep(20 * time.Millisecond) {
		d.step()
		if ok() {
			return
		}
	}
	d.shot("timeout")
	d.t.Fatalf("timed out: %s", what)
}

// press uses the notation of the command table, such as shift+cmd+p.
func (d *driver) press(chord string) {
	parts := strings.Split(chord, "+")
	e := key.Event{Name: key.Name(strings.ToUpper(parts[len(parts)-1])), State: key.Press}
	for n, word := range keyWords {
		if word == parts[len(parts)-1] && n != key.NameEnter {
			e.Name = n
		}
	}
	for _, m := range parts[:len(parts)-1] {
		e.Modifiers |= map[string]key.Modifiers{"ctrl": key.ModCtrl, "alt": key.ModAlt, "shift": key.ModShift, "cmd": key.ModCommand}[m]
	}
	d.step(e)
}

func (d *driver) typeText(s string) { d.step(key.EditEvent{Text: s}) }

func (d *driver) enter(s string) { d.typeText(s); d.press("enter") }

func (d *driver) mouseAt(kind pointer.Kind, p image.Point, b pointer.Buttons, mods key.Modifiers) {
	d.step(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y)), Buttons: b, Modifiers: mods, Time: time.Since(time.Time{})})
}

func (d *driver) area(id string) rect {
	d.t.Helper()
	d.step() // what loaded since the last frame
	for i := len(d.hits) - 1; i >= 0; i-- {
		if strings.HasPrefix(d.hits[i].id, id) {
			return d.hits[i].r
		}
	}
	d.shot("missing")
	d.t.Fatalf("nothing on screen is called %q", id)
	return rect{}
}

func middle(r rect) image.Point { return r.Min.Add(r.Max).Div(2) }

func (d *driver) click(id string) {
	d.t.Helper()
	p := middle(d.area(id))
	d.mouseAt(pointer.Move, p, 0, 0)
	d.mouseAt(pointer.Press, p, pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Release, p, 0, 0)
}

func (d *driver) doubleClick(id string) {
	d.t.Helper()
	p := middle(d.area(id))
	d.mouseAt(pointer.Move, p, 0, 0)
	for range 2 {
		d.mouseAt(pointer.Press, p, pointer.ButtonPrimary, 0)
		d.mouseAt(pointer.Release, p, 0, 0)
	}
}

func (d *driver) drag(from, to image.Point) {
	d.mouseAt(pointer.Move, from, 0, 0)
	d.mouseAt(pointer.Press, from, pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Move, from.Add(to).Div(2), pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Move, to, pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Release, to, 0, 0)
}

// shot saves what is on screen when TERMIDE_SHOTS names a folder.
func (d *driver) shot(name string) {
	dir := os.Getenv("TERMIDE_SHOTS")
	if dir == "" {
		return
	}
	if d.gpu == nil {
		w, err := headless.NewWindow(d.size.X, d.size.Y)
		if err != nil {
			d.t.Logf("no GPU: %v", err)
			return
		}
		d.gpu = w
		d.t.Cleanup(w.Release)
	}
	d.step()
	img := image.NewRGBA(rect{Max: d.size})
	if err := d.gpu.Frame(&d.frame); err != nil {
		d.t.Error(err)
	}
	_ = d.gpu.Screenshot(img)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		d.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		d.t.Error(err)
	}
}

func TestWindows(t *testing.T) {
	d := newDriver(t, "")
	d.enter("printf '\\e[1;32mbold\\e[0m \\e[38;5;208morange\\e[0m \\e[7mreverse\\e[0m ⏺ ⎿ ✳ 🚀 👨‍👩‍👧 中文 é → ❯ ⠋⠙\\n╭──┬──╮\\n│▌▐│██│\\n├━━┿══┤\\n╰──┴──╯\\n░▒▓█▇▆▅▄▃▂▁\\n'; false")
	d.wait("the failure", func() bool { return d.focused().Hint != nil })
	d.shot("1-terminal")

	// The keyboard goes back to the terminal when the sidebar goes away.
	d.press("shift+cmd+f")
	if !d.sidebar || d.input != d.query {
		t.Error("the search did not open")
	}
	d.press("cmd+b")
	if d.sidebar || d.input != nil {
		t.Error("the search kept the keyboard")
	}

	first := d.focused()
	d.press("cmd+d")
	d.press("shift+cmd+d")
	d.press("cmd+e")
	tab := d.core.Tab()
	if len(tab.Root.Panes()) != 3 || len(tab.Floats) != 1 {
		t.Fatalf("tiles %v, floats %d", tab.Root.Panes(), len(tab.Floats))
	}
	d.enter("echo from scratch")
	d.wait("the scratch terminal", func() bool { return strings.Contains(d.focused().Screen.Tail(5), "\nfrom scratch") })
	d.sleep(300 * time.Millisecond)
	d.shot("2-scratch")

	// Floating windows move and resize with the mouse.
	head := d.area("head:" + tab.Scratch)
	before := tab.Floats[0].Rect
	d.drag(middle(head), middle(head).Add(image.Pt(200, 100)))
	if after := tab.Floats[0].Rect; after.X <= before.X || after.Y <= before.Y || after.W != before.W {
		t.Errorf("moved from %v to %v", before, after)
	}
	d.press("cmd+e")
	if len(tab.Floats) != 0 {
		t.Error("the scratch terminal is still there")
	}

	d.press("cmd+r")
	d.enter("echo quick; exit_with() { return 4 }; exit_with")
	quick := d.focused()
	d.wait("the quick command", func() bool { return quick.Finished })
	d.shot("3-quick")
	d.press("enter")
	if d.core.Panes[quick.ID] != nil {
		t.Error("Enter must close a finished quick command")
	}

	d.press("alt+cmd+left")
	if d.focused() != first {
		t.Error("focus did not move left")
	}
	d.press("cmd+m")
	if !tab.OnWall(first.ID) || d.focused() == first {
		t.Error("the window is not in the wall")
	}
	d.press("cmd+u")
	if d.focused() != first || tab.Wall != nil {
		t.Error("the window did not leave the wall")
	}
}

func TestWall(t *testing.T) {
	d := newDriver(t, "")
	user := d.focused()
	tab := d.core.Tab()
	for _, cmd := range []string{"seq 1 200; echo done", "while :; do echo tick; sleep 1; done", "echo broken; false", "cat -v"} {
		d.press("shift+cmd+g")
		d.focused().Name = strings.Fields(cmd)[0]
		d.enter(cmd)
	}
	last := d.focused()
	d.wait("the last program", func() bool { return last.Screen.LastCommand().Running })
	if len(tab.Wall.Cams) != 4 || len(tab.Root.Panes()) != 2 || tab.Wall.Big != last.ID {
		t.Fatalf("wall %+v", tab.Wall)
	}
	// Escape belongs to the program that has the keyboard.
	d.press("escape")
	if tab.Wall.Big == "" {
		t.Error("Escape did not go to the program")
	}
	d.press("shift+escape")
	if tab.Wall.Big != "" || d.focused().Kind != core.WallKind {
		t.Error("the wall did not come back")
	}
	d.settle()
	d.shot("18-wall")

	cols := last.Screen.View(0, nil).Cols
	d.click("cam:" + last.ID)
	d.settle()
	d.shot("19-enlarged")
	if tab.Wall.Big != last.ID || d.focused().Kind != core.WallKind || last.Screen.View(0, nil).Cols != cols {
		t.Errorf("wall %+v, focus on %+v", tab.Wall, d.focused())
	}
	d.press("escape")
	if tab.Wall.Big != "" {
		t.Error("Escape did not put the window back")
	}
	d.click("cam:" + last.ID)
	d.typeText("hello") // goes to the window that is looked at
	d.press("enter")
	d.wait("the text", func() bool { return strings.HasSuffix(last.Screen.Tail(3), "\n^[hello") })
	if d.focused() != last {
		t.Error("typing did not take the keyboard")
	}
	d.click("term:" + user.ID)
	if d.focused() != user || tab.Wall.Big != last.ID {
		t.Error("leaving the wall must not change it")
	}
	d.press("shift+cmd+enter")
	d.press("cmd+n")
	d.settle()
	if !tab.Root.Contains(tab.Notes) || len(tab.Floats) != 0 {
		t.Error("the notes are not on the side")
	}
	d.shot("20-notes")
	d.press("cmd+n")
	if tab.Root.Contains(tab.Notes) || d.focused() != user {
		t.Error("the notes did not hide")
	}
	d.settle()
	d.click("wall-back")
	d.press("cmd+w")
	if d.overlay == nil || tab.Wall == nil {
		t.Error("closed running programs without asking")
	}
	d.press("enter")
	if tab.Wall != nil || len(tab.Root.Panes()) != 1 {
		t.Errorf("wall %+v", tab.Wall)
	}
}

// An agent that calls from another tab is one click away.
func TestBoard(t *testing.T) {
	d := newDriver(t, "")
	p := d.focused()
	d.press("cmd+t")
	d.core.Agents = []agent.Agent{{Pane: p.ID, Status: agent.Attention, Pending: []agent.Permission{{ID: "1", Summary: "Run the tests"}}}}
	d.click("bell:" + p.ID)
	if d.focused() != p {
		t.Error("the bell did not lead to its agent")
	}
}

func TestTerminalInput(t *testing.T) {
	d := newDriver(t, "")
	p := d.focused()
	// A dead key: the accent shows while composing, and only the result is sent.
	d.typeText("echo t")
	// Frames come between its events, and must agree with the input method on what
	// it wrote, or Gio cancels it.
	d.step(key.EditEvent{Text: "^"}, key.CompositionEvent{Start: 0, End: 1}, key.SelectionEvent{Start: 1, End: 1})
	d.step()
	if st := d.router.EditorState(); st.Selection.Range != (key.Range{Start: 1, End: 1}) || st.Snippet.Text != "^" || st.Snippet.Range != (key.Range{Start: 0, End: 1}) {
		t.Errorf("the input method is told %+v", st)
	}
	d.step(key.EditEvent{Range: key.Range{Start: 0, End: 1}, Text: "ê"}, key.CompositionEvent{Start: -1, End: -1}, key.SelectionEvent{Start: 1, End: 1})
	d.enter("te $((40+2))")
	d.wait("the echo", func() bool { return strings.Contains(p.Screen.Tail(5), "\ntête 42") })

	d.enter("cat -v")
	d.wait("cat", func() bool { return p.Screen.LastCommand().Running })
	for _, k := range []string{"up", "alt+left", "shift+tab", "ctrl+a"} {
		d.press(k)
	}
	d.press("enter")
	d.wait("the keys", func() bool { return strings.Count(p.Screen.Tail(5), "^[[A^[b^[[Z^A") == 2 })
	d.press("ctrl+c") // only once cat runs: the shell ignores it before
	d.wait("the interrupt", func() bool { return !p.Screen.LastCommand().Running })

	d.enter("clear; seq 1 500; echo 'https://example.com/a?b=1.'")
	d.wait("the numbers", func() bool { return strings.Contains(p.Screen.Tail(3), "\nhttps://example") })
	pv := d.paneView(p.ID)
	g := d.grid(float32(d.core.Config.FontSize))
	cell := func(x, y int) image.Point {
		return pv.content.Min.Add(image.Pt(x*g.w+g.w/2, y*g.h+g.h/2))
	}
	f := p.Screen.View(0, nil)
	d.drag(cell(0, f.CursorY-3), cell(2, f.CursorY-2))
	if got := d.selected(p); got != "499\n500" {
		t.Errorf("selected %q", got)
	}
	if l := d.linkAt(p, pv.sel.to); l.target != "" {
		t.Errorf("unexpected link %+v", l)
	}
	d.mouseAt(pointer.Move, cell(12, f.CursorY-1), 0, key.ModCommand)
	if pv.link.target != "https://example.com/a?b=1" {
		t.Errorf("link %+v", pv.link)
	}

	d.press("cmd+f")
	d.typeText("123")
	d.shot("4-find")
	if len(pv.matches) != 1 || pv.anchor < 0 {
		t.Errorf("matches %v, anchor %d", pv.matches, pv.anchor)
	}
	d.press("escape")
	d.typeText("x")
	if pv.anchor >= 0 {
		t.Error("typing must go back to the bottom")
	}
}

func TestEditor(t *testing.T) {
	d := newDriver(t, "")
	dir := filepath.Join(d.home, "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "main.go")
	src := "package main\n\nimport \"fmt\"\n\n// main says hello.\nfunc main() {\n\tfmt.Println(\"héllo 中\", 42)\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d.enter("cd project && git init -q && git add . && git -c user.name=t -c user.email=t commit -qm init; cat main.go:7")
	d.wait("the project", func() bool { return d.core.Root == dir && d.git != nil && len(d.tree[dir]) == 1 })
	d.press("cmd+p")
	d.typeText("main.go")
	d.wait("the file in the list", func() bool { return d.overlay.(*palette).shown[0].title == "main.go" })
	d.press("enter")
	d.wait("the file", func() bool { return d.docs[path] != nil && d.docs[path].loaded })
	d.press("cmd+f")
	d.typeText("42")
	d.press("escape")
	d.typeText("43")
	d.press("cmd+z") // brings the selection back too
	d.typeText("44")
	d.press("cmd+s")
	d.wait("the save", func() bool { return !d.docs[path].modified() })
	if got, _ := os.ReadFile(path); string(got) != strings.Replace(src, "42", "44", 1) {
		t.Errorf("saved %q", got)
	}

	d.press("ctrl+shift+g")
	d.wait("the change", func() bool { return len(d.git.Changes) == 1 })
	d.click("change:main.go")
	d.wait("the diff", func() bool { v := d.diffs[d.focused().Files[1]]; return v != nil && v.loaded })
	d.click("diff:")
	d.press("cmd+l")
	d.enter("Why this number?")
	d.shot("5-diff")
	if len(d.comments) != 1 || !strings.HasSuffix(d.comments[0].path, "main.go") {
		t.Errorf("comments %+v", d.comments)
	}
	d.press("cmd+enter")
	dialog, ok := d.overlay.(*agentDialog)
	if !ok || !strings.Contains(dialog.prompt.text(), "main.go:") || !strings.Contains(dialog.prompt.text(), "Why this number?") {
		t.Fatalf("comments must go to a new agent when there is none: %+v", d.overlay)
	}
	d.shot("6-new-agent")
	d.press("escape")

	// A change made elsewhere shows up, unless it would lose what was typed.
	if err := os.WriteFile(path, []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.wait("the new content", func() bool { return d.docs[path].buf.Text() == "changed\n" })
	d.click("file:" + d.focused().ID + ":0")
	d.typeText("mine ")
	if err := os.WriteFile(path, []byte("theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.wait("the conflict", func() bool { return d.docs[path].conflict })
	d.press("cmd+s")
	d.wait("the refusal", func() bool { return d.toast != "" })
	if got, _ := os.ReadFile(path); string(got) != "theirs\n" {
		t.Errorf("overwrote a change made by someone else: %q", got)
	}
}

func TestCollapseAndSavedTabs(t *testing.T) {
	d := newDriver(t, "")
	first := d.focused()
	d.press("cmd+d")
	right := d.focused()
	right.Name = "dev server"
	d.press("shift+cmd+d")
	d.settle()
	cols := first.Screen.View(0, nil).Cols

	d.press("alt+cmd+m")
	d.settle()
	d.shot("7-stacked")
	d.press("alt+cmd+m")
	if d.focused() != first {
		t.Fatalf("focus went to %+v", d.focused())
	}
	d.press("alt+cmd+m") // the last open tile stays
	d.settle()
	d.shot("7-collapsed")
	if first.Screen.View(0, nil).Cols < cols*3/2 {
		t.Error("collapsing did not give room to the others")
	}
	d.click("fold:" + right.ID)
	if d.focused() != right {
		t.Error("a click must open a collapsed window")
	}
	d.settle()
	d.shot("8-expanded")

	// Double clicking a title collapses that window, and only that one.
	folded := func() int { return len(d.core.Tab().Rects(d.core.Fold).Folded) }
	before := folded()
	d.enter("while :; do echo tick; sleep 1; done")
	d.wait("the loop", func() bool { return strings.Contains(right.Screen.Tail(2), "\ntick") })
	d.doubleClick("head:" + right.ID)
	d.settle()
	d.mouseAt(pointer.Move, image.Pt(5, 5), 0, 0)
	d.shot("8-double-click")
	if folded() != before+1 || d.focused() == right || d.core.Tab().Zoom {
		t.Errorf("%d collapsed windows, focus on %+v", folded(), d.focused())
	}
	if got := d.peek(right); got != "tick" {
		t.Errorf("the collapsed window shows %q", got)
	}
	// Nor does a double click to open it collapse it again.
	d.doubleClick("fold:" + right.ID)
	if folded() != before || d.focused() != right {
		t.Error("the window did not open again")
	}
	d.press("ctrl+c")
	d.wait("the end of the loop", func() bool { return !right.Screen.LastCommand().Running })

	d.press("alt+cmd+s")
	d.enter("work")
	d.enter("echo hello")
	d.wait("the output", func() bool { return strings.Contains(right.Screen.Tail(3), "\nhello") })
	d.press("shift+cmd+w")
	if len(d.core.Parked) != 1 || len(d.core.Tabs) != 1 || d.core.Tab().Saved {
		t.Fatalf("%d saved tabs", len(d.core.Parked))
	}
	d.press("shift+cmd+t")
	d.mouseAt(pointer.Move, middle(d.area("palette:0")), 0, 0)
	d.shot("9-saved")
	d.press("enter")
	if tab := d.core.Tab(); tab.Name != "work" || len(tab.Root.Panes()) != 3 || d.focused().ID != right.ID {
		t.Errorf("opened %+v", tab)
	}
	d.settle()
	d.shot("10-reopened")
}

func TestSubTabs(t *testing.T) {
	d := newDriver(t, "")
	first := d.core.Tab()
	d.renameTab()
	d.enter("api")
	high := d.main.Dy()
	d.press("alt+cmd+t")
	d.settle()
	if d.main.Dy() >= high || len(d.core.Fronts()) != 1 {
		t.Fatal("the sub tabs do not show")
	}
	d.doubleClick("sub:" + d.core.Tab().ID)
	d.enter("tests")
	d.click("sub-new")
	d.press("cmd+n")
	d.settle()
	d.shot("40-subtabs")
	d.click("sub:" + first.ID)
	d.settle()
	if d.core.Tab() != first || !first.Root.Contains(first.Notes) {
		t.Error("the notes did not follow")
	}
	d.press("ctrl+cmd+right")
	if got := d.tabName(d.core.Tab()); got != "tests" || d.topName(d.core.Tab()) != "api" {
		t.Errorf("on %q of %q", got, d.topName(d.core.Tab()))
	}
	// A number stands for a whole tab.
	sub := d.core.Tab()
	d.press("cmd+t")
	d.settle()
	d.shot("41-subtabs-away")
	d.press("cmd+1")
	if d.core.Tab() != sub {
		t.Error("the tab opened on another sub tab")
	}

	// One agent in each sub tab.
	d.core.Config.Agents = []config.Profile{{Name: "Fake", Command: "echo agent"}}
	d.press("shift+cmd+a")
	d.click("ws-tree")
	d.click("count:2")
	d.click("in-sub")
	d.settle()
	d.shot("42-new-agent")
	d.press("escape")
	d.press("shift+cmd+a")
	d.click("in-sub")
	d.click("agent-start")
	d.wait("the agent", func() bool { return len(d.core.Subs(sub)) == 4 })

	d.press("alt+cmd+w")
	d.press("alt+cmd+w")
	d.press("alt+cmd+w")
	d.settle()
	if len(d.core.Fronts()) != 2 || d.main.Dy() != high || d.topName(d.core.Tab()) != "api" {
		t.Errorf("%d tabs, %q", len(d.core.Fronts()), d.topName(d.core.Tab()))
	}
}
