package web

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"html/template"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	watchGap = 400 * time.Millisecond
	maxSeen  = 2000
)

// Site serves a folder on this machine only.
type Site struct {
	Dir string
	URL string // ends with a slash

	root    *os.Root
	ln      net.Listener
	stop    chan struct{}
	changed func()

	mu   sync.Mutex
	seen map[string]string // files that were asked, and what they were
}

// Serve starts the server of a folder. changed is called when a file that it
// served is not the same anymore.
func Serve(dir string, changed func()) (*Site, error) {
	root, err := os.OpenRoot(dir) // links do not lead out of it
	if err != nil {
		return nil, err
	}
	// The same folder gets the same port, if it is free, as what pages store
	// depends on it.
	h := fnv.New32a()
	_, _ = h.Write([]byte(dir))
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 41000+h.Sum32()%8000))
	if err != nil {
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return nil, errors.Join(err, root.Close())
		}
	}
	s := &Site{Dir: dir, root: root, ln: ln, stop: make(chan struct{}), changed: changed, seen: map[string]string{}}
	s.URL = fmt.Sprintf("http://localhost:%d/", ln.Addr().(*net.TCPAddr).Port)
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	go s.watch()
	return s, nil
}

// Address returns that of a file of the folder.
func (s *Site) Address(file string) string {
	rel, err := filepath.Rel(s.Dir, file)
	if err != nil || rel == "." {
		return s.URL
	}
	return s.URL + (&url.URL{Path: filepath.ToSlash(rel)}).EscapedPath()
}

// Close stops the server.
func (s *Site) Close() {
	close(s.stop)
	_ = s.ln.Close()
	_ = s.root.Close()
}

func (s *Site) stamp(name string) string {
	info, err := s.root.Stat(name)
	if err != nil {
		return ""
	}
	return fmt.Sprint(info.ModTime().UnixNano(), " ", info.Size())
}

func (s *Site) note(name string) {
	stamp := s.stamp(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.seen) < maxSeen {
		s.seen[name] = stamp
	}
}

func (s *Site) watch() {
	for {
		select {
		case <-s.stop:
			return
		case <-time.After(watchGap):
		}
		s.mu.Lock()
		was := make(map[string]string, len(s.seen))
		for name, stamp := range s.seen {
			was[name] = stamp
		}
		s.mu.Unlock()
		for name, stamp := range was {
			if s.stamp(name) != stamp {
				s.mu.Lock()
				clear(s.seen) // the page asks again for what it still uses
				s.mu.Unlock()
				s.changed()
				break
			}
		}
	}
}

func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Another name means that a site of the web leads here to read the folder.
	port := fmt.Sprint(s.ln.Addr().(*net.TCPAddr).Port)
	if r.Host != "localhost:"+port && r.Host != "127.0.0.1:"+port {
		http.Error(w, "unknown host", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "this server only reads files", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "."
	}
	if hidden(name) {
		s.missing(w, r.URL.Path)
		return
	}
	info, err := s.root.Stat(name)
	if err != nil {
		s.note(name) // it may come
		s.missing(w, r.URL.Path)
		return
	}
	if info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			to := url.URL{Path: "/" + name + "/", RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, to.String(), http.StatusFound)
			return
		}
		index := ""
		for _, n := range []string{"index.html", "index.htm"} {
			if i, err := s.root.Stat(path.Join(name, n)); err == nil && !i.IsDir() {
				index = path.Join(name, n)
				break
			}
		}
		if index == "" {
			s.note(name)
			s.list(w, name)
			return
		}
		name = index
	}
	s.note(name)
	f, err := s.root.Open(name)
	if err != nil {
		http.Error(w, "this file cannot be read", http.StatusForbidden)
		return
	}
	defer func() { _ = f.Close() }()
	if info, err = f.Stat(); err != nil || !info.Mode().IsRegular() {
		http.Error(w, "this is not a file", http.StatusForbidden)
		return
	}
	start := make([]byte, 512)
	n, _ := io.ReadFull(f, start)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "this file cannot be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType(name, start[:n]))
	http.ServeContent(w, r, "", info.ModTime(), f)
}

type listed struct {
	Name, Link, Size, Time string
	Dir                    bool
}

type listing struct {
	Path, Note string
	Up         bool
	Files      []listed
}

func (s *Site) list(w http.ResponseWriter, dir string) {
	entries, err := fs.ReadDir(s.root.FS(), dir)
	if err != nil {
		http.Error(w, "this folder cannot be read", http.StatusForbidden)
		return
	}
	l := listing{Path: "/" + strings.TrimPrefix(dir, "."), Up: dir != "."}
	for _, e := range entries {
		info, err := s.root.Stat(path.Join(dir, e.Name())) // of what a link leads to
		if hidden(e.Name()) || err != nil {
			continue
		}
		f := listed{Name: e.Name(), Link: "./" + url.PathEscape(e.Name()), Time: info.ModTime().Format("2006-01-02 15:04"), Dir: info.IsDir()}
		if f.Dir {
			f.Name, f.Link = f.Name+"/", f.Link+"/"
		} else {
			f.Size = size(info.Size())
		}
		l.Files = append(l.Files, f)
	}
	sort.SliceStable(l.Files, func(i, j int) bool {
		a, b := l.Files[i], l.Files[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	if len(l.Files) == 0 {
		l.Note = "This folder is empty."
	}
	render(w, http.StatusOK, l)
}

func (s *Site) missing(w http.ResponseWriter, name string) {
	render(w, http.StatusNotFound, listing{Path: name, Note: "There is nothing at this address.", Up: name != "/"})
}

func size(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if i == 0 || v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func render(w http.ResponseWriter, status int, l listing) {
	var b bytes.Buffer
	if err := listTemplate.Execute(&b, l); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}

var listTemplate = template.Must(template.New("list").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>{{.Path}}</title>
<style>
:root { color-scheme: light dark; --bg: light-dark(#fff, #0e0e0f); --text: light-dark(#0e0e0f, #f2f2f2); --dim: light-dark(#68686e, #8d8d93); --line: light-dark(#e4e4e6, #212123); --on: light-dark(#f1f1f2, #1d1d1f) }
body { margin: 0; padding: 28px 32px; background: var(--bg); color: var(--text); font: 13px/1.5 Menlo, monospace }
h1 { margin: 0 0 18px; font-size: 15px; overflow-wrap: anywhere }
table { width: 100%; max-width: 860px; border-collapse: collapse }
th { text-align: left; font-weight: normal; color: var(--dim); border-bottom: 1px solid var(--line) }
th, td { padding: 5px 10px }
td { color: var(--dim); white-space: nowrap }
td:first-child { width: 100%; white-space: normal; overflow-wrap: anywhere }
tr:hover td { background: var(--on) }
.size { text-align: right }
a { color: var(--text); text-decoration: none }
a:hover, a:focus-visible { text-decoration: underline }
.dir a { font-weight: bold }
p { color: var(--dim) }
</style></head><body>
<h1>{{.Path}}</h1>
{{if .Note}}<p>{{.Note}}</p>{{end}}
{{if or .Up .Files}}<table>
{{if .Files}}<tr><th>Name</th><th>Modified</th><th class="size">Size</th></tr>{{end}}
{{if .Up}}<tr class="dir"><td><a href="../">../</a></td><td></td><td></td></tr>{{end}}
{{range .Files}}<tr{{if .Dir}} class="dir"{{end}}><td><a href="{{.Link}}">{{.Name}}</a></td><td>{{.Time}}</td><td class="size">{{.Size}}</td></tr>
{{end}}</table>{{end}}
</body></html>
`))

// Address reads what the user typed as an address of the web: localhost:3000,
// :3000 and example.com work without http.
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, ":") {
		s = "localhost" + s
	}
	if !strings.Contains(s, "://") {
		host, _, _ := strings.Cut(s, "/")
		name, _, _ := strings.Cut(host, ":")
		scheme := "https://"
		if name == "localhost" || strings.HasSuffix(name, ".localhost") || net.ParseIP(name) != nil {
			scheme = "http://"
		} else if !strings.Contains(name, ".") {
			return "", fmt.Errorf("%q is not an address", s)
		}
		s = scheme + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || strings.Contains(u.Host, " ") {
		return "", fmt.Errorf("%q is not an address of the web", s)
	}
	return u.String(), nil
}
