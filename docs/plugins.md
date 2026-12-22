# Plugins

A plugin is a Lua 5.1 file in `~/.termide/plugins`. "New plugin…" in the command palette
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

## Functions

All are in the `termide` table.

| Function | Effect |
| --- | --- |
| `command { name, run, key }` | Add a command to the palette, with an optional shortcut that has ctrl or cmd. Those of Termide come first |
| `on(event, fn)` | Follow an event, see below |
| `every(seconds, fn)` | Call `fn` again and again, until it fails |
| `run(command, { title, place, cwd })` | Run a command in a window and return its id. `place` is `wall` (default), `side`, `float`, `quick` or `tab`. A command that already runs under the same title is shown instead |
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

## Events

| Event | Fields |
| --- | --- |
| `command_finished` | `window`, `command`, `code` |
| `agent_status` | `window`, `agent`, `status` (`working`, `attention`, `done`, `error`, `idle`), `task`, `message` |
| `project_changed` | `root` |
