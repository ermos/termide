// Package git wraps the git command line for the views Termide needs.
package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	// Background refreshes must not take index.lock while an agent uses git.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return stdout.String(), errors.New(msg)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

// Root returns the top level of the repository containing dir, or "".
func Root(dir string) string {
	out, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

type Change struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // M, A, D, R or ?
	Staged    bool   `json:"staged"`
	Partial   bool   `json:"partial"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Conflict  bool   `json:"conflict"`
	Committed bool   `json:"committed"`
}

type Status struct {
	Root    string   `json:"root"`
	Branch  string   `json:"branch"`
	Base    string   `json:"base"` // revision the changes are compared to
	Ahead   int      `json:"ahead"`
	Behind  int      `json:"behind"`
	Changes []Change `json:"changes"`
}

// GetStatus lists changes against HEAD, or against the point where the branch
// left the default branch when sinceBase is set.
func GetStatus(dir string, sinceBase bool) (*Status, error) {
	root := Root(dir)
	if root == "" {
		return nil, nil
	}
	out, err := run(root, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	st := parseStatus(out)
	st.Root, st.Base = root, "HEAD"
	if _, err := run(root, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		st.Base = ""
		return st, nil
	}
	if sinceBase {
		if base := mergeBase(root); base != "" {
			st.Base = base
			if names, err := run(root, "diff", "--name-status", "--no-renames", "-z", base); err == nil {
				st.Changes = mergeCommitted(st.Changes, names)
			}
		}
	}
	if stat, err := run(root, "diff", "--numstat", "--no-renames", "-z", st.Base); err == nil {
		applyNumstat(st.Changes, stat)
	}
	return st, nil
}

func parseStatus(out string) *Status {
	st := &Status{Changes: []Change{}}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		line := fields[i]
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			st.Branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.ab "):
			_, _ = fmt.Sscanf(line, "# branch.ab +%d -%d", &st.Ahead, &st.Behind)
		case strings.HasPrefix(line, "? "):
			st.Changes = append(st.Changes, Change{Path: line[2:], Status: "?"})
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "), strings.HasPrefix(line, "u "):
			count := map[byte]int{'1': 9, '2': 10, 'u': 11}[line[0]]
			p := strings.SplitN(line, " ", count)
			if len(p) < count {
				continue
			}
			x, y := p[1][0], p[1][1]
			c := Change{Path: p[count-1], Staged: x != '.', Partial: x != '.' && y != '.', Conflict: line[0] == 'u'}
			c.Status = string(x)
			if x == '.' {
				c.Status = string(y)
			}
			if line[0] == '2' {
				i++ // the original path is its own field
			}
			st.Changes = append(st.Changes, c)
		}
	}
	return st
}

func mergeCommitted(changes []Change, names string) []Change {
	known := map[string]bool{}
	for _, c := range changes {
		known[c.Path] = true
	}
	f := strings.Split(names, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if !known[f[i+1]] {
			changes = append(changes, Change{Path: f[i+1], Status: f[i][:1], Committed: true})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes
}

func applyNumstat(changes []Change, out string) {
	byPath := map[string]*Change{}
	for i := range changes {
		byPath[changes[i].Path] = &changes[i]
	}
	for _, line := range strings.Split(out, "\x00") {
		p := strings.SplitN(line, "\t", 3)
		if len(p) == 3 && byPath[p[2]] != nil {
			byPath[p[2]].Added, _ = strconv.Atoi(p[0])
			byPath[p[2]].Removed, _ = strconv.Atoi(p[1])
		}
	}
}

// DefaultBranch returns the branch new work is expected to start from, or "".
func defaultBranch(root string) string {
	if out, err := run(root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimSpace(out)
	}
	for _, name := range []string{"main", "master"} {
		if _, err := run(root, "rev-parse", "--verify", "-q", "refs/heads/"+name); err == nil {
			return name
		}
	}
	return ""
}

func mergeBase(root string) string {
	base := defaultBranch(root)
	if base == "" {
		return ""
	}
	out, err := run(root, "merge-base", "HEAD", base)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Show returns a file at a revision. A file that did not exist yet is empty.
func Show(root, rev, path string) string {
	if rev == "" {
		return ""
	}
	out, err := run(root, "show", rev+":"+path)
	if err != nil {
		return ""
	}
	return out
}

func Stage(root string, paths []string) error {
	_, err := run(root, append([]string{"add", "-A", "--"}, paths...)...)
	return err
}

func Unstage(root string, paths []string) error {
	_, err := run(root, append([]string{"reset", "-q", "--"}, paths...)...)
	return err
}

func Commit(root, message string) error {
	_, err := run(root, "commit", "-m", message)
	return err
}

type Worktree struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Main   bool   `json:"main"`
}

func Worktrees(dir string) ([]Worktree, error) {
	out, err := run(dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	list := []Worktree{}
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		var w Worktree
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "worktree "); ok {
				w.Path = v
			}
			if v, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
				w.Branch = v
			}
		}
		if w.Path != "" {
			w.Main = len(list) == 0
			list = append(list, w)
		}
	}
	return list, nil
}

var unsafeChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// AddWorktree checks out a new branch in its own directory below base.
func AddWorktree(dir, base, branch string) (string, error) {
	list, err := Worktrees(dir)
	if err != nil {
		return "", err
	}
	if _, err := run(dir, "check-ref-format", "--branch", branch); err != nil {
		return "", fmt.Errorf("%q is not a valid branch name", branch)
	}
	repo := filepath.Base(list[0].Path)
	path := filepath.Join(base, repo, unsafeChars.ReplaceAllString(branch, "-"))
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	_, err = run(dir, "worktree", "add", "-b", branch, path)
	return path, err
}

// RemoveWorktree deletes a worktree but keeps its branch. Without force git
// refuses when the worktree has uncommitted work.
func RemoveWorktree(dir, path string, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	list, err := Worktrees(dir)
	if err != nil {
		return err
	}
	_, err = run(list[0].Path, append(args, path)...)
	return err
}
