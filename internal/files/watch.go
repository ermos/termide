package files

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const watchDebounce = 120 * time.Millisecond

// Watcher reports directories whose content changed.
type Watcher struct {
	mu   sync.Mutex
	w    *fsnotify.Watcher
	dirs map[string]bool
}

func NewWatcher(onChange func(dirs []string)) (*Watcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	go func() {
		dirty := map[string]bool{}
		var timer <-chan time.Time
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if ev.Op == fsnotify.Chmod {
					continue
				}
				dirty[filepath.Dir(ev.Name)] = true
				if timer == nil {
					timer = time.After(watchDebounce)
				}
			case <-w.Errors: //nolint:errcheck // what was missed shows up on the next change
			case <-timer:
				dirs := make([]string, 0, len(dirty))
				for d := range dirty {
					dirs = append(dirs, d)
				}
				dirty, timer = map[string]bool{}, nil
				onChange(dirs)
			}
		}
	}()
	return &Watcher{w: w, dirs: map[string]bool{}}, nil
}

// Set replaces the watched directories.
func (w *Watcher) Set(dirs []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := map[string]bool{}
	for _, d := range dirs {
		if w.dirs[d] || w.w.Add(d) == nil {
			next[d] = true
		}
	}
	for d := range w.dirs {
		if !next[d] {
			_ = w.w.Remove(d)
		}
	}
	w.dirs = next
}

func (w *Watcher) Close() { _ = w.w.Close() }
