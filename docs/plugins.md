# Plugins

A plugin is either a Lua script, for commands and automation, or a [web page](#web-plugins),
for anything with an interface.

## Lua plugins

A Lua plugin is a Lua 5.1 file in `~/.termide/plugins`. "New plugin…" in the command palette
(⇧⌘P) starts one, "Plugins…" lists them with their last error. They are loaded at the
start, and again each time a file changes. `require "name"` reads
`~/.termide/plugins/lib/name.lua`.

Plugins run with your rights, like any program you start: read those you did not write.

```lua
-- The Kubernetes context in the status bar, and a command to change it.
local function refresh()
  termide.exec({ "kubectl", "config", "current-context" }, function(r)
    termide.status(r.code == 0 and "k8s " .. r.out or "")
  end)
end
refresh()
termide.every(30, refresh)

termide.command {
  name = "Kubernetes: change context",
  key = "ctrl+cmd+k",
  run = function()
    termide.ask("Context", "", function(name)
      termide.exec({ "kubectl", "config", "use-context", name }, refresh)
    end)
  end,
}

-- A notification when a command fails.
termide.on("command_finished", function(e)
  if e.code ~= 0 then termide.notify(e.command .. " failed with code " .. e.code) end
end)
```

### Functions

All are in the `termide` table.

| Function | Effect |
| --- | --- |
| `command { name, run, key }` | Add a command to the palette, with an optional shortcut that has ctrl or cmd. Those of Termide come first |
| `on(event, fn)` | Follow an event, see below |
| `every(seconds, fn)` | Call `fn` again and again, until it fails |
| `run(command, { title, place, cwd })` | Run a command in a window and return its id. `place` is `wall` (default), `side`, `down`, `float`, `quick` or `tab`. A command that already runs under the same title is shown instead |
| `exec(command, fn)` | Run a program out of sight, for a minute at most, then call `fn` with `{ code, out, err }`. `command` is a list, or a text for `sh` |
| `windows()`, `focused()` | The terminals of the tab, the one in use or nil: `{ id, title, cwd, command, running, agent }` |
| `output(id, lines)` | The last lines of a terminal |
| `send(id, text)` | Type in a terminal. `"\r"` is Enter |
| `ask(title, value, fn)` | Ask for a text, then call `fn` with it |
| `say(text)`, `notify(text)` | Show a message in the window, send a system notification |
| `status(text)` | Text of the plugin in the status bar, `""` to remove it |
| `open(path, line)` | Open a file in the editor |
| `copy(text)` | Put a text in the clipboard |
| `root()` | Folder of the current project |

`print` shows a message. `os.execute`, `os.exit`, `io.popen` and `io.read` are not there,
as they would freeze the window: use `exec`. A call that takes more than half a second is
stopped for the same reason.

### Events

| Event | Fields |
| --- | --- |
| `command_finished` | `window`, `command`, `code` |
| `agent_status` | `window`, `agent`, `status` (`working`, `attention`, `done`, `error`, `idle`), `task`, `message` |
| `project_changed` | `root` |

## Web plugins

A web plugin is a folder of HTML, CSS, JavaScript and images with a `plugin.json`. It gets
a window and a command in the palette. "New web plugin…" in the palette starts one in
`~/.termide/plugins`, and it is loaded again each time you save a file.
The title of its window is its name, also when its folder is only served with ⌘O.
[`examples/calculator`](../examples/calculator) is a complete one.

```json
{
  "name": "Calculator",
  "description": "Four operations, with the keyboard or the mouse.",
  "key": "alt+cmd+c",
  "place": "float",
  "width": 300,
  "height": 420,
  "permissions": []
}
```

| Field | Value |
| --- | --- |
| `name` | The only one that is required |
| `entry` | First page, `index.html` by default |
| `key` | Shortcut with ctrl or cmd. Those of Termide come first |
| `place` | `float` (default), `side` for a tile on the right of the focused window, `down` for one below, or `tab` |
| `width`, `height` | Size when it floats |
| `permissions` | What it needs, see below |

### Share it

`termide pack calculator` makes `calculator.termide`, a single file with everything in it.
The menu of the folder in the sidebar does it too. To install one, open it: with
`termide open calculator.termide`, a click in the sidebar, or by moving it to
`~/.termide/plugins`. Opening it tells what it can do and asks first. The file is a zip.

### What it can do

A web plugin reads its own files and keeps data in `localStorage` or IndexedDB. It cannot
use the network, or see your files and terminals, unless it has the permission. Functions
are in `window.termide` and return a promise.

| Function | Permission |
| --- | --- |
| `say(text)`, `notify(text)`, `status(text)`, `copy(text)`, `close()` | None |
| `windows()`, `focused()`, `output(id, lines)`, `root()`, `open(path, line)` | `windows` |
| `on(event, fn)` for the [events](#events) of Lua plugins, while its window is open | `windows` |
| `run(command, { title, place, cwd })`, `send(id, text)`, `exec(command)` | `run` |
| `fetch` and everything else that goes to the network | `network` |

They do the same as in Lua. `exec` gives `{ code, out, err }`.

```html
<button>Test</button>
<script>
  document.querySelector("button").onclick = async () => {
    const r = await termide.exec("make test");
    termide.say(r.code ? "It failed" : "It passed");
  };
</script>
```

`run` is as powerful as a terminal: read a plugin that asks for it, as you would for any
program.

### Colors

The theme is in CSS variables, which follow its changes: `--termide-background`, `panel`,
`raised`, `hover`, `border`, `text`, `dim`, `faint`, `accent`, `on-accent`, `attention`,
`failed`, `done` and `added`. They are in `termide.theme` too, and `termide.on("theme", fn)`
tells when they change.
