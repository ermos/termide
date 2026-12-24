package agent

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Rules tells agents to work in sight of the user. It goes in their system prompt,
// since they may load the tools and what comes with them only when asked.
const Rules = `You run inside Termide, a terminal whose user watches what you do. Start what keeps running, such as dev servers, watchers, databases, containers and logs to follow, with the "run" tool of the "termide" MCP server: it shows it live in a window next to you. Four windows at most can be open, so they are for that. Run everything that ends on its own, such as tests, linters, builds, installs, git and scripts, with your built-in shell, unless the user asks to see it. If the tools of termide are not loaded yet, load them first. The user reads your notes in the notes of Termide, next to you. Anything you write for them to read or keep, such as notes, plans, to-do lists, summaries, reports, research, ideas and decisions, goes there with the "write_note" tool of the "termide" MCP server. Never create a file such as NOTES.md, TODO.md, PLAN.md or SUMMARY.md for it, in the project or elsewhere. Only files that belong to the project itself, such as its README or its documentation, and files the user asks for at a given path are written as files.`

const instructions = `You run inside Termide, a terminal the user is looking at. These tools open and control real terminal windows next to you.

Use "run" for what keeps running and is worth watching: dev servers, watchers, databases, containers, logs. Use your built-in shell for everything that ends on its own: tests, linters, builds, installs, git, scripts, lookups. The exception is a command that the user asks to see.

- Windows go to a wall next to you, where the user sees all of them at once and enlarges one with a click. Leave place empty unless the user wants something else.
- "run" returns immediately with a window id unless you pass wait_seconds. For a server, run it, then "wait" for the text that says it is ready.
- Four windows at most can be open. Look at "list" before you start a server: it may already run, even in a window of the user.
- "run" takes one of your finished windows again once you have read its result, and does not start twice what already runs. Pass new_window only for commands that must show side by side.
- Windows show the user what you do, so give them short, clear titles.
- After a change to a web page or application, show it with "open_page" and read its console. It keeps one window, which goes from page to page. It serves folders itself, so do not start a server for static files.
- Close windows that are no longer useful, and leave servers the user needs running.

Notes are Markdown pages that this tab shares with the user, who opens them with ⌘N. Write there everything meant for the user to read or keep: notes, plans, to-do lists, summaries, reports, ideas. Do not create loose files for that. Give each subject its own note with a short, clear name, look at "list_notes" before starting another one, and begin a new note with a "# " heading. Tick a task by replacing its "- [ ]" with "- [x]". Leave what the user wrote as it is unless they ask.`

type runInput struct {
	Command string `json:"command" jsonschema:"shell command, run in the user's interactive shell"`
	Title   string `json:"title,omitempty" jsonschema:"short name shown on the window, such as dev server"`
	CWD     string `json:"cwd,omitempty" jsonschema:"directory, defaults to yours"`
	Place   string `json:"place,omitempty" jsonschema:"wall (default, a grid of live windows next to you), side (a tile of its own), down (a tile under your terminal), float (above the others, to draw attention) or tab"`
	Window  string `json:"window,omitempty" jsonschema:"id of a finished window of yours to run it in, chosen for you if empty"`
	New     bool   `json:"new_window,omitempty" jsonschema:"open another window even if one of yours is free or already runs this, only to show commands side by side"`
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
	Place  string `json:"place" jsonschema:"wall, side, down (under your terminal), float or tab"`
}

type openInput struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

type webInput struct {
	Page  string `json:"page" jsonschema:"address such as localhost:3000, or path of a folder or an HTML file, which a small server then serves"`
	Place string `json:"place,omitempty" jsonschema:"side (default), down (under your terminal), float or tab, for a new window"`
	New   bool   `json:"new_window,omitempty" jsonschema:"keep the page you already show and open this one next to it, only if the user needs both"`
	Lines int    `json:"lines,omitempty" jsonschema:"lines of the page and of its console to return, 80 by default"`
}

type noteInput struct {
	Note string `json:"note,omitempty" jsonschema:"name of the note, as in list_notes"`
}

type writeNoteInput struct {
	Note string `json:"note,omitempty" jsonschema:"short name of the note, such as Release plan, created if needed"`
	Text string `json:"text" jsonschema:"Markdown added on a new line at the end, or put in place of old_text"`
	Old  string `json:"old_text,omitempty" jsonschema:"exact text to replace, which must be there once"`
}

// FreeTools may be used without asking the user: they change nothing, except the
// notes of the tab, which are made for that.
var FreeTools = []string{"list", "read", "wait", "list_notes", "read_note", "write_note"}

// ServeMCP runs the MCP server of a terminal on stdin and stdout.
func ServeMCP(ctx context.Context) error {
	return newMCP().Run(ctx, &mcp.StdioTransport{})
}

func newMCP() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "termide", Title: "Termide windows", Version: "0.2.0"}, &mcp.ServerOptions{Instructions: instructions})
	read := &mcp.ToolAnnotations{ReadOnlyHint: true}

	tool(s, "run", "Run a dev server, a watcher or another program that keeps running in a terminal window that the user can see. Tests, linters, builds and other commands that end go to your built-in shell instead. Four windows at most. The window stays open, so servers keep running. A finished window of yours is used again, and a command that already runs is not started twice.", nil, func(in runInput) Request {
		return Request{Kind: "run", Command: in.Command, Message: in.Title, CWD: in.CWD, Place: in.Place, Window: in.Window, Timeout: in.Wait, Lines: in.Lines, New: in.New}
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
	tool(s, "open_page", "Show a web page to the user in a window drawn by Chrome, and return its text with its console, errors included. Use it to show and check what you build for the web. A folder is served as it is, and its pages load again when their files change. It takes the place of the page you showed before. Opening the same page again loads it again; \"read\" returns what it says now.", nil, func(in webInput) Request {
		return Request{Kind: "web", Path: in.Page, Place: in.Place, Lines: in.Lines, New: in.New, Owned: true}
	})
	tool(s, "list_notes", "List the notes of this tab, the last one changed first.", read, func(struct{}) Request { return Request{Kind: "notes"} })
	tool(s, "read_note", "Read a note of this tab.", read, func(in noteInput) Request {
		return Request{Kind: "read_note", Path: in.Note}
	})
	tool(s, "write_note", "Create a note for the user, add text at the end of one, or replace a part of it. The rest is kept. Use it instead of a file for notes, plans, to-do lists, summaries and reports.", nil, func(in writeNoteInput) Request {
		return Request{Kind: "write_note", Path: in.Note, Text: in.Text, Old: in.Old}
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
