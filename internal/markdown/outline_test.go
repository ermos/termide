package markdown

import (
	"fmt"
	"strings"
	"testing"
)

func TestOutline(t *testing.T) {
	src := "---\na: 1\n---\n# Title\n\ntext over\ntwo lines\n- one\n  - [x] deep\n    rest\n1. n\n\n\n> [!TIP]\n> quote\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\n```go\nx\n\n```\n***\n![i](a.png)\n\n<div>\nx\n</div>"
	var lines [][]rune
	for _, l := range strings.Split(src, "\n") {
		lines = append(lines, []rune(l))
	}
	names := map[RowKind]string{RowText: "text", RowHeading: "h", RowBullet: "ul", RowNumber: "ol", RowTask: "task", RowQuote: "quote", RowCode: "code", RowRule: "rule", RowBlank: "-", RowRich: "rich"}
	var got []string
	next := 0
	for _, r := range Outline(lines) {
		if r.From != next || len(r.Prefix) != r.To-r.From+1 {
			t.Errorf("row %+v does not follow line %d", r, next)
		}
		next = r.To + 1
		got = append(got, fmt.Sprintf("%s%d", names[r.Kind], r.Level))
	}
	want := "code0 h1 -0 text0 ul0 task1 ol0 -0 -0 quote0 quote0 -0 rich0 -0 code0 rule0 rich0 -0 rich0"
	if s := strings.Join(got, " "); s != want || next != len(lines) {
		t.Errorf("rows\n%s, want\n%s", s, want)
	}
}

func TestInline(t *testing.T) {
	for src, want := range map[string]string{
		"a **bé** c":           "a bé c",
		"`x*y` and *i*":        "x*y and i",
		"[site](http://a.b) !": "site !",
		"see https://a.b/c ok": "see https://a.b/c ok",
		`2 \* 3`:               "2 * 3",
		"~~no~~ **open":        "no **open",
		"end  ":                "end  ",
	} {
		var b strings.Builder
		styles := Inline(src)
		for i, r := range []rune(src) {
			if !styles[i].Mark {
				b.WriteRune(r)
			}
		}
		if b.String() != want {
			t.Errorf("%q shows %q", src, b.String())
		}
	}
	if st := Inline("a **b**")[4]; !st.Bold {
		t.Errorf("not bold: %+v", st)
	}
}
