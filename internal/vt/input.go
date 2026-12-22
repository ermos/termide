package vt

import (
	"fmt"
	"strings"
)

// Key is a key that does not simply produce text.
type Key int

const (
	KeyUp Key = iota
	KeyDown
	KeyRight
	KeyLeft
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyDelete
	KeyBackspace
	KeyEnter
	KeyTab
	KeyEscape
	KeyF1  // F1 to F12 are consecutive
	KeyF12 = KeyF1 + 11
)

type Mod int

const (
	Shift Mod = 1 << iota
	Alt
	Ctrl
)

// EncodeKey returns the bytes a program expects for a key.
func (t *Terminal) EncodeKey(k Key, m Mod) string {
	t.mu.Lock()
	app, kitty := t.modes.appCursor, t.kittyFlags() != 0
	t.mu.Unlock()

	esc := ""
	if m&Alt != 0 {
		esc = "\x1b"
	}
	csiU := func(code int) string { return fmt.Sprintf("\x1b[%d;%du", code, m+1) }
	letter := func(c byte) string {
		switch {
		case m != 0:
			return fmt.Sprintf("\x1b[1;%d%c", m+1, c)
		case app:
			return "\x1bO" + string(c)
		}
		return "\x1b[" + string(c)
	}
	tilde := func(n int) string {
		if m != 0 {
			return fmt.Sprintf("\x1b[%d;%d~", n, m+1)
		}
		return fmt.Sprintf("\x1b[%d~", n)
	}

	switch k {
	case KeyUp, KeyDown, KeyRight, KeyLeft:
		return letter("ABCD"[k-KeyUp])
	case KeyHome:
		return letter('H')
	case KeyEnd:
		return letter('F')
	case KeyPageUp:
		return tilde(5)
	case KeyPageDown:
		return tilde(6)
	case KeyInsert:
		return tilde(2)
	case KeyDelete:
		return tilde(3)
	case KeyBackspace:
		if kitty && m != 0 {
			return csiU(127)
		}
		if m&Ctrl != 0 {
			return esc + "\x08"
		}
		return esc + "\x7f"
	case KeyEnter:
		if kitty && m != 0 {
			return csiU(13)
		}
		if m&Shift != 0 {
			return "\x1b\r" // read as "insert a line" by agents and shells
		}
		return esc + "\r"
	case KeyTab:
		if kitty && m&^Shift != 0 {
			return csiU(9)
		}
		if m&Shift != 0 {
			return "\x1b[Z"
		}
		return esc + "\t"
	case KeyEscape:
		if kitty {
			return "\x1b[27u"
		}
		return "\x1b"
	}
	if k >= KeyF1 && k <= KeyF12 {
		if n := int(k - KeyF1); n < 4 {
			if m != 0 {
				return fmt.Sprintf("\x1b[1;%d%c", m+1, "PQRS"[n])
			}
			return "\x1bO" + string("PQRS"[n])
		}
		return tilde([]int{15, 17, 18, 19, 20, 21, 23, 24}[k-KeyF1-4])
	}
	return ""
}

// EncodeCtrl returns the bytes for ctrl plus a character.
func (t *Terminal) EncodeCtrl(r rune, m Mod) string {
	t.mu.Lock()
	kitty := t.kittyFlags() != 0
	t.mu.Unlock()
	if r >= 'A' && r <= 'Z' {
		r += 'a' - 'A'
	}
	if kitty {
		return fmt.Sprintf("\x1b[%d;%du", r, (m|Ctrl)+1)
	}
	esc := ""
	if m&Alt != 0 {
		esc = "\x1b"
	}
	switch {
	case r >= 'a' && r <= 'z':
		return esc + string(r-'a'+1)
	case r == ' ' || r == '@' || r == '2':
		return esc + "\x00"
	case r >= '[' && r <= '_':
		return esc + string(r-'@')
	case r == '/' || r == '-':
		return esc + "\x1f"
	}
	return ""
}

// EncodePaste prepares pasted text. Escape characters are removed so that the
// text cannot end the paste and run as typed commands.
func (t *Terminal) EncodePaste(s string) string {
	t.mu.Lock()
	paste := t.modes.paste
	t.mu.Unlock()
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\x1b", "")
	if paste {
		return "\x1b[200~" + s + "\x1b[201~"
	}
	return strings.ReplaceAll(s, "\n", "\r")
}

type MouseAction uint8

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
)

// Mouse buttons as they are encoded in reports.
const (
	MouseLeft     = 0
	MouseMiddle   = 1
	MouseRight    = 2
	MouseNone     = 3
	MouseWheelUp  = 64
	MouseWheelDwn = 65
)

// EncodeMouse returns the report for a mouse event, or "" if the program did
// not ask for it.
func (t *Terminal) EncodeMouse(a MouseAction, button, x, y int, m Mod) string {
	t.mu.Lock()
	mode, sgr := t.modes.mouse, t.modes.mouseSGR
	t.mu.Unlock()
	switch {
	case mode == MouseOff,
		a == MouseMotion && mode == MouseClick,
		a == MouseMotion && mode == MouseDrag && button == MouseNone:
		return ""
	}
	code := button
	if a == MouseMotion {
		code += 32
	}
	code += int(m&Shift)*4 + int(m&Alt)*4 + int(m&Ctrl)*4
	if sgr {
		final := 'M'
		if a == MouseRelease {
			final = 'm'
		}
		return fmt.Sprintf("\x1b[<%d;%d;%d%c", code, x+1, y+1, final)
	}
	if a == MouseRelease {
		code = code&^3 | 3
	}
	if x > 222 || y > 222 {
		return ""
	}
	return string([]byte{0x1b, '[', 'M', byte(32 + code), byte(33 + x), byte(33 + y)})
}

// EncodeFocus returns the focus report, or "" if the program did not ask.
func (t *Terminal) EncodeFocus(focused bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case !t.modes.focus:
		return ""
	case focused:
		return "\x1b[I"
	}
	return "\x1b[O"
}
