package web

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Modifiers of keys and clicks, as Chrome counts them.
const (
	Alt = 1 << iota
	Ctrl
	Meta
	Shift
)

// Mouse is what happens at a point, in pixels of CSS.
type Mouse struct {
	Type   string // mousePressed, mouseReleased, mouseMoved or mouseWheel
	X, Y   float64
	Button string // left, right, middle or empty
	Held   int    // buttons that are down: 1 left, 2 right, 4 middle
	Clicks int
	DX, DY float64
	Mods   int
}

// Mouse sends a move, a click or a scroll.
func (p *Page) Mouse(m Mouse) {
	args := params{"type": m.Type, "x": m.X, "y": m.Y, "buttons": m.Held, "modifiers": m.Mods}
	switch m.Type {
	case "mouseWheel":
		args["deltaX"], args["deltaY"] = m.DX, m.DY
	case "mousePressed", "mouseReleased":
		args["button"], args["clickCount"] = m.Button, m.Clicks
		p.mu.Lock()
		p.acted = time.Now()
		p.mu.Unlock()
	case "mouseMoved":
		if m.Button != "" {
			args["button"] = m.Button
		}
		p.look(m.X, m.Y)
	}
	p.do("Input.dispatchMouseEvent", args)
}

// look asks for the pointer to show at a place.
func (p *Page) look(x, y float64) {
	p.mu.Lock()
	wait := time.Since(p.hoverAt) < hoverGap
	if !wait {
		p.hoverAt = time.Now()
	}
	p.mu.Unlock()
	if wait {
		return
	}
	go func() {
		time.Sleep(hoverGap) // the pointer may have gone further
		var r struct{ Cursor, Link string }
		if p.eval(fmt.Sprintf("(%s)(%g, %g)", hoverScript, x, y), &r) != nil {
			return
		}
		p.mu.Lock()
		same := p.info.Cursor == r.Cursor && p.info.Link == r.Link
		p.info.Cursor, p.info.Link = r.Cursor, r.Link
		p.mu.Unlock()
		if !same {
			p.o.Changed()
		}
	}()
}

const hoverScript = `(x, y) => {
	const e = document.elementFromPoint(x, y);
	if (!e) return {cursor: "", link: ""};
	let cursor = getComputedStyle(e).cursor;
	const a = e.closest("a[href]");
	if (cursor === "auto") {
		if (e.matches("input:not([type=button], [type=submit], [type=checkbox], [type=radio], [type=range], [type=color], [type=file]), textarea, [contenteditable]")) cursor = "text";
		else if ([...e.childNodes].some(n => n.nodeType === 3 && n.data.trim()) && getComputedStyle(e).userSelect !== "none" && !e.closest("button")) cursor = "text";
	}
	return {cursor, link: a ? a.href : ""};
}`

// Key is a key of the keyboard as the web names it.
type Key struct {
	Name string // enter, left, a…
	Text string // that it writes
	Mods int
}

var keyNames = map[string]struct {
	key  string
	code int
	text string
}{
	"enter": {"Enter", 13, "\r"}, "tab": {"Tab", 9, ""}, "escape": {"Escape", 27, ""}, "backspace": {"Backspace", 8, ""},
	"delete": {"Delete", 46, ""}, "left": {"ArrowLeft", 37, ""}, "up": {"ArrowUp", 38, ""}, "right": {"ArrowRight", 39, ""},
	"down": {"ArrowDown", 40, ""}, "home": {"Home", 36, ""}, "end": {"End", 35, ""}, "pageup": {"PageUp", 33, ""},
	"pagedown": {"PageDown", 34, ""}, "space": {" ", 32, " "},
}

// editing gives the commands of macOS to text fields, which Chrome gets from a
// window it does not have here.
var editing = map[string]string{
	"cmd+a": "selectAll", "cmd+c": "copy", "cmd+x": "cut", "cmd+z": "undo", "shift+cmd+z": "redo",
	"cmd+left": "moveToBeginningOfLine", "cmd+right": "moveToEndOfLine", "cmd+up": "moveToBeginningOfDocument", "cmd+down": "moveToEndOfDocument",
	"alt+left": "moveWordLeft", "alt+right": "moveWordRight",
	"shift+cmd+left": "moveToBeginningOfLineAndModifySelection", "shift+cmd+right": "moveToEndOfLineAndModifySelection",
	"shift+cmd+up": "moveToBeginningOfDocumentAndModifySelection", "shift+cmd+down": "moveToEndOfDocumentAndModifySelection",
	"alt+shift+left": "moveWordLeftAndModifySelection", "alt+shift+right": "moveWordRightAndModifySelection",
	"alt+backspace": "deleteWordBackward", "alt+delete": "deleteWordForward", "cmd+backspace": "deleteToBeginningOfLine",
	"ctrl+a": "moveToBeginningOfLine", "ctrl+e": "moveToEndOfLine", "ctrl+k": "deleteToEndOfLine",
}

func (k Key) params() params {
	key, code, text, name := k.Text, 0, k.Text, ""
	if key == "" {
		key = k.Name
	}
	if n, ok := keyNames[k.Name]; ok {
		key, code, text, name = n.key, n.code, n.text, n.key
		if key == " " {
			name = "Space"
		}
	} else if r := []rune(key); len(r) == 1 {
		switch u := unicode.ToUpper(r[0]); {
		case u >= 'A' && u <= 'Z':
			code, name = int(u), "Key"+string(u)
		case u >= '0' && u <= '9':
			code, name = int(u), "Digit"+string(u)
		}
	}
	if k.Mods&(Ctrl|Meta) != 0 {
		text = ""
	}
	return params{"key": key, "code": name, "windowsVirtualKeyCode": code, "text": text, "modifiers": k.Mods}
}

// Press sends a key. chord is its whole name, such as cmd+a. It stays down until
// Release.
func (p *Page) Press(k Key, chord string) {
	p.mu.Lock()
	_, again := p.keys[k.Name]
	p.keys[k.Name], p.acted = k, time.Now()
	p.mu.Unlock()
	args := k.params()
	args["type"], args["autoRepeat"] = "keyDown", again
	if args["text"] == "" {
		args["type"] = "rawKeyDown"
	}
	if c := editing[chord]; c != "" {
		args["commands"] = []string{c}
	}
	p.do("Input.dispatchKeyEvent", args)
}

// Release lets a key go. It returns false if it was not down.
func (p *Page) Release(name string) bool {
	p.mu.Lock()
	k, ok := p.keys[name]
	delete(p.keys, name)
	p.mu.Unlock()
	if ok {
		args := k.params()
		delete(args, "text")
		args["type"] = "keyUp"
		p.do("Input.dispatchKeyEvent", args)
	}
	return ok
}

// ReleaseAll lets every key go, when the keyboard moves elsewhere.
func (p *Page) ReleaseAll() {
	p.mu.Lock()
	var names []string
	for n := range p.keys {
		names = append(names, n)
	}
	p.mu.Unlock()
	for _, n := range names {
		p.Release(n)
	}
}

// Type writes a text at once, as a paste does.
func (p *Page) Type(text string) {
	p.do("Input.insertText", params{"text": strings.ReplaceAll(text, "\r\n", "\n")})
}
