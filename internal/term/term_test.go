package term

import (
	"strings"
	"testing"
	"time"
)

func start(t *testing.T, script string) (*Manager, *Session, <-chan int) {
	t.Helper()
	exited := make(chan int, 1)
	m := NewManager(Callbacks{
		Changed: func(string) {},
		Exit:    func(_ string, code int) { exited <- code },
	})
	s, err := m.Start(Options{ID: "a", Argv: []string{"/bin/sh", "-c", script}, Cols: 80, Rows: 24, Scrollback: 100})
	if err != nil {
		t.Fatal(err)
	}
	return m, s, exited
}

// The end of a long output must be on screen by the time the exit is reported.
func TestOutputIsCompleteAtExit(t *testing.T) {
	_, s, exited := start(t, "seq 1 200000; exit 7")
	select {
	case code := <-exited:
		if code != 7 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still running")
	}
	if got := s.VT.Tail(2); got != "199999\n200000" {
		t.Errorf("last lines %q", got)
	}
}

// A program that stops reading must not block whoever writes to it.
func TestWriteNeverBlocks(t *testing.T) {
	m, s, exited := start(t, "stty raw -echo; sleep 30")
	done := make(chan struct{})
	go func() {
		s.Write(strings.Repeat("x", 1<<20))
		s.Write("y")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked")
	}
	m.Close("a")
	<-exited
}

func TestCloseKillsStubbornProcess(t *testing.T) {
	m, _, exited := start(t, "trap '' HUP TERM; while :; do sleep 0.1; done")
	time.Sleep(200 * time.Millisecond)
	m.Close("a")
	select {
	case <-exited:
	case <-time.After(killDelay + 3*time.Second):
		t.Fatal("process survived")
	}
}

func TestCommandLine(t *testing.T) {
	for in, want := range map[string]string{
		" ls -l ":            "ls -l\r",
		"echo 'a'\necho \\b": `eval $'echo \'a\'\necho \\b'` + "\r",
	} {
		if got := CommandLine(in); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}
