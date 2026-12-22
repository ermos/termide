package ui

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/vt"
)

func TestPorts(t *testing.T) {
	d := newDriver(t, "")
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	script := fmt.Sprintf(`if nc -z 127.0.0.1 %[1]d 2>/dev/null; then
  echo "Error: listen EADDRINUSE: address already in use :::%[1]d"; exit 1
fi
echo ready; nc -lk 127.0.0.1 %[1]d
`, port)
	if err := os.WriteFile(filepath.Join(d.home, "serve"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	holder := d.focused()
	holds := func(p *core.Pane) func() bool {
		return func() bool { l := d.core.Ports(p.ID); return len(l) == 1 && l[0].Port == port }
	}
	d.enter("sh serve")
	d.within(40*time.Second, "the port", holds(holder))

	d.press("cmd+d")
	second := d.focused()
	d.wait("the second shell", func() bool { return strings.TrimSpace(second.Screen.Tail(3)) != "" })
	d.enter("sh serve")
	d.wait("the owner of the port", func() bool { return second.Hint != nil && second.Taken != nil })
	if second.Taken.Pane != holder.ID {
		t.Fatalf("unexpected owner %+v", second.Taken)
	}
	d.settle()
	d.shot("7-port-taken")
	d.click("free:" + second.ID)
	d.within(40*time.Second, "the retry", holds(second))
	if holder.Screen.LastCommand().Running || holder.Exited || second.Hint != nil {
		t.Error("only the server had to stop")
	}

	d.click("port:" + second.ID)
	d.settle()
	d.shot("8-port-menu")
	d.press("escape")
	d.press("shift+cmd+p")
	d.typeText("Ports in use")
	d.press("enter")
	d.wait("the list of ports", func() bool { return len(d.overlay.(*palette).all) > 0 })
	d.typeText(itoa(port))
	if list := d.overlay.(*palette).shown; len(list) != 1 || !strings.Contains(list[0].title, "nc") {
		t.Errorf("listed %+v", list)
	}
}

func TestCommitLinks(t *testing.T) {
	d := newDriver(t, "")
	src := "package main\n\nfunc main() {\n\tprintln(1)\n}\n"
	if err := os.WriteFile(filepath.Join(d.home, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p := d.focused()
	d.enter("git init -q r && mv main.go r && cd r && git remote add origin git@github.com:a/b.git && " +
		"c() { git -c user.name=Ada -c user.email=t -c commit.gpgsign=false commit -qam $1 } && git add . && c first && " +
		"sed -i '' 's/1/2/' main.go && echo hi > new.txt && git add . && c 'feat: print two' && clear && " +
		"echo \"$(git rev-parse --short HEAD) see #12, c/d#34, localhost:3000/x. deadbee color:#123456 x#5\"")
	line := 0
	d.wait("the line", func() bool {
		for y := range 4 {
			if s, _ := p.Screen.LineText(p.Screen.View(0, nil).Top + y); strings.Contains(s, " see #12") && !strings.Contains(s, "echo") {
				line = p.Screen.View(0, nil).Top + y
				return true
			}
		}
		return false
	})
	text, _ := p.Screen.LineText(line)
	at := func(s string) link { return d.linkAt(p, vt.Pos{X: strings.Index(text, s) + 1, Y: line}) }
	for s, want := range map[string]string{
		"#12,": "https://github.com/a/b/issues/12", "c/d#34": "https://github.com/c/d/issues/34",
		"localhost": "http://localhost:3000/x", "deadbee": "", "#123456": "", "#5": "",
	} {
		if got := at(s).target; got != want {
			t.Errorf("%s gives %q", s, got)
		}
	}

	pv, g := d.paneView(p.ID), d.grid(float32(d.core.Config.FontSize))
	y := (line - p.Screen.View(0, nil).Top)
	q := pv.content.Min
	q.X, q.Y = q.X+3*g.w, q.Y+y*g.h+g.h/2
	d.mouseAt(pointer.Press, q, pointer.ButtonPrimary, key.ModCommand)
	d.mouseAt(pointer.Release, q, 0, key.ModCommand)
	d.wait("the commit", func() bool {
		e := d.focused()
		return e.Kind == core.Editor && d.diffs[e.Files[0]] != nil && d.diffs[e.Files[0]].loaded
	})
	d.settle()
	d.shot("9-commit")
	f := d.focused().Files[0]
	v := d.diffs[f]
	if v.err != "" || v.rows[0].Text != "feat: print two" {
		t.Fatalf("%q %+v", v.err, v.rows)
	}
	for i, r := range v.rows {
		if r.Kind == '+' && strings.Contains(r.Text, "println(2)") {
			v.from, v.to = i, len(v.rows)-1 // over the next file
		}
	}
	d.press("cmd+l")
	d.enter("Why?")
	if len(d.comments) != 1 || filepath.Base(d.comments[0].path) != "main.go" || d.comments[0].from != 4 || strings.Contains(d.comments[0].code, "hi") {
		t.Errorf("comments %+v", d.comments)
	}
}
