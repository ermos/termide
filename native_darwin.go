package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <CoreFoundation/CoreFoundation.h>

void setupWindow(CFTypeRef view);
void showButtons(void);
int reduceMotion(void);
void setOverTitleBar(int over);
void setBadge(int count);
void bounceDock(void);
*/
import "C"

import (
	"os/exec"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/x/notify"

	"github.com/ermos/termide/internal/core"
)

// onQuit asks to quit, from the menu or the close button.
var onQuit = func() {}

//export termideQuit
func termideQuit() { go onQuit() }

// onStop saves everything and ends the programs.
var onStop = func() {}

// termideStop runs on the main thread, which a frame may be waiting for, hence
// the limit.
//
//export termideStop
func termideStop() {
	done := make(chan struct{})
	go func() { onStop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func setupWindow(e app.ViewEvent) {
	if v, ok := e.(app.AppKitViewEvent); ok && v.View != 0 {
		C.setupWindow(C.CFTypeRef(v.View))
	}
}

func showButtons() { C.showButtons() }

func reduceMotion() bool { return C.reduceMotion() != 0 }

func setOverTitleBar(over bool) {
	on := C.int(0)
	if over {
		on = 1
	}
	C.setOverTitleBar(on)
}

func setAttention(waiting int, changed bool) {
	C.setBadge(C.int(waiting))
	if changed {
		C.bounceDock()
	}
}

var notifier = sync.OnceValues(notify.NewNotifier)

// send shows a notification, through a script if the app may not.
func send(title, body string) {
	if n, err := notifier(); err == nil {
		if _, err := n.CreateNotification(title, body); err == nil {
			return
		}
	}
	script := "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run"
	_ = exec.Command("osascript", "-e", script, title, body).Run()
}

// alert must be called without the lock of c.
func alert(c *core.Core, title, body string) {
	c.Lock()
	on := c.Config.Notifications
	c.Unlock()
	if on {
		send(title, body)
	}
}
