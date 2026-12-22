package git

import (
	"os"
	"path/filepath"
	"testing"
)

func repo(t *testing.T) string {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"config", "user.email", "t@example.com"},
		{"config", "user.name", "t"}, {"config", "commit.gpgsign", "false"},
	} {
		if _, err := run(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, "a file.txt", "one\n")
	write(t, dir, "gone.txt", "x\n")
	commit(t, dir)
	return dir
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, dir string) {
	t.Helper()
	if err := Stage(dir, []string{"."}); err != nil {
		t.Fatal(err)
	}
	if err := Commit(dir, "wip"); err != nil {
		t.Fatal(err)
	}
}

func TestStatus(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a file.txt", "one\ntwo\n")
	write(t, dir, "new.txt", "n\n")
	if _, err := run(dir, "mv", "gone.txt", "moved.txt"); err != nil {
		t.Fatal(err)
	}
	st, err := GetStatus(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Change{}
	for _, c := range st.Changes {
		got[c.Path] = c
	}
	if len(got) != 3 || got["a file.txt"].Added != 1 || got["a file.txt"].Staged ||
		got["new.txt"].Status != "?" || got["moved.txt"].Status != "R" || !got["moved.txt"].Staged {
		t.Fatalf("unexpected changes %+v", st.Changes)
	}
}

func TestWorktreeFlow(t *testing.T) {
	dir := repo(t)
	path, err := AddWorktree(dir, t.TempDir(), "feat/x")
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, "work.txt", "a\nb\n")
	commit(t, path)

	if st, _ := GetStatus(path, false); len(st.Changes) != 0 || st.Branch != "feat/x" {
		t.Fatalf("unexpected status %+v", st)
	}
	st, err := GetStatus(path, true)
	if err != nil || len(st.Changes) != 1 || !st.Changes[0].Committed || st.Changes[0].Added != 2 {
		t.Fatalf("committed work is not listed: %+v %v", st, err)
	}

	write(t, path, "dirty.txt", "d\n")
	if RemoveWorktree(path, path, false) == nil {
		t.Fatal("a dirty worktree was removed without force")
	}
	if err := RemoveWorktree(path, path, true); err != nil {
		t.Fatal(err)
	}
	if list, _ := Worktrees(dir); len(list) != 1 || !list[0].Main {
		t.Fatalf("unexpected worktrees %+v", list)
	}
}
