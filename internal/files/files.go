// Package files gives the editor access to the file system.
package files

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxFileSize  = 8 << 20
	maxListed    = 50_000
	maxMatches   = 500
	maxMatchText = 300
)

// ErrConflict means the file changed on disk after the editor loaded it.
var ErrConflict = errors.New("conflict: the file changed on disk")

type Entry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

func List(dir string) ([]Entry, error) {
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, it := range items {
		if it.Name() == ".git" || it.Name() == ".DS_Store" {
			continue
		}
		p := filepath.Join(dir, it.Name())
		isDir := it.IsDir()
		if it.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(p); err == nil {
				isDir = info.IsDir()
			}
		}
		out = append(out, Entry{Name: it.Name(), Path: p, Dir: isDir})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Version string `json:"version"`
	Exists  bool   `json:"exists"`
}

func version(info fs.FileInfo) string {
	return strconv.FormatInt(info.ModTime().UnixNano(), 36) + "-" + strconv.FormatInt(info.Size(), 36)
}

// Read loads a text file. A missing file is reported through Exists so that
// diffs can show deletions.
func Read(path string) (*File, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &File{Path: path}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > maxFileSize {
		return nil, fmt.Errorf("file is too large (%d MB)", info.Size()>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, errors.New("binary file")
	}
	return &File{Path: path, Content: string(data), Version: version(info), Exists: true}, nil
}

// Write saves content if the file is still at the given version. An empty
// version overwrites unconditionally.
func Write(path, content, expected string) (string, error) {
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		if expected != "" && version(info) != expected {
			return "", ErrConflict
		}
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return version(info), nil
}

func Create(path string, dir bool) error {
	if dir {
		return os.Mkdir(path, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

func Rename(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s already exists", filepath.Base(to))
	}
	return os.Rename(from, to)
}

// Trash moves a file to the user's trash instead of deleting it.
func Trash(path string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	dst := filepath.Join(home, ".Trash", name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
			return os.Rename(path, dst)
		} else if err != nil {
			return err
		}
		dst = filepath.Join(home, ".Trash", fmt.Sprintf("%s %d", name, i))
	}
}

// All lists the files of a project relative to root, honouring .gitignore.
func All(root string) []string {
	out, err := exec.Command("git", "-C", root, "ls-files", "-co", "--exclude-standard", "-z").Output()
	if err == nil {
		list := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
		return list[:min(len(list), maxListed)]
	}
	list := []string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "Library") {
			return fs.SkipDir
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(root, p)
			list = append(list, rel)
		}
		if len(list) >= maxListed {
			return fs.SkipAll
		}
		return nil
	})
	return list
}

type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Search greps a project for a fixed string, ignoring case unless the query
// contains an upper case letter.
func Search(root, query string) ([]Match, error) {
	if strings.TrimSpace(query) == "" {
		return []Match{}, nil
	}
	args := []string{"-C", root, "grep", "-n", "-I", "-F", "-z", "--untracked", "--max-count=50"}
	if exec.Command("git", "-C", root, "rev-parse").Run() != nil {
		args = []string{"-C", root, "grep", "-n", "-I", "-F", "-z", "--no-index", "--exclude-standard", "--max-count=50"}
	}
	if strings.ToLower(query) == query {
		args = append(args, "-i")
	}
	out, err := exec.Command("git", append(args, "-e", query, "--", ".")...).Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, err
	}
	return parseGrep(string(out)), nil
}

func parseGrep(out string) []Match {
	list := []Match{}
	for _, line := range strings.Split(out, "\n") {
		p := strings.SplitN(line, "\x00", 3)
		if len(p) < 3 {
			continue
		}
		n, _ := strconv.Atoi(p[1])
		text := strings.TrimSpace(p[2])
		if len(text) > maxMatchText {
			text = strings.ToValidUTF8(text[:maxMatchText], "")
		}
		list = append(list, Match{Path: p[0], Line: n, Text: text})
		if len(list) == maxMatches {
			break
		}
	}
	return list
}
