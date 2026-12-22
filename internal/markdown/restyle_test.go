package markdown

import "testing"

func TestRestyle(t *testing.T) {
	bold := func(on bool) func(*Style) bool { return func(s *Style) bool { s.Bold = on; return true } }
	drop := func(*Style) bool { return false }
	for _, c := range []struct {
		in       string
		from, to int
		do       func(*Style) bool
		want     string
	}{
		{"one two", 4, 7, bold(true), "one **two**"},
		{"one two", 3, 7, bold(true), "one **two**"},
		{"**one two**", 6, 9, bold(false), "**one** two"},
		{"a **b** c", 4, 5, drop, "a  c"},
		{"a **bold** c", 6, 11, drop, "a **bo**c"},
		{"[site](http://a.b \"t\") x", 1, 3, drop, "[te](http://a.b \"t\") x"},
		{`2 \* 3`, 5, 6, bold(true), `2 \* **3**`},
		{"see https://a.b/c", 0, 3, bold(true), "**see** https://a.b/c"},
		{"`a*b`", 1, 4, func(s *Style) bool { s.Code = false; return true }, `a\*b`},
		{"a b", 0, 1, func(s *Style) bool { s.Link = "http://x.y/(z)"; return true }, "[a](<http://x.y/(z)>) b"},
		{"**a** b", 6, 7, func(s *Style) bool { s.Italic = true; return true }, "**a** *b*"},
	} {
		got, _, ok := Restyle(c.in, func(i int, s *Style) bool { return i < c.from || i >= c.to || c.do(s) })
		if got != c.want || !ok {
			t.Errorf("%q: %q %v, want %q", c.in, got, ok, c.want)
		}
	}
}
