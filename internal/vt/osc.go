package vt

import (
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
)

func (t *Terminal) osc(s string) {
	code, arg, _ := strings.Cut(s, ";")
	switch code {
	case "0", "2":
		if t.ev.Title != nil {
			t.ev.Title(arg)
		}
	case "7":
		if u, err := url.Parse(arg); err == nil && u.Path != "" && t.ev.CWD != nil {
			t.ev.CWD(u.Path)
		}
	case "8":
		_, uri, _ := strings.Cut(arg, ";")
		t.cur.style.Link = t.link(uri)
	case "9":
		// 9;4 reports progress, which is not a message.
		if !strings.HasPrefix(arg, "4;") && t.ev.Notify != nil {
			t.ev.Notify(arg)
		}
	case "777":
		if title, ok := strings.CutPrefix(arg, "notify;"); ok && t.ev.Notify != nil {
			t.ev.Notify(strings.Replace(title, ";", ": ", 1))
		}
	case "10", "11":
		if arg == "?" {
			c := t.foreground
			if code == "11" {
				c = t.background
			}
			t.reply("\x1b]%s;rgb:%02x%02x/%02x%02x/%02x%02x\x1b\\", code, c[0], c[0], c[1], c[1], c[2], c[2])
		}
	case "52":
		// Programs may set the clipboard, never read it.
		_, data, _ := strings.Cut(arg, ";")
		if b, err := base64.StdEncoding.DecodeString(data); err == nil && len(b) > 0 && t.ev.Clipboard != nil {
			t.ev.Clipboard(b)
		}
	case "133":
		t.mark(arg)
	case "633":
		if text, ok := strings.CutPrefix(arg, "E;"); ok {
			t.command.Text = strings.TrimLeft(unescape(text), " ")
		}
	}
}

func (t *Terminal) link(uri string) uint16 {
	if uri == "" {
		return 0
	}
	for i := len(t.links) - 1; i > 0; i-- {
		if t.links[i] == uri {
			return uint16(i)
		}
	}
	if len(t.links) > 0xfff0 {
		return 0
	}
	t.links = append(t.links, uri)
	return uint16(len(t.links) - 1)
}

// mark handles the shell integration marks: A prompt, C command start, D end.
func (t *Terminal) mark(arg string) {
	kind, code, _ := strings.Cut(arg, ";")
	abs := t.trimmed + len(t.history) + t.cur.y
	switch kind {
	case "A":
		t.atPrompt, t.prompt = true, abs
		if t.ev.Prompt != nil {
			t.ev.Prompt()
		}
	case "C":
		t.startMarks, t.atPrompt = true, false
		t.command.Running, t.command.start = true, abs
		if t.ev.Command != nil {
			t.ev.Command(true)
		}
	case "D":
		if !t.command.Running {
			// Shells without a start mark report every prompt this way.
			t.command.start = t.command.end
		}
		t.command.Running, t.command.end = false, abs
		if t.cur.x == 0 {
			t.command.end-- // the prompt goes on this line
		}
		t.command.Code, _ = strconv.Atoi(code)
		t.command.Count++
		if l := t.line(t.command.start - 1); l != nil && t.command.Code != 0 {
			l.Failed = true
		}
		if t.ev.Command != nil {
			t.ev.Command(false)
		}
	}
}

// unescape decodes the \xNN sequences used by OSC 633.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], `\x`) && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
