package edit

import "testing"

func TestPage(t *testing.T) {
	// The bar is the cursor.
	at := func(s string) *Buffer {
		b := New(s)
		b.Find("|", false)
		b.Insert("")
		return b
	}
	show := func(b *Buffer) string { b.Insert("|"); return b.Text() }
	for _, c := range []struct {
		name, in, want string
		do             func(*Buffer)
	}{
		{"enter", "one| two\n\nz", "one\n\n|two\n\nz", (*Buffer).SplitBlock},
		{"backspace undoes it", "one\n\n|two", "one|two", (*Buffer).JoinBlock},
		{"an empty block goes away", "a\n\n|\n\nb", "a|\n\nb", (*Buffer).JoinBlock},
		{"an empty block first", "a\n\n\n\n|b", "a\n\n|b", (*Buffer).JoinBlock},
		{"an item becomes a text", "- a\n- |b\n- c", "- a\n\n|b\n\n- c", func(b *Buffer) { b.MoveTo(Pos{b.SetLines(1, 1, "b"), 0}, false) }},
		{"first block", "|a", "|a", (*Buffer).JoinBlock},
		{"typing right under", "a\n|\nb", "a\n\n|\n\nb", (*Buffer).OpenLine},
		{"outdent", "- a\n  - |b", "- a\n- |b", func(b *Buffer) { b.ShiftLines(1, 1, -2) }},
		{"move down", "a\n\nb\n\nc|", "b\n\n|a\n\nc", func(b *Buffer) { b.MoveLines(0, 0, 4) }},
		{"move to the end", "a\n\nb|", "b\n\n|a", func(b *Buffer) { b.MoveLines(0, 0, 3) }},
		{"move up", "a\n\nb\n\nc|", "|c\n\na\n\nb\n", func(b *Buffer) { b.MoveLines(4, 4, 0) }},
		{"move an item", "- a\n- b\n- c|", "- b\n|- a\n- c", func(b *Buffer) { b.MoveLines(0, 0, 2) }},
		{"text into a list", "- a\n- b\n\nx|", "- a\n\n|x\n\n- b\n", func(b *Buffer) { b.MoveLines(3, 3, 1) }},
		{"renumber", "1. a\n1. b\n7. |c", "1. a\n2. b\n3. |c", func(b *Buffer) { b.Renumber(2) }},
	} {
		b := at(c.in)
		c.do(b)
		if got := show(b); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
