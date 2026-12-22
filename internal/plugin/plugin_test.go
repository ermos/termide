package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeHost struct {
	Host
	sync.Mutex
	said []string
	ran  RunOptions
}

func (h *fakeHost) Say(s string)                       { h.said = append(h.said, s) }
func (h *fakeHost) Root() string                       { return os.TempDir() }
func (h *fakeHost) Chord(s string) (string, error)     { return s, nil }
func (h *fakeHost) Run(o RunOptions) (string, error)   { h.ran = o; return "w1", nil }
func (h *fakeHost) Output(string, int) (string, error) { return "", errors.New("no such window") }
func (h *fakeHost) Async(work func() func()) {
	go func() {
		apply := work()
		h.Lock()
		defer h.Unlock()
		apply()
	}()
}

func TestPlugins(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := &fakeHost{}
	m := New(dir, h)
	load := func() { m.Refresh(m.Fingerprint()) }
	h.Lock()
	defer h.Unlock()
	last := func() string {
		if len(h.said) == 0 {
			return ""
		}
		return h.said[len(h.said)-1]
	}

	write("a.lua", `
		termide.command { name = "Deploy", key = "ctrl+cmd+d", run = function()
			local id = termide.run("make deploy", { title = "Deploy", place = "wall" })
			termide.status(id .. " " .. tostring(pcall(termide.output, "w2")))
		end }
		termide.on("command_finished", function(e) termide.say(e.command .. "=" .. e.code) end)
		termide.command { name = "Loop", run = function() while true do pcall(function() end) end end }
		termide.command { name = "Exec", run = function()
			termide.exec({ "printf", "%s", "a b" }, function(r) termide.say(r.out .. r.code) end)
			termide.exec("echo oops >&2; exit 3", function(r) termide.status(r.err .. r.code) end)
		end }
		assert(os.execute == nil and io.popen == nil)`)
	write("b.lua", `termide.on("nothing", print)`)
	load()
	if len(m.Plugins) != 2 || m.Plugins[0].Err != nil || m.Plugins[1].Err == nil || !strings.Contains(last(), "unknown event nothing") {
		t.Fatalf("said %q", h.said)
	}
	cmds := m.Commands()
	cmds[0].Run()
	if h.ran != (RunOptions{Command: "make deploy", Title: "Deploy", Place: "wall"}) || m.Status()[0] != "w1 false" {
		t.Errorf("ran %+v, status %q", h.ran, m.Status())
	}
	m.Emit("command_finished", map[string]any{"command": "ls", "code": 2})
	if last() != "ls=2" {
		t.Errorf("said %q", last())
	}
	if cmds[1].Run(); !strings.Contains(last(), "stopped after") {
		t.Errorf("an endless loop says %q", last())
	}
	cmds[2].Run()
	for end := time.Now().Add(5 * time.Second); (last() != "a b0" || m.Status()[0] != "oops") && time.Now().Before(end); {
		h.Unlock()
		time.Sleep(10 * time.Millisecond)
		h.Lock()
	}
	if last() != "a b0" || m.Status()[0] != "oops" {
		t.Errorf("exec gives %q and %q", last(), m.Status())
	}

	// A change replaces what the file registered, and old functions do nothing.
	write("a.lua", `termide.command { name = "New", run = function() end }  -- longer`)
	load()
	if got := m.Commands(); len(got) != 1 || got[0].Name != "New" {
		t.Errorf("commands %+v", got)
	}
	h.ran = RunOptions{}
	if cmds[0].Run(); h.ran.Command != "" {
		t.Error("an unloaded plugin ran")
	}
}
