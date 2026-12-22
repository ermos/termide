package markdown

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type styled struct {
	r       rune
	st      Style
	old     int
	escaped bool
}

// Restyle writes a paragraph again after a change to some of its characters.
// change gets the position and the style of each one that shows, and returns
// false to remove it. at tells where each character went, -1 for those that are
// not there anymore. ok is false if Markdown cannot say it.
func Restyle(s string, change func(i int, st *Style) bool) (out string, at []int, ok bool) {
	if strings.Contains(s, "![") {
		return s, nil, false
	}
	runes, styles := []rune(s), Inline(s)
	var chars []styled
	escaped := false
	for i, r := range runes {
		st := styles[i]
		if st.Mark {
			escaped = r == '\\' && i+1 < len(runes) && !styles[i+1].Mark
			continue
		}
		c := styled{r: r, st: st, old: i, escaped: escaped}
		escaped = false
		code := st.Code
		if !change(i, &c.st) {
			continue
		}
		if code && !c.st.Code && strings.ContainsRune("*_`~[]\\<", r) {
			c.escaped = true
		}
		if c.st.Code && r != '\n' {
			c.escaped = false
		}
		chars = append(chars, c)
	}
	for _, flag := range []func(*Style) *bool{
		func(s *Style) *bool { return &s.Bold }, func(s *Style) *bool { return &s.Italic }, func(s *Style) *bool { return &s.Strike },
	} {
		// Marks do not work next to a space.
		for i := range chars {
			if unicode.IsSpace(chars[i].r) && (i == 0 || !*flag(&chars[i-1].st)) {
				*flag(&chars[i].st) = false
			}
		}
		for i := len(chars) - 1; i >= 0; i-- {
			if unicode.IsSpace(chars[i].r) && (i == len(chars)-1 || !*flag(&chars[i+1].st)) {
				*flag(&chars[i].st) = false
			}
		}
	}
	for _, italic := range []string{"*", "_"} {
		if out, at = write(chars, len(runes), italic); same(out, chars) {
			return out, at, true
		}
	}
	return s, nil, false
}

func write(chars []styled, n int, italic string) (string, []int) {
	at := make([]int, n)
	for i := range at {
		at[i] = -1
	}
	type mark struct{ open, end string }
	var b strings.Builder
	var on []mark
	for i := 0; i <= len(chars); i++ {
		var want []mark
		if i < len(chars) {
			st := chars[i].st
			if st.Link != "" && !bare(chars, i) {
				to := st.Link
				if strings.ContainsAny(to, " ()") {
					to = "<" + to + ">"
				}
				if st.Title != "" {
					to += ` "` + strings.ReplaceAll(st.Title, `"`, `\"`) + `"`
				}
				want = append(want, mark{"[", "](" + to + ")"})
			}
			for _, m := range []struct {
				on   bool
				mark string
			}{{st.Strike, "~~"}, {st.Bold, "**"}, {st.Italic, italic}, {st.Code, "`"}} {
				if m.on {
					want = append(want, mark{m.mark, m.mark})
				}
			}
		}
		keep := 0
		for keep < len(on) && keep < len(want) && on[keep] == want[keep] {
			keep++
		}
		for _, m := range slices.Backward(on[keep:]) {
			b.WriteString(m.end)
		}
		for _, m := range want[keep:] {
			b.WriteString(m.open)
		}
		if on = want; i < len(chars) {
			if chars[i].escaped {
				b.WriteByte('\\')
			}
			at[chars[i].old] = utf8.RuneCountInString(b.String())
			b.WriteRune(chars[i].r)
		}
	}
	return b.String(), at
}

// bare tells whether a character is in an address that is a link by itself.
func bare(chars []styled, i int) bool {
	link := chars[i].st.Link
	from, to := i, i+1
	for from > 0 && chars[from-1].st.Link == link {
		from--
	}
	for to < len(chars) && chars[to].st.Link == link {
		to++
	}
	var b strings.Builder
	for _, c := range chars[from:to] {
		b.WriteRune(c.r)
	}
	s := b.String()
	return s == link && strings.Contains(s, "://") || "http://"+s == link && strings.HasPrefix(s, "www.") || "mailto:"+s == link
}

// same tells whether a text shows as wanted.
func same(s string, chars []styled) bool {
	styles, n := Inline(s), 0
	for i, r := range []rune(s) {
		st := styles[i]
		if st.Mark {
			continue
		}
		if n >= len(chars) || chars[n].r != r || !unicode.IsSpace(r) && chars[n].st != st {
			return false
		}
		n++
	}
	return n == len(chars)
}
