package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/config"
)

func TestSettings(t *testing.T) {
	d := newDriver(t, "")
	path := filepath.Join(d.core.Store.PluginsDir(), "hello.lua")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`termide.command { name = "Greet", key = "ctrl+cmd+h", run = function() end }`), 0o644); err != nil {
		t.Fatal(err)
	}
	d.stale.Store(true)
	d.wait("the plugin", func() bool { return len(d.plugins.Commands()) == 1 })
	saved := func() config.Config {
		t.Helper()
		c, err := d.core.Store.Load(d.home)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	d.press("cmd+=") // for this session only
	d.press("cmd+,")
	d.wait("the fonts", func() bool { return len(d.families) > 0 })
	d.shot("31-settings")
	d.click("theme:nord")
	if c := saved(); c.Theme != "nord" || d.UI.t.term != hex(0x2e3440) || d.core.Config.FontSize != 14 || c.FontSize != 13 {
		t.Errorf("theme %s, size %d, saved %d", c.Theme, d.core.Config.FontSize, c.FontSize)
	}
	d.shot("32-nord")
	d.press("down")
	d.press("down")
	d.press("down")
	d.press("right")
	if c := saved(); c.FontSize != 15 {
		t.Errorf("size %d", c.FontSize)
	}

	d.click("page:Colors")
	d.click("set:color:accent")
	d.enter("blue")
	if len(saved().Colors) != 0 || d.overlay.(*settings).failed == "" {
		t.Error("blue was taken for a color")
	}
	d.press("cmd+a")
	d.enter("#ff8800")
	if saved().Colors["accent"] != "#ff8800" || d.UI.t.accent != hex(0xff8800) {
		t.Errorf("colors %v", saved().Colors)
	}
	d.shot("33-colors")
	d.click("reset:color:accent")
	if len(saved().Colors) != 0 || d.UI.t.accent == hex(0xff8800) {
		t.Error("the color was not reset")
	}

	// A shortcut that is taken needs a second press.
	d.click("page:Shortcuts")
	d.typeText("new tab")
	d.click("set:new-tab")
	d.press("ctrl+c")
	d.press("cmd+n")
	if len(saved().Keys) != 0 {
		t.Errorf("keys %v", saved().Keys)
	}
	d.shot("34-taken")
	d.press("cmd+n")
	if k := saved().Keys; k["new-tab"] != "cmd+n" || k["notes"] != "" || len(k) != 2 {
		t.Errorf("keys %v", k)
	}
	d.press("escape") // clears the search
	d.shot("35-shortcuts")
	d.press("escape")
	if d.overlay != nil {
		t.Fatal("the settings are still open")
	}
	n := len(d.core.Tabs)
	d.press("cmd+t")
	d.press("cmd+n")
	if len(d.core.Tabs) != n+1 {
		t.Errorf("%d tabs, %d before", len(d.core.Tabs), n)
	}
	if got := d.relabel("New tab  ⌘T", "  "); got != "New tab  ⌘N" {
		t.Errorf("the tip says %q", got)
	}

	d.press("cmd+,")
	d.click("page:Agents")
	d.click("set:agent-add")
	d.press("cmd+a")
	d.enter("codex --full-auto")
	if a := saved().Agents; len(a) == 0 || a[len(a)-1].Command != "codex --full-auto" {
		t.Errorf("agents %+v", a)
	}
	d.shot("36-agents")

	d.click("page:Terminal")
	d.shot("37-terminal")
	d.click("page:Plugins")
	d.shot("38-plugins")
	d.click("set:plugin:hello")
	if len(d.plugins.Commands()) != 0 || len(saved().DisabledPlugins) != 1 {
		t.Error("the plugin still runs")
	}
	d.click("set:plugin:hello")
	if len(d.plugins.Commands()) != 1 {
		t.Error("the plugin did not come back")
	}
	d.click("page:Project")
	d.shot("39-project")
	d.press("cmd+,") // closes what it opened
	if d.overlay != nil {
		t.Error("the shortcut did not close the settings")
	}
}

// A list never shows past its ends, not even for a frame.
func TestScrollEnds(t *testing.T) {
	d := newDriver(t, "")
	d.openSettings("Shortcuts")
	d.settle()
	scroll := func(dy float32) {
		at := middle(d.area("settings"))
		d.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(float32(at.X), float32(at.Y)), Scroll: f32.Pt(0, dy)})
		d.core.Unlock()
		d.draw() // the next frame would hide a mistake
		d.core.Lock()
	}
	rows := func() (out []rect) {
		for _, h := range d.hits {
			if strings.HasPrefix(h.id, "set:") {
				out = append(out, h.r)
			}
		}
		return out
	}
	top := rows()
	scroll(-900)
	if got := rows(); len(top) == 0 || !slices.Equal(got, top) {
		t.Errorf("past the top: %v, not %v", got, top)
	}
	scroll(1 << 18)
	end := rows()
	scroll(900)
	if got := rows(); slices.Equal(end, top) || !slices.Equal(got, end) {
		t.Errorf("past the end: %v, not %v", got, end)
	}
	d.press("escape")

	// Small moves add up to rows, rather than being one each.
	d.press("cmd+p")
	p := d.overlay.(*palette)
	at := middle(d.area("palette"))
	for range 10 {
		d.step(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(float32(at.X), float32(at.Y)), Scroll: f32.Pt(0, float32(d.dp(29))/5)})
	}
	if p.top < 1 || p.top > 2 {
		t.Errorf("two rows moved the list by %d", p.top)
	}
}
