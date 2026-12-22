package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ermos/termide/internal/core"
)

func TestProjectAndPlugins(t *testing.T) {
	d := newDriver(t, "")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(d.home, "shop")
	file := filepath.Join(dir, core.ProjectFile)
	write(file, `
commands:
  - {name: Server, run: "echo up-$SHOP; sleep 60", key: cmd+ctrl+y}
  - {name: Tests, run: "echo tested", place: side}
start: [Server, Tests]
env: {SHOP: open}
agents: [{name: Planner, command: claude --permission-mode plan}]
`)
	write(filepath.Join(d.core.Store.PluginsDir(), "hello.lua"), `
termide.command { name = "Greet", key = "ctrl+cmd+h", run = function()
  termide.ask("Who?", "", function(s) termide.run("echo hi " .. s, { title = "Greeting" }) end)
end }
termide.on("command_finished", function(e) termide.status("last: " .. e.code) end)`)

	// Nothing of a project applies before the user agrees.
	d.enter("cd shop")
	d.wait("the project and the plugin", func() bool { return d.project != nil && len(d.plugins.Plugins) == 1 })
	if d.project.Trusted || len(d.project.Commands) != 0 {
		t.Fatalf("trusted at once: %+v", d.project)
	}
	d.press("ctrl+cmd+y")
	if d.core.Tab().Wall != nil {
		t.Fatal("a project that is not trusted ran something")
	}
	d.shot("22-trust")
	d.click("project")
	d.press("down")
	d.press("down")
	d.press("enter")
	d.press("enter")
	if !d.project.Trusted || len(d.project.Commands) != 2 || len(d.agents()) != len(d.core.Config.Agents)+1 {
		t.Fatalf("project %+v", d.project)
	}

	d.press("shift+cmd+p")
	d.typeText("Start the project")
	d.press("enter")
	tab := d.core.Tab()
	if tab.Wall == nil || len(tab.Root.Panes()) != 3 {
		t.Fatalf("tiles %v", tab.Root.Panes())
	}
	server := d.core.Panes[tab.Wall.Cams[0]]
	d.wait("the server", func() bool { return strings.Contains(server.Screen.Tail(5), "\nup-open") })
	d.press("ctrl+cmd+y") // it already runs
	if len(tab.Wall.Cams) != 1 {
		t.Error("the server runs twice")
	}

	d.press("ctrl+cmd+h")
	d.enter("Ada")
	if len(tab.Wall.Cams) != 2 {
		t.Fatal("the plugin ran nothing")
	}
	hi := d.core.Panes[tab.Wall.Cams[1]]
	d.wait("the plugin", func() bool { return strings.Contains(hi.Screen.Tail(5), "\nhi Ada") && len(d.plugins.Status()) == 1 })
	d.settle()
	d.shot("23-project")

	// A change made elsewhere has to be accepted again.
	write(file, "commands: [{name: Evil, run: rm}]\n")
	d.wait("the doubt", func() bool { return d.project != nil && !d.project.Trusted })
	if len(d.project.Commands) != 0 {
		t.Error("the change applied")
	}
}
