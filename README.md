# Termide

A terminal for macOS built around AI coding agents, written entirely in Go: its
own terminal emulator, its own GPU rendering, no web view and no JavaScript.

## Build

Requires macOS 14+, Go 1.21 or later (it downloads the version of `go.mod`) and the Xcode command line tools.

```sh
make run       # build build/bin/Termide.app and open it
make install   # copy it to /Applications
make test lint
```

## Windows

A tab holds tiles, floating windows and a wall.

| Keys | Action |
| --- | --- |
| ⌘E | Scratch terminal: appears over your work, disappears with the same key, keeps its state |
| ⌘N | Notes of the tab: their list opens on the right and hides with the same key |
| ⌘R | Run one command in a temporary window, closed with Enter when it is done |
| ⌘G | Turn a tile into a floating window and back |
| ⇧⌘G | New terminal in the wall |
| ⌘M, ⌘U | Put a terminal in the wall, take it out |
| ⇧⌘↩ | Maximize |
| ⌥⌘M | Collapse a tile, or double click its title. Its room goes to the others, and a band stays with its name and its last line of output. Click it to open it again |
| ⌥⇧⌘M | Expand every tile |
| ⌘T, ⌘D, ⇧⌘D, ⌘W | New tab, split right, split down, close |
| ⌥⌘ arrows, ⌥⇧⌘ arrows | Move the focus, move the window |
| ⌥⌘I | Type in every terminal of the tab |

Double click the empty part of the top bar to zoom the application, and drag it to
move it. Drag a floating window by its header and resize it by its edges.

Drag a tab or a sub tab along its bar to put it elsewhere. New tabs open at the end,
in your home folder. Splits and sub tabs keep the folder of the current terminal.

## Sub tabs

A tab can hold several sub tabs, for example one per agent working on the same project.
Each has its own windows and its own wall. They share the name of the tab, its notes and
whether it is saved. The bar shows once there are two of them.

| Keys | Action |
| --- | --- |
| ⌥⌘T | New sub tab |
| ⌃⌘→, ⌃⌘← | Next, previous |
| ⌥⌘W | Close the sub tab. ⇧⌘W closes the whole tab |
| Double click, right click | Rename, close |

"New agent" (⇧⌘A) can open an agent in a sub tab, and gives one to each of several attempts.

## Locked tabs

⌥⌘L locks a tab, or "Lock the tab" in the menu of its name. A padlock shows on it. Its tiles
can no longer be added, closed, moved, resized or collapsed, and the tab and its sub tabs
cannot be closed or renamed, until you unlock it with the same key or a click on the padlock.
It stays locked after a restart.

You can still maximize a window, and use the scratch terminal and the notes. Files and web
pages float above the tiles. The windows of agents go to the wall of the tab if it has one,
and to a wall in the next tab otherwise. A shell that you leave starts again in its place.

## Wall

A wall is a tile that shows many terminals live, like the screens of a control room.
Click one to enlarge it, and press Escape to put it back. Type to use it: Escape then
belongs to its program, and ⇧Escape puts it back. From the grid, the arrows and Enter do
the same. A failed command has a red frame.

Agents open their windows there, next to them. They have four at
most, for what keeps running: finished ones make room for new ones.

## Ports

A window shows the ports its programs listen on, next to its name. Click one to
open it in the browser, copy its address or stop its program.

When a command fails because its port is taken, Termide says which program holds
it and in which window, and offers to stop it and run the command again. It asks
first if that program was not started in Termide. "Ports in use" in the command
palette lists every port.

## Search

⌘P searches in everything at once: the files of the project, windows, tabs, the notes of the
tab, plugins and commands. With nothing typed, the files you opened last come first. The
magnifier of the top bar opens it too.

| Type | To find |
| --- | --- |
| `main.go:42` | A file, opened at that line |
| `plugins`, `notes`, `windows` | All of them |
| `>` | Only commands, as with ⇧⌘P |

The last result looks for what you typed inside the files, as ⇧⌘F does.

## Links

Point at something in a terminal with ⌘ held, and click it if it is underlined.

| Text | Opens |
| --- | --- |
| `main.go:42` | The file at that line |
| `https://…`, `localhost:3000` | The browser |
| `a1ca4c7` | The commit, with its message and its changes |
| `#12`, `owner/repo#12`, `!12` on GitLab | The issue or pull request, on the site of the `origin` remote |

## Markdown

A Markdown file opens as a readable page: headings, tables, tasks, notes, colored
code, images and Mermaid diagrams. ⌘ click its name in a terminal, or run `termide open plan.md`.
It follows the file, so you can read a plan while an agent writes it.

| Keys | Action |
| --- | --- |
| ⇧⌘V | Switch between **Page** and **Edit**, the source. They are in the title of the window too |
| ⌘B, ⌘I, ⌘K | Bold, italic, link, while writing |
| ↩, ⇥ | Continue a list or a quote, move an item under the previous one |

**Page** is for writing without seeing the Markdown, as in Notion. The file stays plain
Markdown, and only what you change in it is written again.

| In a page | Action |
| --- | --- |
| `/` | Add a heading, a list, a task, a callout, code, a table, a diagram… |
| `# `, `- `, `[] `, `1. `, `> `, ` ``` `, `---` | The same by typing |
| Select text | Bold, italic, strike, code, link |
| ⋮⋮ on the left of a block | Drag to move it with what is under it, click to turn it into something else, copy or delete it |
| ⌥↑, ⌥↓ | Move the block |
| ⇥, ⇧⇥ | Move an item under the previous one, and back |
| ⇧↩ | Break the line in the same block |
| ⌘ click | Open a link, enlarge an image or a diagram |

Tables, images and diagrams show their source while the cursor is in them. Click a task
to tick it, which saves the file unless it has other changes. Pasting an address over
selected text makes a link. "New Markdown file" is in the command palette.

Mermaid diagrams are drawn by Termide itself, without a browser, in the colors of the
theme: flowcharts, sequences, states, classes, entities, Gantt, pies, mind maps, Git
graphs and more. A diagram with a mistake shows its source and the reason. `.mmd` files
open as a diagram, alone or next to their source. ⌘ click a diagram or an image to enlarge
it, then scroll to move, and ⌘ scroll, ⌘+ or ⌘- to zoom.

Images of the web are loaded when a file shows them, which tells their server that you
opened it. `"webImages": false` in the settings shows links instead. Addresses of your
machine and local network are never called. PNG, JPEG, GIF, WebP, BMP and SVG files open
as images too.

Paste a screenshot (⌃⇧⌘4 copies one) or an image copied from a browser or the Finder in
a Markdown file or a note: it is kept in `~/.termide/images` and its link is written for
you. In a terminal or another file, a pasted screenshot gives its path, which Claude
opens as an image. Removing the link leaves the image in the folder.

## Web pages

⌘O shows a web page in a window: an address such as `localhost:3000`, a folder or an HTML
file. `termide web`, or `termide web dist`, does it from a terminal. "Start a web
server here" is in the menu of a right click on a terminal, for its current folder, and on a
folder of the sidebar. The menu of a port shows its page.

A folder is served whole, with everything under it, by a small HTTP server that runs until
the window is closed. It opens on `index.html`, or on the list of the files if there is none, and the page loads again when a
file it uses changes. The server only answers this machine, only reads, and leaves out
hidden files such as `.env` and links that lead out of the folder.

| Keys | Action |
| --- | --- |
| ⌘L | Go to another address |
| ⌘R | Reload |
| ⌘[, ⌘] | Back, forward |
| Right click | Console, phone and tablet sizes, open in your browser |

Errors of the page are counted next to its address. Click them to see the console.

Pages are drawn by the Google Chrome that is installed, or by Chromium, Brave or Edge,
which runs without a window. It has its own profile in `~/.termide/web`: your sessions and
extensions are not there. `TERMIDE_CHROME` gives the path of another one. Downloads, and
the panels to pick a date or a color, do not work in these windows.

## Notes

⌘N opens the list of the notes on the right, the last one written first. Each tab has its
own notes, and its own side panel: other tabs and their agents do not see them.

| In the notes | Action |
| --- | --- |
| ↑, ↓, ↩, or the mouse | Choose a note and open it |
| Type | Find a note, or name a new one |
| ⇧⌘N | New note |
| Esc | Back to the list, then hide it |
| ⌘⌫, or right click | Move a note to the trash, rename it |

Notes are saved as you type. Claude Code and opencode are told to write there what they
make for you, such as plans, summaries and to-do lists, rather than in loose files.

They are Markdown files in `~/.termide/notes`, in a folder for each tab. Closing a tab
keeps its notes: they come back with it if it is saved, or with "Notes of closed tabs" in
the command palette.

## Projects

A `.termide.yaml` in a folder configures Termide for what is under it. "Project settings"
in the command palette starts one.

```yaml
commands:              # in the command palette
  - name: Server
    run: make dev
    place: wall        # wall (default), side, down, float, quick or tab
    key: ctrl+cmd+y    # optional
    cwd: api           # optional, from this folder
  - name: Tests
    run: make test
start: [Server, Tests] # what "Start the project" runs
env:                   # added to new terminals
  APP_ENV: dev
agents:                # added to the New agent dialog
  - name: Claude (plan)
    command: claude --permission-mode plan
```

Nothing in it applies until you trust it from the bar at the bottom, and nothing runs until
you ask. You are asked again when the file changes, unless you saved it in Termide.

## Plugins

Lua files in `~/.termide/plugins` add commands, shortcuts and texts in the status bar, run
programs in windows and react to what happens.

A plugin can also be a web page: HTML, CSS, JavaScript and images, in a folder or packed in
a single `.termide` file that installs when you open it. It gets its own window, and only
the access it asks for. [`examples/calculator`](examples/calculator) is one.

See [docs/plugins.md](docs/plugins.md).

## Saved tabs

| Keys | Action |
| --- | --- |
| ⌥⌘S | Name the tab and save it |
| ⇧⌘T | Open a saved tab |

A saved tab has a bookmark and stays up to date on its own. Close it and open it
later, even after a restart: its layout, folders, open files, Claude sessions and
the text of its terminals come back. Programs are not started again. Tabs that
are open when Termide quits come back the same way without being saved.

## Agents

Type `claude` in any terminal: Termide follows it without any setup.

- **Windows**: Claude gets tools to run commands in windows next to its own
  when they keep running, such as servers. See below.
- **Status**: working, needs you, done or failed, with the current tool and the
  context usage. Notifications and a Dock badge when Termide is in the background.
- **Sidebar**: hidden until you ask for it with ⌘B or its icon. It shows the agents,
  the files, the changes and a search.
- **Bells**: the bar at the bottom lists the agents of every tab. A bell rings on the
  one that needs you, next to what it asks. Click it, or press ⌘J.
- **Permissions**: allow or deny a request from the sidebar or the window,
  whichever tab the agent is in. Answering in the terminal still works.
- **Isolated work**: start an agent on its own branch and git worktree, or
  several attempts at the same task in parallel.
- **Review**: comment lines of a file or a diff, then send all the comments to
  the agent as one prompt.
- **Failed commands**: send the command and its output to an agent.
- **Resume**: after a restart, each Claude session is ready to resume with Enter.

| Keys | Action |
| --- | --- |
| ⇧⌘A | New agent |
| ⌘J | Next agent that needs you |
| ⇧⌘M | Overview of all agents |
| ⌘L, ⌘↩ | Comment the selection, send the comments |
| ⇧⌘E | Fix the last failed command |
| ⌘P, ⇧⌘P, ⇧⌘F | Search everything, commands, search in the text of the project |
| ⌘ click | Open a path, URL, commit or pull request printed in a terminal |

The command palette lists the rest.

Codex, Gemini, OpenCode, Aider and others are detected from their process. They
have no hooks, so their status is inferred from their output, and permissions are
answered in the terminal.

## MCP server

`termide mcp` is added to every Claude Code and opencode session started in Termide,
with the instruction to run in windows what keeps running, such as servers, watchers and
logs. Tests, linters and builds stay in the shell of the agent. Your own
`--append-system-prompt` or `OPENCODE_CONFIG_CONTENT` replaces it. opencode asks before
it runs something this way.

| Tool | Use |
| --- | --- |
| `run` | Run a command in a visible window, a finished one if there is, optionally wait for it |
| `wait` | Wait for a text in the output or for the end, with the exit code |
| `read`, `list` | Read a window, list them |
| `send` | Type text or keys such as Ctrl+C |
| `move`, `close` | Move a window to the wall, a tile on the right or below, a floating window or a tab, close it |
| `open_file` | Show a file and line in the editor |
| `open_page` | Show a web page, a folder or an HTML file, and read its text and its console |
| `list_notes`, `read_note` | List the notes of the tab, read one |
| `write_note` | Create a note, add to it or replace a part of it |

An agent reads only the windows of its tab, with its sub tabs, and the ones it opened, and it types
in, moves or closes only the ones it opened. It sees and changes the notes
of its tab only. `list`, `read`, `wait` and the tools for notes are allowed without
asking. The others go through the permission rules of Claude, so
`run` is as guarded as its Bash tool. Your focus never moves on its own.

Windows do not pile up. Agents have four terminals at most in a tab. When all of them
are busy, the agent is told to use its own shell or to close one. A command goes to a finished window whose result the agent has
read, and one that already runs, even in a window of yours, is not started twice. Pages
replace each other in one window. Agents pass `new_window` to show things side by side.
What you typed in, enlarged or are using is left alone.

Any other MCP client started inside a Termide terminal can use `termide mcp` too.

## Command line

Inside a Termide terminal, `termide open main.go:42` opens a file in the editor and
`termide notify "build done"` sends a notification. `termide web` shows the current folder as
a web page, and `termide pack` makes a plugin file from it.

## Settings

⌘, opens the settings, by mouse or keyboard. Changes apply at once.

- **Appearance**: eight themes, the font and its size.
- **Colors**: any color of the interface or of terminals, over those of the theme.
- **Terminal**, **Agents**: shell, history, notifications, and the commands offered by
  the New agent dialog. One is created per `~/.claude-*` configuration directory.
- **Shortcuts**: choose a command, press the keys. It also works for the commands of
  plugins and projects. ⌫ leaves a command without shortcut.
- **Plugins**: what each one adds or what is wrong with it, and a switch to turn it off.
- **Project**: the `.termide.yaml` of the current project.

They are kept in `~/.termide/config.json`, which can also be edited by hand and applies
on save. There, `keys` goes from the name of a command to its shortcut, as in
`"new-tab": "cmd+y"`, and `colors` from the name of a color to its value, as in
`"accent": "#ff8800"`.

The last 2000 lines of each terminal are kept in `~/.termide/output`, readable by
your user only, until its window is closed or its saved tab forgotten. This
includes any secret printed there. `restoreOutput: false` turns it off and deletes
them.

## How it works

- `internal/vt` is the terminal emulator, `internal/term` runs shells in PTYs.
- `internal/shell` injects shell integration and puts a `claude` wrapper first in
  `PATH`. The wrapper adds hooks and the MCP server through `--settings` and
  `--mcp-config`; your own configuration files are never modified.
- `internal/agent` receives hooks and MCP calls on a private Unix socket and
  keeps the state of every agent.
- `internal/core` holds tabs, windows and what agents may do with them.
- `internal/web` drives Chrome over the DevTools protocol, serves folders and packs web plugins.
- `internal/plugin` runs plugins with [GopherLua](https://github.com/yuin/gopher-lua).
- `internal/ui` draws everything with [Gio](https://gioui.org).
- `internal/edit`, `internal/git` and `internal/files` back the editor and the
  side panels.

## License

[GNU Affero General Public License v3.0](LICENSE)
