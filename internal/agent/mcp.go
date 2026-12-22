package agent

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = `You run inside Termide, a terminal the user is looking at. These tools open and control real terminal windows next to you.

Prefer "run" over your built-in shell for anything the user would want to watch or keep: dev servers, watchers, builds, test suites, logs, deployments, interactive programs. Keep the built-in shell for quick lookups whose output only matters to you.

- "run" returns immediately with a window id unless you pass wait_seconds. For a server, run it, then "wait" for the text that says it is ready.
- Reuse a finished window by passing its id to "run" instead of opening a new one.
- Windows show the user what you do, so give them short, clear titles.
- Close windows that are no longer useful, and leave servers the user needs running.`

type runInput struct {
	Command string `json:"command" jsonschema:"shell command, run in the user's interactive shell"`
	Title   string `json:"title,omitempty" jsonschema:"short name shown on the window, such as dev server"`
	CWD     string `json:"cwd,omitempty" jsonschema:"directory, defaults to yours"`
	Place   string `json:"place,omitempty" jsonschema:"side (default, stacked next to you), float (above the others, to draw attention), shelf (hidden, for background work) or tab"`
	Window  string `json:"window,omitempty" jsonschema:"id of a finished window of yours to reuse"`
	Wait    int    `json:"wait_seconds,omitempty" jsonschema:"wait up to this long for the command to end, 600 at most"`
	Lines   int    `json:"lines,omitempty" jsonschema:"trailing lines of output to return, 80 by default"`
}

type windowInput struct {
	Window string `json:"window" jsonschema:"window id"`
}

type readInput struct {
	Window string `json:"window" jsonschema:"window id"`
	Lines  int    `json:"lines,omitempty" jsonschema:"trailing lines to return, 80 by default, 2000 at most"`
}

type waitInput struct {
	Window  string `json:"window" jsonschema:"window id"`
	Text    string `json:"text,omitempty" jsonschema:"also stop when the output contains this text"`
	Timeout int    `json:"timeout_seconds,omitempty" jsonschema:"60 by default, 600 at most"`
	Lines   int    `json:"lines,omitempty" jsonschema:"trailing lines to return, 80 by default"`
}

type sendInput struct {
	Window string   `json:"window" jsonschema:"window id"`
	Text   string   `json:"text,omitempty" jsonschema:"text to type, not submitted unless enter is in keys"`
	Keys   []string `json:"keys,omitempty" jsonschema:"keys pressed after the text: enter, escape, tab, up, down, left, right, backspace, delete, home, end, pageup, pagedown, ctrl+c..."`
}

type moveInput struct {
	Window string `json:"window" jsonschema:"window id"`
	Place  string `json:"place" jsonschema:"side, float, shelf or tab"`
}

type openInput struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// ReadOnlyTools never change anything, so agents may use them without asking.
var ReadOnlyTools = []string{"list", "read", "wait"}

// ServeMCP runs the MCP server of a terminal on stdin and stdout.
func ServeMCP(ctx context.Context) error {
	return newMCP().Run(ctx, &mcp.StdioTransport{})
}

func newMCP() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "termide", Title: "Termide windows", Version: "0.2.0"}, &mcp.ServerOptions{Instructions: instructions})
	read := &mcp.ToolAnnotations{ReadOnlyHint: true}

	tool(s, "run", "Run a command in a terminal window that the user can see. The window stays open, so servers keep running.", nil, func(in runInput) Request {
		return Request{Kind: "run", Command: in.Command, Message: in.Title, CWD: in.CWD, Place: in.Place, Window: in.Window, Timeout: in.Wait, Lines: in.Lines}
	})
	tool(s, "list", "List the terminal windows of this tab with their state.", read, func(struct{}) Request { return Request{Kind: "list"} })
	tool(s, "read", "Read the output of a window: that of its last command, or the screen of a full screen program.", read, func(in readInput) Request {
		return Request{Kind: "read", Window: in.Window, Lines: in.Lines}
	})
	tool(s, "wait", "Wait until the command of a window ends or prints some text, then return its output. Check the state: it is still running if the time ran out.", read, func(in waitInput) Request {
		if in.Timeout <= 0 {
			in.Timeout = 60
		}
		return Request{Kind: "wait", Window: in.Window, Text: in.Text, Timeout: in.Timeout, Lines: in.Lines}
	})
	tool(s, "send", "Type text or press keys in a window you opened, for example to answer a prompt or stop a server with ctrl+c.", nil, func(in sendInput) Request {
		return Request{Kind: "send", Window: in.Window, Text: in.Text, Keys: in.Keys}
	})
	tool(s, "move", "Move a window you opened.", nil, func(in moveInput) Request {
		return Request{Kind: "move", Window: in.Window, Place: in.Place}
	})
	tool(s, "close", "Close a window you opened, stopping what runs in it.", nil, func(in windowInput) Request {
		return Request{Kind: "close", Window: in.Window}
	})
	tool(s, "open_file", "Show a file to the user in the editor, at a line.", nil, func(in openInput) Request {
		return Request{Kind: "open", Path: in.Path, Line: in.Line}
	})
	return s
}

func tool[In any](s *mcp.Server, name, description string, a *mcp.ToolAnnotations, request func(In) Request) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, Annotations: a},
		func(_ context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Response, error) {
			res, err := Call(request(in))
			return nil, res, err
		})
}
