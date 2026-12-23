// Termide is a terminal built around AI coding agents.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/ui"
	"github.com/ermos/termide/internal/web"
)

func main() {
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "hook", "open", "web", "notify":
			err = agent.RunCLI(os.Args[1:], os.Stdin, os.Stdout)
		case "pack":
			dir := "."
			if len(os.Args) > 2 {
				dir = os.Args[2]
			}
			var path string
			if path, err = web.Build(dir, "."); err == nil {
				fmt.Println(path)
			}
		case "mcp":
			err = agent.ServeMCP(context.Background())
		default:
			err = fmt.Errorf("unknown command %q, use open, web, pack, notify or mcp", os.Args[1])
		}
		exitOn(err)
		return
	}
	c, err := newCore()
	exitOn(err)
	go func() {
		exitOn(run(c))
		os.Exit(0)
	}()
	app.Main()
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "termide:", err)
		os.Exit(1)
	}
}

func newCore() (*core.Core, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	bin, err := os.Executable()
	if err != nil {
		return nil, err
	}
	data := os.Getenv("TERMIDE_HOME")
	if data == "" {
		data = filepath.Join(home, ".termide")
	}
	return core.New(data, home, bin)
}

type window struct {
	*app.Window
	fullscreen bool
	stop       func()
}

// These change the window from the outside, so they must not run in a frame.

// Close ends the application. Asking Gio to close the window instead would press
// the close button, which is what brings us here.
func (w *window) Close() {
	go func() {
		w.stop()
		os.Exit(0)
	}()
}

func (w *window) OverTitleBar(over bool) { setOverTitleBar(over) }

func (w *window) ToggleFullscreen() {
	mode := app.Fullscreen
	if w.fullscreen {
		mode = app.Windowed
	}
	go w.Option(mode.Option())
}

func run(c *core.Core) error {
	w := &window{Window: new(app.Window), stop: sync.OnceFunc(c.Stop)}
	onStop = w.stop
	w.Option(app.Title("Termide"), app.Size(unit.Dp(1440), unit.Dp(900)), app.MinSize(unit.Dp(720), unit.Dp(420)), app.Decorated(false))
	screen, err := ui.New(c, w)
	if err != nil {
		return err
	}
	screen.Still = reduceMotion()
	c.Attention = setAttention
	c.Alert = func(title, body string) { alert(c, title, body) }
	if err := c.Start(); err != nil {
		return err
	}
	onQuit = func() {
		c.Lock()
		screen.Quit()
		c.Unlock()
		w.Invalidate()
	}
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			w.stop()
			return e.Err
		case app.ViewEvent:
			setupWindow(e)
		case app.ConfigEvent:
			w.fullscreen = e.Config.Mode == app.Fullscreen
			c.Lock()
			c.SetFocused(e.Config.Focused)
			screen.Fullscreen = w.fullscreen
			c.Unlock()
			showButtons()
		case app.FrameEvent:
			ops.Reset()
			screen.Frame(app.NewContext(&ops, e))
			e.Frame(&ops)
		}
	}
}
