package markdown

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// RowKind is what a row of a page is.
type RowKind int

const (
	RowText RowKind = iota
	RowHeading
	RowBullet
	RowNumber
	RowTask
	RowQuote
	RowCode
	RowRule
	RowBlank
	RowRich // shown as a whole, and edited as text: tables, images, HTML
)

// Row is a block of a page: some lines of the source that are edited together.
// Unlike Block, it always covers whole lines, and says what to hide in them.
type Row struct {
	Kind     RowKind
	From, To int   // lines, both included
	Prefix   []int // characters to hide at the start of each line
	Level    int   // of a heading, or depth in a list
	Number   string
	Done     bool
	Lang     string
	Fenced   bool
	Closed   bool   // the fence has an end
	Alert    string // of the quote it belongs to
	Title    bool   // the line that names the alert
	Gap      bool   // the blank line that Markdown wants between two blocks
}

var (
	rowHeading  = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+|$)`)
	rowItem     = regexp.MustCompile(`^([ \t]*)(?:[-*+]|(\d{1,9})[.)])[ \t]+(?:\[([ xX])\](?:[ \t]+|$))?`)
	rowQuote    = regexp.MustCompile(`^ {0,3}>[ \t]?`)
	rowFence    = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \t]*([^`\\s]*)[^`]*$")
	rowRule     = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	rowTable    = regexp.MustCompile(`^ {0,3}\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	rowHTML     = regexp.MustCompile(`^ {0,3}<(?:/?[a-zA-Z][\w-]*[\s/>]|/?[a-zA-Z][\w-]*$|!--)`)
	rowSetext   = regexp.MustCompile(`^ {0,3}(?:=+|-+)[ \t]*$`)
	rowIndented = regexp.MustCompile(`^(?: {4}|\t)`)
)

// Outline splits a document into rows.
func Outline(lines [][]rune) []Row {
	src := make([]string, len(lines))
	for i, l := range lines {
		src[i] = string(l)
	}
	blank := func(i int) bool { return i < 0 || i >= len(src) || strings.TrimSpace(src[i]) == "" }
	// starts tells whether a line cannot be the rest of a paragraph.
	starts := func(i int) bool {
		s := src[i]
		return blank(i) || rowHeading.MatchString(s) || rowItem.MatchString(s) || rowQuote.MatchString(s) ||
			rowFence.MatchString(s) || rowRule.MatchString(s) || rowHTML.MatchString(s)
	}
	var out []Row
	var depths []int // indentations of the list
	alert := ""
	add := func(r Row) {
		if r.Prefix == nil {
			r.Prefix = make([]int, r.To-r.From+1)
		}
		out = append(out, r)
	}
	for i := 0; i < len(src); {
		s := src[i]
		if i == 0 && s == "---" && !blank(1) {
			end := 1
			for end < len(src) && src[end] != "---" {
				end++
			}
			if end < len(src) {
				add(Row{Kind: RowCode, To: end, Lang: "yaml", Fenced: true, Closed: true})
				i = end + 1
				continue
			}
		}
		if !rowQuote.MatchString(s) {
			alert = ""
		}
		item := rowItem.FindStringSubmatch(s)
		if item == nil && !blank(i) && !rowIndented.MatchString(s) {
			depths = nil
		}
		// rest is the end of a paragraph that starts here.
		rest := func() int {
			j := i + 1
			for j < len(src) && !starts(j) {
				j++
			}
			return j - 1
		}
		switch m := rowFence.FindStringSubmatch(s); {
		case blank(i):
			add(Row{Kind: RowBlank, From: i, To: i, Gap: i < len(src)-1 && (i > 0 && !blank(i-1) || !blank(i+1))})
		case m != nil:
			r := Row{Kind: RowCode, From: i, To: len(src) - 1, Lang: m[2], Fenced: true}
			for j := i + 1; j < len(src); j++ {
				if t := strings.TrimSpace(src[j]); strings.HasPrefix(t, m[1]) && strings.Trim(t, m[1][:1]) == "" {
					r.To, r.Closed = j, true
					break
				}
			}
			add(r)
		case rowRule.MatchString(s):
			add(Row{Kind: RowRule, From: i, To: i})
		case item != nil:
			depth := 0
			for _, c := range item[1] {
				if depth++; c == '\t' {
					depth += 3
				}
			}
			for len(depths) > 0 && depths[len(depths)-1] >= depth {
				depths = depths[:len(depths)-1]
			}
			r := Row{Kind: RowBullet, From: i, To: rest(), Level: len(depths)}
			depths = append(depths, depth)
			switch {
			case item[3] != "":
				r.Kind, r.Done = RowTask, item[3] != " "
			case item[2] != "":
				r.Kind, r.Number = RowNumber, item[2]
			}
			for j := i; j <= r.To; j++ {
				n := len(src[j]) - len(strings.TrimLeft(src[j], " \t"))
				if j == i {
					n = utf8.RuneCountInString(item[0])
				}
				r.Prefix = append(r.Prefix, n)
			}
			add(r)
		case rowHeading.MatchString(s):
			m := rowHeading.FindStringSubmatch(s)
			add(Row{Kind: RowHeading, From: i, To: i, Level: len(m[1]), Prefix: []int{len(m[0])}})
		case rowQuote.MatchString(s):
			head := rowQuote.FindString(s)
			r := Row{Kind: RowQuote, From: i, To: i, Prefix: []int{len(head)}}
			if m := alertTitle.FindStringSubmatch(s[len(head):]); m != nil {
				alert = strings.ToUpper(m[1][:1]) + strings.ToLower(m[1][1:])
				r.Title = true
			}
			r.Alert = alert
			add(r)
		case rowIndented.MatchString(s) && len(depths) == 0 && blank(i-1):
			end := i
			for j := i; j < len(src) && (blank(j) || rowIndented.MatchString(src[j])); j++ {
				if !blank(j) {
					end = j
				}
			}
			add(Row{Kind: RowCode, From: i, To: end})
		case rowHTML.MatchString(s):
			end := i
			for !blank(end + 1) {
				end++
			}
			add(Row{Kind: RowRich, From: i, To: end})
		case strings.Contains(s, "|") && i+1 < len(src) && strings.Contains(src[i+1], "-") && rowTable.MatchString(src[i+1]):
			end := i + 1
			for !blank(end+1) && strings.Contains(src[end+1], "|") {
				end++
			}
			add(Row{Kind: RowRich, From: i, To: end})
		default:
			r := Row{From: i, To: rest()}
			if next := r.To + 1; next < len(src) && rowSetext.MatchString(src[next]) {
				r.Kind, r.To = RowRich, next
			}
			for j := i; j <= r.To; j++ {
				if r.Prefix = append(r.Prefix, len(src[j])-len(strings.TrimLeft(src[j], " \t"))); strings.Contains(src[j], "![") {
					r.Kind = RowRich
				}
			}
			add(r)
		}
		i = out[len(out)-1].To + 1
	}
	return out
}

var alertTitle = regexp.MustCompile(`(?i)^\[!(note|tip|important|warning|caution)\]\s*$`)

// Style is how a character of a paragraph looks. Mark is set for those that only
// give a style to others.
type Style struct {
	Bold, Italic, Code, Strike, Mark bool
	Link, Title                      string
}

// Inline returns the style of each character of a paragraph.
func Inline(s string) []Style {
	// After a word, nothing can be taken for the start of another kind of block.
	const lead = "x "
	src := []byte(lead + s)
	at := make([]Style, len(src))
	for i := range at {
		at[i].Mark = src[i] != '\n'
	}
	set := func(from, to int, st Style) {
		for i := max(from, 0); i < min(to, len(at)); i++ {
			at[i] = st
		}
	}
	seen := 0
	var walk func(n ast.Node, st Style)
	walk = func(parent ast.Node, st Style) {
		for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
			in := st
			switch n := n.(type) {
			case *ast.Text:
				set(n.Segment.Start, n.Segment.Stop, st)
				seen = max(seen, n.Segment.Stop)
				if st.Code {
					continue
				}
				for i := n.Segment.Start; i+1 < n.Segment.Stop; i++ {
					if src[i] == '\\' && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", src[i+1]) >= 0 {
						at[i].Mark = true
						i++
					}
				}
				continue
			case *ast.CodeSpan:
				in.Code = true
			case *ast.Emphasis:
				if n.Level > 1 {
					in.Bold = true
				} else {
					in.Italic = true
				}
			case *east.Strikethrough:
				in.Strike = true
			case *ast.Link:
				in.Link, in.Title = string(n.Destination), string(n.Title)
			case *ast.Image:
				in.Link = string(n.Destination)
			case *ast.AutoLink:
				label := n.Label(src)
				if i := bytes.Index(src[seen:], label); i >= 0 {
					in.Link = string(n.URL(src))
					set(seen+i, seen+i+len(label), in)
					seen += i + len(label)
				}
				continue
			case *ast.RawHTML:
				for i := range n.Segments.Len() {
					seg := n.Segments.At(i)
					set(seg.Start, seg.Stop, st)
					seen = max(seen, seg.Stop)
				}
				continue
			}
			walk(n, in)
		}
	}
	root := parser.Parse(text.NewReader(src))
	walk(root, Style{})
	src, at = src[len(lead):], at[len(lead):]
	out := make([]Style, 0, len(at))
	for i := range s { // the first byte of each character
		st := at[i]
		if src[i] == ' ' && st.Mark && (strings.TrimSpace(s[:i]) == "" || strings.TrimSpace(s[i:]) == "" || s[i-1] == '\n' || nextBreak(s[i:])) {
			st.Mark = false // spaces around lines, which a cursor can reach
		}
		out = append(out, st)
	}
	return out
}

func nextBreak(s string) bool { return strings.HasPrefix(strings.TrimLeft(s, " "), "\n") }

// Shown returns a paragraph without its marks.
func Shown(s string) string {
	var b strings.Builder
	styles := Inline(s)
	for i, r := range []rune(s) {
		if !styles[i].Mark {
			b.WriteRune(r)
		}
	}
	return b.String()
}
