package ui

import (
	"path/filepath"
	"strings"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/edit"
	"github.com/ermos/termide/internal/git"
)

// Kinds of rows that only a commit has.
const (
	rowText = '#' // its message
	rowFile = 'f' // the name of a file
	rowGap  = '~' // lines left out
)

// maxCommitRows keeps the commit of a whole vendor folder usable.
const maxCommitRows = 20_000

func (u *UI) openCommit(root, hash string) {
	u.input = nil
	u.core.OpenFile(u.core.Tab(), core.File{Path: filepath.Join(root, hash[:min(len(hash), 8)]), Root: root, Rev: hash})
}

func (u *UI) loadCommit(f core.File, v *diffView) {
	t := u.t
	u.async(func() func() {
		c, err := git.ReadCommit(f.Root, f.Rev)
		if err != nil {
			return func() { v.err, v.loaded = err.Error(), true }
		}
		rows, colors, digits := commitRows(c, t)
		return func() {
			v.rows, v.colors, v.digits, v.loaded, v.err = rows, colors, digits, true, ""
			v.fold()
		}
	})
}

func commitRows(c *git.Patch, t *theme) (rows []edit.Row, colors [][]span, digits int) {
	add := func(kind byte, text string) {
		rows, colors = append(rows, edit.Row{Kind: kind, Text: text}), append(colors, nil)
	}
	for line := range strings.SplitSeq(c.Message, "\n") {
		add(rowText, line)
	}
	add(rowText, "")
	add(rowText, c.Hash+" by "+c.Author+", "+c.Date)
	add(rowText, "")
	largest := 0
	for i, f := range c.Files {
		if len(rows) > maxCommitRows {
			add(rowText, "")
			add(rowText, count(len(c.Files)-i, "more file")+" not shown")
			break
		}
		add(rowFile, f.Path)
		if f.Status != "" {
			rows[len(rows)-1].Text += "  " + f.Status
		}
		for j, h := range f.Hunks {
			if j > 0 {
				add(rowGap, "")
			}
			// Each side is colored on its own, since a removed line can open a
			// string that the new code never closes.
			var before, after strings.Builder
			for _, r := range h {
				if r.Kind != '+' {
					before.WriteString(r.Text + "\n")
				}
				if r.Kind != '-' {
					after.WriteString(r.Text + "\n")
				}
				largest = max(largest, r.Old, r.New)
			}
			old, now := highlight(f.Path, before.String(), t), highlight(f.Path, after.String(), t)
			m, n := 0, 0
			for _, r := range h {
				var c []span
				if r.Kind == '-' && m < len(old) {
					c = old[m]
				} else if r.Kind != '-' && n < len(now) {
					c = now[n]
				}
				if r.Kind != '+' {
					m++
				}
				if r.Kind != '-' {
					n++
				}
				rows, colors = append(rows, r), append(colors, c)
			}
		}
	}
	return rows, colors, len(itoa(largest))
}

// commitRow draws the rows that only a commit has.
func (u *UI) commitRow(v *diffView, i int, r rect, x int) bool {
	row, y := v.rows[i], r.Min.Y+r.Dy()/2
	left := r.Min.X + u.dp(14)
	switch row.Kind {
	case rowText:
		f, c := sans, u.t.dim
		if i == 0 {
			f, c = sansBold, u.t.text
		}
		u.str(left, y, row.Text, 13, f, c, r.Max.X-left-u.dp(14))
	case rowFile:
		u.fill(r, u.t.raised)
		u.str(left, y, row.Text, 12.5, sansBold, u.t.text, r.Max.X-left-u.dp(14))
	case rowGap:
		u.fill(r, u.t.panel)
		u.str(x, y, "…", 11.5, sans, u.t.faint, 0)
	default:
		return false
	}
	if i >= v.from && i <= v.to {
		u.fill(r, alpha(u.t.selection, 0.5))
	}
	return true
}

// fileAt returns the file that a row of a commit belongs to, or "".
func (v *diffView) fileAt(f core.File, i int) string {
	for ; i >= 0; i-- {
		if v.rows[i].Kind == rowFile {
			name, _, _ := strings.Cut(v.rows[i].Text, "  ")
			return filepath.Join(f.Root, name)
		}
	}
	return ""
}

// within keeps the selected lines of the first selected file and returns it.
func (v *diffView) within(f core.File) string {
	for v.from < v.to && v.rows[v.from].Old+v.rows[v.from].New == 0 {
		v.from++
	}
	if v.rows[v.from].Old+v.rows[v.from].New == 0 {
		return ""
	}
	for i := v.from; i <= v.to; i++ {
		if v.rows[i].Kind == rowFile {
			v.to = i - 1
		}
	}
	return v.fileAt(f, v.from)
}

func (u *UI) commitMenu(p *core.Pane, f core.File, v *diffView, row int) {
	items := []menuItem{{"Comment for the agent…", func() { u.comment(p) }}}
	if path := v.fileAt(f, row); path != "" {
		line := v.rows[row].New
		items = append(items, menuItem{"Open the file", func() { u.openFile(path, line) }})
	}
	items = append(items, menuItem{"Copy the hash", func() { u.copy(f.Rev) }})
	if web := u.webURL(f.Root); web != "" {
		items = append(items, menuItem{"Open the commit on the web", func() { openExternal(git.CommitURL(web, f.Rev)) }})
	}
	u.menu(items)
}
