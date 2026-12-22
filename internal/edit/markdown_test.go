package edit

import "testing"

func TestContinueList(t *testing.T) {
	for _, c := range [][2]string{
		{"- a", "- a\n- "}, {"  9. a", "  9. a\n  10. "}, {"- [x] é", "- [x] é\n- [ ] "},
		{"> a", "> a\n> "}, {"- ", ""}, {"text", "text\n"}, {"  text", "  text\n  "}, {"**b**", "**b**\n"},
	} {
		b := New(c[0])
		b.MoveTo(Pos{0, 100}, false)
		b.ContinueList()
		if got := b.Text(); got != c[1] {
			t.Errorf("%q gives %q", c[0], got)
		}
	}
}

func TestWrap(t *testing.T) {
	b := New("a word here")
	b.MoveTo(Pos{0, 4}, false)
	for _, want := range []string{"a **word** here", "a ***word*** here", "a **word** here", "a word here"} {
		mark := "**"
		if want == "a ***word*** here" || b.Text() == "a ***word*** here" {
			mark = "*"
		}
		b.Wrap(mark)
		if b.Text() != want || b.Selected() != "word" {
			t.Fatalf("got %q with %q selected, not %q", b.Text(), b.Selected(), want)
		}
	}
}
