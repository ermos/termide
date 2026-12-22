// Package config loads the user's settings and the saved window layout.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Profile is a way to start an agent, for example one Claude account.
type Profile struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

type Config struct {
	Theme         string    `json:"theme"` // dark or light
	FontFamily    string    `json:"fontFamily"`
	FontSize      int       `json:"fontSize"`
	Scrollback    int       `json:"scrollback"`
	Shell         string    `json:"shell"`
	OptionAsMeta  bool      `json:"optionAsMeta"`
	Notifications bool      `json:"notifications"`
	ResumeAgents  bool      `json:"resumeAgents"`  // press Enter on restored resume commands
	RestoreOutput bool      `json:"restoreOutput"` // keep the text of terminals on disk
	WebImages     bool      `json:"webImages"`     // load the images of the web in Markdown files
	Agents        []Profile `json:"agents"`
}

type Store struct{ Dir string }

func (s Store) Path() string       { return filepath.Join(s.Dir, "config.json") }
func (s Store) NotesDir() string   { return filepath.Join(s.Dir, "notes") }
func (s Store) ImagesDir() string  { return filepath.Join(s.Dir, "images") }
func (s Store) PluginsDir() string { return filepath.Join(s.Dir, "plugins") }
func (s Store) statePath() string  { return filepath.Join(s.Dir, "state.json") }

func Default(home string) Config {
	return Config{
		Theme: "dark", FontFamily: "Menlo", FontSize: 13, Scrollback: 10_000,
		Notifications: true, RestoreOutput: true, WebImages: true, Agents: discover(home),
	}
}

// TerminalColors returns the default text and background colors of the theme.
func (c Config) TerminalColors() (fg, bg [3]uint8) {
	if c.Theme == "light" {
		return [3]uint8{0x26, 0x34, 0x3a}, [3]uint8{0xfb, 0xfc, 0xfc}
	}
	return [3]uint8{0xd3, 0xdb, 0xde}, [3]uint8{0x0e, 0x12, 0x14}
}

// discover offers one Claude profile per configuration directory, since
// ~/.claude-<name> is the usual way to keep several accounts apart.
func discover(home string) []Profile {
	list := []Profile{{Name: "Claude", Command: "claude"}}
	dirs, _ := filepath.Glob(filepath.Join(home, ".claude-*"))
	sort.Strings(dirs)
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "projects")); err == nil {
			name := strings.TrimPrefix(filepath.Base(d), ".claude-")
			list = append(list, Profile{
				Name:    "Claude (" + name + ")",
				Command: "CLAUDE_CONFIG_DIR=~/" + filepath.Base(d) + " claude",
			})
		}
	}
	return list
}

// Load reads the configuration, creating it on first start.
func (s Store) Load(home string) (Config, error) {
	c := Default(home)
	data, err := os.ReadFile(s.Path())
	if errors.Is(err, fs.ErrNotExist) {
		out, _ := json.MarshalIndent(c, "", "  ")
		return c, writeAtomic(s.Path(), append(out, '\n'))
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return Default(home), err
	}
	c.FontSize = min(max(c.FontSize, 8), 40)
	return c, nil
}

func (s Store) LoadState() string {
	data, _ := os.ReadFile(s.statePath())
	return string(data)
}

func (s Store) SaveState(state string) error { return writeAtomic(s.statePath(), []byte(state)) }

func (s Store) outputDir() string { return filepath.Join(s.Dir, "output") }

// SaveOutput keeps the text of a terminal for its next start.
func (s Store) SaveOutput(id, text string) error {
	return writeAtomic(filepath.Join(s.outputDir(), id), []byte(text))
}

func (s Store) LoadOutput(id string) string {
	data, _ := os.ReadFile(filepath.Join(s.outputDir(), id))
	return string(data)
}

// PruneOutput forgets the text of the terminals that keep does not want.
func (s Store) PruneOutput(keep func(id string) bool) {
	list, _ := os.ReadDir(s.outputDir())
	for _, f := range list {
		if !keep(f.Name()) {
			_ = os.Remove(filepath.Join(s.outputDir(), f.Name()))
		}
	}
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
