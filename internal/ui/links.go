package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/git"
	"github.com/ermos/termide/internal/vt"
)

// link is something to open with a click: a path, a URL or a commit.
type link struct {
	line, from, to int
	target         string
	row            int    // line number in the file
	root           string // repository of the commit in target
}

var (
	urlPattern    = regexp.MustCompile(`https?://[^\s"'<>\x60│]+`)
	localPattern  = regexp.MustCompile(`\b(?:localhost|127\.0\.0\.1|0\.0\.0\.0):\d{2,5}\b(?:/[^\s"'<>\x60│]*)?`)
	pathPattern   = regexp.MustCompile(`(~/|\.{1,2}/|/)?[\w@.+-]+(/[\w@.+-]+)*(:\d+)?`)
	commitPattern = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	issuePattern  = regexp.MustCompile(`([\w.-]+/[\w.-]+)?([#!])(\d{1,5})\b`)
)

// lookup is the answer of a command that is too slow to run on every move.
type lookup struct {
	value string
	at    time.Time
}

// lookup remembers what is found. What is not may exist later.
func (u *UI) lookup(key string, find func() string) string {
	l, ok := u.known[key]
	if !ok || l.value == "" && time.Since(l.at) > 5*time.Second {
		l = lookup{find(), time.Now()}
		u.known[key] = l
	}
	return l.value
}

func (u *UI) webURL(dir string) string {
	return u.lookup("web\x00"+dir, func() string { return git.WebURL(dir) })
}

func (u *UI) linkAt(p *core.Pane, at vt.Pos) link {
	if uri := p.Screen.Link(at); uri != "" {
		return link{line: at.Y, from: at.X, to: at.X + 1, target: uri}
	}
	text, ok := p.Screen.LineText(at.Y)
	if !ok {
		return link{}
	}
	cols := func(bytes int) int { r := []rune(text[:bytes]); return column(r, len(r)) }
	// match returns what a pattern finds under the pointer.
	match := func(re *regexp.Regexp) (m []int, l link) {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			if from, to := cols(m[0]), cols(m[1]); at.X >= from && at.X < to {
				return m, link{line: at.Y, from: from, to: to}
			}
		}
		return nil, link{}
	}
	for _, re := range []*regexp.Regexp{urlPattern, localPattern} {
		if m, l := match(re); m != nil {
			target := strings.TrimRight(text[m[0]:m[1]], ".,;:)]}")
			if l.to = cols(m[0] + len(target)); at.X >= l.to {
				return link{}
			}
			if re == localPattern {
				target = "http://" + strings.Replace(target, "0.0.0.0", "localhost", 1)
			}
			l.target = target
			return l
		}
	}
	if m, l := match(pathPattern); m != nil {
		path := text[m[0]:m[1]]
		if i := strings.LastIndexByte(path, ':'); i > 0 {
			l.row, _ = strconv.Atoi(path[i+1:])
			path = path[:i]
		}
		if rest, ok := strings.CutPrefix(path, "~/"); ok {
			path = filepath.Join(u.core.Home, rest)
		} else if !filepath.IsAbs(path) {
			path = filepath.Join(p.CWD, path)
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			l.target = path
			return l
		}
	}
	if m, l := match(commitPattern); m != nil {
		hash := text[m[0]:m[1]]
		found := u.lookup("commit\x00"+p.CWD+"\x00"+hash, func() string {
			if root, full := git.FindCommit(p.CWD, hash); full != "" {
				return root + "\x00" + full
			}
			return ""
		})
		if found != "" {
			l.root, l.target, _ = strings.Cut(found, "\x00")
			return l
		}
	}
	if m, l := match(issuePattern); m != nil && (m[0] == 0 || !strings.ContainsRune("/&#", rune(text[m[0]-1])) && !isLetter(text[m[0]-1])) {
		repo := ""
		if m[2] >= 0 {
			repo = text[m[2]:m[3]]
		}
		if l.target = git.IssueURL(u.webURL(p.CWD), repo, text[m[4]:m[5]], text[m[6]:m[7]]); l.target != "" {
			return l
		}
	}
	return link{}
}

func (u *UI) follow(l link) {
	switch {
	case l.root != "":
		u.openCommit(l.root, l.target)
	case filepath.IsAbs(l.target):
		u.openFile(l.target, l.row)
	// A program decides what a link points to, so only the web is allowed.
	case strings.HasPrefix(l.target, "http://"), strings.HasPrefix(l.target, "https://"):
		openExternal(l.target)
	default:
		u.say("This link is not a web address: " + l.target)
	}
}
