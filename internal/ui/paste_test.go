package ui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPasteImage(t *testing.T) {
	var shot bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 400, 160))
	for i := range img.Pix {
		img.Pix[i] = 0xc0
	}
	if err := png.Encode(&shot, img); err != nil {
		t.Fatal(err)
	}
	var files []string
	oldFiles, oldHas, oldImage := copiedFiles, hasImage, copiedImage
	defer func() { copiedFiles, hasImage, copiedImage = oldFiles, oldHas, oldImage }()
	copiedFiles = func() []string { return files }
	hasImage = func() bool { return len(files) == 0 }
	copiedImage = shot.Bytes

	d := newDriver(t, "")
	dir := d.core.Store.ImagesDir()
	kept := func() []string {
		list, _ := filepath.Glob(filepath.Join(dir, "*"))
		return list
	}
	shown := func(path string) func() bool {
		return func() bool {
			image := func(it mdItem) bool { return it.kind == mdImage }
			return slices.ContainsFunc(d.doc(path).md.items, image) || slices.ContainsFunc(d.doc(path).page.laid, func(r pageRow) bool {
				return r.box != nil && slices.ContainsFunc(r.box.items, image)
			})
		}
	}

	// A terminal gets the path, without running anything.
	d.press("cmd+v")
	d.wait("the path in the terminal", func() bool {
		return len(kept()) == 1 && strings.Contains(strings.ReplaceAll(d.focused().Screen.Tail(5), "\n", ""), filepath.Base(kept()[0]))
	})

	d.press("cmd+n")
	d.press("enter")
	note := filepath.Join(d.core.NotesDir(d.core.Tab()), "New note.md")
	d.wait("the note", func() bool { return d.doc(note).loaded })
	d.typeText("Look:\n\n")
	d.press("cmd+v")
	d.wait("the image in the note", shown(note))
	if got := d.doc(note).buf.Text(); !strings.HasPrefix(got, "Look:\n\n![image](../../images/") {
		t.Errorf("the note is %q", got)
	}
	d.settle()
	d.shot("16-paste")
	d.press("cmd+n")

	// Another file, in a folder that needs escaping, with an image of the Finder.
	odd := filepath.Join(d.home, "a (b) é")
	if err := os.Mkdir(odd, 0o755); err != nil {
		t.Fatal(err)
	}
	files = []string{filepath.Join(odd, "One.PNG"), filepath.Join(odd, "Two.png")}
	for _, f := range files {
		if err := os.WriteFile(f, shot.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(odd, "plan.md")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.core.Store.Dir = filepath.Join(odd, ".termide")
	dir = d.core.Store.ImagesDir()
	d.openFile(path, 0)
	d.wait("the file", func() bool { return d.doc(path).loaded })
	d.doc(path).view = mdPreview
	d.press("cmd+v")
	d.settle()
	if len(kept()) != 0 || d.doc(path).modified() {
		t.Error("pasted out of sight")
	}
	d.doc(path).view = mdSplit
	d.press("cmd+v")
	d.wait("the images in the file", shown(path))
	if len(kept()) != 2 {
		t.Errorf("kept %v", kept())
	}
}
