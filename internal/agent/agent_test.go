package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func only(t *testing.T, tr *Tracker) Agent {
	t.Helper()
	list := tr.List()
	if len(list) != 1 {
		t.Fatalf("got %d agents, want 1", len(list))
	}
	return list[0]
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTurnLifecycle(t *testing.T) {
	tr := NewTracker(func([]Agent) {})
	steps := []struct {
		event  Event
		status Status
	}{
		{Event{Name: "SessionStart", SessionID: "s1"}, Idle},
		{Event{Name: "UserPromptSubmit", Prompt: "fix it"}, Working},
		{Event{Name: "PreToolUse", ToolName: "AskUserQuestion"}, Attention},
		// A subagent finishing a tool must not hide the open question.
		{Event{Name: "PostToolUse", ToolName: "Bash", AgentID: "sub"}, Attention},
		{Event{Name: "PostToolUse", ToolName: "AskUserQuestion"}, Working},
		{Event{Name: "Stop", LastMessage: "fixed"}, Done},
		{Event{Name: "UserPromptSubmit", Prompt: "again"}, Working},
		{Event{Name: "Interrupt"}, Idle},
		{Event{Name: "SessionEnd", Reason: "clear"}, Idle},
	}
	for _, s := range steps {
		tr.Handle("t1", "", s.event)
		if got := only(t, tr).Status; got != s.status {
			t.Fatalf("after %s: status %q, want %q", s.event.Name, got, s.status)
		}
	}
	tr.Handle("t1", "", Event{Name: "SessionEnd", Reason: "prompt_input_exit"})
	if n := len(tr.List()); n != 0 {
		t.Fatalf("agent still listed after exit")
	}
}

func TestSeenClearsOnlyFinishedAgents(t *testing.T) {
	tr := NewTracker(func([]Agent) {})
	tr.Handle("t1", "", Event{Name: "UserPromptSubmit"})
	tr.Seen("t1")
	if got := only(t, tr).Status; got != Working {
		t.Fatalf("status %q, want working", got)
	}
	tr.Handle("t1", "", Event{Name: "Stop"})
	tr.Seen("t1")
	if got := only(t, tr).Status; got != Idle {
		t.Fatalf("status %q, want idle", got)
	}
}

func TestInferredStatusForAgentsWithoutHooks(t *testing.T) {
	tr := NewTracker(func([]Agent) {})
	kind := Detect([]string{"node", "/opt/bin/codex", "--full-auto"})
	for _, s := range []struct {
		busy bool
		want Status
	}{{false, Idle}, {true, Idle}, {true, Working}, {false, Done}} {
		tr.Observe("t1", kind, s.busy)
		if got := only(t, tr).Status; got != s.want {
			t.Fatalf("status %q, want %q", got, s.want)
		}
	}
	tr.Observe("t1", "", false)
	if len(tr.List()) != 0 {
		t.Fatal("agent still listed after its process left")
	}
}

// The full path of a permission request: hook process, socket, tracker, answer.
func TestPermissionRoundTrip(t *testing.T) {
	tr := NewTracker(func([]Agent) {})
	srv := &Server{Tracker: tr}
	dir, err := os.MkdirTemp("/tmp", "termide") // socket paths are limited to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	if err := srv.Listen(sock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	t.Setenv(EnvSocket, sock)
	t.Setenv(EnvPane, "t1")

	hook := `{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm x"}}`
	for _, allow := range []bool{true, false} {
		var out bytes.Buffer
		done := make(chan error, 1)
		go func() { done <- RunCLI([]string{"hook"}, strings.NewReader(hook), &out) }()
		waitFor(t, "the request", func() bool { l := tr.List(); return len(l) == 1 && len(l[0].Pending) == 1 })
		a := only(t, tr)
		if a.Status != Attention || a.Pending[0].Detail != "rm x" {
			t.Fatalf("unexpected agent %+v", a)
		}
		if err := tr.Decide(a.Pending[0].ID, allow); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		var res struct {
			HookSpecificOutput struct{ Decision struct{ Behavior string } }
		}
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if got := res.HookSpecificOutput.Decision.Behavior; (got == "allow") != allow {
			t.Fatalf("behavior %q for allow=%v", got, allow)
		}
		waitFor(t, "the request to clear", func() bool { return len(only(t, tr).Pending) == 0 })
	}
}

func TestPermissionAnsweredInTerminal(t *testing.T) {
	bash := func(cmd string) Event {
		return Event{ToolName: "Bash", ToolInput: json.RawMessage(`{"command": "` + cmd + `"}`)}
	}
	after := func(name string, e Event) Event { e.Name = name; return e }
	for name, answer := range map[string]func(tr *Tracker, gone chan struct{}){
		"key":       func(tr *Tracker, _ chan struct{}) { tr.Input("t1", "x"); tr.Input("t1", "\r") },
		"tool ends": func(tr *Tracker, _ chan struct{}) { tr.Handle("t1", "", after("PostToolUse", bash("one"))) },
		"exit":      func(_ *Tracker, gone chan struct{}) { close(gone) },
	} {
		t.Run(name, func(t *testing.T) {
			tr := NewTracker(func([]Agent) {})
			ask := func(e Event, gone chan struct{}, want int) chan bool {
				done := make(chan bool, 1)
				go func() { _, ok := tr.Ask("t1", "", e, gone); done <- ok }()
				waitFor(t, "the request", func() bool { l := tr.List(); return len(l) == 1 && len(l[0].Pending) == want })
				return done
			}
			gone := make(chan struct{})
			first := ask(bash("one"), gone, 1)
			second := ask(bash("two"), make(chan struct{}), 2)
			id := only(t, tr).Pending[0].ID

			answer(tr, gone)
			if <-first {
				t.Fatal("request reported as decided in Termide")
			}
			a := only(t, tr)
			if len(a.Pending) != 1 || a.Pending[0].Detail != "two" || !tr.Blocked("t1") {
				t.Fatalf("the other request should still be open: %+v", a.Pending)
			}
			if tr.Decide(id, true) == nil {
				t.Fatal("a stale request can still be decided")
			}
			tr.Handle("t1", "", Event{Name: "Stop"})
			if <-second || tr.Blocked("t1") {
				t.Fatal("the end of the turn should settle every request")
			}
		})
	}
}

func TestTranscriptUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line := func(id string, in, out int, side bool) string {
		b, _ := json.Marshal(map[string]any{"type": "assistant", "isSidechain": side, "message": map[string]any{
			"id": id, "usage": map[string]int{"input_tokens": in, "output_tokens": out}}})
		return string(b) + "\n"
	}
	partial := line("m3", 300, 7, false)
	data := line("m1", 100, 5, false) + line("m1", 100, 9, false) + line("x", 9999, 99, true) +
		line("m2", 200, 10, false) + partial[:20]
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := transcript{path: path}
	tr.refresh()
	if tr.output != 19 || tr.context != 210 {
		t.Fatalf("output %d context %d, want 19 and 210", tr.output, tr.context)
	}
	if err := os.WriteFile(path, []byte(data[:len(data)-20]+partial), 0o600); err != nil {
		t.Fatal(err)
	}
	tr.refresh()
	if tr.output != 26 || tr.context != 307 {
		t.Fatalf("output %d context %d, want 26 and 307", tr.output, tr.context)
	}
}
