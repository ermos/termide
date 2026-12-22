// Package agent tracks the state of AI agents running inside terminals.
package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Status string

const (
	Idle      Status = "idle"
	Working   Status = "working"
	Attention Status = "attention"
	Done      Status = "done"
	Failed    Status = "error"
)

type Permission struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
	Detail  string `json:"detail"`

	key string
}

type Agent struct {
	Pane           string       `json:"pane"`
	Kind           string       `json:"kind"`
	Status         Status       `json:"status"`
	Task           string       `json:"task"`
	Activity       string       `json:"activity"`
	Message        string       `json:"message"`
	Waiting        string       `json:"waiting"`
	Pending        []Permission `json:"pending"`
	Subagents      int          `json:"subagents"`
	SessionID      string       `json:"sessionId"`
	ConfigDir      string       `json:"configDir"`
	CWD            string       `json:"cwd"`
	Model          string       `json:"model"`
	PermissionMode string       `json:"permissionMode"`
	ContextTokens  int          `json:"contextTokens"`
	ContextSize    int          `json:"contextSize"`
	OutputTokens   int          `json:"outputTokens"`
	Since          int64        `json:"since"`

	base       Status
	transcript transcript
	busyPolls  int
}

// Event is the subset of the Claude Code hook payload that Termide relies on.
type Event struct {
	Name             string          `json:"hook_event_name"`
	SessionID        string          `json:"session_id"`
	TranscriptPath   string          `json:"transcript_path"`
	CWD              string          `json:"cwd"`
	Model            string          `json:"model"`
	PermissionMode   string          `json:"permission_mode"`
	AgentID          string          `json:"agent_id"`
	Prompt           string          `json:"prompt"`
	ToolName         string          `json:"tool_name"`
	ToolInput        json.RawMessage `json:"tool_input"`
	Reason           string          `json:"reason"`
	Error            string          `json:"error"`
	Message          string          `json:"message"`
	NotificationType string          `json:"notification_type"`
	LastMessage      string          `json:"last_assistant_message"`
	ContextWindow    struct {
		Size int `json:"context_window_size"`
	} `json:"context_window"`
}

// Tracker owns every known agent, keyed by the terminal it runs in.
type Tracker struct {
	publish  sync.Mutex // held around onChange so that updates arrive in order
	mu       sync.Mutex
	agents   map[string]*Agent
	waiters  map[string]chan bool
	nextID   int
	onChange func([]Agent)
}

func NewTracker(onChange func([]Agent)) *Tracker {
	return &Tracker{agents: map[string]*Agent{}, waiters: map[string]chan bool{}, onChange: onChange}
}

func (t *Tracker) List() []Agent {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshot()
}

func (t *Tracker) snapshot() []Agent {
	out := make([]Agent, 0, len(t.agents))
	for _, a := range t.agents {
		c := *a
		c.Pending = append([]Permission{}, a.Pending...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pane < out[j].Pane })
	return out
}

// update runs fn under the lock and publishes the result.
func (t *Tracker) update(fn func()) {
	t.publish.Lock()
	defer t.publish.Unlock()
	t.mu.Lock()
	fn()
	for _, a := range t.agents {
		status := a.base
		if len(a.Pending) > 0 || a.Waiting != "" {
			status = Attention
		}
		if status != a.Status {
			a.Status = status
			a.Since = time.Now().UnixMilli()
		}
	}
	list := t.snapshot()
	t.mu.Unlock()
	t.onChange(list)
}

func (t *Tracker) ensure(pane, kind string) *Agent {
	a := t.agents[pane]
	if a == nil {
		a = &Agent{Pane: pane, Kind: kind, base: Idle}
		t.agents[pane] = a
	}
	return a
}

func isQuestion(tool string) bool { return tool == "AskUserQuestion" || tool == "ExitPlanMode" }

// Handle applies one hook event.
func (t *Tracker) Handle(pane, configDir string, e Event) {
	t.update(func() {
		if e.Name == "SessionEnd" {
			// /clear and /resume end a session but the process keeps running.
			if e.Reason != "clear" && e.Reason != "resume" {
				t.drop(pane)
			}
			return
		}
		a := t.ensure(pane, "claude")
		a.Kind = "claude"
		a.ConfigDir = configDir
		if e.CWD != "" && e.AgentID == "" {
			a.CWD = e.CWD
		}
		if e.Model != "" && e.AgentID == "" {
			a.Model = e.Model
		}
		if e.PermissionMode != "" {
			a.PermissionMode = e.PermissionMode
		}
		if e.ContextWindow.Size > 0 && e.AgentID == "" {
			a.ContextSize = e.ContextWindow.Size
		}
		if e.SessionID != "" && e.SessionID != a.SessionID {
			a.SessionID = e.SessionID
			a.transcript = transcript{}
			a.ContextTokens, a.OutputTokens = 0, 0
		}
		if e.TranscriptPath != "" {
			a.transcript.path = e.TranscriptPath
		}
		t.apply(a, e)
		if e.Name != "PreToolUse" {
			a.transcript.refresh()
			a.ContextTokens, a.OutputTokens = a.transcript.context, a.transcript.output
		}
	})
}

func (t *Tracker) apply(a *Agent, e Event) {
	switch e.Name {
	case "SessionStart":
		t.settle(a, "")
		a.Waiting, a.Activity, a.Subagents = "", "", 0
		a.base = Idle
	case "UserPromptSubmit":
		t.settle(a, "")
		a.base, a.Waiting, a.Message, a.Activity = Working, "", "", "Thinking"
		a.Task = clip(e.Prompt, 400)
	case "PreToolUse":
		if e.AgentID != "" {
			return
		}
		a.base = Working
		a.Activity = summarize(e.ToolName, e.ToolInput)
		if isQuestion(e.ToolName) {
			a.Waiting = questionLabel(e.ToolName)
		}
	case "PostToolUse", "PostToolUseFailure", "PermissionDenied":
		t.settle(a, permissionKey(e))
		if isQuestion(e.ToolName) {
			a.Waiting = ""
		}
		if e.AgentID == "" {
			a.base = Working
			a.Activity = "Thinking"
		}
	case "Notification":
		if e.NotificationType == "elicitation_dialog" {
			a.Waiting = clip(e.Message, 200)
		}
	case "SubagentStart":
		a.Subagents++
	case "SubagentStop":
		a.Subagents = max(0, a.Subagents-1)
	case "Stop":
		t.settle(a, "")
		a.base, a.Waiting, a.Activity = Done, "", ""
		a.Message = clip(e.LastMessage, 1200)
	case "StopFailure":
		t.settle(a, "")
		a.base, a.Waiting, a.Activity = Failed, "", ""
		a.Message = clip(strings.TrimSpace(e.Error+" "+e.LastMessage), 400)
	case "Interrupt":
		t.settle(a, "")
		a.base, a.Waiting, a.Activity, a.Subagents = Idle, "", "", 0
	}
}

func questionLabel(tool string) string {
	if tool == "ExitPlanMode" {
		return "Plan ready for review"
	}
	return "Asking you a question"
}

func permissionKey(e Event) string {
	var input bytes.Buffer
	_ = json.Compact(&input, e.ToolInput)
	return e.ToolName + input.String()
}

// settle drops requests answered in the terminal: those with the given key, or
// all of them when key is empty. Claude leaves their hooks running, so later
// events are what tells that the request is over.
func (t *Tracker) settle(a *Agent, key string) {
	left := a.Pending[:0:0]
	for _, p := range a.Pending {
		if key != "" && p.key != key {
			left = append(left, p)
		} else if ch, ok := t.waiters[p.ID]; ok {
			close(ch)
			delete(t.waiters, p.ID)
		}
	}
	a.Pending = left
}

// Input inspects keys typed by the user. A key that answers the dialog on
// screen settles its request at once instead of when the tool completes.
func (t *Tracker) Input(pane, data string) {
	answer := data == "\r" || data == "\x1b" || (len(data) == 1 && data[0] >= '1' && data[0] <= '9')
	if !answer {
		return
	}
	t.mu.Lock()
	a := t.agents[pane]
	pending := a != nil && len(a.Pending) > 0
	t.mu.Unlock()
	if pending {
		t.update(func() {
			if a := t.agents[pane]; a != nil && len(a.Pending) > 0 {
				t.settle(a, a.Pending[0].key)
			}
		})
	}
}

// Blocked reports whether a dialog is open in the agent. Text sent to it would
// answer the dialog.
func (t *Tracker) Blocked(pane string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.agents[pane]
	return a != nil && a.Status == Attention
}

// Ask registers a permission request and blocks until it is decided in Termide.
// It returns ok=false when the request was answered in the terminal, when gone
// fires, or when it cannot be reduced to allow or deny.
func (t *Tracker) Ask(pane, configDir string, e Event, gone <-chan struct{}) (allow, ok bool) {
	if isQuestion(e.ToolName) {
		return false, false
	}
	ch := make(chan bool, 1)
	var id string
	t.update(func() {
		a := t.ensure(pane, "claude")
		a.ConfigDir = configDir
		t.nextID++
		id = fmt.Sprintf("p%d", t.nextID)
		t.waiters[id] = ch
		a.Pending = append(a.Pending, Permission{
			ID: id, Tool: e.ToolName,
			Summary: summarize(e.ToolName, e.ToolInput),
			Detail:  detail(e.ToolInput),
			key:     permissionKey(e),
		})
	})
	select {
	case allow, ok = <-ch:
	case <-gone:
	}
	t.update(func() { t.resolve(id) })
	return allow, ok
}

func (t *Tracker) resolve(id string) {
	delete(t.waiters, id)
	for _, a := range t.agents {
		for i, p := range a.Pending {
			if p.ID == id {
				a.Pending = append(a.Pending[:i:i], a.Pending[i+1:]...)
				return
			}
		}
	}
}

// Decide answers a pending permission request.
func (t *Tracker) Decide(id string, allow bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	ch, ok := t.waiters[id]
	if !ok {
		return fmt.Errorf("this request was already answered")
	}
	delete(t.waiters, id)
	ch <- allow
	return nil
}

// Seen turns a finished agent back to idle once the user has looked at it.
func (t *Tracker) Seen(pane string) {
	t.mu.Lock()
	a := t.agents[pane]
	stale := a != nil && (a.base == Done || a.base == Failed)
	t.mu.Unlock()
	if stale {
		t.update(func() {
			if a := t.agents[pane]; a != nil && (a.base == Done || a.base == Failed) {
				a.base = Idle
			}
		})
	}
}

// Signal records an explicit call for attention (bell, OSC 9) from an agent
// that has no hooks.
func (t *Tracker) Signal(pane, message string) {
	t.mu.Lock()
	a := t.agents[pane]
	hooked := a == nil || a.SessionID != ""
	t.mu.Unlock()
	if hooked {
		return
	}
	t.update(func() {
		if a := t.agents[pane]; a != nil {
			a.base = Done
			a.Message = clip(message, 400)
		}
	})
}

func (t *Tracker) Remove(pane string) {
	t.mu.Lock()
	_, ok := t.agents[pane]
	t.mu.Unlock()
	if ok {
		t.update(func() { t.drop(pane) })
	}
}

func (t *Tracker) drop(pane string) {
	a := t.agents[pane]
	if a == nil {
		return
	}
	for _, p := range a.Pending {
		if ch, ok := t.waiters[p.ID]; ok {
			close(ch)
			delete(t.waiters, p.ID)
		}
	}
	delete(t.agents, pane)
}

var knownAgents = map[string]string{
	"claude": "claude", "codex": "codex", "gemini": "gemini", "opencode": "opencode",
	"aider": "aider", "amp": "amp", "goose": "goose", "cursor-agent": "cursor",
	"copilot": "copilot", "crush": "crush", "qwen": "qwen",
}

// Detect names the agent behind a command line, or returns "". The first
// arguments are checked too because many agents are scripts run by node or python.
func Detect(argv []string) string {
	for i, arg := range argv {
		if i > 1 {
			break
		}
		name := filepath.Base(arg)
		name = strings.TrimSuffix(strings.TrimSuffix(name, ".js"), ".py")
		if kind, ok := knownAgents[name]; ok {
			return kind
		}
	}
	return ""
}

// Observe feeds the tracker with what a terminal is running. Agents that report
// through hooks only use it to notice that the process is gone; for the others
// the status is inferred from sustained output.
func (t *Tracker) Observe(pane, kind string, busy bool) {
	t.mu.Lock()
	a := t.agents[pane]
	var change func()
	switch {
	case kind == "" && a != nil:
		change = func() { t.drop(pane) }
	case kind == "":
	case a == nil:
		change = func() { t.ensure(pane, kind) }
	case a.SessionID == "":
		if next := a.infer(busy); next != a.base {
			change = func() { a.base = next }
		}
	}
	t.mu.Unlock()
	if change != nil {
		t.update(change)
	}
}

func (a *Agent) infer(busy bool) Status {
	if !busy {
		a.busyPolls = 0
		if a.base == Working {
			return Done
		}
		return a.base
	}
	a.busyPolls++
	if a.busyPolls >= 2 {
		return Working
	}
	return a.base
}

// ToolLabel turns mcp__server__tool into server tool.
func ToolLabel(tool string) string {
	if name, ok := strings.CutPrefix(tool, "mcp__"); ok {
		return strings.ReplaceAll(name, "__", " ")
	}
	return tool
}

func summarize(tool string, input json.RawMessage) string {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	tool = ToolLabel(tool)
	for _, key := range []string{"command", "text", "file_path", "notebook_path", "pattern", "url", "query", "description", "skill"} {
		if s, ok := in[key].(string); ok && s != "" {
			if strings.HasSuffix(key, "_path") {
				s = filepath.Base(s)
			}
			return tool + ": " + clip(strings.Join(strings.Fields(s), " "), 160)
		}
	}
	return tool
}

func detail(input json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	if cmd, ok := in["command"].(string); ok {
		return clip(cmd, 4000)
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v, ok := in[k].(string)
		if !ok {
			raw, _ := json.Marshal(in[k])
			v = string(raw)
		}
		fmt.Fprintf(&b, "%s: %s\n", k, v)
	}
	return clip(strings.TrimSpace(b.String()), 4000)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
