package ui

import (
	"strings"
	"testing"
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
