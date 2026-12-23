// Package term runs programs in pseudo terminals attached to an emulator.
package term

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/ermos/termide/internal/vt"
)

const (
	promptTimeout = 3 * time.Second
	killDelay     = 2 * time.Second
	// editorDelay lets the line editor take over the terminal after the prompt
	// mark. Typing sooner makes the kernel echo the input a second time.
	editorDelay = 80 * time.Millisecond
)

type Options struct {
	ID         string
	Argv       []string
	Env        []string
	CWD        string
	Cols, Rows int
	Scrollback int
	FG, BG     [3]uint8
	// Input is typed once the shell shows its first prompt.
	Input string
	// History is output to show before that of the shell.
	History string
}

// Callbacks run on the goroutine of the session, while its emulator is locked
// for all but Changed and Exit. They must return quickly.
type Callbacks struct {
	Changed   func(id string)
	Exit      func(id string, code int)
	Title     func(id, title string)
	CWD       func(id, dir string)
	Bell      func(id string)
	Notify    func(id, message string)
	Clipboard func(data []byte)
	Command   func(id string, started bool)
}

type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	cb       Callbacks
}

func NewManager(cb Callbacks) *Manager {
	return &Manager{sessions: map[string]*Session{}, cb: cb}
}

type Session struct {
	ID string
	VT *vt.Terminal

	cmd *exec.Cmd
	pty *os.File

	mu         sync.Mutex
	cond       *sync.Cond
	out        []byte // waiting to be written to the program
	closed     bool
	pending    string // typed at the next prompt
	lastOutput time.Time
	lastInput  time.Time
}

func (m *Manager) Start(o Options) (*Session, error) {
	if len(o.Argv) == 0 {
		return nil, errors.New("empty command")
	}
	s := &Session{ID: o.ID, pending: o.Input}
	s.cond = sync.NewCond(&s.mu)
	s.VT = vt.New(o.Cols, o.Rows, o.Scrollback, vt.Events{
		Reply:     s.write,
		Title:     func(v string) { m.cb.Title(o.ID, v) },
		CWD:       func(v string) { m.cb.CWD(o.ID, v) },
		Bell:      func() { m.cb.Bell(o.ID) },
		Notify:    func(v string) { m.cb.Notify(o.ID, v) },
		Clipboard: m.cb.Clipboard,
		Command:   func(started bool) { m.cb.Command(o.ID, started) },
		Prompt:    func() { time.AfterFunc(editorDelay, s.typePending) },
	})
	s.VT.SetColors(o.FG, o.BG)
	if o.History != "" {
		_, _ = s.VT.Write([]byte(o.History))
	}

	s.cmd = exec.Command(o.Argv[0], o.Argv[1:]...)
	s.cmd.Env, s.cmd.Dir = o.Env, o.CWD
	var err error
	s.pty, err = pty.StartWithSize(s.cmd, &pty.Winsize{Cols: uint16(max(o.Cols, 2)), Rows: uint16(max(o.Rows, 1))})
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.sessions[o.ID] = s
	m.mu.Unlock()

	go s.writeLoop()
	go m.readLoop(s)
	if o.Input != "" {
		time.AfterFunc(promptTimeout, s.typePending)
	}
	return s, nil
}

func (m *Manager) readLoop(s *Session) {
	chunk := make([]byte, 64<<10)
	for {
		n, err := s.pty.Read(chunk)
		if n > 0 {
			s.mu.Lock()
			s.lastOutput = time.Now()
			s.mu.Unlock()
			_, _ = s.VT.Write(chunk[:n])
			m.cb.Changed(s.ID)
		}
		if err != nil {
			break
		}
	}
	_ = s.cmd.Wait()
	s.mu.Lock()
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()
	_ = s.pty.Close()
	m.mu.Lock()
	delete(m.sessions, s.ID)
	m.mu.Unlock()
	m.cb.Exit(s.ID, s.cmd.ProcessState.ExitCode())
}

// writeLoop keeps slow programs from blocking the interface or the emulator.
func (s *Session) writeLoop() {
	for {
		s.mu.Lock()
		for len(s.out) == 0 && !s.closed {
			s.cond.Wait()
		}
		out, closed := s.out, s.closed
		s.out = nil
		s.mu.Unlock()
		if closed {
			return
		}
		if _, err := s.pty.Write(out); err != nil {
			return
		}
	}
}

func (s *Session) write(b []byte) {
	s.mu.Lock()
	s.out = append(s.out, b...)
	s.cond.Broadcast()
	s.mu.Unlock()
}

// Write sends user input to the program.
func (s *Session) Write(data string) {
	if data == "" {
		return
	}
	s.mu.Lock()
	s.lastInput = time.Now()
	s.mu.Unlock()
	s.write([]byte(data))
}

func (s *Session) typePending() {
	s.mu.Lock()
	text := s.pending
	s.pending = ""
	s.mu.Unlock()
	if text != "" {
		s.write([]byte(text))
	}
}

func (s *Session) Resize(cols, rows int) {
	s.VT.Resize(cols, rows)
	_ = s.control(func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	})
}

// CommandLine turns a command into what must be typed to run it. Line breaks
// would each run a part of it, so such commands go through eval.
func CommandLine(command string) string {
	command = strings.TrimSpace(command)
	if strings.ContainsAny(command, "\n\t\x1b\x03\x04") {
		r := strings.NewReplacer(`\`, `\\`, "'", `\'`, "\n", `\n`, "\t", `\t`, "\x1b", `\x1b`, "\x03", `\x03`, "\x04", `\x04`)
		command = "eval $'" + r.Replace(command) + "'"
	}
	return command + "\r"
}

func (m *Manager) Get(id string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// Close hangs the session up, then kills whatever ignored the hangup.
func (m *Manager) Close(id string) {
	s := m.Get(id)
	if s == nil {
		return
	}
	pid := s.cmd.Process.Pid
	if fg := s.foreground(); fg > 0 && fg != pid {
		_ = syscall.Kill(-fg, syscall.SIGHUP)
	}
	_ = syscall.Kill(-pid, syscall.SIGHUP)
	time.AfterFunc(killDelay, func() {
		if m.Get(id) == s {
			if fg := s.foreground(); fg > 0 && fg != pid {
				_ = syscall.Kill(-fg, syscall.SIGKILL)
			}
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
}

func (m *Manager) all() []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	return list
}

func (m *Manager) CloseAll() {
	for _, s := range m.all() {
		m.Close(s.ID)
	}
}

// AtShell reports whether the shell itself reads what is typed.
func (s *Session) AtShell() bool { return s.foreground() == s.cmd.Process.Pid }

func (s *Session) foreground() int {
	pgid := 0
	_ = s.control(func(fd int) (err error) {
		pgid, err = unix.IoctlGetInt(fd, unix.TIOCGPGRP)
		return err
	})
	return pgid
}

// control runs fn on the descriptor while preventing a concurrent close.
func (s *Session) control(fn func(fd int) error) error {
	conn, err := s.pty.SyscallConn()
	if err != nil {
		return err
	}
	var inner error
	if err := conn.Control(func(fd uintptr) { inner = fn(int(fd)) }); err != nil {
		return err
	}
	return inner
}

// Processes maps what runs in the sessions, without the shells, to their IDs.
func (m *Manager) Processes() map[int]string {
	shells := map[int]string{}
	for _, s := range m.all() {
		shells[s.cmd.Process.Pid] = s.ID
	}
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	parents := map[int]int{}
	for _, p := range all {
		parents[int(p.Proc.P_pid)] = int(p.Eproc.Ppid)
	}
	owned := map[int]string{}
	for pid := range parents {
		if shells[pid] != "" {
			continue
		}
		// A server may have lost its parent, or have left the session.
		if sid, err := unix.Getsid(pid); err == nil && shells[sid] != "" {
			owned[pid] = shells[sid]
			continue
		}
		at := pid
		for range 32 {
			if at = parents[at]; at <= 1 {
				break
			}
			if shells[at] != "" {
				owned[pid] = shells[at]
				break
			}
		}
	}
	return owned
}

// Stop asks a process to end. Unless alone is set, its whole job is interrupted
// first, as Ctrl+C does.
func (m *Manager) Stop(pid int, alone bool) error {
	if pid <= 1 {
		return errors.New("no such process")
	}
	if !alone {
		group, err := unix.Getpgid(pid)
		sid, _ := unix.Getsid(pid)
		if err == nil && group > 1 && group != sid && m.Processes()[pid] != "" {
			return syscall.Kill(-group, syscall.SIGINT)
		}
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

// Activity describes what a terminal is running right now.
type Activity struct {
	ID         string
	Argv       []string // nil when the shell itself is in the foreground
	LastOutput time.Time
	LastInput  time.Time
}

func (m *Manager) Activities() []Activity {
	list := m.all()
	out := make([]Activity, 0, len(list))
	for _, s := range list {
		s.mu.Lock()
		a := Activity{ID: s.ID, LastOutput: s.lastOutput, LastInput: s.lastInput}
		s.mu.Unlock()
		if fg := s.foreground(); fg > 0 && fg != s.cmd.Process.Pid {
			a.Argv = processArgv(fg)
		}
		out = append(out, a)
	}
	return out
}

// processArgv reads the argument vector of a process through sysctl, which
// avoids forking ps on every poll.
func processArgv(pid int) []string {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return nil
	}
	argc := int(raw[0]) | int(raw[1])<<8 | int(raw[2])<<16 | int(raw[3])<<24
	raw = raw[4:]
	end := bytes.IndexByte(raw, 0)
	if end < 0 {
		return nil
	}
	raw = bytes.TrimLeft(raw[end:], "\x00")
	argv := make([]string, 0, min(argc, 8))
	for len(argv) < min(argc, 8) {
		end = bytes.IndexByte(raw, 0)
		if end < 0 {
			break
		}
		argv = append(argv, string(raw[:end]))
		raw = raw[end+1:]
	}
	return argv
}
