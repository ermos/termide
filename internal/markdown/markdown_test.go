package markdown

import (
	"strings"
	"testing"
)

const sample = `---
title: x
---

# A *b* title

Some **bold** and ` + "`code`" + `, a [link](a.md#b), \*escaped\* &amp;
next line.

- one
- [ ] todo
  1. nested
- [x] done

> [!WARNING]
> Careful

` + "```go\nx := 1\n\ny\n```" + `

| a | b |
| - | -: |
| 1 | **2** |

---

<p align="center"><img src="logo.png" alt="Logo"><br></p>
<!-- hidden -->

<https://example.com>
`

func TestParse(t *testing.T) {
	src := strings.Split(sample, "\n")
	b := Parse(sample)
	kinds := []Kind{Code, Heading, Paragraph, List, Quote, Code, Table, Rule, Paragraph, Paragraph}
	if len(b) != len(kinds) {
		t.Fatalf("%d blocks", len(b))
	}
	for i, k := range kinds {
		if b[i].Kind != k {
			t.Errorf("block %d is %d", i, b[i].Kind)
		}
	}
	for i, start := range map[int]string{1: "# A", 2: "Some", 3: "- one", 5: "```go", 6: "| a", 8: "<p", 9: "<https"} {
		if !strings.HasPrefix(src[b[i].Line], start) {
			t.Errorf("block %d is on %q", i, src[b[i].Line])
		}
	}
	if got := Plain(b[2].Text); got != "Some bold and code, a link, *escaped* & next line." {
		t.Errorf("text %q", got)
	}
	if s := b[2].Text; !s[1].Bold || !s[3].Code || s[5].Link != "a.md#b" {
		t.Errorf("styles %+v", s)
	}
	items := b[3].Blocks
	if len(items) != 3 || items[0].Task || !items[1].Task || items[1].Done || !items[2].Done || items[1].Blocks[1].Blocks[0].Number != 1 {
		t.Errorf("items %+v", items)
	}
	if !strings.HasPrefix(src[items[2].Line], "- [x]") {
		t.Errorf("the last item is on line %d", items[2].Line)
	}
	if b[4].Alert != "Warning" || Plain(b[4].Blocks[0].Text) != " Careful" && Plain(b[4].Blocks[0].Text) != "Careful" {
		t.Errorf("alert %+v", b[4])
	}
	if b[5].Lang != "go" || b[5].Code != "x := 1\n\ny" {
		t.Errorf("code %+v", b[5])
	}
	if r := b[6].Rows; len(r) != 2 || r[1][1].Align != 1 || !r[1][1].Text[0].Bold {
		t.Errorf("table %+v", r)
	}
	if s := b[8].Text; len(s) != 1 || s[0].Image != "logo.png" || s[0].Text != "Logo" {
		t.Errorf("html %+v", s)
	}
}

func TestCheckbox(t *testing.T) {
	for line, want := range map[string]string{"- [ ] é": "- [x] é", "> 1. [X] a": "> 1. [ ] a", "- [link] x": "", "a [ ]": ""} {
		at, mark, ok := Checkbox(line)
		got := ""
		if ok {
			r := []rune(line)
			got = string(r[:at]) + mark + string(r[at+1:])
		}
		if got != want {
			t.Errorf("%q becomes %q", line, got)
		}
	}
}
