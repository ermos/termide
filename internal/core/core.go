// Package core holds the state of Termide: tabs, windows, sessions and agents. It
// knows nothing about drawing, which keeps window management testable.
package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/config"
	"github.com/ermos/termide/internal/git"
	"github.com/ermos/termide/internal/shell"
	"github.com/ermos/termide/internal/term"
	"github.com/ermos/termide/internal/vt"
	"github.com/ermos/termide/internal/web"
)

const (
	pollInterval = time.Second
	// submitDelay lets a program finish handling a paste before Enter arrives.
	submitDelay = 150 * time.Millisecond
	// maxSide is how many windows an agent may stack next to itself.
	maxSide = 3
	// outputInterval is how much output may be lost if the machine goes down.
	outputInterval = 30 * time.Second
	outputLines    = 2000
)

type Kind string

const (
	Terminal Kind = "term"
	Editor   Kind = "editor"
	WallKind Kind = "wall"
	Web      Kind = "web"
)

// File is an entry of an editor window. Diffs are shown against Base.
type File struct {
	Path string `json:"path"`
	Root string `json:"root,omitempty"` // set for diffs
	Base string `json:"base,omitempty"`
	Rev  string `json:"rev,omitempty"` // set for a commit, whose path is only a name
}

func (f File) Diff() bool { return f.Root != "" }

// Pane is the content of a window.
type Pane struct {
	ID     string `json:"id"`
	Kind   Kind   `json:"kind"`
	CWD    string `json:"cwd,omitempty"`
	Name   string `json:"name,omitempty"`
	Owner  string `json:"owner,omitempty"` // the pane of the agent that opened it
	Quick  bool   `json:"-"`               // goes away with a key once finished
	Files  []File `json:"files,omitempty"`
	Active int    `json:"active,omitempty"`
	Resume string `json:"resume,omitempty"` // command that brings the agent back
	URL    string `json:"url,omitempty"`    // of a web window, only its path within Site
	Site   string `json:"site,omitempty"`   // folder that it shows
	App    string `json:"app,omitempty"`    // plugin that it shows
	Device string `json:"device,omitempty"` // whose size it has

	Title    string        `json:"-"`
	Session  *term.Session `json:"-"`
	Screen   *vt.Terminal  `json:"-"` // outlives the session
	Exited   bool          `json:"-"`
	ExitCode int           `json:"-"`
	Command  string        `json:"-"` // the command the window was opened for
	Finished bool          `json:"-"` // that command ended
	Code     int           `json:"-"`
	Hint     *vt.Command   `json:"-"` // last failure, until dismissed
	Taken    *Listener     `json:"-"` // who holds the port that Hint is about
	Agent    *agent.Agent  `json:"-"`
	Page     *web.Page     `json:"-"` // started when it is first shown
	Pack     *web.Pack     `json:"-"` // that Page shows
	commands int
	kept     bool   // the user touched it, so it is not tidied away
	typing   bool   // its agent left a line to be completed
	seen     bool   // its agent read the end of its command
	ranIn    string // the folder that command started in
}

type Float struct {
	Pane   string `json:"pane"`
	Rect   Rect   `json:"rect"`             // fractions of the tab
	Pinned bool   `json:"pinned,omitempty"` // it was there when the tab was locked
}

type Tab struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Root    *Node    `json:"root"`
	Focus   string   `json:"focus"`
	Floats  []*Float `json:"floats,omitempty"` // the last one is on top
	Wall    *Wall    `json:"wall,omitempty"`
	Shelf   []string `json:"shelf,omitempty"` // of older versions, moved to the wall
	Scratch string   `json:"scratch,omitempty"`
	Notes   string   `json:"notes,omitempty"`
	NoteDir string   `json:"noteDir,omitempty"`    // where its notes are, its id if empty
	NotesW  float32  `json:"notesWidth,omitempty"` // share of the tab, once resized
	Saved   bool     `json:"saved,omitempty"`      // kept in the list of saved tabs when closed
	Group   string   `json:"group,omitempty"`      // shared by the sub tabs of a tab, empty without any
	Title   string   `json:"title,omitempty"`      // name of the tab they are in
	Front   bool     `json:"front,omitempty"`      // the sub tab its tab shows
	Locked  bool     `json:"locked,omitempty"`     // its tiles stay as they are
	Annex   string   `json:"annex,omitempty"`      // the locked tab whose windows its wall takes
	Zoom    bool     `json:"-"`
	last    string   // tile focused before a floating window
	peeked  string   // collapsed tile open while it is focused, in a locked tab
}

func (t *Tab) float(pane string) *Float {
	for _, f := range t.Floats {
		if f.Pane == pane {
			return f
		}
	}
	return nil
}

func (t *Tab) Panes() []string {
	out := t.Root.Panes()
	for _, f := range t.Floats {
		out = append(out, f.Pane)
	}
	if t.Wall != nil {
		out = append(out, t.Wall.Cams...)
	}
	for _, id := range []string{t.Scratch, t.Notes} {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// pops tells whether a window comes and goes with a key.
func (t *Tab) pops(id string) bool { return id != "" && (id == t.Scratch || id == t.Notes) }

// settle makes such a window a regular one.
func (t *Tab) settle(id string) {
	if t.Scratch == id {
		t.Scratch = ""
	}
	if t.Notes == id {
		t.Notes = ""
	}
}

// Place is where a window goes.
type Place string

const (
	OnWall   Place = "wall"  // in the wall, next to its agent
	Side     Place = "side"  // a tile of its own
	Floating Place = "float" // above the tiles
	Quick    Place = "quick" // same, until its command is over and dismissed
	NewTab   Place = "tab"
	SubTab   Place = "subtab"
	SplitR   Place = "right"
	SplitD   Place = "down" // a tile under another
)

// Core is protected by its mutex. Exported methods expect the caller to hold it
// unless they say otherwise.
type Core struct {
	sync.Mutex
	Home   string
	Store  config.Store
	Config config.Config
	Tabs   []*Tab
	Active int
	Parked []*SavedTab // saved tabs that are closed
	Panes  map[string]*Pane
	Fold   Size
	Root   string // project of the focused window
	Agents []agent.Agent

	// Set by the interface before Start.
	Redraw     func()
	Alert      func(title, body string)
	Attention  func(waiting int, changed bool)
	Clipboard  func([]byte)
	OnActivity func() // files may have changed
	OnOpen     func(path string, line int)
	OnCommand  func(pane string, cmd vt.Command) // one ended, in any terminal
	OnAgent    func(a agent.Agent)               // its status changed
	OnNote     func(path string) error           // before and after an agent uses a note
	Say        func(message string)
	OnPack     func(path string)                                               // an agent or a command shows a plugin
	Packs      func(id string) *web.Pack                                       // the plugins made of web files
	PackCall   func(p *Pane, method string, args json.RawMessage) (any, error) // without the lock

	Focused   bool
	LastAgent string

	browser   *web.Browser
	sites     map[string]*web.Site // by folder
	packNames map[string]string    // of the plugins among them
	pages     map[string]*web.Page // by window
	dark      bool
	palette   map[string]string // for plugins
	fg, bg    [3]uint8          // of terminals
	dataDir   string
	socket    string
	shell     *shell.Integration
	terms     *term.Manager
	tracker   *agent.Tracker
	server    *agent.Server
	statuses  map[string]agent.Status
	listeners []Listener // programs of the windows that listen on a port
	scan      sync.Mutex // held while looking for them
	closing   bool
	shared    bool // each tab has its own notes since the last start
	saved     string
	outputs   map[string]string // last text saved for each terminal
	changed   chan struct{}     // closed and replaced when a terminal progresses
}

// New prepares the state without starting anything.
func New(dataDir, home, bin string) (*Core, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	in, err := shell.Install(filepath.Join(dataDir, "shell"), bin)
	if err != nil {
		return nil, err
	}
	c := &Core{
		Home: home, Root: home, dataDir: dataDir, shell: in, Store: config.Store{Dir: dataDir},
		Panes: map[string]*Pane{}, statuses: map[string]agent.Status{}, outputs: map[string]string{}, changed: make(chan struct{}),
		// One socket per process, so two instances never steal each other's agents.
		socket: filepath.Join(os.TempDir(), fmt.Sprintf("termide-%d.sock", os.Getpid())),
		Redraw: func() {}, Alert: func(string, string) {}, Attention: func(int, bool) {},
		Clipboard: func([]byte) {}, OnActivity: func() {}, OnCommand: func(string, vt.Command) {}, OnAgent: func(agent.Agent) {}, Say: func(string) {}, Focused: true,
		browser: web.NewBrowser(filepath.Join(dataDir, "web")), sites: map[string]*web.Site{}, packNames: map[string]string{}, pages: map[string]*web.Page{},
		OnPack: func(string) {}, Packs: func(string) *web.Pack { return nil },
		PackCall: func(*Pane, string, json.RawMessage) (any, error) { return nil, errors.New("there are no plugins") },
	}
	c.Config, err = c.Store.Load(home)
	c.terms = term.NewManager(c.callbacks())
	c.tracker = agent.NewTracker(c.agentsChanged)
	c.server = &agent.Server{Tracker: c.tracker, Handle: c.handleRequest}
	return c, err
}

// Start listens to agents and restores the last layout. It takes the lock.
func (c *Core) Start() error {
	err := c.server.Listen(c.socket)
	c.Lock()
	if !c.restore() {
		c.OpenTab(c.Home, "")
	}
	if !c.shared {
		c.share()
	}
	for _, t := range c.Tabs {
		c.ownNotes(t)
	}
	c.Store.PruneOutput(c.known)
	c.Unlock()
	go c.poll()
	return err
}

// Stop saves the state and ends every program. It takes the lock.
func (c *Core) Stop() {
	c.Lock()
	c.Save()
	c.saveOutputs()
	c.closing = true
	c.Unlock()
	c.browser.Close()
	c.Lock()
	for dir, s := range c.sites {
		s.Close()
		delete(c.sites, dir)
	}
	c.Unlock()
	c.terms.CloseAll()
	c.server.Close()
	_ = os.Remove(c.socket)
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

/* Lookups */

func (c *Core) Tab() *Tab {
	if len(c.Tabs) == 0 {
		return nil
	}
	c.Active = min(max(c.Active, 0), len(c.Tabs)-1)
	return c.Tabs[c.Active]
}

func (c *Core) TabOf(pane string) *Tab {
	for _, t := range c.Tabs {
		if slices.Contains(t.Panes(), pane) {
			return t
		}
	}
	return nil
}

func (c *Core) FocusedPane() *Pane {
	if t := c.Tab(); t != nil {
		return c.Panes[t.Focus]
	}
	return nil
}

// Label is the name shown for a window.
func (c *Core) Label(p *Pane) string {
	switch {
	case p.Name != "":
		return p.Name
	case p.Kind == WallKind:
		return "Wall"
	case p.Kind == Web:
		return c.webLabel(p)
	case p.Kind == Editor:
		if p.Active < len(p.Files) {
			return filepath.Base(p.Files[p.Active].Path)
		}
		return "Editor"
	case p.Command != "":
		return p.Command
	case p.Agent != nil && p.Title != "":
		return p.Title
	case p.CWD == c.Home:
		return "Home"
	}
	return filepath.Base(p.CWD)
}

func (c *Core) Short(path string) string {
	if path == c.Home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, c.Home+"/"); ok {
		return "~/" + rest
	}
	return path
}

func (c *Core) cwd() string {
	if p := c.FocusedPane(); p != nil && p.Kind == Terminal {
		if p.Agent != nil && p.Agent.CWD != "" {
			return p.Agent.CWD
		}
		return p.CWD
	}
	return c.Root
}

/* Windows */

func (c *Core) newTerminal(cwd, input string) *Pane {
	return c.newTerminalOf("", cwd, input)
}

// newTerminalOf opens a terminal for the agent in the window owner.
func (c *Core) newTerminalOf(owner, cwd, input string) *Pane {
	p := &Pane{ID: newID(), Kind: Terminal, CWD: cwd, Owner: owner}
	c.Panes[p.ID] = p
	c.start(p, input)
	return p
}

func (c *Core) start(p *Pane, input string) { c.startWith(p, input, "") }

// startWith shows the text of a previous session above the new one.
func (c *Core) startWith(p *Pane, input, history string) {
	if info, err := os.Stat(p.CWD); err != nil || !info.IsDir() {
		p.CWD = c.Home
	}
	vars := map[string]string{}
	maps.Copy(vars, c.projectEnv(p.CWD))
	maps.Copy(vars, map[string]string{agent.EnvSocket: c.socket, agent.EnvPane: p.ID, "PWD": p.CWD})
	if p.Owner != "" {
		vars[shell.EnvUnrecorded] = "1"
	}
	argv, env := c.shell.Command(c.Config.Shell, os.Environ(), vars)
	s, err := c.terms.Start(term.Options{
		ID: p.ID, Argv: argv, Env: env, CWD: p.CWD, Cols: 100, Rows: 30,
		Scrollback: c.Config.Scrollback, Input: input, FG: c.fg, BG: c.bg, History: history,
	})
	if err != nil {
		p.Exited, p.ExitCode = true, -1
		p.Screen = vt.New(80, 10, 0, vt.Events{})
		_, _ = fmt.Fprintf(p.Screen, "Could not start the shell: %v", err)
		return
	}
	p.Session, p.Screen = s, s.VT
}

// OpenTab opens a tab with one terminal, in the home folder if cwd is empty.
func (c *Core) OpenTab(cwd, input string) *Pane {
	if cwd == "" {
		cwd = c.Home
	}
	p := c.newTerminal(cwd, input)
	c.addTab(&Tab{ID: newID(), Root: leaf(p.ID), Focus: p.ID})
	return p
}

// addTab puts a tab after all the others and shows it.
func (c *Core) addTab(t *Tab) {
	c.Tabs = append(c.Tabs, t)
	c.Focus(t.Focus)
}

// Split opens a terminal next to the focused tile, or nothing in a locked tab.
func (c *Core) Split(dir Dir, cwd, input string) *Pane {
	t := c.Tab()
	if t == nil {
		return c.OpenTab(cwd, input)
	}
	if c.Refuse(t) {
		return nil
	}
	if cwd == "" {
		cwd = c.cwd()
	}
	p := c.newTerminal(cwd, input)
	c.tile(t, p.ID, c.tileFocus(t), dir)
	c.Focus(p.ID)
	return p
}

// tileFocus returns the focused tile, or the last one that was.
func (c *Core) tileFocus(t *Tab) string {
	for _, id := range []string{t.Spot(t.Focus), t.last} {
		if n := t.Root.find(id); id != "" && n != nil && !n.Folded {
			return id
		}
	}
	if list := append(t.Root.open(), t.Root.Panes()...); len(list) > 0 {
		return list[0]
	}
	return ""
}

func (c *Core) tile(t *Tab, pane, at string, dir Dir) {
	if t.Locked && t.Root != nil {
		t.Floats = append(t.Floats, &Float{Pane: pane, Rect: t.cascade(floatRect)})
		return
	}
	t.Zoom = false
	if t.Root == nil {
		t.Root = leaf(pane)
	} else if !t.Root.Split(at, dir, pane) {
		t.Root.Split(c.tileFocus(t), dir, pane)
	}
}

// Focus shows a window and gives it the keyboard.
func (c *Core) Focus(id string) {
	t := c.TabOf(id)
	if t == nil {
		return
	}
	c.front(t)
	if t.pops(id) && t.float(id) == nil && !t.Root.Contains(id) {
		if id == t.Notes {
			c.dock(t, id, t.notesWidth())
		} else {
			c.Float(id)
		}
	}
	from, to := t.Spot(t.Focus), t.Spot(id)
	if t.Root.Contains(from) && from != to {
		t.last = from
	}
	if t.Zoom && t.Root.Contains(to) && from != to {
		t.Zoom = false
	}
	if t.OnWall(id) {
		t.Wall.Big = id
	}
	t.refold(to)
	if n := t.Root.find(to); n != nil {
		n.Folded = false // the keyboard needs something to show
	}
	c.reportFocus(t.Focus, false)
	t.Focus = id
	c.reportFocus(id, true)
	if i := slices.IndexFunc(t.Floats, func(f *Float) bool { return f.Pane == id }); i >= 0 {
		f := t.Floats[i]
		t.Floats = append(slices.Delete(t.Floats, i, i+1), f)
	}
	if p := c.Panes[id]; p != nil && p.Agent != nil {
		c.LastAgent = id
		go c.tracker.Seen(id)
	}
	c.updateRoot()
	c.Redraw()
}

func (c *Core) reportFocus(id string, on bool) {
	if p := c.Panes[id]; p != nil && p.Session != nil {
		p.Session.Write(p.Screen.EncodeFocus(on && c.Focused))
	}
}

// SetFocused tells whether the application itself has the keyboard.
func (c *Core) SetFocused(on bool) {
	if c.Focused == on {
		return
	}
	c.Focused = on
	if p := c.FocusedPane(); p != nil {
		c.reportFocus(p.ID, on)
		if on && p.Agent != nil {
			go c.tracker.Seen(p.ID)
		}
	}
}

// detach takes a window out of the layout without closing it.
func (c *Core) detach(t *Tab, id string) {
	if t.Root.Contains(id) {
		t.Root = t.Root.Remove(id)
		t.Zoom = false
	}
	t.Floats = slices.DeleteFunc(t.Floats, func(f *Float) bool { return f.Pane == id })
	c.leaveWall(t, id)
}

// refocus picks a window after the focused one went away.
func (c *Core) refocus(t *Tab) {
	if t.Root.Contains(t.Spot(t.Focus)) || t.float(t.Focus) != nil {
		return
	}
	next := ""
	if n := len(t.Floats); n > 0 {
		next = t.Floats[n-1].Pane
	} else {
		next = c.tileFocus(t)
	}
	active := c.Tab() == t
	t.Focus = next
	if active && next != "" {
		c.Focus(next)
	}
}

// cascade offsets each new floating window so that none hides another.
func (t *Tab) cascade(r Rect) Rect {
	for slices.ContainsFunc(t.Floats, func(f *Float) bool { return f.Rect == r }) {
		r.X, r.Y = r.X+0.025, r.Y+0.035
	}
	return r
}

var (
	floatRect   = Rect{0.18, 0.14, 0.64, 0.66}
	scratchRect = Rect{0.08, 0.06, 0.84, 0.72}
)

// Float lifts a window above the tiles.
func (c *Core) Float(id string) {
	t := c.TabOf(id)
	if t == nil || t.float(id) != nil || c.Panes[id] != nil && c.Panes[id].Kind == WallKind {
		return
	}
	if id != t.Scratch && c.Refuse(t) {
		return
	}
	r := floatRect
	if id == t.Scratch {
		r = scratchRect
	}
	c.detach(t, id)
	t.Floats = append(t.Floats, &Float{Pane: id, Rect: t.cascade(r)})
}

// Tile puts a window back among the tiles.
func (c *Core) Tile(id string) {
	t := c.TabOf(id)
	if t == nil || t.Root.Contains(id) || c.Refuse(t) {
		return
	}
	at := c.tileFocus(t)
	c.detach(t, id)
	if id != t.Notes {
		t.settle(id)
	}
	c.tile(t, id, at, Row)
	c.Focus(id)
}

// ToggleFloat switches the focused window between floating and tiled.
func (c *Core) ToggleFloat() {
	t := c.Tab()
	if t == nil {
		return
	}
	if t.float(t.Focus) != nil {
		c.Tile(t.Focus)
		return
	}
	id := t.Focus
	c.Float(id)
	c.Focus(id)
}

// hide puts away a window that comes back with a key.
func (c *Core) hide(id string) {
	t := c.TabOf(id)
	if t == nil || !t.pops(id) {
		return
	}
	c.detach(t, id)
	if t.Root == nil && len(t.Floats) == 0 {
		// The tab would be empty, so a fresh terminal takes the place.
		t.Root = leaf(c.newTerminal(c.Root, "").ID)
	}
	c.refocus(t)
	c.Redraw()
}

// ToggleScratch shows or hides the scratch terminal of the tab.
func (c *Core) ToggleScratch() {
	t := c.Tab()
	if t == nil {
		return
	}
	if t.Scratch == "" {
		t.Scratch = c.newTerminal(c.cwd(), "").ID
	} else if t.float(t.Scratch) != nil && t.Focus == t.Scratch {
		c.hide(t.Scratch)
		return
	}
	c.Focus(t.Scratch)
}

// notesShare is the width of the notes until the user resizes them.
const notesShare = 0.36

// ToggleNotes shows the list of the notes of the tab on the right, or hides it.
func (c *Core) ToggleNotes() {
	t := c.Tab()
	switch {
	case t == nil:
	case c.Panes[t.Notes] == nil || !t.Root.Contains(t.Notes) && t.float(t.Notes) == nil:
		c.ShowNotes("")
	case t.Focus == t.Notes:
		t.keepWidth(c.Fold)
		c.hide(t.Notes)
	default:
		c.Focus(t.Notes)
	}
}

// ShowNotes shows a note of the tab, or their list without one.
func (c *Core) ShowNotes(path string) {
	t := c.Tab()
	if t == nil {
		return
	}
	p := c.Panes[t.Notes]
	if p == nil {
		p = &Pane{ID: newID(), Kind: Editor}
		c.Panes[p.ID] = p
		t.Notes = p.ID
		if t.NotesW == 0 {
			t.NotesW = notesShare
		}
	}
	p.Files, p.Active = nil, 0
	if path != "" {
		p.Files = []File{{Path: path}}
	}
	c.Focus(p.ID)
}

func (p *Pane) open(f File) {
	if p.Active = slices.Index(p.Files, f); p.Active < 0 {
		p.Files = append(p.Files, f)
		p.Active = len(p.Files) - 1
	}
}

// Quick runs a command in a temporary window.
func (c *Core) Quick(command string) *Pane {
	if strings.TrimSpace(command) == "" {
		return nil
	}
	p := c.run(command, c.cwd())
	p.Quick = true
	t := c.Tab()
	t.Floats = append(t.Floats, &Float{Pane: p.ID, Rect: t.cascade(floatRect)})
	c.Focus(p.ID)
	return p
}

func (c *Core) run(command, cwd string) *Pane {
	return c.runInput("", command, cwd, term.CommandLine(command))
}

// runFor runs a command of the agent in the window owner.
func (c *Core) runFor(owner, command, cwd string) *Pane {
	return c.runInput(owner, command, cwd, unrecorded+term.CommandLine(command))
}

func (c *Core) runInput(owner, command, cwd, input string) *Pane {
	p := c.newTerminalOf(owner, cwd, input)
	p.Command, p.ranIn = strings.TrimSpace(command), cwd
	return p
}

// Dismiss closes a finished temporary window. It returns false if there is
// nothing to dismiss, in which case the key belongs to the program.
func (c *Core) Dismiss() bool {
	p := c.FocusedPane()
	if p == nil || !p.Quick || !p.Finished || p.kept {
		return false
	}
	c.Close(p.ID)
	return true
}

// Touch records that the user typed in a window, which makes it theirs.
func (c *Core) Touch(id string) {
	if p := c.Panes[id]; p != nil && p.Finished {
		p.kept = true
	}
}

// Close ends a window and forgets it.
func (c *Core) Close(id string) {
	t, p := c.TabOf(id), c.Panes[id]
	if p == nil {
		return
	}
	if p.Kind == WallKind {
		if t != nil && t.Wall != nil { // it goes away with the last one
			for _, cam := range slices.Clone(t.Wall.Cams) {
				c.Close(cam)
			}
		}
		return
	}
	if t != nil && t.Saved && len(c.Subs(t)) == 1 && (len(t.Panes()) == 1 || t.OnWall(id) && len(t.Panes()) == 2) {
		c.park(t)
	}
	delete(c.Panes, id)
	delete(c.outputs, id)
	if p.Kind == Terminal {
		c.terms.Close(id)
		go c.tracker.Remove(id)
	}
	if t != nil {
		c.detach(t, id)
		t.settle(id)
	}
	// What an agent opened goes with it, except what is still running.
	for _, o := range c.Panes {
		if o.Owner != id {
			continue
		}
		o.Owner = ""
		if o.Finished {
			c.Close(o.ID)
		}
	}
	if t == nil {
		return
	}
	if len(c.Subs(t)) > 1 && !slices.ContainsFunc(t.Panes(), func(id string) bool { return !t.pops(id) }) {
		// The notes and the scratch terminal do not hold a sub tab on their own.
		c.leaveSub(t)
		if left := t.Panes(); len(left) > 0 {
			c.Close(left[0]) // and so on
			return
		}
	}
	if len(t.Panes()) == 0 {
		c.removeTab(t)
	} else {
		c.refocus(t)
	}
	c.Redraw()
}

func (c *Core) removeTab(t *Tab) {
	i := slices.Index(c.Tabs, t)
	if i < 0 {
		return
	}
	current := i == c.Active
	c.Tabs = slices.Delete(c.Tabs, i, i+1)
	c.regroup()
	if left := c.LeftNotes()[t.noteDir()]; len(left) > 0 && !c.closing {
		c.Say("Its notes are kept, “Notes of closed tabs” in ⇧⌘P brings them back")
	}
	if i < c.Active || c.Active == len(c.Tabs) {
		c.Active--
	}
	if len(c.Tabs) == 0 {
		c.Active = 0
		if !c.closing {
			c.OpenTab(c.Home, "")
		}
		return
	}
	next := c.Tab()
	if current { // of the tab that takes its place, the sub tab it shows
		if subs := c.Subs(next); subs[0].Group != "" {
			next = subs[max(0, slices.IndexFunc(subs, func(s *Tab) bool { return s.Front }))]
		}
	}
	c.Focus(next.Focus)
}

// CloseTab closes a tab with its sub tabs.
func (c *Core) CloseTab(t *Tab) {
	if t.Saved {
		c.park(t)
	}
	for _, s := range c.Subs(t) {
		for _, id := range s.Panes() {
			c.Close(id)
		}
	}
}

// Busy counts the agents still at work among some windows.
func (c *Core) Busy(ids []string) int {
	n := 0
	for _, id := range ids {
		if p := c.Panes[id]; p != nil && p.Agent != nil && (p.Agent.Status == agent.Working || p.Agent.Status == agent.Attention) {
			n++
		}
	}
	return n
}

func (c *Core) CycleTab(step int) {
	if t := c.Tab(); t != nil {
		list := c.Fronts()
		c.Focus(list[(slices.Index(list, t)+step+len(list))%len(list)].Focus)
	}
}

// Rects returns where the windows of a tab are, in fractions of its area.
func (t *Tab) Rects(fold Size) Layout {
	all := Rect{0, 0, 1, 1}
	if at := t.Spot(t.Focus); t.Zoom && t.Root.Contains(at) {
		return Layout{Rects: map[string]Rect{at: all}}
	}
	return t.Root.Layout(all, fold)
}

// openRects leaves out folded tiles, which the keyboard skips.
func (c *Core) openRects(t *Tab) map[string]Rect {
	l := t.Root.Layout(Rect{0, 0, 1, 1}, c.Fold)
	for id := range l.Folded {
		delete(l.Rects, id)
	}
	return l.Rects
}

// Collapse reduces a tile to its title and gives its room to the others. It
// returns false when there is no other open tile to take it.
func (c *Core) Collapse(id string) bool {
	t := c.TabOf(id)
	if t == nil {
		return false
	}
	id = t.Spot(id)
	if c.Refuse(t) {
		return true
	}
	n := t.Root.find(id)
	if n == nil || n.Folded || len(t.Root.open()) < 2 {
		return false
	}
	n.Folded, t.Zoom = true, false
	if t.Spot(t.Focus) == id {
		next := t.Root.heir(id)
		if c.Tab() == t {
			c.Focus(next)
		} else {
			t.Focus = next
		}
	}
	c.Redraw()
	return true
}

// CollapseOthers leaves a single tile open.
func (c *Core) CollapseOthers(id string) {
	t := c.TabOf(id)
	if t == nil || !t.Root.Contains(t.Spot(id)) || c.Refuse(t) {
		return
	}
	id = t.Spot(id)
	c.Focus(id)
	for _, o := range t.Root.open() {
		if o != id {
			t.Root.find(o).Folded = true
		}
	}
	t.Zoom = false
}

// ExpandAll opens every folded tile of a tab.
func (t *Tab) ExpandAll() {
	if t.Locked {
		return
	}
	for _, id := range t.Root.Panes() {
		t.Root.find(id).Folded = false
	}
}

func (c *Core) MoveFocus(to Direction) {
	t := c.Tab()
	if t == nil {
		return
	}
	rects := c.openRects(t)
	if f := t.float(t.Focus); f != nil {
		rects[t.Focus] = f.Rect
		// From a floating window, any tile whose center is that way will do.
		cx, cy := f.Rect.center()
		for id, r := range rects {
			x, y := r.center()
			if id != t.Focus && (to == Left && x < cx || to == Right && x > cx || to == Up && y < cy || to == Down && y > cy) {
				c.Focus(id)
				return
			}
		}
		c.Focus(c.tileFocus(t))
		return
	}
	if next := neighbour(rects, t.Spot(t.Focus), to); next != "" {
		c.Focus(next)
	}
}

// MoveWindow swaps the focused tile with its neighbour, or nudges a floating
// window.
func (c *Core) MoveWindow(to Direction) {
	t := c.Tab()
	if t == nil || t.Fixed(t.Spot(t.Focus)) && c.Refuse(t) {
		return
	}
	if f := t.float(t.Focus); f != nil {
		dx := map[Direction]float32{Left: -0.05, Right: 0.05}[to]
		dy := map[Direction]float32{Up: -0.05, Down: 0.05}[to]
		f.Place(Rect{f.Rect.X + dx, f.Rect.Y + dy, f.Rect.W, f.Rect.H})
	} else {
		if next := neighbour(c.openRects(t), t.Spot(t.Focus), to); next != "" && !c.Refuse(t) {
			t.Zoom = false
			t.Root.swap(t.Spot(t.Focus), next)
		}
	}
	c.Redraw()
}

// Place moves and resizes a floating window, keeping it reachable.
func (f *Float) Place(r Rect) {
	r.W, r.H = min(max(r.W, 0.15), 1), min(max(r.H, 0.12), 1)
	r.X, r.Y = min(max(r.X, 0.1-r.W), 0.9), min(max(r.Y, 0), 0.92)
	f.Rect = r
}

/* Editor windows */

// OpenFile shows a file in the editor of a tab, opening one on the right half
// if there is none.
func (c *Core) OpenFile(t *Tab, f File) *Pane {
	if t == nil {
		return nil
	}
	var p *Pane
	for _, id := range t.Panes() {
		if c.Panes[id].Kind == Editor && id != t.Notes {
			p = c.Panes[id]
		}
	}
	if p == nil {
		p = &Pane{ID: newID(), Kind: Editor}
		c.Panes[p.ID] = p
		if t.Locked {
			c.tile(t, p.ID, "", Row)
		} else {
			c.dock(t, p.ID, 0.5)
		}
	}
	p.open(f)
	c.Focus(p.ID)
	return p
}

// CloseFile removes a file from an editor, and the editor with its last file.
func (c *Core) CloseFile(p *Pane, i int) {
	if i < 0 || i >= len(p.Files) {
		return
	}
	if t := c.TabOf(p.ID); len(p.Files) == 1 && t.Fixed(p.ID) && c.Refuse(t) {
		return
	}
	p.Files = slices.Delete(p.Files, i, i+1)
	if p.Active > i || p.Active == len(p.Files) {
		p.Active = max(0, p.Active-1)
	}
	if t := c.TabOf(p.ID); len(p.Files) == 0 && (t == nil || t.Notes != p.ID) { // notes go back to their list
		c.Close(p.ID)
	}
}

/* Agents */

// Launch describes a new agent.
type Launch struct {
	CWD     string
	Command string
	Prompt  string
	Branch  string // non empty to work in its own worktree
	Count   int
	In      Place // NewTab if empty, SubTab, or SplitR when there is only one
}

// StartAgents opens one or several agents. It takes the lock.
func (c *Core) StartAgents(l Launch) error {
	input, err := c.agentCommand(l.Command, l.Prompt)
	if err != nil {
		return err
	}
	dirs := []string{l.CWD}
	if l.Branch != "" {
		dirs = nil
		for i := 1; i <= max(l.Count, 1); i++ {
			branch := l.Branch
			if l.Count > 1 {
				branch = fmt.Sprintf("%s-%d", l.Branch, i)
			}
			dir, err := git.AddWorktree(l.CWD, filepath.Join(c.dataDir, "worktrees"), branch)
			if err != nil {
				return err
			}
			dirs = append(dirs, dir)
		}
	}
	c.Lock()
	defer c.Unlock()
	if t := c.Tab(); t != nil && t.Locked {
		l.In = NewTab
	}
	if l.In == SubTab {
		first := ""
		for i, dir := range dirs {
			if p := c.OpenSub(dir, input+"\r"); i == 0 {
				first = p.ID
			}
			if t := c.Tab(); l.Count > 1 {
				t.Name = fmt.Sprintf("%s-%d", l.Branch, i+1)
			} else {
				t.Name = l.Branch
			}
		}
		c.Focus(first)
		return nil
	}
	if l.In == SplitR && len(dirs) == 1 {
		c.Split(Row, dirs[0], input+"\r")
		return nil
	}
	first := c.OpenTab(dirs[0], input+"\r")
	t := c.Tab()
	if len(dirs) > 1 {
		t.Name = l.Branch
	}
	var ids []string
	for _, dir := range dirs[1:] {
		ids = append(ids, c.newTerminal(dir, input+"\r").ID)
	}
	// Two columns: 1 3 / 2 4.
	switch len(ids) {
	case 1:
		t.Root.Split(first.ID, Row, ids[0])
	case 2, 3:
		t.Root.Split(first.ID, Row, ids[1])
		t.Root.Split(first.ID, Col, ids[0])
		if len(ids) == 3 {
			t.Root.Split(ids[1], Col, ids[2])
		}
	}
	return nil
}

// agentCommand builds the shell command that starts an agent on a prompt. Long
// prompts go through a file because typing them in a shell is not reliable.
func (c *Core) agentCommand(command, prompt string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return command, nil
	}
	if len(prompt) < 200 && !strings.ContainsAny(prompt, "\n\x1b") {
		return command + " " + shell.Quote(prompt), nil
	}
	dir := filepath.Join(c.dataDir, "prompts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, newID()+".md")
	if err := os.WriteFile(path, []byte(prompt), 0o600); err != nil {
		return "", err
	}
	return command + ` "$(cat ` + shell.Quote(path) + `)"`, nil
}

// Prompt sends text to an agent and submits it. It must be called without the
// lock.
func (c *Core) Prompt(pane, text string) error {
	if c.tracker.Blocked(pane) {
		return errors.New("this agent is waiting for an answer, reply to it first")
	}
	s := c.terms.Get(pane)
	if s == nil {
		return errors.New("this terminal is closed")
	}
	s.Write(s.VT.EncodePaste(text))
	time.Sleep(submitDelay)
	s.Write("\r")
	return nil
}

func (c *Core) Decide(id string, allow bool) error { return c.tracker.Decide(id, allow) }

// Input sends what the user typed in a window.
func (c *Core) Input(id, data string) {
	p := c.Panes[id]
	if p == nil || p.Session == nil || data == "" {
		return
	}
	if p.Agent != nil {
		go c.tracker.Input(id, data)
	}
	c.Touch(id)
	p.Session.Write(data)
}

// TargetAgent is the agent that receives comments and questions, or "".
func (c *Core) TargetAgent() string {
	if p := c.Panes[c.LastAgent]; p != nil && p.Agent != nil {
		return p.ID
	}
	if t := c.Tab(); t != nil {
		for _, id := range t.Panes() {
			if p := c.Panes[id]; p != nil && p.Agent != nil {
				return id
			}
		}
	}
	for _, a := range c.Agents {
		if strings.HasPrefix(a.CWD, c.Root) {
			return a.Pane
		}
	}
	return ""
}

// NextAttention focuses the agent that has been waiting for the longest time.
func (c *Core) NextAttention() bool {
	rank := map[agent.Status]int{agent.Attention: 3, agent.Failed: 2, agent.Done: 1}
	best := agent.Agent{}
	current := c.FocusedPane()
	for _, a := range c.Agents {
		if current != nil && a.Pane == current.ID || rank[a.Status] == 0 {
			continue
		}
		if best.Pane == "" || rank[a.Status] > rank[best.Status] || rank[a.Status] == rank[best.Status] && a.Since < best.Since {
			best = a
		}
	}
	if best.Pane == "" {
		return false
	}
	c.Focus(best.Pane)
	return true
}

/* Events from terminals and agents */

func (c *Core) callbacks() term.Callbacks {
	// Emulator callbacks run with the emulator locked, and drawing locks core
	// before the emulator, so they must not wait for core.
	later := func(id string, fn func(p *Pane)) {
		go func() {
			c.Lock()
			defer c.Unlock()
			if p := c.Panes[id]; p != nil {
				fn(p)
				c.Redraw()
			}
		}()
	}
	return term.Callbacks{
		Changed: func(string) { c.Redraw() },
		Title: func(id, title string) {
			// Agents put their own spinner first, and we already show their state.
			if first, rest, ok := strings.Cut(title, " "); ok && len([]rune(first)) == 1 && []rune(first)[0] > 0x2000 {
				title = rest
			}
			later(id, func(p *Pane) { p.Title = title })
		},
		CWD: func(id, dir string) {
			later(id, func(p *Pane) {
				p.CWD = dir
				if c.FocusedPane() == p {
					c.updateRoot()
				}
			})
		},
		Bell:      func(id string) { go c.tracker.Signal(id, "Needs your attention") },
		Notify:    func(id, msg string) { go c.tracker.Signal(id, msg); go c.Notify("Termide", msg) },
		Clipboard: func(data []byte) { go c.Clipboard(slices.Clone(data)) },
		Command: func(id string, _ bool) {
			later(id, c.commandChanged)
		},
		Exit: func(id string, code int) {
			c.tracker.Remove(id)
			c.Lock()
			defer c.Unlock()
			p := c.Panes[id]
			if p == nil || c.closing {
				return
			}
			p.Exited, p.ExitCode, p.Session = true, code, nil
			c.wake()
			// A shell that never reached a prompt has something to say.
			if last := p.Screen.LastCommand(); last.Count > 0 || last.Running || code == 0 && !c.TabOf(id).Fixed(id) {
				c.End(id)
			}
			c.Redraw()
		},
	}
}

// commandChanged follows the command that a window was opened for.
func (c *Core) commandChanged(p *Pane) {
	cmd := p.Screen.LastCommand()
	c.wake()
	if cmd.Running {
		p.Hint = nil
		return
	}
	if cmd.Count == p.commands {
		return
	}
	p.commands = cmd.Count
	c.OnCommand(p.ID, cmd)
	if cmd.Code != 0 && cmd.Code != 130 && cmd.Text != "" && p.Agent == nil {
		p.Hint, p.Taken = &cmd, nil
		c.findTaken(p)
	}
	c.OnActivity()
	if p.Command == "" || p.Finished || cmd.Text == "" && cmd.Count == 1 && !p.Screen.StartsCommands() {
		return
	}
	p.Finished, p.Code = true, cmd.Code
}

// wake releases the requests that wait for a terminal to progress.
func (c *Core) wake() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Core) agentsChanged(list []agent.Agent) {
	c.Lock()
	defer c.Unlock()
	for _, p := range c.Panes {
		p.Agent = nil
	}
	waiting := 0
	type alert struct{ title, body string }
	var alerts []alert
	statuses := map[string]agent.Status{}
	c.Agents = c.Agents[:0:0]
	for _, a := range list {
		p := c.Panes[a.Pane]
		if p == nil {
			continue
		}
		p.Agent = &a
		if a.SessionID != "" && a.Task != "" {
			p.Resume = resumeCommand(&a)
		}
		c.Agents = append(c.Agents, a)
		statuses[a.Pane] = a.Status
		if a.Status == agent.Attention {
			waiting++
		}
		if c.statuses[a.Pane] == a.Status {
			continue
		}
		c.OnAgent(a)
		focused := c.Focused && c.FocusedPane() == p
		if focused && (a.Status == agent.Done || a.Status == agent.Failed) {
			go c.tracker.Seen(a.Pane)
		}
		if c.Focused {
			continue
		}
		name := c.AgentName(&a)
		switch a.Status {
		case agent.Attention:
			body := a.Waiting
			if len(a.Pending) > 0 {
				body = a.Pending[0].Summary
			}
			alerts = append(alerts, alert{name + " needs you", body})
		case agent.Done:
			alerts = append(alerts, alert{name + " is done", firstLine(a.Message)})
		case agent.Failed:
			alerts = append(alerts, alert{name + " stopped on an error", firstLine(a.Message)})
		}
	}
	for id := range c.statuses {
		if p := c.Panes[id]; p != nil && p.Agent == nil && !c.closing {
			p.Resume = ""
		}
	}
	c.statuses = statuses
	c.Attention(waiting, len(alerts) > 0)
	for _, al := range alerts {
		go c.Notify(al.title, al.body)
	}
	c.updateRoot()
	c.OnActivity()
	c.Redraw()
}

func (c *Core) AgentName(a *agent.Agent) string {
	if a.CWD != "" {
		return filepath.Base(a.CWD)
	}
	if p := c.Panes[a.Pane]; p != nil && p.CWD != "" {
		return filepath.Base(p.CWD)
	}
	return a.Kind
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func resumeCommand(a *agent.Agent) string {
	cmd := "claude --resume " + a.SessionID
	if a.ConfigDir != "" {
		cmd = "CLAUDE_CONFIG_DIR=" + shell.Quote(a.ConfigDir) + " " + cmd
	}
	if a.PermissionMode != "" && a.PermissionMode != "default" {
		cmd += " --permission-mode " + a.PermissionMode
	}
	return cmd
}

func (c *Core) poll() {
	outputs := time.Now()
	var scanned, active time.Time
	for range time.Tick(pollInterval) {
		now, running := time.Now(), false
		for _, act := range c.terms.Activities() {
			running = running || act.Argv != nil
			if act.LastOutput.After(active) {
				active = act.LastOutput
			}
			busy := now.Sub(act.LastOutput) < 1500*time.Millisecond && now.Sub(act.LastInput) > time.Second
			c.tracker.Observe(act.ID, agent.Detect(act.Argv), busy)
		}
		c.Lock()
		if c.closing {
			c.Unlock()
			return
		}
		c.Save()
		if now.Sub(outputs) > outputInterval {
			outputs = now
			c.saveOutputs()
		}
		c.Unlock()
		// Most servers say something when they start, and shells when they end.
		wait := portsInterval
		if now.Sub(active) > portsSettle {
			wait = quietInterval
		}
		if now.Sub(scanned) > wait && (running || now.Sub(active) < portsSettle) {
			scanned = now
			if c.scan.TryLock() { // the last one may still run on a busy machine
				c.scan.Unlock()
				go c.scanPorts()
			}
		}
	}
}

// updateRoot follows the project of the focused terminal.
func (c *Core) updateRoot() {
	p := c.FocusedPane()
	if p == nil || p.Kind != Terminal {
		return
	}
	dir := c.cwd()
	go func() {
		root := git.Root(dir)
		if root == "" {
			root = dir
		}
		c.Lock()
		defer c.Unlock()
		if c.cwd() == dir && c.Root != root {
			c.Root = root
			c.OnActivity()
			c.Redraw()
		}
	}()
}

/* Persistence */

type savedState struct {
	Tabs   []*Tab           `json:"tabs"`
	Active int              `json:"active"`
	Panes  map[string]*Pane `json:"panes"`
	Parked []*SavedTab      `json:"parked,omitempty"`
	Notes  bool             `json:"tabNotes"` // tabs have their own notes
}

// Save writes the layout if it changed.
func (c *Core) Save() {
	if c.closing {
		return
	}
	c.syncPages()
	data, err := json.Marshal(savedState{c.Tabs, c.Active, c.Panes, c.Parked, true})
	if err != nil || string(data) == c.saved {
		return
	}
	if c.Store.SaveState(string(data)) == nil {
		c.saved = string(data)
	}
}

func (c *Core) restore() bool {
	var s savedState
	if json.Unmarshal([]byte(c.Store.LoadState()), &s) != nil {
		return false
	}
	c.Parked, c.shared = s.Parked, s.Notes
	for _, t := range s.Tabs {
		if c.adopt(t, s.Panes) {
			c.Tabs = append(c.Tabs, t)
		}
	}
	if len(c.Tabs) == 0 {
		return false
	}
	c.regroup()
	c.Active = s.Active
	for _, t := range c.Tabs {
		c.refocus(t)
	}
	c.Focus(c.Tab().Focus)
	return true
}

// adopt brings back the windows of a saved tab. It returns false if none is
// worth it.
func (c *Core) adopt(t *Tab, panes map[string]*Pane) bool {
	for _, id := range t.Shelf {
		if p := panes[id]; p != nil && p.Kind == Terminal && p.Owner == "" {
			c.toWall(t, id, "")
		} else if p != nil && p.Kind == Editor {
			c.dock(t, id, 0.5)
		}
	}
	t.Shelf = nil
	for _, id := range t.Panes() {
		p := panes[id]
		if t.Wall != nil && id == t.Wall.Pane {
			c.Panes[id] = &Pane{ID: id, Kind: WallKind}
			continue
		}
		// Commands are not run again, so the windows of agents have nothing
		// left to do.
		if p == nil || p.Owner != "" || p.Kind == Editor && len(p.Files) == 0 && id != t.Notes {
			c.detach(t, id)
			t.settle(id)
			continue
		}
		p.Active = min(max(p.Active, 0), max(len(p.Files)-1, 0))
		c.Panes[id] = p
		if p.Kind != Terminal {
			continue
		}
		// A resumed agent prints its conversation again.
		input, history := p.Resume, ""
		if input == "" && c.Config.RestoreOutput {
			history = c.Store.LoadOutput(id)
		}
		if input != "" && c.Config.ResumeAgents {
			input += "\r"
		}
		c.startWith(p, input, history)
	}
	if t.Root == nil {
		if len(t.Panes()) == 0 {
			return false
		}
		t.Root = leaf(c.newTerminal(c.Home, "").ID)
	}
	return true
}

// ReloadConfig applies the settings again after they were edited.
func (c *Core) ReloadConfig() error {
	cfg, err := c.Store.Load(c.Home)
	if err != nil {
		return err
	}
	c.Config = cfg
	return nil
}

// Notify alerts the user, unless they turned that off. It takes the lock.
func (c *Core) Notify(title, body string) {
	c.Lock()
	on := c.Config.Notifications
	c.Unlock()
	if on {
		c.Alert(title, body)
	}
}

// Configure changes the settings and their file. The font size of the moment stays,
// unless it is what changes.
func (c *Core) Configure(change func(*config.Config)) error {
	cfg, err := c.Store.Load(c.Home)
	if err != nil {
		return err
	}
	size := cfg.FontSize
	change(&cfg)
	if err := c.Store.Save(cfg); err != nil {
		return err
	}
	if cfg.FontSize == size {
		cfg.FontSize = c.Config.FontSize
	}
	c.Config = cfg
	return nil
}

// SetColors gives terminals the colors they tell programs about.
func (c *Core) SetColors(fg, bg [3]uint8) {
	c.fg, c.bg = fg, bg
	for _, p := range c.Panes {
		if p.Screen != nil {
			p.Screen.SetColors(fg, bg)
		}
	}
}
