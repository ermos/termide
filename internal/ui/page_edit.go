package ui

import (
	"strings"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/markdown"
)

// pageBlock is something the "/" menu adds, or turns a row into.
type pageBlock struct {
	name, hint    string
	before, after string
	insert        bool   // a block of its own, under the text there is
	pick          string // selected once added
	words         string // other names to find it
}

var pageBlocks = []pageBlock{
	{name: "Text", words: "paragraph"},
	{name: "Heading 1", hint: "#", before: "# ", words: "title h1"},
	{name: "Heading 2", hint: "##", before: "## ", words: "title h2"},
	{name: "Heading 3", hint: "###", before: "### ", words: "title h3"},
	{name: "To-do list", hint: "[]", before: "- [ ] ", words: "todo task checkbox"},
	{name: "Bulleted list", hint: "-", before: "- ", words: "bullet item"},
	{name: "Numbered list", hint: "1.", before: "1. ", words: "ordered item"},
	{name: "Quote", hint: ">", before: "> "},
	{name: "Callout", before: "> [!NOTE]\n> ", words: "note alert tip warning"},
	{name: "Code", hint: "```", before: "```\n", after: "\n```", words: "snippet"},
	{name: "Divider", hint: "---", before: "---\n\n", insert: true, words: "rule line separator"},
	{name: "Table", before: "| Name | Notes |\n| --- | --- |\n|  |  |", insert: true, pick: "Name", words: "grid"},
	{name: "Diagram", before: "```mermaid\nflowchart LR\n  A[Start] --> B[End]\n```", insert: true, pick: "Start", words: "mermaid chart"},
}

/* Rows */

// rewrite changes the content of a row and keeps what starts its lines. The
// cursor goes to a place in the new content.
func (d *doc) rewrite(first, last markdown.Row, content string, cur, anchor int) {
	prefix := func(line int) string {
		if line > 0 && len(first.Prefix) > 1 {
			line = 1
		} else if line > 0 {
			return strings.Repeat(" ", map[bool]int{true: first.Prefix[0]}[isListItem(first)])
		}
		return string(d.buf.Lines[first.From+line][:min(first.Prefix[line], len(d.buf.Lines[first.From+line]))])
	}
	lines := strings.Split(content, "\n")
	for i := range lines {
		lines[i] = prefix(i) + lines[i]
	}
	size := func(line int) int { return len([]rune(prefix(line))) }
	runes := []rune(content)
	from, to := place(runes, size, anchor), place(runes, size, cur)
	from.Line, to.Line = from.Line+first.From, to.Line+first.From
	end := edit.Pos{Line: last.To, Col: len(d.buf.Lines[last.To])}
	d.buf.Replace(edit.Pos{Line: first.From}, end, strings.Join(lines, "\n"))
	d.buf.MoveTo(from, false)
	d.buf.MoveTo(to, true)
}

// cut removes characters of a content, and the styles that are left empty.
func cut(content string, from, to int) (string, int) {
	runes := []rune(content)
	out, at, ok := markdown.Restyle(content, func(i int, _ *markdown.Style) bool { return i < from || i >= to })
	if !ok {
		return string(runes[:from]) + string(runes[to:]), from
	}
	for i := from - 1; i >= 0; i-- {
		if at[i] >= 0 {
			return out, at[i] + 1
		}
	}
	return out, 0
}

// erase removes the selection without breaking the marks around it.
func (d *doc) erase() {
	b := d.buf
	if !b.HasSelection() {
		return
	}
	from, to := b.Selection()
	rows := d.outline()
	i, j := d.rowAt(from.Line), d.rowAt(to.Line)
	first, last := rows[i], rows[j]
	plain := func(r markdown.Row) bool { return written(r) || r.Kind == markdown.RowBlank }
	if !plain(first) || !plain(last) || from.Line == 0 && from.Col == 0 && i != j {
		b.Insert("")
		return
	}
	a, z := index(first, b.Lines, from), index(last, b.Lines, to)
	content := d.content(first)
	if i == j {
		if n := len([]rune(content)); a > n || z > n {
			b.Insert("")
			return
		}
		if marked(content, a, z) {
			s, at := cut(content, a, z)
			d.rewrite(first, first, s, at, at)
		} else {
			b.Insert("")
		}
		return
	}
	head, at := cut(content, a, len([]rune(content)))
	tail, _ := cut(d.content(last), 0, z)
	d.rewrite(first, last, head+tail, at, at)
	b.Renumber(b.Cur.Line)
}

// marked tells whether a part of a content has marks in it, or would leave some
// around nothing.
func marked(content string, from, to int) bool {
	styles := markdown.Inline(content)
	for i := max(from-1, 0); i < min(to+1, len(styles)); i++ {
		if styles[i].Mark {
			return true
		}
	}
	return false
}

// turn makes a row something else.
func (d *doc) turn(i int, k pageBlock) {
	r, b := d.outline()[i], d.buf
	content := d.content(r)
	if r.Kind == markdown.RowBlank {
		content = ""
	}
	at := min(index(r, b.Lines, b.Cur), len([]rune(content)))
	if k.insert {
		start := r.From
		text := k.before
		if content != "" {
			start = b.SetLines(r.From, r.To, strings.Join(linesOf(b, r), "\n")+"\n\n"+text) + r.To - r.From + 2
		} else {
			start = b.SetLines(start, r.To, text)
		}
		if k.pick == "" {
			b.MoveTo(edit.Pos{Line: start + strings.Count(text, "\n")}, false)
			return
		}
		b.MoveTo(edit.Pos{Line: start}, false)
		b.Find(k.pick, false)
		return
	}
	pad := ""
	mark := strings.HasPrefix(k.before, "- ") || strings.HasPrefix(k.before, "1.")
	if isListItem(r) && mark {
		l := string(b.Lines[r.From])
		pad = l[:len(l)-len(strings.TrimLeft(l, " \t"))]
	}
	if k.after == "" { // one line, as most blocks want
		content = strings.ReplaceAll(strings.ReplaceAll(content, "\\\n", " \n"), "\n", " ")
	}
	start := b.SetLines(r.From, r.To, pad+k.before+content+k.after)
	head := []rune(pad + k.before + string([]rune(content)[:min(at, len([]rune(content)))]))
	p := place(head, func(int) int { return 0 }, len(head))
	b.MoveTo(edit.Pos{Line: start + p.Line, Col: p.Col}, false)
	b.Renumber(b.Cur.Line)
}

// extent returns the rows that move with one: what is under an item, and the
// rest of a quote.
func (d *doc) extent(i int) (from, to int) {
	rows := d.outline()
	from, to = i, i
	switch r := rows[i]; {
	case isListItem(r):
		for j := i + 1; j < len(rows); j++ {
			if isListItem(rows[j]) && rows[j].Level > r.Level {
				to = j
			} else if rows[j].Kind != markdown.RowBlank {
				break
			}
		}
	case r.Kind == markdown.RowQuote:
		for from > 0 && rows[from-1].Kind == markdown.RowQuote {
			from--
		}
		for to+1 < len(rows) && rows[to+1].Kind == markdown.RowQuote {
			to++
		}
	}
	return from, to
}

// carry moves a row to a line, the cursor staying in it.
func (d *doc) carry(i, dest int) {
	rows := d.outline()
	a, z := d.extent(i)
	from, to := rows[a].From, rows[z].To
	if dest >= from && dest <= to+1 {
		return
	}
	cur := d.buf.Cur
	if cur.Line < from || cur.Line > to {
		cur = edit.Pos{Line: from, Col: rows[a].Prefix[0]}
	}
	d.buf.MoveLines(from, to, dest)
	d.buf.MoveTo(edit.Pos{Line: d.buf.Cur.Line + cur.Line - from, Col: cur.Col}, false)
	d.buf.Renumber(d.buf.Cur.Line)
	d.follow = true
}

// shiftRow moves a row over its neighbour.
func (d *doc) shiftRow(step int) {
	rows := d.outline()
	i := d.rowAt(d.buf.Cur.Line)
	if rows[i].Kind == markdown.RowBlank {
		return
	}
	a, z := d.extent(i)
	if step > 0 {
		for z++; z < len(rows) && rows[z].Kind == markdown.RowBlank; z++ {
		}
		if z < len(rows) {
			_, end := d.extent(z)
			d.carry(i, rows[end].To+1)
		}
		return
	}
	for a--; a >= 0 && rows[a].Kind == markdown.RowBlank; a-- {
	}
	if a < 0 {
		return
	}
	for a > 0 && isListItem(rows[i]) && isListItem(rows[a]) && rows[a].Level > rows[i].Level {
		a--
	}
	a, _ = d.extent(a)
	d.carry(i, rows[a].From)
}

// indentRow puts an item under the previous one, or takes it out.
func (d *doc) indentRow(out bool) {
	rows := d.outline()
	i := d.rowAt(d.buf.Cur.Line)
	r := rows[i]
	if !isListItem(r) {
		return
	}
	lead := func(r markdown.Row) int {
		l := string(d.buf.Lines[r.From])
		return len(l) - len(strings.TrimLeft(l, " \t"))
	}
	target := -1
	for j := i - 1; j >= 0 && target < 0; j-- {
		switch k := rows[j]; {
		case k.Kind == markdown.RowBlank:
		case !isListItem(k):
			j = 0
		case out && k.Level < r.Level:
			target = lead(k)
		case !out && k.Level < r.Level:
			return // already under it
		case !out && k.Level == r.Level:
			l := strings.TrimLeft(string(d.buf.Lines[k.From]), " \t")
			target = lead(k) + strings.IndexAny(l, " \t") + 1
		}
	}
	if target < 0 {
		return
	}
	_, last := d.extent(i)
	d.buf.ShiftLines(r.From, rows[last].To, target-lead(r))
	d.buf.Renumber(r.From)
}

/* Style */

// restyle changes the style of the selection, or of the word under the cursor.
func (u *UI) restyle(d *doc, change func(st *markdown.Style)) {
	b := d.buf
	if !b.HasSelection() {
		if b.SelectWord(b.Cur); strings.TrimSpace(b.Selected()) == "" {
			b.MoveTo(b.Cur, false)
			return
		}
	}
	from, to := b.Selection()
	for i := d.rowAt(to.Line); i >= 0; i-- { // backwards, as lines may change
		r := d.outline()[i]
		if r.To < from.Line {
			break
		}
		if !written(r) {
			continue
		}
		content := d.content(r)
		a, z := 0, len([]rune(content))
		if r.From <= from.Line {
			a = index(r, b.Lines, from)
		}
		if to.Line <= r.To {
			z = min(index(r, b.Lines, to), z)
		}
		out, at, ok := markdown.Restyle(content, func(i int, st *markdown.Style) bool {
			if i >= a && i < z {
				change(st)
			}
			return true
		})
		if !ok {
			u.say("Markdown cannot write this style here")
			continue
		}
		first, last := -1, 0
		for i := a; i < z; i++ {
			if at[i] >= 0 {
				if first < 0 {
					first = at[i]
				}
				last = at[i] + 1
			}
		}
		if first >= 0 {
			d.rewrite(r, r, out, last, first)
		}
	}
	d.follow = true
}

// styleOf returns what all the characters of the selection have in common.
func (d *doc) styleOf() markdown.Style {
	from, to := d.buf.Selection()
	r := d.outline()[d.rowAt(from.Line)]
	if !written(r) {
		return markdown.Style{}
	}
	a, z := index(r, d.buf.Lines, from), 1<<30
	if to.Line <= r.To {
		z = index(r, d.buf.Lines, to)
	}
	var all markdown.Style
	seen := false
	for i, st := range markdown.Inline(d.content(r)) {
		if i < a || i >= z || st.Mark {
			continue
		}
		if !seen {
			all, seen = st, true
		}
		all.Bold, all.Italic = all.Bold && st.Bold, all.Italic && st.Italic
		all.Strike, all.Code = all.Strike && st.Strike, all.Code && st.Code
		if all.Link != st.Link {
			all.Link = ""
		}
	}
	return all
}

func (u *UI) pageStyle(d *doc, name string) {
	if !d.buf.HasSelection() {
		d.buf.SelectWord(d.buf.Cur)
	}
	now := d.styleOf()
	switch name {
	case "Bold":
		u.restyle(d, func(st *markdown.Style) { st.Bold = !now.Bold })
	case "Italic":
		u.restyle(d, func(st *markdown.Style) { st.Italic = !now.Italic })
	case "Strike":
		u.restyle(d, func(st *markdown.Style) { st.Strike = !now.Strike })
	case "Code":
		u.restyle(d, func(st *markdown.Style) { st.Code = !now.Code })
	case "Link":
		if strings.TrimSpace(d.buf.Selected()) == "" {
			u.say("Select the text of the link first")
			return
		}
		u.ask("Address of the link, empty for none", now.Link, func(s string) {
			u.restyle(d, func(st *markdown.Style) { st.Link, st.Title = strings.TrimSpace(s), "" })
		})
	}
}

/* Typing */

func (u *UI) pageText(d *doc, s string, pasted bool) {
	b := d.buf
	d.follow, d.page.goal, d.page.touched = true, -1, true
	if text := b.Selected(); pasted && text != "" && webAddress.MatchString(s) {
		u.restyle(d, func(st *markdown.Style) { st.Link, st.Title = s, "" })
		return
	}
	d.erase()
	if d.outline()[d.rowAt(b.Cur.Line)].Kind == markdown.RowBlank {
		b.OpenLine()
	}
	b.Insert(s)
	if pasted {
		return
	}
	r := d.outline()[d.rowAt(b.Cur.Line)]
	line := string(b.Lines[b.Cur.Line])
	head := edit.Pos{Line: b.Cur.Line}
	switch {
	case r.From != b.Cur.Line:
	case strings.HasSuffix(s, " ") && (line == "[] " || line == "[ ] "):
		b.MoveTo(head, true)
		b.Insert("- [ ] ")
	case strings.HasSuffix(s, "`") && line == "```":
		b.Insert("\n\n```")
		b.MoveTo(edit.Pos{Line: head.Line + 1}, false)
	case r.Kind == markdown.RowRule && len(line) == 3 && strings.HasSuffix(line, s):
		b.Insert("\n\n")
	case r.Kind == markdown.RowNumber && strings.HasSuffix(s, " "):
		b.Renumber(head.Line)
	}
	if s == "/" && written(r) {
		at := b.Cur
		at.Col--
		if at.Col <= r.Prefix[at.Line-r.From] || b.Lines[at.Line][at.Col-1] == ' ' {
			d.page.slash = &slash{at: at}
		}
	}
}

func (u *UI) pageKey(p *core.Pane, d *doc, chord string) {
	m, b := &d.page, d.buf
	if m.slash != nil && u.slashKey(d, chord) {
		return
	}
	u.layoutPage(d, u.paneView(p.ID).content.Dx(), true)
	d.follow, m.touched = true, true
	goal := m.goal
	m.goal = -1
	base, extend := strings.CutPrefix(chord, "shift+")
	cur := m.spot(b.Cur)
	r := m.laid[cur.row].Row
	move := func(s spot) { b.MoveTo(m.pos(s), extend) }
	page := max(1, u.paneView(p.ID).content.Dy()/u.dp(float32(u.core.Config.FontSize)*1.8)-2)
	switch base {
	case "left", "right", "alt+left", "alt+right":
		step := map[bool]int{true: -1, false: 1}[strings.HasSuffix(base, "left")]
		if b.HasSelection() && !extend && len(base) < 6 {
			from, to := b.Selection()
			if step < 0 {
				to = from
			}
			b.MoveTo(to, false)
		} else if strings.HasPrefix(base, "alt") {
			move(m.word(b, cur, step))
		} else if next, ok := m.step(cur, step); ok {
			move(next)
		}
		return
	case "up", "down", "pageup", "pagedown":
		m.goal = goal
		n := map[string]int{"up": -1, "down": 1, "pageup": -page, "pagedown": page}[base]
		next, ok := m.vertical(cur, n)
		if ok || abs(n) > 1 {
			if !ok {
				next.stop = m.closest(next, m.goal)
			}
			move(next)
		} else if n > 0 && !extend {
			d.below()
		}
		return
	case "cmd+left", "home", "ctrl+a":
		cur.stop = 0
		move(cur)
		return
	case "cmd+right", "end", "ctrl+e":
		cur.stop = len(m.laid[cur.row].box.lines[cur.line].stops) - 1
		move(cur)
		return
	case "alt+backspace", "cmd+backspace", "ctrl+w", "alt+delete", "ctrl+k":
		if !b.HasSelection() {
			to := cur
			switch base {
			case "cmd+backspace":
				to.stop = 0
			case "ctrl+k":
				to.stop = len(m.laid[cur.row].box.lines[cur.line].stops) - 1
			case "alt+delete":
				to = m.word(b, cur, 1)
			default:
				to = m.word(b, cur, -1)
			}
			if to == cur {
				if base != "ctrl+k" && base != "alt+delete" {
					u.pageBackspace(d, cur, r)
				}
				return
			}
			b.MoveTo(m.pos(to), true)
		}
		d.erase()
		return
	case "backspace":
		if b.HasSelection() {
			d.erase()
		} else {
			u.pageBackspace(d, cur, r)
		}
		return
	case "delete", "ctrl+d":
		if !b.HasSelection() {
			next, ok := m.step(cur, 1)
			if !ok {
				return
			}
			if next.row != cur.row {
				if n := m.laid[next.row].Row; written(r) && written(n) {
					d.join(r, n)
				} else if r.Kind == markdown.RowBlank || n.Kind == markdown.RowBlank {
					b.MoveTo(m.pos(next), false)
					b.JoinBlock()
				}
				return
			}
			b.MoveTo(m.pos(next), true)
		}
		d.erase()
		return
	}
	switch chord {
	case "enter":
		d.erase()
		u.pageEnter(d)
	case "shift+enter":
		d.erase()
		switch r := d.outline()[d.rowAt(b.Cur.Line)]; {
		case r.Kind == markdown.RowQuote:
			b.Insert("\n" + b.NextMark(b.Cur.Line))
		case isListItem(r):
			b.Insert("\\\n" + strings.Repeat(" ", r.Prefix[0]))
		case r.Kind == markdown.RowText:
			b.Insert("\\\n")
		default:
			u.pageEnter(d)
		}
	case "tab":
		if r.Kind == markdown.RowCode {
			b.Indent(false)
		} else {
			d.indentRow(false)
		}
	case "shift+tab":
		if r.Kind == markdown.RowCode {
			b.Indent(true)
		} else {
			d.indentRow(true)
		}
	case "alt+up":
		d.shiftRow(-1)
	case "alt+down":
		d.shiftRow(1)
	case "escape":
		b.MoveTo(b.Cur, false)
	case "cmd+x":
		u.copy(b.Selected())
		d.erase()
	default:
		if !u.editKey(b, chord) {
			d.follow = false
		}
	}
}

// below starts a paragraph at the end of the page, after a block that keeps the
// cursor.
func (d *doc) below() {
	rows := d.outline()
	if last := rows[len(rows)-1]; written(last) || last.Kind == markdown.RowBlank {
		return
	}
	end := len(d.buf.Lines) - 1
	d.buf.MoveTo(edit.Pos{Line: end, Col: len(d.buf.Lines[end])}, false)
	d.buf.Insert("\n\n")
	d.follow = true
}

// join puts the text of a row at the end of the previous one.
func (d *doc) join(prev, r markdown.Row) {
	head := d.content(prev)
	at := len([]rune(head))
	d.rewrite(prev, r, head+d.content(r), at, at)
	d.buf.Renumber(prev.From)
}

func (u *UI) pageBackspace(d *doc, cur spot, r markdown.Row) {
	m, b := &d.page, d.buf
	if cur.line > 0 || cur.stop > 0 {
		to, _ := m.step(cur, -1)
		// Exactly the character that shows before the cursor, out of its marks.
		_, _, k := m.stop(to)
		from := edit.Pos{Line: m.laid[to.row].From + k.hi.Line, Col: k.hi.Col}
		if !written(r) {
			from = m.pos(to)
		}
		end := edit.Pos{Line: from.Line, Col: from.Col + 1}
		if from.Col >= len(b.Lines[from.Line]) {
			end = b.Cur
		}
		b.MoveTo(from, false)
		b.MoveTo(end, true)
		d.erase()
		return
	}
	prev := m.near(cur.row, -1)
	switch {
	case isListItem(r) && r.Level > 0:
		d.indentRow(true)
		return
	case r.Kind == markdown.RowQuote && prev >= 0 && m.laid[prev].Kind == markdown.RowQuote && !m.laid[prev].Title:
		d.join(m.laid[prev].Row, r)
		return
	case isListItem(r) || r.Kind == markdown.RowHeading || r.Kind == markdown.RowQuote && !r.Title:
		d.turn(cur.row, pageBlock{})
		return
	case r.Kind == markdown.RowCode && strings.TrimSpace(fenced(b, r)) == "":
		b.MoveTo(edit.Pos{Line: b.SetLines(r.From, r.To, "")}, false)
		return
	case r.Kind != markdown.RowText && r.Kind != markdown.RowBlank || prev < 0 && r.From == 0:
		return
	}
	if prev < 0 {
		b.JoinBlock()
		return
	}
	switch before := m.laid[prev].Row; {
	case before.Kind == markdown.RowBlank:
		b.JoinBlock()
	case before.Kind == markdown.RowRule:
		at := b.Cur
		b.SetLines(before.From, before.To, "")
		b.MoveTo(at, false)
		b.JoinBlock()
	case written(before) && r.Kind == markdown.RowText:
		d.join(before, r)
	default:
		if r.Kind == markdown.RowBlank {
			b.JoinBlock()
		}
		lines := m.laid[prev].box.lines
		b.MoveTo(m.pos(spot{prev, len(lines) - 1, len(lines[len(lines)-1].stops) - 1}), false)
	}
}

func (u *UI) pageEnter(d *doc) {
	b := d.buf
	i := d.rowAt(b.Cur.Line)
	r := d.outline()[i]
	content := ""
	if written(r) {
		content = d.content(r)
	}
	switch {
	case r.Kind == markdown.RowCode || r.Kind == markdown.RowRich:
		b.NewLine()
		return
	case r.Kind == markdown.RowBlank || r.Kind == markdown.RowRule:
		b.SplitBlock()
		return
	case r.Title:
		b.MoveTo(edit.Pos{Line: b.Cur.Line, Col: 1 << 20}, false)
		b.Insert("\n> ")
		return
	case content == "" && isListItem(r) && r.Level > 0:
		d.indentRow(true)
		return
	case content == "":
		d.turn(i, pageBlock{})
		return
	}
	at := min(index(r, b.Lines, b.Cur), len([]rune(content)))
	if at == 0 && !isListItem(r) && r.Kind != markdown.RowQuote { // makes room above
		col := b.Cur.Col
		b.MoveTo(edit.Pos{Line: r.From}, false)
		b.Insert("\n\n")
		b.MoveTo(edit.Pos{Line: r.From + 2, Col: col}, false)
		return
	}
	// Both halves keep their style.
	n := len([]rune(content))
	head, _ := cut(content, at, n)
	tail, _ := cut(content, 0, at)
	head, tail = strings.TrimSuffix(strings.TrimRight(head, " \n"), "\\"), strings.TrimLeft(tail, " \n")
	mark, gap := "", "\n\n"
	if isListItem(r) || r.Kind == markdown.RowQuote {
		mark, gap = b.NextMark(r.From), "\n"
	}
	first := string(b.Lines[r.From][:r.Prefix[0]])
	if head == "" && at > 0 {
		head = string([]rune(content)[:at])
	}
	b.MoveTo(edit.Pos{Line: r.From}, false)
	b.MoveTo(edit.Pos{Line: r.To, Col: len(b.Lines[r.To])}, true)
	pad := ""
	if len(r.Prefix) > 1 {
		pad = strings.Repeat(" ", r.Prefix[1])
	}
	text := first + strings.ReplaceAll(head, "\n", "\n"+pad) + gap + mark
	b.Insert(text + strings.ReplaceAll(tail, "\n", "\n"+pad))
	b.MoveTo(edit.Pos{Line: r.From + strings.Count(text, "\n"), Col: len([]rune(mark))}, false)
	b.Renumber(b.Cur.Line)
}

/* The "/" menu */

type slash struct {
	at   edit.Pos // of the "/"
	sel  int
	rest float32 // of a scroll
}

// choices returns the blocks that match what follows the "/".
func (s *slash) choices(b *edit.Buffer) []pageBlock {
	if b.Cur.Line != s.at.Line || b.Cur.Col <= s.at.Col || b.HasSelection() {
		return nil
	}
	line := b.Lines[s.at.Line]
	if s.at.Col >= len(line) || line[s.at.Col] != '/' {
		return nil
	}
	query := strings.ToLower(string(line[s.at.Col+1 : b.Cur.Col]))
	var out []pageBlock
	for _, k := range pageBlocks {
		name := strings.ToLower(k.name + " " + k.words)
		if strings.HasPrefix(name, query) || strings.Contains(name, " "+query) || strings.Contains(strings.ReplaceAll(name, " ", ""), query) {
			out = append(out, k)
		}
	}
	return out
}

func (u *UI) slashKey(d *doc, chord string) bool {
	s := d.page.slash
	list := s.choices(d.buf)
	if len(list) == 0 {
		d.page.slash = nil
		return false
	}
	switch chord {
	case "down":
		s.sel = (s.sel + 1) % len(list)
	case "up":
		s.sel = (s.sel - 1 + len(list)) % len(list)
	case "enter", "tab":
		d.pickSlash(list[min(s.sel, len(list)-1)])
	case "escape":
		d.page.slash = nil
	case "backspace":
		s.sel = 0
		return false
	default:
		return false
	}
	return true
}

func (d *doc) pickSlash(k pageBlock) {
	d.buf.MoveTo(d.page.slash.at, true)
	d.page.slash = nil
	d.buf.Insert("")
	d.turn(d.rowAt(d.buf.Cur.Line), k)
	d.follow, d.page.goal = true, -1
}
