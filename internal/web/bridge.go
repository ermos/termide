package web

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// This file is about what plugins get: their own files, and the functions of
// Termide in window.termide.

const binding = "__termide"

type paused struct {
	RequestID string
	Request   struct{ URL, Method string }
}

// fetch answers the requests of a plugin. Its files come from its package.
func (p *Page) fetch(e paused) {
	rest, own := strings.CutPrefix(e.Request.URL, p.o.Origin+"/")
	switch {
	case own:
		p.serve(e.RequestID, rest)
	case p.o.Online && onWeb(e.Request.URL), strings.HasPrefix(e.Request.URL, "data:"), strings.HasPrefix(e.Request.URL, "blob:"):
		p.do("Fetch.continueRequest", params{"requestId": e.RequestID})
	default:
		p.do("Fetch.failRequest", params{"requestId": e.RequestID, "errorReason": "BlockedByClient"})
	}
}

func (p *Page) serve(id, rest string) {
	status, kind := http.StatusOK, ""
	var data []byte
	name, _, _ := strings.Cut(rest, "?")
	name, _, _ = strings.Cut(name, "#")
	name, err := url.PathUnescape(name)
	if name == "" || strings.HasSuffix(name, "/") {
		name += "index.html"
	}
	if err == nil {
		if name = path.Clean(name); hidden(name) {
			err = fs.ErrNotExist
		} else {
			data, err = readFile(p.o.Files, name)
		}
	}
	if err != nil {
		status, kind, data = http.StatusNotFound, "text/plain; charset=utf-8", []byte(name+" is not in this plugin")
	} else {
		kind = contentType(name, data)
	}
	headers := []params{
		{"name": "Content-Type", "value": kind}, {"name": "Cache-Control", "value": "no-store"},
		{"name": "X-Content-Type-Options", "value": "nosniff"},
	}
	if !p.o.Online {
		// Requests are stopped too, but sockets are not seen there.
		headers = append(headers, params{"name": "Content-Security-Policy", "value": "default-src 'self' 'unsafe-inline' 'unsafe-eval' data: blob:"})
	}
	p.do("Fetch.fulfillRequest", params{"requestId": id, "responseCode": status, "responseHeaders": headers, "body": base64.StdEncoding.EncodeToString(data)})
}

// types are those that the tables of the system may lack or get wrong.
var types = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".json": "application/json", ".map": "application/json",
	".svg": "image/svg+xml", ".wasm": "application/wasm", ".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".webmanifest": "application/manifest+json",
	".md": "text/plain; charset=utf-8", ".txt": "text/plain; charset=utf-8", ".ts": "text/plain; charset=utf-8", ".go": "text/plain; charset=utf-8",
}

func contentType(name string, data []byte) string {
	ext := strings.ToLower(path.Ext(name))
	if t := types[ext]; t != "" {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return http.DetectContentType(data)
}

// bridge is the script that gives window.termide to the pages of a plugin.
func (p *Page) bridge() string {
	origin, _ := json.Marshal(p.o.Origin)
	p.mu.Lock()
	colors, _ := json.Marshal(p.o.Theme)
	p.mu.Unlock()
	return "(" + bridgeScript + ")(" + string(origin) + ", " + string(colors) + ")"
}

const bridgeScript = `(origin, colors) => {
	const send = window.__termide;
	delete window.__termide;
	if (location.origin !== origin || !send) return;
	const waiting = new Map(), handlers = {};
	let last = 0;
	const call = (method, ...args) => new Promise((ok, fail) => {
		waiting.set(++last, { ok, fail });
		send(JSON.stringify({ id: last, method, args }));
	});
	const paint = () => {
		const root = document.documentElement;
		if (root) for (const [k, v] of Object.entries(colors)) root.style.setProperty("--termide-" + k, v);
	};
	const termide = { on(event, fn) { (handlers[event] ||= []).push(fn); } };
	for (const m of ["say", "notify", "status", "copy", "close", "root", "windows", "focused", "output", "open", "run", "send", "exec"])
		termide[m] = (...args) => call(m, ...args);
	Object.defineProperty(termide, "theme", { get: () => ({ ...colors }), enumerable: true });
	Object.defineProperty(window, "termide", { value: Object.freeze(termide) });
	Object.defineProperty(window, "__termideAnswer", { value: (id, error, value) => {
		const w = waiting.get(id);
		waiting.delete(id);
		if (w) error ? w.fail(new Error(error)) : w.ok(value);
	} });
	Object.defineProperty(window, "__termideEvent", { value: (event, value) => {
		if (event === "theme") { colors = value; paint(); }
		for (const fn of handlers[event] || []) fn(value);
	} });
	if (document.documentElement) paint();
	else new MutationObserver((_, o) => { if (document.documentElement) { o.disconnect(); paint(); } }).observe(document, { childList: true });
	navigator.clipboard && (navigator.clipboard.writeText = text => call("copy", String(text)));
}`

// asked runs a function of Termide for the page, and gives it the result.
func (p *Page) asked(context int, payload string) {
	p.mu.Lock()
	origin := p.contexts[context]
	p.mu.Unlock()
	var r struct {
		ID     int
		Method string
		Args   json.RawMessage
	}
	// A plugin that goes online may show pages of others, which get nothing.
	if origin != p.o.Origin || json.Unmarshal([]byte(payload), &r) != nil {
		return
	}
	value, err := p.o.Call(r.Method, r.Args)
	problem := ""
	if err != nil {
		if problem = err.Error(); problem == "" {
			problem = "failed"
		}
	}
	p.tell(context, "__termideAnswer", r.ID, problem, value)
}

// Emit tells a plugin that something happened.
func (p *Page) Emit(event string, value any) {
	p.mu.Lock()
	var list []int
	for id, origin := range p.contexts {
		if origin == p.o.Origin {
			list = append(list, id)
		}
	}
	p.mu.Unlock()
	for _, id := range list {
		p.tell(id, "__termideEvent", event, value)
	}
}

func (p *Page) tell(context int, fn string, args ...any) {
	var list []string
	for _, a := range args {
		data, err := json.Marshal(a)
		if err != nil {
			data = []byte("null")
		}
		list = append(list, string(data))
	}
	p.do("Runtime.evaluate", params{"contextId": context, "expression": "window." + fn + " && " + fn + "(" + strings.Join(list, ", ") + ")"})
}
