// Package markdown turns a document into blocks that are easy to draw.
package markdown

import (
	"bytes"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

type Kind int

const (
	Paragraph Kind = iota
	Heading
	Code
	Quote
	List
	Item
	Table
	Rule
)

// Block is a part of a document. Lines start at 0.
type Block struct {
	Kind   Kind
	Line   int
	Level  int    // of a heading
	Text   []Span // of a paragraph or a heading
	Code   string
	Lang   string
	Alert  string // Note, Tip, Important, Warning or Caution
	Number int    // of an item, 0 for a bullet
	Task   bool
	Done   bool
	Rows   [][]Cell // the first one is the header
	Blocks []*Block
}

type Cell struct {
	Text  []Span
	Align int // -1 left, 0 center, 1 right
}

// Span is a text in a single style.
type Span struct {
	Text                       string
	Bold, Italic, Code, Strike bool
	Link                       string
	Image                      string // its address, Text being the alternative
	Width                      int    // of the image, 0 if it does not say
	Break                      bool
}

var parser = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

type reader struct {
	src   []byte
	lines []int // where each line starts
	last  int
}

func Parse(src string) []*Block {
	r := &reader{src: []byte(src), lines: []int{0}}
	for i, b := range r.src {
		if b == '\n' {
			r.lines = append(r.lines, i+1)
		}
	}
	var out []*Block
	if meta, end := frontMatter(src); end > 0 {
		out = append(out, &Block{Kind: Code, Lang: "yaml", Code: meta})
		for i, b := range r.src[:end] { // hidden, with the same lines
			if b != '\n' {
				r.src[i] = ' '
			}
		}
	}
	return append(out, r.blocks(parser.Parse(text.NewReader(r.src)))...)
}

// frontMatter returns the metadata at the start of a document and its size.
func frontMatter(src string) (string, int) {
	rest, ok := strings.CutPrefix(src, "---\n")
	if !ok || strings.HasPrefix(rest, "\n") {
		return "", 0
	}
	i := strings.Index(rest, "\n---\n")
	if i < 0 {
		return "", 0
	}
	return rest[:i], len("---\n") + i + len("\n---\n")
}

// line finds where a node starts. Some nodes do not know it, and are taken to
// follow the previous one.
func (r *reader) line(n ast.Node) int {
	at := -1
	_ = ast.Walk(n, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		if !in {
			return ast.WalkContinue, nil
		}
		if n.Type() == ast.TypeBlock && n.Lines() != nil && n.Lines().Len() > 0 {
			at = n.Lines().At(0).Start
		} else if t, ok := n.(*ast.Text); ok {
			at = t.Segment.Start
		}
		if at >= 0 {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	if at >= 0 {
		r.last = sort.SearchInts(r.lines, at+1) - 1
	}
	return r.last
}

func (r *reader) blocks(parent ast.Node) []*Block {
	var out []*Block
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		if b := r.block(n); b != nil {
			out = append(out, b)
		}
	}
	return out
}

func (r *reader) block(n ast.Node) *Block {
	b := &Block{Line: r.line(n)}
	switch n := n.(type) {
	case *ast.Heading:
		b.Kind, b.Level, b.Text = Heading, n.Level, r.spans(n, Span{})
	case *ast.ThematicBreak:
		b.Kind = Rule
	case *ast.FencedCodeBlock:
		b.Kind, b.Lang, b.Code = Code, string(n.Language(r.src)), r.raw(n)
		b.Line = max(b.Line-1, 0) // the fence
	case *ast.CodeBlock:
		b.Kind, b.Code = Code, r.raw(n)
	case *ast.HTMLBlock:
		raw := r.raw(n)
		if n.HasClosure() {
			raw += string(n.ClosureLine.Value(r.src))
		}
		if b.Text = fromHTML(raw); len(b.Text) == 0 {
			return nil
		}
	case *ast.Blockquote:
		b.Kind, b.Blocks = Quote, r.blocks(n)
		b.takeAlert()
	case *ast.List:
		b.Kind = List
		number := n.Start
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			it := &Block{Kind: Item, Line: r.line(c), Blocks: r.blocks(c)}
			if n.IsOrdered() {
				it.Number = number
				number++
			}
			if p := c.FirstChild(); p != nil {
				if box, ok := p.FirstChild().(*east.TaskCheckBox); ok {
					it.Task, it.Done = true, box.IsChecked
				}
			}
			b.Blocks = append(b.Blocks, it)
		}
	case *east.Table:
		b.Kind = Table
		for row := n.FirstChild(); row != nil; row = row.NextSibling() {
			var cells []Cell
			for c := row.FirstChild(); c != nil; c = c.NextSibling() {
				cell := Cell{Text: r.spans(c, Span{}), Align: -1}
				if tc, ok := c.(*east.TableCell); ok {
					switch tc.Alignment {
					case east.AlignCenter:
						cell.Align = 0
					case east.AlignRight:
						cell.Align = 1
					}
				}
				cells = append(cells, cell)
			}
			b.Rows = append(b.Rows, cells)
		}
	default:
		if b.Text = r.spans(n, Span{}); len(b.Text) == 0 {
			return nil
		}
	}
	return b
}

func (r *reader) raw(n ast.Node) string {
	var b bytes.Buffer
	for i := range n.Lines().Len() {
		s := n.Lines().At(i)
		b.Write(s.Value(r.src))
	}
	return strings.TrimRight(b.String(), "\n")
}

var alert = regexp.MustCompile(`(?i)^\[!(note|tip|important|warning|caution)\]\s*`)

// takeAlert recognizes the "[!NOTE]" of GitHub at the start of a quote.
func (b *Block) takeAlert() {
	if len(b.Blocks) == 0 || b.Blocks[0].Kind != Paragraph {
		return
	}
	p := b.Blocks[0]
	first, n := "", 0
	for n < len(p.Text) && !p.Text[n].Break && p.Text[n].Text != "\n" && len(first) < 16 {
		first += p.Text[n].Text
		n++
	}
	m := alert.FindStringSubmatch(first)
	if m == nil {
		return
	}
	b.Alert = strings.ToUpper(m[1][:1]) + strings.ToLower(m[1][1:])
	if rest := first[len(m[0]):]; rest != "" {
		p.Text = append([]Span{{Text: rest}}, p.Text[n:]...)
	} else {
		p.Text = p.Text[n:]
	}
	if len(p.Text) == 0 {
		b.Blocks = b.Blocks[1:]
	}
}

// spans flattens the content of a node, s being the style around it.
func (r *reader) spans(parent ast.Node, s Span) []Span {
	var out []Span
	add := func(text string) {
		if text != "" {
			s := s
			s.Text = text
			out = append(out, s)
		}
	}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		switch n := n.(type) {
		case *ast.Text:
			v := string(n.Value(r.src))
			if !n.IsRaw() {
				v = unescape(v)
			}
			add(v)
			if n.HardLineBreak() {
				out = append(out, Span{Break: true})
			} else if n.SoftLineBreak() {
				add(" ")
			}
		case *ast.String:
			add(string(n.Value))
		case *ast.CodeSpan:
			in := s
			in.Code = true
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					in.Text += string(t.Value(r.src))
				}
			}
			in.Text = strings.ReplaceAll(in.Text, "\n", " ")
			out = append(out, in)
		case *ast.Emphasis:
			in := s
			if n.Level > 1 {
				in.Bold = true
			} else {
				in.Italic = true
			}
			out = append(out, r.spans(n, in)...)
		case *east.Strikethrough:
			in := s
			in.Strike = true
			out = append(out, r.spans(n, in)...)
		case *ast.Link:
			in := s
			in.Link = string(n.Destination)
			out = append(out, r.spans(n, in)...)
		case *ast.AutoLink:
			in := s
			in.Text, in.Link = string(n.Label(r.src)), string(n.URL(r.src))
			if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(in.Link, "mailto:") {
				in.Link = "mailto:" + in.Link
			}
			out = append(out, in)
		case *ast.Image:
			in := s
			in.Image = string(n.Destination)
			in.Text = Plain(r.spans(n, Span{}))
			out = append(out, in)
		case *ast.RawHTML:
			var tag strings.Builder
			for i := range n.Segments.Len() {
				seg := n.Segments.At(i)
				tag.Write(seg.Value(r.src))
			}
			for _, t := range fromHTML(tag.String()) {
				t.Link = s.Link
				out = append(out, t)
			}
		case *east.TaskCheckBox:
		default:
			out = append(out, r.spans(n, s)...)
		}
	}
	return out
}

var escaped = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")

func unescape(s string) string { return html.UnescapeString(escaped.ReplaceAllString(s, "$1")) }

var (
	hidden  = regexp.MustCompile(`(?is)<!--.*?-->|<(script|style)\b.*?</(script|style)>`)
	htmlTag = regexp.MustCompile(`(?s)<(/?[a-zA-Z][\w-]*)([^>]*)>`)
	attr    = regexp.MustCompile(`(?is)\b(src|alt|href|width)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	blanks  = regexp.MustCompile(`\s+`)
)

// fromHTML keeps the text, the images, the links and the line breaks.
func fromHTML(s string) []Span {
	s = hidden.ReplaceAllString(s, "")
	var out []Span
	link, at := "", 0
	add := func(text string) {
		if text = blanks.ReplaceAllString(html.UnescapeString(text), " "); text != "" && (text != " " || len(out) > 0) {
			out = append(out, Span{Text: text, Link: link})
		}
	}
	for _, m := range htmlTag.FindAllStringSubmatchIndex(s, -1) {
		add(s[at:m[0]])
		at = m[1]
		attrs := map[string]string{}
		for _, a := range attr.FindAllStringSubmatch(s[m[4]:m[5]], -1) {
			attrs[strings.ToLower(a[1])] = html.UnescapeString(a[2] + a[3] + a[4])
		}
		switch strings.ToLower(s[m[2]:m[3]]) {
		case "a":
			link = attrs["href"]
		case "/a":
			link = ""
		case "img":
			width, _ := strconv.Atoi(strings.TrimSuffix(attrs["width"], "px"))
			out = append(out, Span{Image: attrs["src"], Text: attrs["alt"], Link: link, Width: max(width, 0)})
		case "br", "/p", "/div", "/h1", "/h2", "/h3", "/li", "/summary":
			out = append(out, Span{Break: true})
		}
	}
	add(s[at:])
	alone := len(out) == 1 && out[0].Break // an inline <br>
	for !alone && len(out) > 0 && (out[len(out)-1].Break || strings.TrimSpace(out[len(out)-1].Text) == "" && out[len(out)-1].Image == "") {
		out = out[:len(out)-1]
	}
	return out
}

// Plain returns the text without its style.
func Plain(spans []Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Slug is the anchor of a heading, as on GitHub.
func Slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case r == ' ' || r == '-':
			b.WriteByte('-')
		case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

var task = regexp.MustCompile(`^(?:[\s>]*(?:[-*+]|\d+[.)])\s+)+\[([ xX])\]`)

// Checkbox returns the position in a line of the mark of a task, in
// characters, and the mark that toggles it.
func Checkbox(line string) (at int, toggled string, ok bool) {
	m := task.FindStringSubmatchIndex(line)
	if m == nil {
		return 0, "", false
	}
	if toggled = "x"; line[m[2]] != ' ' {
		toggled = " "
	}
	return len([]rune(line[:m[2]])), toggled, true
}

// Is tells whether a file is written in Markdown, or is a Mermaid diagram.
func Is(path string) bool {
	return slices.Contains([]string{".md", ".markdown", ".mdx", ".mdown", ".mmd", ".mermaid"}, strings.ToLower(filepath.Ext(path)))
}
