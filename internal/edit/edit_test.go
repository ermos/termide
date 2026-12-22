package edit

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// Undoing everything gives the first text back, and redoing gives the last.
func TestUndoRedo(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		start := "func a() {\n\tx := 1\n}\n\né中🚀 end"
		b := New(start)
		b.Cur = Pos{1, 3}
		b.Anchor = b.Cur
		for range 40 {
			switch r.IntN(6) {
			case 0:
				b.Insert([]string{"a", "é", "two\nlines", " ", "\n"}[r.IntN(5)])
			case 1:
				b.Delete(Motion(r.IntN(6)))
			case 2:
				b.NewLine()
			case 3:
				b.Indent(r.IntN(2) == 0)
			default:
				b.Move(Motion(r.IntN(10)), 1+r.IntN(3), r.IntN(2) == 0)
			}
		}
		end := b.Text()
		for len(b.undo) > 0 {
			b.Undo()
		}
		if b.Text() != start {
			t.Fatalf("undo gives %q", b.Text())
		}
		for len(b.redo) > 0 {
			b.Redo()
		}
		if b.Text() != end {
			t.Fatalf("redo gives %q, want %q", b.Text(), end)
		}
	}
}

func TestTypingIsUndoneAsAWord(t *testing.T) {
	b := New("")
	for _, r := range "hello world" {
		b.Insert(string(r))
	}
	b.Undo()
	if b.Text() != "hello" {
		t.Errorf("got %q", b.Text())
	}
}

func TestFind(t *testing.T) {
	b := New("Foo bar\nfoo\nbar foo")
	var at []Pos
	for range 4 {
		b.Find("foo", false)
		from, _ := b.Selection()
		at = append(at, from)
	}
	if at[0] != (Pos{0, 0}) || at[1] != (Pos{1, 0}) || at[2] != (Pos{2, 4}) || at[3] != at[0] {
		t.Errorf("matches %v", at)
	}
	b.Find("foo", true)
	if from, _ := b.Selection(); from != (Pos{2, 4}) {
		t.Errorf("backwards %v", from)
	}
}

func TestDiff(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	text := func() string {
		var s strings.Builder
		for range r.IntN(12) {
			s.WriteString(string(rune('a'+r.IntN(4))) + "\n")
		}
		return s.String()
	}
	for range 2000 {
		a, b := text(), text()
		var before, after strings.Builder
		edits := 0
		for _, row := range Diff(a, b) {
			if row.Kind != '+' {
				before.WriteString(row.Text + "\n")
			}
			if row.Kind != '-' {
				after.WriteString(row.Text + "\n")
			}
			if row.Kind != ' ' {
				edits++
			}
		}
		if before.String() != a || after.String() != b {
			t.Fatalf("%q to %q: got %q and %q", a, b, before.String(), after.String())
		}
		if a == b && edits > 0 {
			t.Fatal("identical texts differ")
		}
	}
	if rows := Diff("a\nb\nc\nd\n", "a\nc\nx\nd\n"); len(rows) != 5 {
		t.Errorf("not minimal: %+v", rows)
	}
}
