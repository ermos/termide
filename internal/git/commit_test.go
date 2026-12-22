package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadCommit(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a file.txt", "one\n-- two\n++ three\n")
	write(t, dir, "é b/x.txt", "n") // no newline at the end
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	commit(t, dir)
	write(t, dir, "a file.txt", "one\n") // removes lines that look like headers
	if _, err := run(dir, "mv", "é b/x.txt", "moved.txt"); err != nil {
		t.Fatal(err)
	}
	commit(t, dir)

	read := func(rev string) map[string]FilePatch {
		root, full := FindCommit(dir, rev)
		if root != dir || len(full) != 40 {
			t.Fatalf("found %q %q", root, full)
		}
		p, err := ReadCommit(root, full)
		if err != nil || p.Message != "wip" || p.Author != "t" {
			t.Fatalf("%+v %v", p, err)
		}
		files := map[string]FilePatch{}
		for _, f := range p.Files {
			files[f.Path] = f
		}
		return files
	}
	got := read("HEAD~1")
	if len(got) != 3 || got["é b/x.txt"].Status != "new" || got["é b/x.txt"].Added != 1 || got["gone.txt"].Status != "deleted" {
		t.Errorf("unexpected files %+v", got)
	}
	if rows := got["a file.txt"].Hunks[0]; len(rows) != 3 || rows[2].Kind != '+' || rows[2].New != 3 || rows[2].Text != "++ three" {
		t.Errorf("unexpected rows %+v", rows)
	}
	got = read("HEAD")
	if len(got) != 2 || got["a file.txt"].Removed != 2 || got["moved.txt"].Status != "renamed" {
		t.Errorf("unexpected files %+v", got)
	}
	if got := read("HEAD~2"); len(got) != 2 {
		t.Errorf("the first commit has %+v", got)
	}
	if _, full := FindCommit(dir, "deadbeef"); full != "" {
		t.Errorf("found %q", full)
	}
}

func TestWebLinks(t *testing.T) {
	alias := func(h string) string {
		if h == "github-work" {
			return "github.com"
		}
		return h
	}
	for remote, want := range map[string]string{
		"git@github.com:ermos/termide.git":            "https://github.com/ermos/termide",
		"git@github-work:ermos/termide.git":           "https://github.com/ermos/termide",
		"ssh://git@gitlab.example.com:2222/a/b/c.git": "https://gitlab.example.com/a/b/c",
		"https://user:secret@github.com/ermos/x/":     "https://github.com/ermos/x",
		"http://localhost:3000/a/b":                   "http://localhost:3000/a/b",
		"/srv/git/x.git":                              "",
		"../x":                                        "",
	} {
		if got := webURL(remote, alias); got != want {
			t.Errorf("%s gives %q", remote, got)
		}
	}
	for _, c := range [][5]string{
		{"https://github.com/a/b", "", "#", "12", "https://github.com/a/b/issues/12"},
		{"https://github.com/a/b", "c/d", "#", "12", "https://github.com/c/d/issues/12"},
		{"https://github.com/a/b", "", "!", "12", ""},
		{"https://gitlab.com/a/b", "", "!", "12", "https://gitlab.com/a/b/-/merge_requests/12"},
	} {
		if got := IssueURL(c[0], c[1], c[2], c[3]); got != c[4] {
			t.Errorf("%v gives %q", c, got)
		}
	}
}
