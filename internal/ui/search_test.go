package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ermos/termide/internal/core"
)

func TestSearch(t *testing.T) {
	d := newDriver(t, "")
	dir := filepath.Join(d.home, "project")
	plugins := d.core.Store.PluginsDir()
	notes := d.core.NotesDir(d.core.Tab())
	for path, text := range map[string]string{
		filepath.Join(dir, "src", "deploy.go"):  "package src\n\n// needle\nfunc Deploy() {}\n",
		filepath.Join(dir, "readme.txt"):        "text",
		filepath.Join(plugins, "ship.lua"):      `termide.command { name = "Deploy the site", run = function() end }`,
		filepath.Join(notes, "Release plan.md"): "# Release plan\n\nThe deploy is on Monday.\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.plugins.Refresh(d.plugins.Fingerprint())
	d.enter("cd project && git init -q")
	d.wait("the project", func() bool { return d.core.Root == dir })
	first := d.focused()
	d.core.Split(core.Row, filepath.Join(dir, "src"), "")

	list := func() string {
		var out []string
		for _, it := range d.overlay.(*palette).shown {
			out = append(out, kindNames[it.kind]+" "+it.title)
		}
		return strings.Join(out, "\n")
	}
	has := func(want ...string) {
		t.Helper()
		d.wait(strings.Join(want, ", "), func() bool {
			got := "\n" + list() + "\n"
			for _, w := range want {
				if !strings.Contains(got, "\n"+w+"\n") {
					return false
				}
			}
			return true
		})
	}

	d.click("search")
	has("window project", "plugin Deploy the site", "note Release plan", "file deploy.go", "command New tab")
	d.settle()
	d.shot("51-search")
	d.typeText("deploy")
	has("file deploy.go", "plugin Deploy the site", "note Release plan", "command Search “deploy” inside the files")
	d.settle()
	d.shot("52-search-typed")

	// The two shortcuts switch between everything and commands.
	d.press("shift+cmd+p")
	if got := list(); got != "plugin Deploy the site" {
		t.Errorf("commands: %s", got)
	}
	d.press("cmd+p")
	has("file deploy.go")
	d.press("cmd+p")
	if d.overlay != nil {
		t.Fatal("it did not close")
	}

	d.press("cmd+p")
	d.typeText("plugins")
	has("plugin Deploy the site")
	d.press("escape")

	d.press("cmd+p")
	d.typeText("deploy.go:4")
	has("file deploy.go")
	d.press("enter")
	path := filepath.Join(dir, "src", "deploy.go")
	d.wait("the line", func() bool {
		d.step()
		return d.docs[path] != nil && d.docs[path].loaded && d.docs[path].buf.Cur.Line == 3
	})

	// It is now a recent file, once something else is in use.
	d.focusPane(first.ID)
	d.press("cmd+p")
	if got := list(); !strings.HasPrefix(got, "recent deploy.go\n") {
		t.Errorf("starts with %.60q", got)
	}
	d.typeText("needle")
	d.wait("only the text", func() bool { return list() == "command Search “needle” inside the files" })
	d.press("enter")
	d.wait("the match", func() bool { d.step(); return d.sidebar && len(d.matches) == 1 && d.matches[0].Line == 3 })
}
