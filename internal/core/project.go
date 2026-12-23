package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ermos/termide/internal/config"
	"github.com/ermos/termide/internal/term"
)

// ProjectFile configures Termide for the folder that holds it.
const ProjectFile = ".termide.yaml"

const maxProjectFile = 256 << 10

// ProjectTemplate starts a new file.
const ProjectTemplate = `# Termide settings of this project.

# In the command palette (⇧⌘P). place: wall, side, down, float, quick or tab.
commands:
  - name: Tests
    run: echo "replace me with your tests"
    place: wall
    # key: ctrl+cmd+t

# What "Start the project" runs, by name.
# start: [Tests]

# Added to the terminals opened in this folder.
# env:
#   APP_ENV: dev

# Added to the New agent dialog.
# agents:
#   - name: Claude (plan)
#     command: claude --permission-mode plan
`

// ProjectCommand is a command of a project in the palette.
type ProjectCommand struct {
	Name  string `yaml:"name"`
	Run   string `yaml:"run"`
	Place Place  `yaml:"place"`
	Key   string `yaml:"key"`
	CWD   string `yaml:"cwd"` // from the folder of the project
}

type projectAgent struct {
	Name    string `yaml:"name"`
	Command string `yaml:"command"`
}

type projectFile struct {
	Commands []ProjectCommand  `yaml:"commands"`
	Start    []string          `yaml:"start"`
	Env      map[string]string `yaml:"env"`
	Agents   []projectAgent    `yaml:"agents"`
}

// Project is what a folder asks of Termide. It is empty until the user trusts it,
// as a cloned repository could ask for anything.
type Project struct {
	Path     string // of its file
	Dir      string
	Trusted  bool
	Err      error
	Commands []ProjectCommand
	Start    []ProjectCommand
	Env      map[string]string
	Agents   []config.Profile
	sum      string
}

// FindProject reads the settings that apply to a folder: its own, or those of the
// closest folder above. It returns nil if there are none.
func (c *Core) FindProject(dir string) *Project {
	for ; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ProjectFile)
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			return c.readProject(path)
		}
		if dir == c.Home || dir == filepath.Dir(dir) {
			return nil
		}
	}
}

func (c *Core) readProject(path string) *Project {
	p := &Project{Path: path, Dir: filepath.Dir(path)}
	f, err := os.Open(path)
	if err != nil {
		p.Err = err
		return p
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxProjectFile+1))
	if err == nil && len(data) > maxProjectFile {
		err = errors.New("the file is too large")
	}
	if err != nil {
		p.Err = err
		return p
	}
	sum := sha256.Sum256(data)
	p.sum = hex.EncodeToString(sum[:])
	if p.Trusted = c.trusted()[path] == p.sum; !p.Trusted {
		return p
	}
	var y projectFile
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true) // a typo would be silent otherwise
	if err := d.Decode(&y); err != nil && !errors.Is(err, io.EOF) {
		p.Err = err
		return p
	}
	p.Err = p.apply(y)
	return p
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (p *Project) apply(y projectFile) error {
	for i := range y.Commands {
		k := &y.Commands[i]
		if k.Name = strings.TrimSpace(k.Name); k.Name == "" || strings.TrimSpace(k.Run) == "" {
			return fmt.Errorf("command %d needs a name and a run", i+1)
		}
		switch k.Place {
		case "":
			k.Place = OnWall
		case OnWall, Side, SplitD, Floating, Quick, NewTab:
		default:
			return fmt.Errorf("%s: unknown place %q, use wall, side, down, float, quick or tab", k.Name, k.Place)
		}
		if k.Key != "" {
			key, err := Chord(k.Key)
			if err != nil {
				return fmt.Errorf("%s: %w", k.Name, err)
			}
			k.Key = key
		}
		if !filepath.IsAbs(k.CWD) {
			k.CWD = filepath.Join(p.Dir, k.CWD)
		}
	}
	var start []ProjectCommand
	for _, name := range y.Start {
		i := slices.IndexFunc(y.Commands, func(k ProjectCommand) bool { return k.Name == name })
		if i < 0 {
			return fmt.Errorf("start: there is no command %q", name)
		}
		start = append(start, y.Commands[i])
	}
	for k := range y.Env {
		if !envName.MatchString(k) || strings.HasPrefix(k, "TERMIDE_") {
			return fmt.Errorf("env: %q cannot be set", k)
		}
	}
	for _, a := range y.Agents {
		if a.Name == "" || a.Command == "" {
			return errors.New("an agent needs a name and a command")
		}
		p.Agents = append(p.Agents, config.Profile{Name: a.Name, Command: a.Command})
	}
	p.Commands, p.Start, p.Env = y.Commands, start, y.Env
	return nil
}

// Chord checks a shortcut and puts its modifiers in the order of the interface.
func Chord(s string) (string, error) {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(s, " ", "")), "+")
	last := parts[len(parts)-1]
	out, strong := "", false
	mods := parts[:len(parts)-1]
	for _, m := range []string{"ctrl", "alt", "shift", "cmd"} {
		if slices.Contains(mods, m) {
			out += m + "+"
			strong = strong || m == "ctrl" || m == "cmd"
			mods = slices.DeleteFunc(slices.Clone(mods), func(o string) bool { return o == m })
		}
	}
	if last == "" || len(mods) > 0 || !strong {
		return "", fmt.Errorf("%q is not a shortcut, use for example ctrl+cmd+t", s)
	}
	return out + last, nil
}

func (c *Core) trustPath() string { return filepath.Join(c.dataDir, "trusted.json") }

func (c *Core) trusted() map[string]string {
	out := map[string]string{}
	data, _ := os.ReadFile(c.trustPath())
	_ = json.Unmarshal(data, &out)
	if out == nil {
		out = map[string]string{}
	}
	return out
}

// Trust accepts the settings of a project as they were read. Another version of
// the file has to be accepted again.
func (c *Core) Trust(p *Project) error {
	if p.sum == "" {
		return p.Err
	}
	all := c.trusted()
	all[p.Path] = p.sum
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(c.trustPath(), data, 0o600)
}

// projectEnv is what a project adds to the environment of a terminal.
func (c *Core) projectEnv(dir string) map[string]string {
	if p := c.FindProject(dir); p != nil && p.Trusted && p.Err == nil {
		out := map[string]string{}
		for k, v := range p.Env {
			out[k] = os.ExpandEnv(v)
		}
		return out
	}
	return nil
}

// RunNamed runs a command in a window with a name. The same command is not opened
// twice in a tab: it shows if it still runs, and runs again if it is over.
func (c *Core) RunNamed(name, command, cwd string, place Place) *Pane {
	command = strings.TrimSpace(command)
	t := c.Tab()
	if t == nil || command == "" {
		return nil
	}
	ids := t.Panes()
	for _, o := range c.Tabs {
		if o.Annex == t.ID {
			ids = append(ids, o.Panes()...)
		}
	}
	for _, id := range ids {
		p := c.Panes[id]
		if p == nil || p.Name != name || p.Command != command || p.Session == nil {
			continue
		}
		switch {
		case !p.Finished:
		case p.Screen.LastCommand().Running:
			continue // the user runs something else there
		default:
			p.Finished, p.kept = false, false
			p.Session.Write(term.CommandLine(command))
		}
		if o := c.TabOf(id); o.OnWall(id) {
			c.Focus(o.Wall.Pane)
		} else {
			c.Focus(id)
		}
		return p
	}
	p := c.run(command, cwd)
	p.Name = name
	switch place {
	case Side:
		c.tile(t, p.ID, c.tileFocus(t), Row)
		c.Focus(p.ID)
	case SplitD:
		c.tile(t, p.ID, c.tileFocus(t), Col)
		c.Focus(p.ID)
	case Floating, Quick:
		p.Quick = place == Quick
		t.Floats = append(t.Floats, &Float{Pane: p.ID, Rect: t.cascade(floatRect)})
		c.Focus(p.ID)
	case NewTab:
		c.addTab(&Tab{ID: newID(), Root: leaf(p.ID), Focus: p.ID})
	default:
		c.reveal(t, func() {
			to := c.wallOf(t)
			c.toWall(to, p.ID, "")
			if to.Wall.Big = ""; to != t {
				c.Say(name + " runs in the tab next to this one, which is locked")
			}
		})
	}
	c.Redraw()
	return p
}

// Windows describes the terminals of the current tab.
func (c *Core) Windows() []*Pane {
	var out []*Pane
	if t := c.Tab(); t != nil {
		for _, id := range t.Panes() {
			if p := c.Panes[id]; p != nil && p.Kind == Terminal {
				out = append(out, p)
			}
		}
	}
	return out
}
