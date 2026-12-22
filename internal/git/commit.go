package git

import (
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/ermos/termide/internal/edit"
)

// Patch is what a commit changed.
type Patch struct {
	Hash, Author, Date, Message string
	Files                       []FilePatch
}

type FilePatch struct {
	Path           string
	Status         string // new, deleted, renamed, binary or ""
	Added, Removed int
	Hunks          [][]edit.Row
}

// FindCommit returns the full hash of a commit of the repository containing dir,
// with its root, or empty strings.
func FindCommit(dir, hash string) (root, full string) {
	if root = Root(dir); root == "" {
		return "", ""
	}
	out, err := run(root, "rev-parse", "--verify", "-q", hash+"^{commit}")
	if err != nil {
		return "", ""
	}
	return root, strings.TrimSpace(out)
}

// ReadCommit compares a commit with its first parent.
func ReadCommit(root, hash string) (*Patch, error) {
	head, err := run(root, "show", "-s", "--no-show-signature", "--format=%h%x00%an%x00%ad%x00%B", "--date=format:%d %b %Y, %H:%M", hash)
	if err != nil {
		return nil, err
	}
	out, err := run(root, "-c", "core.quotePath=false", "show", "--no-show-signature", "--format=", "--patch", "-m", "--first-parent",
		"-M", "-U4", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", hash)
	if err != nil {
		return nil, err
	}
	f := append(strings.SplitN(head, "\x00", 4), "", "", "", "")
	return &Patch{Hash: f[0], Author: f[1], Date: f[2], Message: strings.TrimSpace(f[3]), Files: parsePatch(out)}, nil
}

var hunk = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parsePatch(out string) []FilePatch {
	var files []FilePatch
	var f *FilePatch
	var before, after, oldLeft, newLeft int
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if f != nil && oldLeft+newLeft > 0 { // inside a hunk, whatever the line looks like
			if line == "" {
				line = " "
			}
			row := edit.Row{Kind: line[0], Text: strings.TrimSuffix(line[1:], "\r")}
			if row.Kind == '\\' {
				continue // no newline at the end of the file
			}
			if row.Kind != '+' {
				row.Old = before
				before, oldLeft = before+1, oldLeft-1
			}
			if row.Kind != '-' {
				row.New = after
				after, newLeft = after+1, newLeft-1
			}
			switch row.Kind {
			case '+':
				f.Added++
			case '-':
				f.Removed++
			}
			last := len(f.Hunks) - 1
			f.Hunks[last] = append(f.Hunks[last], row)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "diff --git "); ok {
			files = append(files, FilePatch{Path: unquote(rest[strings.LastIndex(rest, "b/")+2:])})
			f = &files[len(files)-1]
			// Both names are the same without a rename, even with " b/" in them.
			if n := len(rest) / 2; len(rest)%2 == 1 && strings.HasPrefix(rest, "a/") && rest[2:n] == rest[min(n+3, len(rest)):] {
				f.Path = rest[2:n]
			}
			continue
		}
		if f == nil {
			continue
		}
		if m := hunk.FindStringSubmatch(line); m != nil {
			num := func(s string) int {
				if s == "" {
					return 1
				}
				n, _ := strconv.Atoi(s)
				return n
			}
			before, oldLeft, after, newLeft = num(m[1]), num(m[2]), num(m[3]), num(m[4])
			f.Hunks = append(f.Hunks, nil)
			continue
		}
		switch {
		case strings.HasPrefix(line, "new file"):
			f.Status = "new"
		case strings.HasPrefix(line, "deleted file"):
			f.Status = "deleted"
		case strings.HasPrefix(line, "rename to "):
			f.Path, f.Status = unquote(line[len("rename to "):]), "renamed"
		case strings.HasPrefix(line, "Binary files "):
			f.Status = "binary"
		}
	}
	return files
}

func unquote(s string) string {
	if strings.HasSuffix(s, `"`) {
		if v, err := strconv.Unquote(`"` + strings.Trim(s, `"`) + `"`); err == nil {
			return v
		}
	}
	return s
}

// WebURL returns the page of the repository containing dir, or "".
func WebURL(dir string) string {
	out, err := run(dir, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return webURL(strings.TrimSpace(out), sshHost)
}

var scpLike = regexp.MustCompile(`^(?:[\w.-]+@)?([\w.-]+):([^/].*)$`)

func webURL(remote string, resolve func(string) string) string {
	scheme, host, path := "https", "", ""
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		host, path = u.Hostname(), u.Path
		switch u.Scheme {
		case "http", "https":
			scheme, host = u.Scheme, u.Host
		case "ssh":
			host = resolve(host)
		}
	} else if m := scpLike.FindStringSubmatch(remote); m != nil {
		host, path = resolve(m[1]), m[2]
	}
	if path = strings.TrimSuffix(strings.Trim(path, "/"), ".git"); host == "" || path == "" {
		return ""
	}
	return scheme + "://" + host + "/" + path
}

// sshHost follows an alias of the SSH configuration, common with two accounts.
func sshHost(host string) string {
	if strings.Contains(host, ".") || strings.HasPrefix(host, "-") {
		return host
	}
	out, _ := exec.Command("ssh", "-G", host).Output()
	for line := range strings.Lines(string(out)) {
		if v, ok := strings.CutPrefix(line, "hostname "); ok {
			return strings.TrimSpace(v)
		}
	}
	return host
}

// IssueURL returns the page of an issue or a pull request ("#") or of a GitLab
// merge request ("!"). repo is "owner/name", or "" for the repository of web.
func IssueURL(web, repo, mark, number string) string {
	u, err := url.Parse(web)
	if err != nil || u.Host == "" {
		return ""
	}
	if repo != "" {
		u.Path = "/" + repo
	}
	gitlab := strings.Contains(u.Host, "gitlab")
	switch {
	case mark == "!" && !gitlab:
		return ""
	case mark == "!":
		u.Path += "/-/merge_requests/"
	case gitlab:
		u.Path += "/-/issues/"
	case strings.Contains(u.Host, "bitbucket"):
		u.Path += "/pull-requests/"
	default:
		u.Path += "/issues/" // GitHub goes to the pull request if it is one
	}
	return u.String() + number
}

// CommitURL returns the page of a commit.
func CommitURL(web, hash string) string {
	switch {
	case strings.Contains(web, "gitlab"):
		return web + "/-/commit/" + hash
	case strings.Contains(web, "bitbucket"):
		return web + "/commits/" + hash
	}
	return web + "/commit/" + hash
}
