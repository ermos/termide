package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/pointer"

	"github.com/ermos/termide/internal/edit"
)

// TestPageKeys types in a page, and looks at the Markdown it makes. The bar is
// the cursor.
func TestPageKeys(t *testing.T) {
	d := newDriver(t, "")
	path := filepath.Join(d.home, "page.md")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.openFile(path, 0)
	d.wait("the file", func() bool { return d.doc(path).loaded })
	doc := d.doc(path)
	doc.view = mdPage
	for _, c := range []struct{ name, in, keys, want string }{
		{"blocks from their marks", "|", "# ;Title;enter;[] ;task;enter;more;enter;enter;end", "# Title\n\n- [ ] task\n- [ ] more\n\nend|"},
		{"numbers follow", "1. a|\n2. b", "enter;x", "1. a\n2. x|\n3. b"},
		{"the slash menu", "a|", "enter;/;h;2;enter;Sub", "a\n\n## Sub|"},
		{"a table to fill", "|", "/;table;enter;Who", "| Who| | Notes |\n| --- | --- |\n|  |  |"},
		{"code", "|", "`;`;`;x := 1;enter;y;down;z", "```\nx := 1\ny\n```\n\nz|"},
		{"a divider", "a|", "enter;-;-;-;b", "a\n\n---\n\nb|"},
		{"marks do not take a step", "a **bc** d|", "left;left;left;x", "a **bx|c** d"},
		{"erasing goes out of marks", "a **b**|", "backspace;c", "a c|"},
		{"erasing a word in a style", "**one two**|", "alt+backspace;x", "**one** x|"},
		{"splitting a style", "**one| two**", "enter", "**one**\n\n|**two**"},
		{"back to one paragraph", "one\n\n|two", "backspace", "one|two"},
		{"a heading to text", "# |a", "backspace", "|a"},
		{"an item under another", "- a\n- |b\n  - c", "tab", "- a\n  - |b\n    - c"},
		{"and out of it", "- a\n  - |b", "backspace", "- a\n- |b"},
		{"a break in a paragraph", "a|b", "shift+enter", "a\\\n|b"},
		{"bold", "one two|", "alt+left;shift+alt+right;cmd+b", "one **two|**"},
		{"not bold anymore", "one **two**|", "shift+alt+left;cmd+b", "one two|"},
		{"moving a block", "a\n\nb|", "alt+up", "b|\n\na\n"},
		{"over an image", "a|\n\n![x](y.png)\n\nb", "down;down;down;c", "a\n\n![x](y.png)\n\nbc|"},
		{"several rows", "a| **b**\n\nc *d*", "shift+down;backspace", "a| *d*"},
		{"delete joins", "a|\n\n- b", "delete", "a|b"},
		{"a title keeps its row", "# |T", "enter", "\n\n# |T"},
	} {
		doc.buf.Reset(strings.Replace(c.in, "|", "\x01", 1))
		doc.buf.MoveTo(edit.Pos{}, false)
		doc.buf.Find("\x01", false)
		doc.buf.Insert("")
		d.step()
		for _, k := range strings.Split(c.keys, ";") {
			if strings.Contains(k, "+") || strings.Contains(" enter tab backspace delete up down left right ", " "+k+" ") {
				d.press(k)
			} else {
				for _, r := range k {
					d.typeText(string(r))
				}
			}
		}
		b := doc.buf
		b.MoveTo(b.Cur, false)
		b.Insert("|")
		if got := b.Text(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPage(t *testing.T) {
	d := newDriver(t, "")
	path := filepath.Join(d.home, "plan.md")
	src := `# Release plan

Ship the **new page** this week, see [the board](https://example.com) and run ` + "`make test`" + ` before. This line is long enough to go on a second one, as paragraphs do in real documents of all kinds.

## To do

- [x] Draw the rows
- [ ] Move them
  - with the *grip*
  - or the keys
- [ ] Write the notes

> [!TIP]
> Type / to add a block.

| Part | State |
| --- | --- |
| Editor | done |
| Menu | started |

` + "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```" + `

` + "```mermaid\nflowchart LR\n  A[Write] --> B[Read]\n```" + `

The end.
`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d.openFile(path, 0)
	d.wait("the file", func() bool { return d.doc(path).loaded })
	d.settle()
	d.click("view-page:")
	doc := d.doc(path)
	d.settle()
	d.shot("24-page")
	if doc.modified() {
		t.Fatal("showing the page changes the file")
	}
	m := &doc.page
	view := d.area("page:")
	at := func(line, x int) image.Point {
		r := m.laid[doc.rowAt(line)]
		return image.Pt(view.Min.X+m.x+x, view.Min.Y-m.y+r.y+r.box.lines[0].y+r.box.lines[0].h/2)
	}
	press := func(p image.Point) {
		d.mouseAt(pointer.Move, p, 0, 0)
		d.mouseAt(pointer.Press, p, pointer.ButtonPrimary, 0)
		d.mouseAt(pointer.Release, p, 0, 0)
	}
	// Tasks are ticked, and the style bar works on what the mouse selects.
	press(at(7, 8))
	d.wait("the task to be saved", func() bool {
		b, _ := os.ReadFile(path)
		return strings.Contains(string(b), "- [x] Move them") && !doc.modified()
	})
	d.drag(at(2, 0), at(2, d.width("Ship the", float32(d.core.Config.FontSize)+1.5, sans)))
	if s := doc.buf.Selected(); s != "Ship the" {
		t.Fatalf("selected %q", s)
	}
	d.settle()
	d.shot("25-page-style")
	d.click("style-italic")
	if l := string(doc.buf.Lines[2]); !strings.HasPrefix(l, "*Ship the* **new page** this") {
		t.Errorf("the line is %q", l)
	}
	// The grip takes what is under an item with it.
	d.mouseAt(pointer.Move, at(7, 60), 0, 0)
	d.step()
	grip := middle(d.area("page-grip:"))
	d.drag(grip, at(6, 0).Sub(image.Pt(0, 30)))
	if got := doc.buf.Text(); !strings.Contains(got, "\n\n- [x] Move them\n  - with the *grip*\n  - or the keys\n- [x] Draw the rows\n- [ ] Write") {
		t.Errorf("moved to %q", got)
	}
	// The menu of a row.
	d.mouseAt(pointer.Move, at(2, 60), 0, 0)
	d.click("page-grip:")
	d.shot("26-page-menu")
	d.press("escape")
	d.mouseAt(pointer.Move, at(2, 60), 0, 0)
	d.click("page-add:")
	d.settle()
	d.shot("27-page-slash")
	d.typeText("quo")
	d.press("enter")
	d.typeText("Said")
	if !strings.Contains(doc.buf.Text(), "kinds.\n\n> Said\n\n## To do") {
		t.Errorf("added in %q", doc.buf.Text())
	}
	// The source of a table shows while the cursor is in it.
	for i, l := range doc.buf.Lines {
		if strings.HasPrefix(string(l), "| Part") {
			press(at(i, 20))
			d.settle()
			d.shot("28-page-table")
			if r := m.laid[doc.rowAt(i)]; len(r.box.lines) != 4 {
				t.Errorf("the table has %d lines", len(r.box.lines))
			}
			break
		}
	}
}
