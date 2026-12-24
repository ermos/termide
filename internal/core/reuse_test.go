package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ermos/termide/internal/agent"
)

func TestReuse(t *testing.T) {
	c := newCore(t)
	c.Lock()
	me := c.OpenTab(c.Home, "").ID
	user := c.Split(Col, "", "").ID
	c.Focus(me)
	c.Unlock()
	sub := filepath.Join(c.Home, "it's here")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(r agent.Request) (agent.Window, string) {
		t.Helper()
		r.Pane, r.Kind = me, "run"
		res, err := c.handleRequest(r)
		if err != nil {
			t.Fatal(err)
		}
		if r.Timeout > 0 && res.Windows[0].State == "finished" {
			id := res.Windows[0].ID
			eventually(t, c, "the prompt", func() bool { return c.Panes[id].Session.AtShell() })
		}
		return res.Windows[0], res.Message
	}

	one, _ := run(agent.Request{Command: "echo one", Message: "One", Timeout: 10})
	two, _ := run(agent.Request{Command: "pwd; false", CWD: sub, Timeout: 10})
	if two.ID != one.ID || two.Output != sub || two.ExitCode == nil || *two.ExitCode != 1 || two.Title == "One" {
		t.Errorf("a finished window in another folder: %+v", two)
	}

	// Nobody read the end of this one, so it stays.
	quick, _ := run(agent.Request{Command: "echo unread"})
	if quick.ID != one.ID || quick.Output != "" {
		t.Errorf("the output of the command before: %+v", quick)
	}
	eventually(t, c, "the end", func() bool { p := c.Panes[one.ID]; return p.Finished && p.Session.AtShell() })
	server, _ := run(agent.Request{Command: "sleep 60"})
	if server.ID == one.ID {
		t.Error("an unread output was lost")
	}
	if again, say := run(agent.Request{Command: " sleep 60 "}); again.ID != server.ID || say == "" {
		t.Errorf("started twice: %+v %q", again, say)
	}
	if other, _ := run(agent.Request{Command: "sleep 60", CWD: sub}); other.ID == server.ID {
		t.Error("another folder is another command")
	}
	if other, _ := run(agent.Request{Command: "sleep 60", New: true}); other.ID == server.ID {
		t.Error("no new window")
	}

	// What the user started counts too, what they touched is theirs.
	c.Lock()
	c.Input(user, "sleep 61\r")
	c.Unlock()
	eventually(t, c, "the command of the user", func() bool { return c.Panes[user].Screen.LastCommand().Running })
	if w, say := run(agent.Request{Command: "sleep 61"}); w.ID != user || say == "" {
		t.Errorf("already run by the user: %+v", w)
	}
	c.Lock()
	c.Touch(one.ID)
	c.Unlock()
	if w, _ := run(agent.Request{Command: "echo unread", Timeout: 10}); w.ID == one.ID {
		t.Error("took a window that the user typed in")
	}
}

func TestWindowLimit(t *testing.T) {
	c := newCore(t)
	c.Lock()
	me := c.OpenTab(c.Home, "").ID
	c.Unlock()
	run := func(command, place string, wait int) (string, error) {
		res, err := c.handleRequest(agent.Request{Pane: me, Kind: "run", Command: command, Place: place, Timeout: wait, New: true})
		if err != nil {
			return "", err
		}
		return res.Windows[0].ID, nil
	}
	var ids []string
	for _, command := range []string{"sleep 60", "false", "true", "sleep 60"} {
		wait := 10
		if command == "sleep 60" {
			wait = 0
		}
		id, err := run(command, "", wait)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// Those that are done leave, the failure last, and never a server.
	for _, gone := range []string{ids[2], ids[1]} {
		if _, err := run("sleep 60", "", 0); err != nil || c.Panes[gone] != nil || c.Panes[ids[0]] == nil {
			t.Errorf("no room was made: %v", err)
		}
	}
	for _, place := range []string{"", "side", "tab"} {
		if _, err := run("sleep 60", place, 0); err == nil {
			t.Errorf("a fifth window in %q", place)
		}
	}
	if n := len(c.Tab().Wall.Cams); n != maxWindows {
		t.Errorf("%d windows", n)
	}
}

func TestSameAddress(t *testing.T) {
	for _, a := range []string{"http://localhost:3000", "http://127.0.0.1:3000/", "http://0.0.0.0:3000/index.html", "http://[::1]:3000"} {
		if !sameAddress(a, "http://localhost:3000/") {
			t.Error(a)
		}
	}
	for _, a := range []string{"http://localhost:3001/", "http://localhost:3000/a", "http://localhost:3000/?a", "http://localhost:3000/#/a", "https://localhost:3000/"} {
		if sameAddress(a, "http://localhost:3000/") {
			t.Error(a)
		}
	}
}
