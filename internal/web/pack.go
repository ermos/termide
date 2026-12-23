package web

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// ManifestFile makes a folder of web files a plugin.
	ManifestFile = "plugin.json"
	// PackExt is the extension of a plugin in a single file, which is a zip.
	PackExt = ".termide"

	maxFile = 64 << 20  // of a plugin
	maxPack = 256 << 20 // all together
)

// Permissions that a plugin can ask for, and what they allow.
var Permissions = map[string]string{
	"windows": "read your terminals and open files in the editor",
	"run":     "run commands and type in your terminals",
	"network": "use the network",
}

// Manifest describes a plugin made of web files.
type Manifest struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Entry       string   `json:"entry,omitempty"` // index.html if empty
	Key         string   `json:"key,omitempty"`
	Place       string   `json:"place,omitempty"` // float (default), side, down or tab
	Width       int      `json:"width,omitempty"`
	Height      int      `json:"height,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
}

// Can tells whether the plugin asked for a permission.
func (m Manifest) Can(permission string) bool { return slices.Contains(m.Permissions, permission) }

// Asks tells in a sentence what the plugin can do, or is empty.
func (m Manifest) Asks() string {
	var list []string
	for _, p := range []string{"run", "windows", "network"} {
		if m.Can(p) {
			list = append(list, Permissions[p])
		}
	}
	if n := len(list); n > 1 {
		return "It can " + strings.Join(list[:n-1], ", ") + " and " + list[n-1] + "."
	} else if n == 1 {
		return "It can " + list[0] + "."
	}
	return ""
}

// Pack is a plugin made of web files, in a folder or in a file.
type Pack struct {
	Manifest
	Path  string
	Files fs.FS
	close func() error
}

var notID = regexp.MustCompile(`[^a-z0-9]+`)

// ID names the plugin in addresses and files.
func (m Manifest) ID() string {
	return strings.Trim(notID.ReplaceAllString(strings.ToLower(m.Name), "-"), "-")
}

// Origin is where its pages seem to be. It never changes, so that what they store
// stays, and nothing is asked to the network for it.
func (p *Pack) Origin() string { return "https://" + p.ID() + ".plugin.termide" }

// URL is the address of its first page.
func (p *Pack) URL() string { return p.Origin() + "/" + p.Entry }

// Close frees the file of the plugin.
func (p *Pack) Close() {
	if p.close != nil {
		_ = p.close()
	}
}

// IsPack tells whether a path looks like a plugin made of web files.
func IsPack(name string) bool {
	info, err := os.Stat(name)
	if err != nil {
		return false
	}
	if info.IsDir() {
		_, err = os.Stat(filepath.Join(name, ManifestFile))
		return err == nil
	}
	return filepath.Ext(name) == PackExt && filepath.Base(name) != PackExt
}

// OpenPack reads a plugin from its folder or its file.
func OpenPack(name string) (*Pack, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	p := &Pack{Path: name}
	if info.IsDir() {
		root, err := os.OpenRoot(name) // links do not lead out of it
		if err != nil {
			return nil, err
		}
		p.Files, p.close = root.FS(), root.Close
	} else {
		z, err := zip.OpenReader(name)
		if err != nil {
			return nil, err
		}
		p.Files, p.close = z, z.Close
	}
	if err := p.read(); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// PackName returns the name of the plugin in a folder, or nothing if there is none.
func PackName(dir string) string {
	p, err := OpenPack(dir)
	if err != nil {
		return ""
	}
	defer p.Close()
	return p.Name
}

func (p *Pack) read() error {
	data, err := readFile(p.Files, ManifestFile)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("there is no %s in %s", ManifestFile, filepath.Base(p.Path))
	} else if err != nil {
		return err
	}
	m := &p.Manifest
	if err := json.Unmarshal(data, m); err != nil {
		return fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if m.Entry == "" {
		m.Entry = "index.html"
	}
	if m.Place == "" {
		m.Place = "float"
	}
	switch {
	case m.ID() == "":
		return errors.New(ManifestFile + " needs a name with letters or digits")
	case !slices.Contains([]string{"float", "side", "down", "tab"}, m.Place):
		return fmt.Errorf("unknown place %q in %s, use float, side, down or tab", m.Place, ManifestFile)
	case !fs.ValidPath(m.Entry):
		return fmt.Errorf("the entry %q is not a path inside the plugin", m.Entry)
	}
	for _, w := range m.Permissions {
		if Permissions[w] == "" {
			return fmt.Errorf("unknown permission %q in %s, use windows, run or network", w, ManifestFile)
		}
	}
	if _, err := fs.Stat(p.Files, m.Entry); err != nil {
		return fmt.Errorf("the entry %s is missing", m.Entry)
	}
	return nil
}

func readFile(files fs.FS, name string) ([]byte, error) {
	f, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || info.IsDir() {
		return nil, errors.Join(err, fmt.Errorf("%s is not a file", name))
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if len(data) > maxFile {
		return nil, fmt.Errorf("%s is too large", name)
	}
	return data, err
}

// hidden tells whether a path has a part that starts with a dot, such as .git or
// .env, which nobody means to show.
func hidden(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") && part != "." && part != ".well-known" {
			return true
		}
	}
	return false
}

// Build puts the plugin of a folder in a file, in the folder out, and returns its
// path. Hidden files and other plugins are left out.
func Build(dir, out string) (string, error) {
	p, err := OpenPack(dir)
	if err != nil {
		return "", err
	}
	defer p.Close()
	name := filepath.Join(out, p.ID()+PackExt)
	tmp, err := os.CreateTemp(out, "."+p.ID()+"-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	z := zip.NewWriter(tmp)
	total := 0
	err = fs.WalkDir(p.Files, ".", func(file string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case hidden(file):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir() || path.Ext(file) == PackExt:
			return nil
		}
		data, err := readFile(p.Files, file)
		if err != nil {
			return err
		}
		if total += len(data); total > maxPack {
			return errors.New("the files of this plugin are too large")
		}
		w, err := z.Create(file)
		if err == nil {
			_, err = w.Write(data)
		}
		return err
	})
	if err = errors.Join(err, z.Close(), tmp.Chmod(0o644), tmp.Close()); err != nil {
		return "", err
	}
	return name, os.Rename(tmp.Name(), name)
}

// Install puts a plugin, from its folder or its file, in the folder of plugins.
func Install(from, dir string) error {
	if info, err := os.Stat(from); err != nil {
		return err
	} else if info.IsDir() {
		_, err := Build(from, dir)
		return err
	}
	p, err := OpenPack(from)
	if err != nil {
		return err
	}
	name := filepath.Join(dir, p.ID()+PackExt)
	p.Close()
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if len(data) > maxPack {
		return errors.New("this plugin is too large")
	}
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// Create starts a plugin in a new folder.
func Create(dir string, m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return errors.Join(
		os.WriteFile(filepath.Join(dir, ManifestFile), append(data, '\n'), 0o644),
		os.WriteFile(filepath.Join(dir, "index.html"), []byte(firstPage), 0o644),
	)
}

const firstPage = `<!doctype html>
<!-- Loaded again each time you save it. Everything it can do:
     https://github.com/ermos/termide/blob/main/docs/plugins.md -->
<meta charset="utf-8">
<style>
  /* The colors of the theme are in --termide-background, --termide-text… */
  body { margin: 0; padding: 24px; background: var(--termide-background); color: var(--termide-text); font: 14px system-ui }
  button { padding: 6px 12px; border: 0; border-radius: 6px; background: var(--termide-accent); color: var(--termide-on-accent); font: inherit }
</style>
<p>This plugin is a web page.</p>
<button>Say hello</button>
<script>
  document.querySelector("button").onclick = () => termide.say("hello");
</script>
`
