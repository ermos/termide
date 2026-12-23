package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"gioui.org/io/key"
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
	doc := d.doc(path)
	m := &doc.page
	d.wait("the page", func() bool { return len(m.laid) > 0 && len(d.images) == 1 && d.pictures == 1 })
	d.settle()
	d.shot("10-markdown")
	d.press("shift+cmd+enter")
	d.settle()
	d.shot("11-markdown-wide")
	d.press("shift+cmd+enter")
	d.settle()

	// The other view shows the same place, both ways, without moving a cursor in sight.
	lineH := d.grid(float32(d.core.Config.FontSize)).h + d.dp(2)
	d.press("shift+cmd+v")
	d.settle()
	d.shot("12-markdown-edit")
	if doc.view != mdEdit || doc.y != 0 || doc.buf.Cur != (edit.Pos{}) {
		t.Errorf("view %d at %d, cursor %+v", doc.view, doc.y, doc.buf.Cur)
	}
	d.press("shift+cmd+v")
	d.settle()
	m.y = m.h / 2
	d.settle()
	want := m.laid[m.under(m.y+d.area("page:").Dy()/3)].From
	d.click("view-edit:")
	d.settle()
	if at := doc.rowOf(edit.Pos{Line: want}) * lineH; at < doc.y || at > doc.y+d.area("doc:").Dy() {
		t.Errorf("the source is at %d, line %d at %d", doc.y, want, at)
	}
	doc.y = 0
	d.settle()
	d.click("view-page:")
	d.settle()
	if m.y > d.dp(300) {
		t.Errorf("the page is at %d", m.y)
	}
	d.click("view-edit:")
	d.settle()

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

const diagramSample = `# Diagrams

` + "```mermaid" + `
flowchart LR
  user([User]) --> api[API server]
  api -->|reads| db[(Database)]
  api -.-> cache{Cached?}
  cache -- yes --> user
  subgraph jobs [Background jobs]
    queue --> worker
  end
  api ==> queue
` + "```" + `

` + "```mermaid" + `
sequenceDiagram
  participant C as Client
  participant S as Server
  C->>+S: POST /login
  alt valid
    S-->>-C: 200, token
  else refused
    S-->>C: 401
  end
  Note over C,S: The token lasts an hour
` + "```" + `

` + "```mermaid" + `
flowchart LR
  a --> [broken
` + "```" + `

![Badge](BASE/badge.svg) ![Photo](BASE/photo.png)
`

func TestDiagramsAndImages(t *testing.T) {
	old := publicOnly
	defer func() { publicOnly = old }()
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 300, 120))); err != nil {
		t.Fatal(err)
	}
	badge := `<svg xmlns="http://www.w3.org/2000/svg" width="90" height="20"><rect width="90" height="20" fill="#2a7"/><text x="8" y="14" fill="#fff" font-size="11">passing</text></svg>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/badge.svg" {
			_, _ = w.Write([]byte(badge))
		} else {
			_, _ = w.Write(photo.Bytes())
		}
	}))
	defer server.Close()
	if _, err := fetch(server.URL + "/badge.svg"); err == nil {
		t.Error("a document reached this machine")
	}
	publicOnly = func(string, string, syscall.RawConn) error { return nil }

	d := newDriver(t, "")
	path := filepath.Join(d.home, "diagrams.md")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(diagramSample, "BASE", server.URL)), 0o644); err != nil {
		t.Fatal(err)
	}
	d.openFile(path, 0)
	m := &d.doc(path).page
	items := func(ok func(*mdItem) bool) (at []rect) {
		for _, l := range m.laid {
			if l.box == nil {
				continue
			}
			for i := range l.box.items {
				if it := &l.box.items[i]; ok(it) {
					at = append(at, it.r.Add(image.Pt(m.x, l.y)))
				}
			}
		}
		return at
	}
	kind := func(k mdKind) []rect { return items(func(it *mdItem) bool { return it.kind == k }) }
	d.wait("the diagrams and the images", func() bool { return len(kind(mdDiagram)) == 2 && len(kind(mdImage)) == 2 })
	if len(items(func(it *mdItem) bool { return it.kind == mdText && strings.Contains(it.text, "drawn:") })) == 0 || len(kind(mdCells)) == 0 {
		t.Error("the broken diagram does not say why")
	}
	d.press("shift+cmd+enter")
	d.settle()
	d.shot("13-diagrams")

	at := d.area("page:").Min.Add(middle(kind(mdDiagram)[0])).Sub(image.Pt(0, m.y))
	d.mouseAt(pointer.Press, at, pointer.ButtonPrimary, key.ModCommand)
	d.mouseAt(pointer.Release, at, 0, 0)
	v, ok := d.overlay.(*viewer)
	if !ok {
		t.Fatal("the diagram did not open")
	}
	d.shot("14-viewer")
	if d.press("cmd+="); v.zoom <= 1 {
		t.Errorf("zoom is %v", v.zoom)
	}
	d.press("escape")
	d.openFile(filepath.Join(d.home, "badge.svg"), 0)
	if d.overlay != nil {
		t.Error("the viewer did not close")
	}

	// A Mermaid file has no page: it keeps its preview, which nothing is typed in.
	path = filepath.Join(d.home, "flow.mmd")
	if err := os.WriteFile(path, []byte("flowchart LR\n  a --> b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.openFile(path, 0)
	doc := d.doc(path)
	d.wait("the diagram", func() bool {
		return slices.ContainsFunc(doc.md.items, func(it mdItem) bool { return it.kind == mdDiagram })
	})
	d.typeText("x")
	for _, want := range []mdView{mdSplit, mdEdit, mdPreview} {
		if d.press("shift+cmd+v"); doc.view != want {
			t.Errorf("view %d, want %d", doc.view, want)
		}
		d.settle()
	}
	if doc.modified() {
		t.Error("typed out of sight")
	}
}

func TestNotes(t *testing.T) {
	d := newDriver(t, "")
	terminal := d.focused()
	d.press("cmd+n")
	notes := d.focused()
	path := filepath.Join(d.core.NotesDir(d.core.Tab()), "New note.md")
	d.press("enter") // there is none yet, so it adds one
	if notes == terminal || len(notes.Files) != 1 || notes.Files[0].Path != path {
		t.Fatalf("focused %+v", notes)
	}
	d.wait("the note", func() bool { return d.doc(path).loaded })
	d.typeText("# Idées\n\n- [ ] ship it")
	d.settle()
	d.shot("15-notes")
	d.wait("the note to be saved", func() bool {
		b, _ := os.ReadFile(path)
		return strings.HasSuffix(string(b), "- [ ] ship it")
	})
	// Files of the project go elsewhere, and the key hides only the notes.
	if err := os.WriteFile(filepath.Join(d.home, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.openFile(filepath.Join(d.home, "a.go"), 0)
	if len(notes.Files) != 1 || d.focused() == notes {
		t.Error("a file opened among the notes")
	}
	d.press("cmd+n")
	d.typeText("!")
	d.press("cmd+n")
	if b, _ := os.ReadFile(path); !strings.HasSuffix(string(b), "ship it!") {
		t.Errorf("hiding the notes did not save them: %q", b)
	}
	if d.focused() == notes || d.core.Tab().Notes != notes.ID {
		t.Error("the notes did not hide")
	}
	// An agent sees what was just typed, and its text shows at once.
	d.press("cmd+n")
	d.wait("the list", func() bool { return d.notes[notes.ID] != nil && len(d.notes[notes.ID].shown) == 1 })
	d.press("enter")
	d.wait("the note", func() bool { return d.doc(path).loaded })
	d.doc(path).buf.MoveTo(edit.Pos{Line: 99, Col: 99}, false)
	d.typeText(" soon")
	if err := d.core.OnNote(path); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.HasSuffix(string(b), "ship it! soon") {
		t.Errorf("the agent reads %q", b)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "[ ] ship it! soon", "[x] ship `it` **now** and then", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.core.OnNote(path); err != nil || d.doc(path).modified() {
		t.Error("the text of the agent does not show", err)
	}
	m := &d.doc(path).page
	d.wait("the done task to be struck", func() bool {
		return slices.ContainsFunc(m.laid, func(r pageRow) bool {
			return r.box != nil && slices.ContainsFunc(r.box.items, func(it mdItem) bool { return it.strike && strings.Contains(it.text, "then") })
		})
	})
	d.settle()
	d.shot("17-done")
	d.doc(path).buf.MoveTo(edit.Pos{Line: 99, Col: 99}, false)
	d.typeText("?") // closing at once must not lose it
	d.press("cmd+w")
	if d.overlay != nil || len(notes.Files) != 0 {
		t.Error("closing a note does not show the others")
	}
	if b, _ := os.ReadFile(path); !strings.HasSuffix(string(b), "and then?") {
		t.Errorf("the note is %q", b)
	}
}

func TestNotesOfTabs(t *testing.T) {
	d := newDriver(t, "")
	first := d.core.Tab()
	dir := d.core.NotesDir(first)
	list := func() *noteList { return d.notes[d.core.Tab().Notes] }
	d.press("cmd+n")
	for _, name := range []string{"Ideas", "Release plan"} {
		d.typeText(name)
		d.press("enter")
		d.wait(name, func() bool { return d.doc(filepath.Join(dir, name+".md")).loaded })
		d.settle()
		d.typeText("About " + name)
		d.press("escape")
	}
	// What an agent writes shows by itself.
	for i := range 30 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("Old %02d.md", i)), []byte("- [ ] **some** task"), 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Duration(i+20) * time.Hour)
		if err := os.Chtimes(filepath.Join(dir, fmt.Sprintf("Old %02d.md", i)), old, old); err != nil {
			t.Fatal(err)
		}
	}
	d.wait("the list", func() bool { return len(list().shown) == 32 })
	if n := list().shown; n[0].Title != "Release plan" || n[0].Excerpt != "About Release plan" || n[2].Excerpt != "some task" {
		t.Errorf("the list starts with %+v", n[:3])
	}
	d.settle()
	d.shot("29-notes-list")
	for range 31 {
		d.press("down")
	}
	d.step()
	if l := list(); l.y == 0 || l.selected() != 31 {
		t.Errorf("selected %d at %d", l.selected(), l.y)
	}
	d.typeText("idea")
	d.step()
	if l := list(); len(l.shown) != 1 || l.selected() != 0 {
		t.Errorf("found %+v", l.shown)
	}
	d.press("escape")
	d.typeText("rel")
	d.press("enter")
	d.settle()
	d.shot("30-note")
	opened := d.focused().Files[0].Path

	// Another tab has its own, and the first one is found as it was.
	d.press("cmd+t")
	d.settle()
	if p := d.core.Panes[d.core.Tab().Notes]; p != nil {
		t.Fatal("the notes show in another tab")
	}
	d.press("cmd+n")
	d.settle()
	if n := len(list().shown); n != 0 {
		t.Errorf("the other tab sees %d notes", n)
	}
	d.press("cmd+n")
	d.click("tab:" + first.ID)
	if !first.Root.Contains(first.Notes) || d.core.Panes[first.Notes].Files[0].Path != opened {
		t.Error("the notes of the first tab changed")
	}
	// Closing a tab keeps its notes for another one.
	d.closeTab(first)
	d.settle()
	d.leftNotes()
	d.press("enter")
	d.wait("the notes of the closed tab", func() bool { return len(list().shown) == 32 })
}
