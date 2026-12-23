package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/web"
)

func needChrome(t *testing.T) {
	t.Helper()
	if web.Find() == "" {
		t.Skip("Chrome is not installed")
	}
}

func (d *driver) page(what string, ok func(web.Info) bool) {
	d.t.Helper()
	d.wait(what, func() bool {
		d.step()
		p := d.focused()
		return p.Page != nil && ok(p.Page.Info())
	})
}

func TestWebFolder(t *testing.T) {
	needChrome(t)
	d := newDriver(t, "")
	site := filepath.Join(d.home, "site")
	for name, text := range map[string]string{
		"docs/index.html": `<title>Docs</title><body style="font:20px sans-serif"><h1>Docs</h1><input id=i autofocus oninput="document.title=this.value">
<button style="position:absolute;left:0;top:300px;width:300px;height:100px" onclick="document.title=prompt('Your name?','Ada')">Ask</button><script>nope()</script>`,
		"notes.txt": "text",
	} {
		path := filepath.Join(site, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.press("cmd+o")
	d.enter(site)
	d.page("the listing", func(i web.Info) bool { return i.Title == "/" && !i.Loading })
	p := d.focused()
	pv := d.paneView(p.ID)
	d.wait("its image", func() bool { d.step(); return pv.web.ready })
	d.settle()
	d.shot("43-web-listing")

	d.press("cmd+l")
	d.enter(d.core.Address(p) + "docs/")
	d.page("the index", func(i web.Info) bool { return i.Title == "Docs" && !i.Loading && i.Back && i.Errors == 1 })
	d.typeText("h")
	d.typeText("é")
	d.page("what is typed", func(i web.Info) bool { return i.Title == "hé" })
	d.click("web-errors:" + p.ID)
	d.settle()
	d.shot("44-web-page")
	at := pv.web.area.Min.Add(image.Pt(d.dp(100), d.dp(350)))
	d.click("web-errors:" + p.ID)
	d.settle()
	d.mouseAt(pointer.Press, at, pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Release, at, 0, 0)
	d.page("the question", func(i web.Info) bool { return i.Dialog != nil })
	d.step()
	d.shot("45-web-dialog")
	d.enter("Grace")
	d.page("the answer", func(i web.Info) bool { return i.Title == "Grace" })

	if err := os.WriteFile(filepath.Join(site, "docs/index.html"), []byte("<title>Changed</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.page("the change of the file", func(i web.Info) bool { return i.Title == "Changed" })
	d.press("cmd+[")
	d.page("the way back", func(i web.Info) bool { return i.Title == "/" })

	d.core.Save()
	if p.URL != "/" || p.Site != site {
		t.Errorf("saved as %q in %q", p.URL, p.Site)
	}
	d.press("cmd+w")
	if d.focused().Kind != core.Terminal {
		t.Error("the window is still there")
	}
}

func TestWebPlugin(t *testing.T) {
	needChrome(t)
	d := newDriver(t, "")
	out := t.TempDir()
	path, err := web.Build("../../examples/calculator", out)
	if err != nil {
		t.Fatal(err)
	}
	d.openFile(path, 0)
	d.step()
	d.shot("46-web-install")
	d.press("enter")
	d.page("the calculator", func(i web.Info) bool { return i.Title == "Calculator" && !i.Loading })
	p := d.focused()
	read := func(want string) {
		t.Helper()
		got := ""
		d.wait(want, func() bool {
			d.step()
			d.core.Unlock()
			got, _ = p.Page.Text()
			d.core.Lock()
			lines := strings.Fields(got)
			return len(lines) > 0 && lines[0] == want
		})
	}
	d.typeText("1")
	d.typeText("2")
	d.typeText("*")
	d.typeText("3")
	d.press("enter")
	read("36")
	d.settle()
	d.shot("47-web-calculator")

	// Closed and opened again with its shortcut, it still has the result.
	d.press("cmd+w")
	d.press("alt+cmd+c")
	d.page("the calculator again", func(i web.Info) bool { return i.Title == "Calculator" })
	p = d.focused()
	read("36")

	// It did not ask for anything, so it gets nothing more.
	call := func(method, args string) (any, error) {
		d.core.Unlock()
		defer d.core.Lock()
		return d.packCall(p, method, []byte(args))
	}
	for _, m := range []string{"run", "exec", "send", "windows", "output", "root", "nothing"} {
		if _, err := call(m, `["ls"]`); err == nil {
			t.Errorf("%s is allowed", m)
		}
	}
	if _, err := call("status", `["36"]`); err != nil || strings.Join(d.plugins.Status(), "") != "36" {
		t.Errorf("status %v %v", err, d.plugins.Status())
	}
	d.openSettings("Plugins")
	d.step()
	d.shot("48-web-settings")
	d.press("escape")

	// Files are loaded again, and what a plugin asks for is given.
	dir := filepath.Join(d.core.Store.PluginsDir(), "probe")
	if err := web.Create(dir, web.Manifest{Name: "Probe", Permissions: []string{"windows", "run"}}); err != nil {
		t.Fatal(err)
	}
	script := `<title>wait</title><script>
termide.on("command_finished", e => document.title = e.command);
termide.exec(["echo", "hi"]).then(async r => document.title = r.code + r.out.trim() + (await termide.windows()).length);</script>`
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	d.plugins.Refresh(d.plugins.Fingerprint())
	d.showPack(d.plugins.Pack("probe"))
	d.page("the functions", func(i web.Info) bool { return i.Title == "0hi1" })
	d.plugins.Emit("command_finished", map[string]any{"command": "make"})
	d.page("the event", func(i web.Info) bool { return i.Title == "make" })
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>new</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.plugins.Refresh(d.plugins.Fingerprint())
	d.page("its new files", func(i web.Info) bool { return i.Title == "new" })
}

// The folder of a plugin that is served has its name as a title, not its address.
func TestWebPluginFolder(t *testing.T) {
	needChrome(t)
	d := newDriver(t, "")
	dir := filepath.Join(d.home, "calc")
	if err := web.Create(dir, web.Manifest{Name: "My calculator"}); err != nil {
		t.Fatal(err)
	}
	d.showWeb(dir)
	d.page("the plugin", func(i web.Info) bool { return i.URL != "" && !i.Loading })
	p := d.focused()
	d.settle()
	d.shot("50-web-plugin-folder")
	title := func(name string, address bool) {
		t.Helper()
		d.step()
		shown := false
		for _, h := range d.hits {
			shown = shown || h.id == "web-address:"+p.ID
		}
		if got := d.core.PluginName(p); got != name || shown != address {
			t.Errorf("the title is %q, with the address: %v", got, shown)
		}
	}
	title("My calculator", false)

	// The address comes back when the window leaves the plugin.
	d.press("cmd+l")
	other := filepath.Join(d.home, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	d.enter(other)
	d.page("another folder", func(i web.Info) bool { return i.Title == "/" && !i.Loading })
	title("", true)
}

// The menu of a terminal serves its whole folder.
func TestWebServerMenu(t *testing.T) {
	needChrome(t)
	d := newDriver(t, "")
	if err := os.MkdirAll(filepath.Join(d.home, "css"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"index.html": `<link rel="stylesheet" href="css/a.css"><script>onload = () => document.title = getComputedStyle(document.body).color</script><body>`,
		"css/a.css":  "body { color: rgb(1, 2, 3) }",
	} {
		if err := os.WriteFile(filepath.Join(d.home, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.mouseAt(pointer.Press, middle(d.area("term:"+d.focused().ID)), pointer.ButtonSecondary, 0)
	m, ok := d.overlay.(*menu)
	if !ok {
		t.Fatal("there is no menu")
	}
	d.step()
	d.shot("49-web-menu")
	for i, it := range m.items {
		if it.title == "Start a web server here" {
			m.pick(d.UI, i)
			break
		}
	}
	d.page("the page with its style", func(i web.Info) bool { return i.Title == "rgb(1, 2, 3)" })
	if p := d.focused(); p.Site != d.home {
		t.Errorf("served %q", p.Site)
	}
}
