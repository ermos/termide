package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Environment variables shared with the processes started in a terminal.
const (
	EnvSocket = "TERMIDE_SOCKET"
	EnvPane   = "TERMIDE_PANE"
)

// Request is one message sent to the running app from inside a terminal.
type Request struct {
	Kind      string          `json:"kind"`
	Pane      string          `json:"pane"`
	ConfigDir string          `json:"configDir,omitempty"`
	Hook      json.RawMessage `json:"hook,omitempty"`
	Path      string          `json:"path,omitempty"`
	Line      int             `json:"line,omitempty"`
	Message   string          `json:"message,omitempty"`

	// Window control, see the MCP tools.
	Window  string   `json:"window,omitempty"`
	Command string   `json:"command,omitempty"`
	CWD     string   `json:"cwd,omitempty"`
	Place   string   `json:"place,omitempty"`
	Text    string   `json:"text,omitempty"`
	Keys    []string `json:"keys,omitempty"`
	Lines   int      `json:"lines,omitempty"`
	Timeout int      `json:"timeout,omitempty"`
	Old     string   `json:"old,omitempty"`   // text that Text replaces in a note
	Owned   bool     `json:"owned,omitempty"` // the window belongs to the agent
	New     bool     `json:"new,omitempty"`   // in a window of its own, even if another one would do
}

type Response struct {
	Error   string   `json:"error,omitempty"`
	Windows []Window `json:"windows,omitempty"`
	Notes   []Note   `json:"notes,omitempty"`
	Message string   `json:"message,omitempty"`
}

// Note is a note of the user.
type Note struct {
	Name     string `json:"name"`
	Title    string `json:"title,omitempty"`
	Modified string `json:"modified,omitempty"`
	Text     string `json:"text,omitempty"`
}

// Window describes a terminal window to an agent.
type Window struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Command  string `json:"command,omitempty"`
	CWD      string `json:"cwd,omitempty"`
	State    string `json:"state" jsonschema:"running, finished (see exit_code), idle, exited, or page for a web page"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Place    string `json:"place"`
	Yours    bool   `json:"yours" jsonschema:"whether you opened it; other windows are read only"`
	Output   string `json:"output,omitempty"`
}

type Server struct {
	Tracker *Tracker
	Handle  func(Request) (Response, error)
	ln      net.Listener
}

func (s *Server) Listen(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return errors.Join(err, ln.Close())
	}
	s.ln = ln
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return nil
}

func (s *Server) Close() {
	if s.ln != nil {
		_ = s.ln.Close()
	}
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req Request
	if json.Unmarshal(line, &req) != nil || req.Pane == "" {
		return
	}
	switch req.Kind {
	default:
		res, err := s.Handle(req)
		if err != nil {
			res.Error = err.Error()
		}
		_ = json.NewEncoder(conn).Encode(res)
	case "hook":
		var e Event
		// A field whose type changed must not discard the rest of the event.
		if _ = json.Unmarshal(req.Hook, &e); e.Name == "" {
			return
		}
		if e.Name != "PermissionRequest" {
			s.Tracker.Handle(req.Pane, req.ConfigDir, e)
			return
		}
		// The connection closes early if Claude exits with the request open.
		gone := make(chan struct{})
		go func() {
			_, _ = r.ReadByte()
			close(gone)
		}()
		if allow, ok := s.Tracker.Ask(req.Pane, req.ConfigDir, e, gone); ok {
			_, _ = conn.Write(decision(allow))
		}
	}
}

func decision(allow bool) []byte {
	d := map[string]any{"behavior": "allow"}
	if !allow {
		d = map[string]any{"behavior": "deny", "message": "The user denied this request."}
	}
	out, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d},
	})
	return append(out, '\n')
}

// RunCLI implements the subcommands available inside Termide terminals. Hooks never
// fail loudly: a missing app must not get in the way of the agent.
func RunCLI(args []string, stdin io.Reader, stdout io.Writer) error {
	req := Request{Kind: args[0], Pane: os.Getenv(EnvPane), ConfigDir: os.Getenv("CLAUDE_CONFIG_DIR")}
	switch args[0] {
	case "hook":
		raw, err := io.ReadAll(stdin)
		if err != nil || !json.Valid(raw) {
			return nil
		}
		req.Hook = raw
	case "web":
		req.Path, req.Place = ".", "side"
		if len(args) > 1 {
			req.Path = args[1]
		}
		if dir, err := os.Getwd(); err == nil {
			req.CWD = dir
		}
	case "open":
		if len(args) < 2 {
			return errors.New("usage: termide open <file>[:line]")
		}
		path := args[1]
		if i := strings.LastIndexByte(path, ':'); i > 0 {
			if n, err := strconv.Atoi(path[i+1:]); err == nil {
				path, req.Line = path[:i], n
			}
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if _, err := os.Stat(abs); err != nil {
			return err
		}
		req.Path = abs
	case "notify":
		req.Message = strings.Join(args[1:], " ")
	}

	conn, err := send(req)
	if err != nil {
		if req.Kind == "hook" {
			return nil
		}
		return err
	}
	defer func() { _ = conn.Close() }()
	if req.Kind == "hook" {
		_, _ = io.Copy(stdout, conn)
		return nil
	}
	_, err = receive(conn)
	return err
}

func send(req Request) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", os.Getenv(EnvSocket), time.Second)
	if err != nil {
		return nil, fmt.Errorf("termide is not running: %w", err)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func receive(conn net.Conn) (Response, error) {
	var res Response
	if err := json.NewDecoder(conn).Decode(&res); err != nil {
		return res, fmt.Errorf("no answer from termide: %w", err)
	}
	if res.Error != "" {
		return res, errors.New(res.Error)
	}
	return res, nil
}

// Call sends a request from the current terminal and returns the answer.
func Call(req Request) (Response, error) {
	req.Pane = os.Getenv(EnvPane)
	conn, err := send(req)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = conn.Close() }()
	return receive(conn)
}
