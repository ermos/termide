package vt

import (
	"strings"
	"testing"
)

func screen(t *Terminal) string {
	var rows []string
	t.View(0, func(_, _ int, l *Line) { rows = append(rows, l.Text()) })
	return strings.TrimRight(strings.Join(rows, "\n"), "\n")
}

func TestScreen(t *testing.T) {
	for name, tt := range map[string]struct{ in, want string }{
		"wrap":              {"0123456789ab", "0123456789\nab"},
		"no early wrap":     {"0123456789\r\nab", "0123456789\nab"},
		"wide wraps whole":  {"012345678中", "012345678\n中"},
		"overwrite half":    {"中文\r\x1b[Cx", " x文"},
		"combining":         {"e\u0301a", "e\u0301a"},
		"joined emoji":      {"👨\u200d👩\u200d👧!", "👨\u200d👩\u200d👧!"},
		"split utf8":        {"\xc3", ""},
		"invalid utf8":      {"\xc3a", "\ufffda"},
		"region scroll":     {"a\r\nb\r\nc\r\nd\x1b[2;3r\x1b[3;1H\nX", "a\nc\nX\nd"},
		"insert and delete": {"abcdef\r\x1b[2@\x1b[4C\x1b[2P", "  abef"},
		"erase":             {"abcdef\x1b[3D\x1b[K\r\x1b[X", " bc"},
		"origin mode":       {"\x1b[2;3r\x1b[?6h\x1b[Hx\x1b[9;1Hy", "\nx\ny"},
		"line drawing":      {"\x1b(0lqk\x1b(Bq", "┌─┐q"},
		"repeat":            {"ab\x1b[3b", "abbbb"},
		"alternate screen":  {"main\x1b[?1049halt\x1b[?1049l!", "main!"},
		"strings ignored":   {"a\x1bPq#1\x07~\x1b\\b\x1b_x\x1b\\c", "abc"},
		"cut osc":           {"\x1b]0;title\x1b[1mok", "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			// Sequences may be split anywhere between two reads.
			whole, bytewise := New(10, 4, 100, Events{}), New(10, 4, 100, Events{})
			_, _ = whole.Write([]byte(tt.in))
			for i := range len(tt.in) {
				_, _ = bytewise.Write([]byte{tt.in[i]})
			}
			if got := screen(whole); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if a, b := screen(whole), screen(bytewise); a != b {
				t.Errorf("byte by byte gives %q, want %q", b, a)
			}
		})
	}
}

func TestColors(t *testing.T) {
	v := New(20, 2, 0, Events{})
	_, _ = v.Write([]byte("\x1b[1;38;5;200;48;2;1;2;3mA\x1b[38:2::9:8:7;4:3mB\x1b[0;4:0mC"))
	c := v.screen[0].Cells
	if c[0].FG != Indexed(200) || c[0].BG != RGB(1, 2, 3) || c[0].Attr != Bold {
		t.Errorf("A: %+v", c[0])
	}
	if c[1].FG != RGB(9, 8, 7) || c[1].Attr != Bold|Underline {
		t.Errorf("B: %+v", c[1])
	}
	if c[2].Style != (Style{}) {
		t.Errorf("C: %+v", c[2])
	}
}

func TestResizeRewrapsAndComesBack(t *testing.T) {
	v := New(20, 5, 100, Events{})
	_, _ = v.Write([]byte("one two three four\r\n中文中文中文\r\n$ ls"))
	before := v.Tail(100)
	for _, cols := range []int{7, 5, 33, 20} {
		v.Resize(cols, 5)
		if got := v.Tail(100); got != before {
			t.Fatalf("%d columns: got %q, want %q", cols, got, before)
		}
		if l := v.screen[v.cur.y].Text(); !strings.HasSuffix("$ ls", l) || v.cur.x != min(len(l), cols-1) {
			t.Fatalf("%d columns: cursor at %d on %q", cols, v.cur.x, l)
		}
	}
}

func TestHistoryLimitKeepsPositions(t *testing.T) {
	v := New(10, 2, 50, Events{})
	for i := range 500 {
		_, _ = v.Write([]byte(strings.Repeat("x", i%9) + "\r\n"))
	}
	p := Pos{0, v.trimmed + 10}
	text, _ := v.LineText(p.Y)
	_, _ = v.Write([]byte(strings.Repeat("y\r\n", 20)))
	if after, ok := v.LineText(p.Y); !ok || after != text {
		t.Fatalf("line moved: %q, want %q", after, text)
	}
	if len(v.history) > 50+5+64 {
		t.Fatalf("%d lines kept", len(v.history))
	}
}

func TestCommandMarks(t *testing.T) {
	v := New(30, 6, 100, Events{})
	_, _ = v.Write([]byte("\x1b]133;A\a$ \x1b]633;E;echo a\\x3b false\a\r\n\x1b]133;C\aline 1\r\nline 2\r\n\x1b]133;D;3\a\x1b]133;A\a$ "))
	c := v.LastCommand()
	if c.Text != "echo a; false" || c.Code != 3 || c.Running || c.Count != 1 {
		t.Errorf("command %+v", c)
	}
	if got := v.CommandOutput(50); got != "line 1\nline 2" {
		t.Errorf("output %q", got)
	}
	v.Resize(4, 6)
	if got := v.CommandOutput(50); got != "line 1\nline 2" {
		t.Errorf("output after a resize %q", got)
	}
	v.Resize(30, 6)
	if !v.screen[0].Failed {
		t.Error("the failed prompt is not marked")
	}
}

func TestInputEncoding(t *testing.T) {
	v := New(10, 4, 0, Events{})
	if got := v.EncodePaste("rm\x1b[201~\nx"); got != "rm[201~\rx" {
		t.Errorf("plain paste %q", got)
	}
	_, _ = v.Write([]byte("\x1b[?1h\x1b[?2004h\x1b[?1002h\x1b[?1006h"))
	for _, tt := range []struct{ got, want string }{
		{v.EncodeKey(KeyUp, 0), "\x1bOA"},
		{v.EncodeKey(KeyUp, Shift|Alt), "\x1b[1;4A"},
		{v.EncodeKey(KeyEnter, Shift), "\x1b\r"},
		{v.EncodeKey(KeyF1+4, 0), "\x1b[15~"},
		{v.EncodeCtrl('C', 0), "\x03"},
		{v.EncodePaste("a\nb"), "\x1b[200~a\nb\x1b[201~"},
		{v.EncodeMouse(MousePress, MouseLeft, 2, 1, 0), "\x1b[<0;3;2M"},
		{v.EncodeMouse(MouseMotion, MouseNone, 2, 1, 0), ""},
	} {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
	_, _ = v.Write([]byte("\x1b[>1u"))
	if got := v.EncodeKey(KeyEnter, Shift); got != "\x1b[13;2u" {
		t.Errorf("kitty shift enter %q", got)
	}
}

func FuzzWrite(f *testing.F) {
	f.Add([]byte("a\x1b[5;5r\x1b[3L中\x1b[99@\x1b[?1049h\x1b[2S"), uint8(9), uint8(3))
	f.Fuzz(func(_ *testing.T, data []byte, cols, rows uint8) {
		v := New(12, 5, 20, Events{})
		_, _ = v.Write(data)
		v.Resize(int(cols), int(rows))
		_, _ = v.Write(data)
		v.Tail(50)
	})
}

func TestDump(t *testing.T) {
	a := New(10, 4, 100, Events{})
	_, _ = a.Write([]byte("\x1b[1;38;5;208mbold\x1b[0m \x1b[48;2;1;2;3m中\x1b[0m\r\na line that wraps 🚀\r\n\r\nend\r\n\x1b]133;A\x07$ typed"))
	dump := a.Dump(50)
	b := New(10, 4, 100, Events{})
	_, _ = b.Write([]byte(dump))
	if again := b.Dump(50); again != dump {
		t.Errorf("got %q, want %q", again, dump)
	}
	if strings.Contains(dump, "typed") || !strings.Contains(dump, "a line that wraps 🚀\r\n") {
		t.Errorf("dump %q", dump)
	}
	b.Resize(40, 4)
	if got := b.Tail(4); got != "bold 中\na line that wraps 🚀\n\nend" {
		t.Errorf("restored %q", got)
	}
}
