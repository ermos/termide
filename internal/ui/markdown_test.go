package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/edit"
)

const mdSample = `---
title: Release plan
owner: Ada
---

# Release plan

A **bold** idea, an *italic* one, ` + "`make test`" + `, ~~old~~ and a [link to the notes](notes.md). This paragraph is long enough to go over several lines, in the preview as well as in the source next to it.

![Logo](logo.png)

## Steps

- [x] Write the parser
- [ ] Draw the **preview**
  - nested item with ` + "`code`" + `
- Plain bullet

1. First
2. Second

> [!WARNING]
> The migration takes *ten minutes*.

> A plain quote.

` + "```go\nfunc main() {\n\t// say hello\n\tfmt.Println(\"hello\", 42)\n}\n```" + `

| Service | Port | State |
| --- | ---: | :---: |
| api | 3000 | **up** |
| worker with a longer name | 8080 | down |

---

See https://example.com/a/very/long/address and the [steps](#steps).
`

func TestMarkdown(t *testing.T) {
	d := newDriver(t, "")
	write := func(name, text string) string {
		path := filepath.Join(d.home, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	img := image.NewRGBA(image.Rect(0, 0, 360, 90))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for x := range 360 {
		for y := range 90 {
			img.Set(x, y, color.RGBA{uint8(x / 2), 90, 200, 255})
		}
	}
	f, err := os.Create(filepath.Join(d.home, "logo.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	write("notes.md", "# Notes\n")
	path := write("plan.md", mdSample+strings.Repeat("\n## More\n\nSome words here.\n", 40))

	d.openFile(path, 0)
	m := &d.doc(path).md
	doc := d.doc(path)
	d.wait("the preview", func() bool { return len(m.items) > 0 && len(d.images) == 1 && d.pictures == 1 })
	d.settle()
	d.shot("10-markdown")
	d.press("shift+cmd+enter")
	d.settle()
	d.shot("11-markdown-wide")
	d.press("shift+cmd+enter")
	d.settle()

	view := d.area("md:" + d.focused().ID)
	item := func(ok func(*mdItem) bool) image.Point {
		for i := range m.items {
			if it := &m.items[i]; ok(it) {
				return view.Min.Add(it.r.Min).Add(image.Pt(5, 5-m.y))
			}
		}
		t.Fatal("no such item")
		return image.Point{}
	}
	at := item(func(it *mdItem) bool { return it.kind == mdCheck && !it.done })
	d.mouseAt(pointer.Press, at, pointer.ButtonPrimary, 0)
	d.mouseAt(pointer.Release, at, 0, 0)
	d.wait("the task to be saved", func() bool {
		b, _ := os.ReadFile(path)
		return strings.Contains(string(b), "- [x] Draw") && !doc.modified()
	})
	d.typeText("x")
	if doc.modified() {
		t.Error("typed out of sight")
	}

	// The source and its preview scroll together, both ways.
	d.press("shift+cmd+v")
	d.settle()
	doc.buf.MoveTo(edit.Pos{Line: len(doc.buf.Lines) - 30}, false)
	doc.follow = true
	d.settle()
	if line, _ := m.lineAt(m.y); m.y == 0 || line < doc.rows[doc.y/(d.grid(float32(d.core.Config.FontSize)).h+d.dp(2))].line-2 {
		t.Errorf("the preview is at %d, line %d", m.y, line)
	}
	m.y, m.leads = 0, true
	d.settle()
	if doc.y != 0 {
		t.Errorf("the source is at %d", doc.y)
	}
	d.shot("12-markdown-split")

	// A long paragraph takes several steps, and shortcuts act on the source.
	line := 7
	doc.buf.MoveTo(edit.Pos{Line: line}, false)
	d.press("down")
	if doc.buf.Cur.Line != line || doc.buf.Cur.Col == 0 {
		t.Errorf("moved to %+v", doc.buf.Cur)
	}
	doc.buf.MoveTo(edit.Pos{Line: line, Col: 0}, false)
	d.press("cmd+b")
	if got := string(doc.buf.Lines[line]); !strings.HasPrefix(got, "**A** ") || d.sidebar {
		t.Errorf("bold gives %q", got)
	}
	d.wait("the new preview", func() bool { return m.version == doc.buf.Version && !m.parsing })

	d.press("cmd+s")
	d.wait("the save", func() bool { return !doc.modified() })
	d.followMarkdown(doc, "notes.md")
	if got := d.focused().Files; len(got) != 2 || filepath.Base(got[1].Path) != "notes.md" {
		t.Errorf("open files %+v", got)
	}
}

func TestWrapLine(t *testing.T) {
	for _, s := range []string{"", "short", "one two three four", "averyveryverylongword and more", "a      b      c", "日本語日本語日本語"} {
		l := []rune(s)
		at := 0
		for _, p := range wrapLine(l, 8) {
			if p[0] != at || column([]rune(strings.TrimRight(string(l[p[0]:p[1]]), " ")), 100) > 8 {
				t.Errorf("%q has a part %v", s, p)
			}
			at = p[1]
		}
		if at != len(l) {
			t.Errorf("%q ends at %d", s, at)
		}
	}
}
