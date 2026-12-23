package ui

import (
	"fmt"
	"image"
	"strings"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
)

const maxChips = 3

// portChips draws the ports of a window after its name and returns where the
// rest of the title goes.
func (u *UI) portChips(p *core.Pane, x, right, y int) int {
	list := u.core.Ports(p.ID)
	for i, l := range list[:min(len(list), maxChips)] {
		label := ":" + itoa(l.Port)
		w := u.width(label, 11.5, sans) + u.dp(12)
		if x+w > right {
			break
		}
		r := image.Rect(x, y-u.dp(9), x+w, y+u.dp(9))
		id := fmt.Sprintf("port:%s:%d", p.ID, i)
		bg, c := u.t.raised, u.t.dim
		if u.hovered(id) {
			bg, c = u.t.hover, u.t.text
		}
		u.round(r, 5, bg)
		u.str(x+u.dp(6), y, label, 11.5, sans, c, 0)
		u.hit(hit{r: r, id: id, cursor: pointer.CursorPointer, tip: l.Program + " listens here", press: func(pointer.Event, int) {
			u.focusPane(p.ID)
			address := "http://localhost" + label
			u.menu([]menuItem{
				{"Open next to it", func() { u.showWeb(address) }},
				{"Open in the browser", func() { openExternal(address) }},
				{"Copy the address", func() { u.copy(address) }},
				{"Stop " + l.Program, func() { u.stopPort(l, nil) }},
			})
		}})
		x = r.Max.X + u.dp(6)
	}
	return x
}

// whereabouts completes the name of a program with its window.
func (u *UI) whereabouts(l core.Listener) string {
	if p := u.core.Panes[l.Pane]; p != nil {
		return " in " + u.core.Label(p)
	}
	return ", outside Termide"
}

// goTo shows a window wherever it is.
func (u *UI) goTo(pane string) {
	if p := u.core.Panes[pane]; p != nil {
		u.focusPane(pane)
	}
}

// stopPort frees a port, then runs next.
func (u *UI) stopPort(l core.Listener, next func()) {
	stop := func() {
		u.say(fmt.Sprintf("Stopping %s…", l.Program))
		u.core.FreePort(l, func(err error) {
			if err != nil {
				u.say(err.Error())
				return
			}
			u.say(fmt.Sprintf("Port %d is free", l.Port))
			if next != nil {
				next()
			}
		})
	}
	if u.core.Panes[l.Pane] != nil {
		stop()
		return
	}
	body := "It was not started in Termide, and may be doing something else too."
	if strings.HasPrefix(l.Program, "com.docke") {
		body = "This is Docker itself: every container stops with it. To free only this port, stop its container."
	}
	u.confirm("Stop "+l.Program+"?", body, "Stop", stop)
}

func (u *UI) openPorts() {
	p := &palette{input: newField("Looking for ports…")}
	p.input.change = p.filter
	u.overlay = p
	u.core.AllPorts(func(list []core.Listener, all bool) {
		if all {
			p.input.hint = "Ports in use"
		}
		p.all = nil
		for _, l := range list {
			it := paletteItem{
				title: fmt.Sprintf("%d  %s", l.Port, l.Program), detail: strings.TrimLeft(u.whereabouts(l), ", "), tip: "Stop",
				run:    func(u *UI) { u.goTo(l.Pane) },
				remove: func(u *UI) { u.closeOverlay(); u.stopPort(l, nil) },
			}
			if l.Pane == "" {
				it.run = it.remove // there is no window to go to
			}
			p.all = append(p.all, it)
		}
		p.filter()
	})
}
