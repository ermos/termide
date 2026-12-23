// Package web shows web pages: it serves folders and drives Chrome without a window.
package web

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrNoChrome tells that there is nothing to draw pages with.
var ErrNoChrome = errors.New("install Google Chrome to show web pages")

const callTimeout = 15 * time.Second

// Browser is a Chrome of its own, apart from the one of the user. It speaks the
// DevTools protocol over pipes, so no port is open and it ends with Termide.
type Browser struct {
	dir string

	mu    sync.Mutex
	cmd   *exec.Cmd
	in    *os.File
	done  chan struct{} // closed when it ended
	next  int
	calls map[int]chan reply
	pages map[string]*Page // by session
	ours  map[string]bool  // targets that show a page
}

type reply struct {
	Result json.RawMessage
	Error  *struct{ Message string }
}

type message struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type params = map[string]any

// NewBrowser prepares a browser that keeps its data in a folder. It starts with
// the first page.
func NewBrowser(dir string) *Browser { return &Browser{dir: dir} }

// Find returns the program to draw pages with, or an empty string.
func Find() string {
	if path := os.Getenv("TERMIDE_CHROME"); path != "" {
		return path
	}
	home, _ := os.UserHomeDir()
	for _, name := range []string{"Google Chrome", "Chromium", "Brave Browser", "Microsoft Edge", "Google Chrome Canary"} {
		for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
			path := filepath.Join(root, name+".app", "Contents", "MacOS", name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

// density is how many pixels of the pages make one of CSS. It cannot change once
// Chrome runs, and is reduced on other screens.
const density = 2

func (b *Browser) start() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd != nil {
		return nil
	}
	path := Find()
	if path == "" {
		return ErrNoChrome
	}
	dir := b.dir
	if inUse(dir) {
		dir += "-" + strconv.Itoa(os.Getpid()) // of another Termide, and Chrome does not share it
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	theirIn, in, err := os.Pipe()
	if err != nil {
		return err
	}
	out, theirOut, err := os.Pipe()
	if err != nil {
		return errors.Join(err, theirIn.Close(), in.Close())
	}
	cmd := exec.Command(path,
		"--headless=new", "--remote-debugging-pipe", "--user-data-dir="+dir, "--no-first-run",
		"--no-default-browser-check", "--disable-sync", "--disable-component-update", "--disable-default-apps", "--disable-extensions",
		"--force-color-profile=srgb", "--use-mock-keychain", "--force-device-scale-factor="+strconv.Itoa(density), "about:blank",
	)
	cmd.ExtraFiles = []*os.File{theirIn, theirOut}
	err = cmd.Start()
	_, _ = theirIn.Close(), theirOut.Close()
	if err != nil {
		return errors.Join(err, in.Close(), out.Close())
	}
	b.cmd, b.in, b.done = cmd, in, make(chan struct{})
	b.calls, b.pages, b.ours = map[int]chan reply{}, map[string]*Page{}, map[string]bool{}
	go func() {
		b.read(out)
		_ = cmd.Wait()
		if dir != b.dir {
			_ = os.RemoveAll(dir)
		}
		b.ended()
	}()
	return nil
}

// inUse tells whether a running Chrome has the folder.
func inUse(dir string) bool {
	owner, err := os.Readlink(filepath.Join(dir, "SingletonLock")) // host-pid
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(owner[strings.LastIndexByte(owner, '-')+1:])
	return err == nil && syscall.Kill(pid, 0) == nil
}

func (b *Browser) read(out *os.File) {
	defer func() { _ = out.Close() }()
	r := bufio.NewReaderSize(out, 1<<20)
	for {
		data, err := r.ReadBytes(0)
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(data[:len(data)-1], &m) != nil {
			continue
		}
		b.mu.Lock()
		if m.ID != 0 {
			ch := b.calls[m.ID]
			delete(b.calls, m.ID)
			b.mu.Unlock()
			if ch != nil {
				ch <- reply{m.Result, (*struct{ Message string })(m.Error)}
			}
			continue
		}
		p := b.pages[m.SessionID]
		b.mu.Unlock()
		if p != nil {
			p.event(m.Method, m.Params)
		} else if m.Method == "Target.targetCreated" {
			b.stray(m.Params)
		}
	}
}

// stray closes the windows that pages open by themselves. Termide opens its own
// instead, see Page.event.
func (b *Browser) stray(data json.RawMessage) {
	var e struct {
		TargetInfo struct{ TargetID, Type string }
	}
	if json.Unmarshal(data, &e) != nil || e.TargetInfo.Type != "page" {
		return
	}
	id := e.TargetInfo.TargetID
	time.AfterFunc(time.Second, func() {
		b.mu.Lock()
		ours := b.ours[id]
		b.mu.Unlock()
		if !ours {
			_ = b.send("", "Target.closeTarget", params{"targetId": id}, nil)
		}
	})
}

func (b *Browser) ended() {
	b.mu.Lock()
	pages, calls := b.pages, b.calls
	_ = b.in.Close()
	close(b.done)
	b.cmd, b.pages, b.calls = nil, nil, nil
	b.mu.Unlock()
	for _, ch := range calls {
		ch <- reply{Error: &struct{ Message string }{"the browser stopped"}}
	}
	for _, p := range pages {
		p.gone()
	}
}

// send writes a command. ch gets the answer, if it is not nil.
func (b *Browser) send(session, method string, args params, ch chan reply) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd == nil {
		return errors.New("the browser is not running")
	}
	b.next++
	m := params{"id": b.next, "method": method, "params": args}
	if args == nil {
		m["params"] = params{}
	}
	if session != "" {
		m["sessionId"] = session
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if ch != nil {
		b.calls[b.next] = ch
	}
	_, err = b.in.Write(append(data, 0))
	return err
}

func (b *Browser) call(session, method string, args params, result any) error {
	ch := make(chan reply, 1)
	if err := b.send(session, method, args, ch); err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return errors.New(r.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(r.Result, result)
	case <-time.After(callTimeout):
		return errors.New("the browser does not answer")
	}
}

// Close ends the browser, giving it a moment to write its data.
func (b *Browser) Close() {
	b.mu.Lock()
	cmd, done := b.cmd, b.done
	b.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = b.send("", "Browser.close", nil, nil)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
	}
}
