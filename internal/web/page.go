package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io/fs"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxLogs = 200
	// popupTime is how long after an action a page may open another one.
	popupTime = 2 * time.Second
	hoverGap  = 80 * time.Millisecond
)

// Options tells what a page shows and what it may do.
type Options struct {
	URL   string
	Dark  bool
	Theme map[string]string // colors given to plugins

	// For plugins.
	Files  fs.FS
	Origin string // where Files are, see Pack.Origin
	Online bool   // it may use the network
	Call   func(method string, args json.RawMessage) (any, error)

	// Called without any lock.
	Changed func()
	Open    func(url string) // in another window
	Say     func(text string)
}

// Info is the state of a page.
type Info struct {
	URL, Title    string
	Loading       bool
	Back, Forward bool
	Err           string // why it cannot be shown
	Errors        int    // in the console
	Cursor        string // of CSS
	Link          string // under the pointer
	Dialog        *Dialog
	Files         *Files
}

// Dialog is a question asked by a page: alert, confirm, prompt or beforeunload.
type Dialog struct{ Type, Message, Default string }

// Files is a request of a page for files of the user.
type Files struct {
	Many bool
	node int
}

// Log is a line of the console.
type Log struct {
	Level, Text string // log, warning, error…
}

// Page is a web page that is drawn without a window.
type Page struct {
	b *Browser
	o Options

	mu          sync.Mutex
	target      string
	session     string
	closed      bool
	info        Info
	size        image.Point
	mobile      bool
	frames      []frame
	sent, shown int // orders of the last frame of Chrome and of the last one taken
	logs        []Log
	contexts    map[int]string // their origin
	history     []int
	at          int
	acted       time.Time
	hoverAt     time.Time
	keys        map[string]Key // held
}

type frame struct {
	image *image.RGBA
	id    int
	order int // they are decoded side by side, so a late one may come first
}

// Open starts to show a page. It returns at once.
func (b *Browser) Open(o Options) *Page {
	p := &Page{b: b, o: o, size: image.Pt(900, 700), keys: map[string]Key{}}
	p.info.URL, p.info.Loading = o.URL, true
	go p.open()
	return p
}

func (p *Page) open() {
	err := p.attach()
	p.mu.Lock()
	if p.info.Loading = err == nil; err != nil {
		p.info.Err = err.Error()
	}
	p.mu.Unlock()
	p.o.Changed()
}

func (p *Page) attach() error {
	if err := p.b.start(); err != nil {
		return err
	}
	for _, c := range []struct {
		method string
		args   params
	}{
		{"Target.setDiscoverTargets", params{"discover": true}},
		{"Browser.setDownloadBehavior", params{"behavior": "deny"}},
	} {
		if err := p.b.call("", c.method, c.args, nil); err != nil {
			return err
		}
	}
	var made struct{ TargetID string }
	if err := p.b.call("", "Target.createTarget", params{"url": "about:blank"}, &made); err != nil {
		return err
	}
	p.b.mu.Lock()
	p.b.ours[made.TargetID] = true
	p.b.mu.Unlock()
	var on struct{ SessionID string }
	if err := p.b.call("", "Target.attachToTarget", params{"targetId": made.TargetID, "flatten": true}, &on); err != nil {
		return err
	}
	p.b.mu.Lock()
	if p.b.pages != nil {
		p.b.pages[on.SessionID] = p
	}
	p.b.mu.Unlock()
	p.mu.Lock()
	p.target, p.session, p.contexts = made.TargetID, on.SessionID, map[int]string{}
	p.frames, p.info.Err = nil, ""
	closed, url := p.closed, p.info.URL
	p.mu.Unlock()
	if closed {
		p.Close()
		return nil
	}
	setup := []struct {
		method string
		args   params
	}{
		{"Page.enable", nil},
		{"Runtime.enable", nil},
		{"Log.enable", nil},
		{"Emulation.setFocusEmulationEnabled", params{"enabled": true}},
		{"Page.setInterceptFileChooserDialog", params{"enabled": true}},
		{"Page.addScriptToEvaluateOnNewDocument", params{"source": pickers}},
		{"Runtime.addBinding", params{"name": titled, "executionContextName": world}},
		{"Page.addScriptToEvaluateOnNewDocument", params{"source": titles, "worldName": world}},
	}
	if p.o.Files != nil {
		setup = append(setup, []struct {
			method string
			args   params
		}{
			{"Fetch.enable", params{"patterns": []params{{"urlPattern": "*"}}}},
			{"Runtime.addBinding", params{"name": binding}},
			{"Page.addScriptToEvaluateOnNewDocument", params{"source": p.bridge()}},
		}...)
	}
	for _, c := range setup {
		if err := p.b.call(on.SessionID, c.method, c.args, nil); err != nil {
			return fmt.Errorf("%s: %w", c.method, err)
		}
	}
	p.SetTheme(p.o.Dark, p.o.Theme)
	p.measure()
	p.Go(url)
	return nil
}

// pickers makes the page itself draw the lists of choices, as there is no window to
// show those of the system.
const pickers = `(() => {
	const sheet = new CSSStyleSheet();
	sheet.replaceSync(":where(select:not([multiple], [size])), :where(select)::picker(select) { appearance: base-select }");
	document.adoptedStyleSheets = [sheet];
})()`

// titles follows the title of the page, which scripts change without telling. It
// runs in a world that the page does not see.
const (
	world  = "termide"
	titled = "__termideTitle"
	titles = `if (top === self) {
	let last;
	setInterval(() => { if (last !== document.title) __termideTitle(last = document.title); }, 300);
}`
)

func (p *Page) do(method string, args params) {
	p.mu.Lock()
	session := p.session
	p.mu.Unlock()
	if session != "" {
		_ = p.b.send(session, method, args, nil)
	}
}

func (p *Page) change(fn func()) {
	p.mu.Lock()
	fn()
	p.mu.Unlock()
	p.o.Changed()
}

// Info returns the state of the page.
func (p *Page) Info() Info {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.info
}

// Logs returns the last lines of the console.
func (p *Page) Logs() []Log {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.logs)
}

/* Navigation */

// Go shows another address.
func (p *Page) Go(url string) {
	p.change(func() { p.info.URL, p.info.Loading, p.acted = url, true, time.Now() })
	p.do("Page.navigate", params{"url": url})
}

// Reload loads the page again, starting the browser if it stopped.
func (p *Page) Reload() {
	p.mu.Lock()
	gone := p.session == ""
	p.info.Loading = true
	p.mu.Unlock()
	if gone {
		go p.open()
		return
	}
	p.do("Page.reload", params{"ignoreCache": true})
}

// Move goes back or forward in the history.
func (p *Page) Move(step int) {
	p.mu.Lock()
	i := p.at + step
	if i < 0 || i >= len(p.history) {
		p.mu.Unlock()
		return
	}
	id := p.history[i]
	p.mu.Unlock()
	p.do("Page.navigateToHistoryEntry", params{"entryId": id})
}

func (p *Page) readHistory() {
	var h struct {
		CurrentIndex int
		Entries      []struct {
			ID         int
			URL, Title string
		}
	}
	if p.call("Page.getNavigationHistory", nil, &h) != nil || h.CurrentIndex >= len(h.Entries) {
		return
	}
	p.change(func() {
		p.history, p.at = nil, h.CurrentIndex
		for _, e := range h.Entries {
			p.history = append(p.history, e.ID)
		}
		now := h.Entries[h.CurrentIndex]
		p.info.URL, p.info.Title = now.URL, now.Title
		first := 0
		if h.Entries[0].URL == "about:blank" {
			first = 1 // from before the first page
		}
		p.info.Back, p.info.Forward = h.CurrentIndex > first, h.CurrentIndex < len(h.Entries)-1
	})
}

func (p *Page) call(method string, args params, result any) error {
	p.mu.Lock()
	session := p.session
	p.mu.Unlock()
	if session == "" {
		return errors.New("the page is not open")
	}
	return p.b.call(session, method, args, result)
}

// eval runs a script in the page and reads its result.
func (p *Page) eval(script string, result any) error {
	var r struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct{ Text string }
	}
	if err := p.call("Runtime.evaluate", params{"expression": script, "returnByValue": true}, &r); err != nil {
		return err
	}
	if r.ExceptionDetails != nil {
		return errors.New(r.ExceptionDetails.Text)
	}
	if len(r.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(r.Result.Value, result)
}

// Settle waits until the page is loaded, for a limited time.
func (p *Page) Settle(limit time.Duration) {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if !p.Info().Loading {
			time.Sleep(200 * time.Millisecond) // for what its scripts do next
			return
		}
	}
}

// Text returns what can be read in the page.
func (p *Page) Text() (string, error) {
	var s string
	err := p.eval("document.body ? document.body.innerText : ''", &s)
	return s, err
}

// Selection returns the selected text.
func (p *Page) Selection() string {
	var s string
	_ = p.eval(`(() => {
		const e = document.activeElement;
		if (e && typeof e.selectionStart === "number" && e.type !== "password") return e.value.slice(e.selectionStart, e.selectionEnd);
		return String(getSelection());
	})()`, &s)
	return s
}

// Close ends the page.
func (p *Page) Close() {
	p.mu.Lock()
	target, session := p.target, p.session
	p.closed, p.session = true, ""
	p.mu.Unlock()
	if target == "" {
		return
	}
	p.b.mu.Lock()
	delete(p.b.pages, session)
	delete(p.b.ours, target)
	p.b.mu.Unlock()
	_ = p.b.send("", "Target.closeTarget", params{"targetId": target}, nil)
}

// gone is called when the browser stopped.
func (p *Page) gone() {
	p.change(func() {
		p.session, p.target, p.info.Loading, p.info.Dialog, p.info.Files = "", "", false, nil, nil
		if !p.closed {
			p.info.Err = "Chrome stopped"
		}
	})
}

/* Drawing */

// Resize sets the size of the page in pixels of CSS.
func (p *Page) Resize(size image.Point, mobile bool) {
	size = image.Pt(max(size.X, 50), max(size.Y, 50))
	p.mu.Lock()
	same := p.size == size && p.mobile == mobile
	p.size, p.mobile = size, mobile
	p.mu.Unlock()
	if !same {
		p.measure()
	}
}

func (p *Page) measure() {
	p.mu.Lock()
	size, mobile := p.size, p.mobile
	p.mu.Unlock()
	// A density of zero keeps that of the browser: images are blurred with another.
	p.do("Emulation.setDeviceMetricsOverride", params{"width": size.X, "height": size.Y, "deviceScaleFactor": 0, "mobile": mobile})
	// A page that does not move sends no image of its new size, unless it starts again.
	p.do("Page.stopScreencast", nil)
	p.do("Page.startScreencast", params{"format": "jpeg", "quality": 94, "maxWidth": 8192, "maxHeight": 8192})
}

// Frame returns the last image of the page, or nil if it did not change. Chrome
// draws no more of them until they are taken, so a page out of sight costs little.
func (p *Page) Frame() *image.RGBA {
	p.mu.Lock()
	list := p.frames
	p.frames = nil
	var last *image.RGBA
	for _, f := range list {
		if f.order > p.shown {
			last, p.shown = f.image, f.order
		}
	}
	p.mu.Unlock()
	for _, f := range list {
		p.do("Page.screencastFrameAck", params{"sessionId": f.id})
	}
	return last
}

// Scale is how many pixels of an image make one of CSS.
const Scale = density

func (p *Page) addFrame(data []byte, id, order int) {
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		p.do("Page.screencastFrameAck", params{"sessionId": id})
		return
	}
	out := image.NewRGBA(image.Rectangle{Max: img.Bounds().Size()})
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
	p.change(func() { p.frames = append(p.frames, frame{out, id, order}) })
}

// SetTheme tells the page which colors the user prefers.
func (p *Page) SetTheme(dark bool, colors map[string]string) {
	p.mu.Lock()
	p.o.Dark, p.o.Theme = dark, colors
	p.mu.Unlock()
	scheme := "light"
	if dark {
		scheme = "dark"
	}
	p.do("Emulation.setEmulatedMedia", params{"features": []params{{"name": "prefers-color-scheme", "value": scheme}}})
	if p.o.Files != nil {
		p.Emit("theme", colors)
	}
}

/* Events */

func (p *Page) event(method string, data json.RawMessage) {
	switch method {
	case "Page.screencastFrame":
		var e struct {
			Data      []byte
			SessionID int
		}
		if json.Unmarshal(data, &e) == nil {
			p.mu.Lock()
			p.sent++
			order := p.sent
			p.mu.Unlock()
			go p.addFrame(e.Data, e.SessionID, order)
		}
	case "Page.frameStartedLoading", "Page.frameStoppedLoading":
		var e struct{ FrameID string }
		if json.Unmarshal(data, &e) != nil || !p.isMain(e.FrameID) {
			return
		}
		p.change(func() { p.info.Loading = method == "Page.frameStartedLoading" })
		go p.readHistory()
	case "Page.frameNavigated":
		var e struct {
			Frame struct{ ID, ParentID, URL string }
		}
		if json.Unmarshal(data, &e) != nil || e.Frame.ParentID != "" {
			return
		}
		p.change(func() {
			p.info.URL, p.info.Errors, p.info.Link, p.info.Dialog, p.info.Files = e.Frame.URL, 0, "", nil, nil
			p.logs = nil
		})
		go p.readHistory()
	case "Page.navigatedWithinDocument":
		go p.readHistory()
	case "Page.windowOpen":
		var e struct{ URL string }
		p.mu.Lock()
		asked := time.Since(p.acted) < popupTime
		p.acted = time.Time{}
		p.mu.Unlock()
		if json.Unmarshal(data, &e) == nil && asked && onWeb(e.URL) {
			go p.o.Open(e.URL)
		}
	case "Page.downloadWillBegin":
		go p.o.Say("Files are not downloaded here, open the page in your browser for that")
	case "Page.javascriptDialogOpening":
		var e struct{ Type, Message, DefaultPrompt string }
		if json.Unmarshal(data, &e) == nil {
			p.change(func() { p.info.Dialog = &Dialog{e.Type, e.Message, e.DefaultPrompt} })
		}
	case "Page.javascriptDialogClosed":
		p.change(func() { p.info.Dialog = nil })
	case "Page.fileChooserOpened":
		var e struct {
			Mode          string
			BackendNodeID int
		}
		if json.Unmarshal(data, &e) == nil {
			p.change(func() { p.info.Files = &Files{e.Mode == "selectMultiple", e.BackendNodeID} })
		}
	case "Inspector.targetCrashed":
		p.Close()
		p.change(func() { p.closed, p.target, p.info.Loading, p.info.Err = false, "", false, "This page crashed" })
	case "Runtime.executionContextCreated":
		var e struct {
			Context struct {
				ID     int
				Origin string
			}
		}
		if json.Unmarshal(data, &e) == nil {
			p.mu.Lock()
			p.contexts[e.Context.ID] = e.Context.Origin
			p.mu.Unlock()
		}
	case "Runtime.executionContextDestroyed":
		var e struct{ ExecutionContextID int }
		if json.Unmarshal(data, &e) == nil {
			p.mu.Lock()
			delete(p.contexts, e.ExecutionContextID)
			p.mu.Unlock()
		}
	case "Runtime.executionContextsCleared":
		p.mu.Lock()
		clear(p.contexts)
		p.mu.Unlock()
	case "Runtime.bindingCalled":
		var e struct {
			Name, Payload      string
			ExecutionContextID int
		}
		switch {
		case json.Unmarshal(data, &e) != nil:
		case e.Name == titled:
			p.change(func() { p.info.Title = e.Payload })
		case e.Name == binding:
			go p.asked(e.ExecutionContextID, e.Payload)
		}
	case "Fetch.requestPaused":
		var e paused
		if json.Unmarshal(data, &e) == nil {
			go p.fetch(e)
		}
	case "Runtime.consoleAPICalled", "Runtime.exceptionThrown", "Log.entryAdded":
		if l, ok := readLog(method, data); ok {
			p.change(func() {
				if p.logs = append(p.logs, l); len(p.logs) > maxLogs {
					p.logs = p.logs[1:]
				}
				if l.Level == "error" {
					p.info.Errors++
				}
			})
		}
	}
}

// isMain tells whether a frame is the page itself, whose frame has the id of the
// target.
func (p *Page) isMain(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.target == id
}

func onWeb(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func readLog(method string, data json.RawMessage) (Log, bool) {
	where := func(link string, line int) string {
		u, err := url.Parse(link)
		if link == "" || err != nil {
			return ""
		}
		return fmt.Sprintf("  (%s:%d)", strings.TrimPrefix(u.Path, "/"), line+1)
	}
	switch method {
	case "Runtime.consoleAPICalled":
		var e struct {
			Type string
			Args []struct {
				Value       any
				Description string
				Preview     *struct {
					Subtype    string
					Properties []struct{ Name, Value string }
				}
			}
		}
		if json.Unmarshal(data, &e) != nil {
			return Log{}, false
		}
		var parts []string
		for _, a := range e.Args {
			switch {
			case a.Preview != nil && a.Preview.Subtype != "error" && len(a.Preview.Properties) > 0:
				var in []string
				for _, f := range a.Preview.Properties {
					in = append(in, f.Name+": "+f.Value)
				}
				parts = append(parts, "{"+strings.Join(in, ", ")+"}")
			case a.Description != "":
				parts = append(parts, a.Description)
			default:
				parts = append(parts, fmt.Sprint(a.Value))
			}
		}
		return Log{e.Type, strings.Join(parts, " ")}, true
	case "Runtime.exceptionThrown":
		var e struct {
			ExceptionDetails struct {
				Text, URL  string
				LineNumber int
				Exception  struct{ Description string }
			}
		}
		if json.Unmarshal(data, &e) != nil {
			return Log{}, false
		}
		d := e.ExceptionDetails
		text, _, _ := strings.Cut(d.Exception.Description, "\n")
		if text == "" {
			text = d.Text
		}
		return Log{"error", text + where(d.URL, d.LineNumber)}, true
	}
	var e struct {
		Entry struct{ Level, Text, URL string }
	}
	if json.Unmarshal(data, &e) != nil || strings.HasSuffix(e.Entry.URL, "/favicon.ico") {
		return Log{}, false
	}
	return Log{e.Entry.Level, e.Entry.Text + "  " + e.Entry.URL}, true
}

/* Answers of the user */

// Answer closes the dialog of the page.
func (p *Page) Answer(ok bool, text string) {
	p.change(func() { p.info.Dialog, p.acted = nil, time.Now() })
	p.do("Page.handleJavaScriptDialog", params{"accept": ok, "promptText": text})
}

// Choose returns how to hand the files that the page asks for, or nil. It answers
// only once for each question.
func (p *Page) Choose() (give func(paths []string), many bool) {
	p.mu.Lock()
	f := p.info.Files
	p.info.Files = nil
	p.mu.Unlock()
	if f == nil {
		return nil, false
	}
	return func(paths []string) {
		if len(paths) > 0 {
			p.do("DOM.setFileInputFiles", params{"files": paths, "backendNodeId": f.node})
		}
	}, f.Many
}
