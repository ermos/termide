package ui

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
)

func TestLockTab(t *testing.T) {
	d := newDriver(t, "")
	d.press("cmd+d")
	d.press("alt+cmd+l")
	tab := d.core.Tab()
	d.settle()
	d.shot("53-locked")
	for _, h := range d.hits {
		if strings.HasPrefix(h.id, "divider:") || strings.HasPrefix(h.id, "close-tab:") {
			t.Errorf("%s is there", h.id)
		}
	}
	for _, k := range []string{"cmd+w", "shift+cmd+w", "alt+cmd+w", "cmd+d", "alt+cmd+t"} {
		d.press(k)
	}
	d.renameTab()
	if d.overlay != nil || len(d.core.Tabs) != 1 || d.core.Tab() != tab || len(tab.Root.Panes()) != 2 {
		t.Fatalf("a locked tab changed: %v", tab.Root.Panes())
	}
	d.click("unlock-tab:")
	d.press("cmd+w")
	if tab.Locked || len(tab.Root.Panes()) != 1 {
		t.Error("it is still locked")
	}
}

func TestDragTab(t *testing.T) {
	d := newDriver(t, "")
	for _, name := range []string{"one", "a much longer name", "three"} {
		if name != "one" {
			d.click("tab-new")
		}
		d.renameTab()
		d.enter(name)
	}
	one, long, three := d.core.Tabs[0], d.core.Tabs[1], d.core.Tabs[2]
	d.settle()
	from, end := middle(d.area("tab:"+one.ID)), middle(d.area("tab:"+three.ID))
	d.mouseAt(pointer.Move, from, 0, 0)
	d.mouseAt(pointer.Press, from, pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Move, from.Add(image.Pt(d.dp(2), 0)), pointer.ButtonPrimary, 0) // a click that shakes
	if d.tabDrag.moved {
		t.Error("a click drags the tab")
	}
	d.mouseAt(pointer.Move, end.Sub(image.Pt(d.dp(60), 0)), pointer.ButtonPrimary, 0)
	if !slices.Equal(d.core.Tabs, []*core.Tab{long, one, three}) {
		t.Errorf("on the way: %v", d.core.Tabs)
	}
	d.shot("54-drag-tab")
	d.mouseAt(pointer.Move, end.Add(image.Pt(d.dp(300), 0)), pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Release, end, 0, 0)
	if !slices.Equal(d.core.Tabs, []*core.Tab{long, three, one}) || d.core.Tab() != one || d.tabDrag.id != "" {
		t.Errorf("at the end: %v", d.core.Tabs)
	}
}
