package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long for %s", what)
}

func TestSite(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, out, map[string]string{"private.txt": "private"})
	write(t, dir, map[string]string{"site/index.html": "<h1>Home</h1>", "site/app.js": "1", "a <b>.txt": "text", ".env": "KEY=1", ".git/config": "x"})
	if err := os.Symlink(filepath.Join(out, "private.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	changed := make(chan struct{}, 10)
	s, err := Serve(dir, func() { changed <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	get := func(path, host string) (int, string, http.Header) {
		r, err := http.NewRequest("GET", s.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body), res.Header
	}
	code, body, _ := get("", "")
	if code != 200 || !strings.Contains(body, `href="./site/"`) || !strings.Contains(body, `href="./a%20%3Cb%3E.txt">a &lt;b&gt;.txt`) {
		t.Errorf("listing: %d %s", code, body)
	}
	if strings.Contains(body, ".env") || strings.Contains(body, ".git") || strings.Contains(body, "link.txt") {
		t.Errorf("the listing shows what it should not: %s", body)
	}
	if code, body, _ := get("site", ""); code != 200 || body != "<h1>Home</h1>" {
		t.Errorf("index: %d %q", code, body)
	}
	if _, _, h := get("site/app.js", ""); !strings.HasPrefix(h.Get("Content-Type"), "text/javascript") {
		t.Errorf("type of a script: %v", h)
	}
	for _, path := range []string{".env", ".git/config", "link.txt", "%2e%2e/" + filepath.Base(out) + "/private.txt"} {
		if code, body, _ := get(path, ""); code != 404 || strings.Contains(body, "KEY=1") {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code, _, _ := get("site/", "evil.example"); code != 403 {
		t.Errorf("another host: %d", code)
	}
	time.Sleep(10 * time.Millisecond)
	write(t, dir, map[string]string{"site/app.js": "12"})
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Error("the change of a served file was not seen")
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"localhost:3000": "http://localhost:3000", ":8080/x": "http://localhost:8080/x", "example.com/a": "https://example.com/a",
		"127.0.0.1:80": "http://127.0.0.1:80", "https://x.dev": "https://x.dev",
		"file:///etc/passwd": "", "javascript:alert(1)": "", "chrome://settings": "", "hello": "", "two words.com": "", "": "",
	} {
		if got, err := Address(in); got != want || (err != nil) != (want == "") {
			t.Errorf("Address(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
}

func TestPack(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{
		"plugin.json": `{"name": "My Calculator", "permissions": ["run", "network"]}`,
		"index.html":  "<b>1</b>", "img/a.svg": "<svg/>", ".git/config": "x",
	})
	path, err := Build(dir, out)
	if err != nil || filepath.Base(path) != "my-calculator.termide" {
		t.Fatal(path, err)
	}
	p, err := OpenPack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.URL() != "https://my-calculator.plugin.termide/index.html" || p.Asks() != "It can run commands and type in your terminals and use the network." {
		t.Errorf("%s %s", p.URL(), p.Asks())
	}
	if data, err := readFile(p.Files, "img/a.svg"); string(data) != "<svg/>" {
		t.Error(string(data), err)
	}
	if _, err := readFile(p.Files, ".git/config"); err == nil {
		t.Error("hidden files are packed")
	}
	for text, want := range map[string]string{
		`{`: "plugin.json", `{"name": "!"}`: "name", `{"name": "a", "permissions": ["root"]}`: "permission",
		`{"name": "a", "entry": "../x.html"}`: "inside", `{"name": "a", "entry": "no.html"}`: "missing", `{"name": "a", "place": "moon"}`: "place",
	} {
		write(t, dir, map[string]string{"plugin.json": text})
		if _, err := OpenPack(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// TestPage drives the real Chrome.
func TestPage(t *testing.T) {
	if Find() == "" {
		t.Skip("Chrome is not installed")
	}
	t.Parallel()
	b := NewBrowser(filepath.Join(t.TempDir(), "chrome"))
	defer b.Close()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"index.html": `<title>First</title><body style="margin:0;background:#00f"><input id=i style="position:absolute;left:0;top:0;width:200px;height:40px">
<a href="two.html" style="position:absolute;left:0;top:100px;width:200px;height:40px;background:#fff">two</a>
<select id=s style="position:absolute;left:0;top:200px;width:200px;height:40px"><option>one<option>other</select>
<script>window.keys=[]; i.onkeydown=e=>keys.push(e.key+":"+e.code); i.onkeyup=e=>keys.push("-"+e.key); console.log("hello", {a: 1}); nope()</script>`,
		"two.html": `<title>Second</title><p>Text of two</p><button style="position:absolute;left:0;top:100px;width:200px;height:40px" onclick="document.title = confirm('Sure?') ? 'yes' : 'no'">ask</button>
<a href="/index.html" target="_blank" style="position:absolute;left:0;top:200px;width:200px;height:40px">out</a>`,
	})
	s, err := Serve(dir, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	opened := make(chan string, 5)
	p := b.Open(Options{URL: s.URL, Changed: func() {}, Say: func(string) {}, Open: func(u string) { opened <- u }})
	p.Resize(image.Pt(600, 400), false)
	eventually(t, "the first page", func() bool { i := p.Info(); return i.Title == "First" && !i.Loading && i.Errors == 1 })
	if i := p.Info(); i.Back || i.Forward {
		t.Errorf("history at the start: %+v", i)
	}
	logs := p.Logs()
	if len(logs) != 2 || logs[0].Text != "hello {a: 1}" || !strings.Contains(logs[1].Text, "nope is not defined") {
		t.Errorf("console: %+v", logs)
	}
	var frame *image.RGBA
	eventually(t, "an image", func() bool {
		if f := p.Frame(); f != nil {
			frame = f
		}
		return frame != nil && frame.Rect.Dx() == 600*Scale && frame.Rect.Dy() == 400*Scale && frame.RGBAAt(1100, 700).B > 240
	})
	for _, size := range []image.Point{{X: 600, Y: 300}, {X: 700, Y: 500}, {X: 600, Y: 400}} {
		p.Resize(size, false)
		eventually(t, "the new size", func() bool { f := p.Frame(); return f != nil && f.Rect.Size() == size.Mul(Scale) })
	}
	click := func(x, y float64) {
		p.Mouse(Mouse{Type: "mouseMoved", X: x, Y: y})
		p.Mouse(Mouse{Type: "mousePressed", X: x, Y: y, Button: "left", Held: 1, Clicks: 1})
		p.Mouse(Mouse{Type: "mouseReleased", X: x, Y: y, Button: "left", Clicks: 1})
	}
	value := func(script string) string {
		var v string
		if err := p.eval(script, &v); err != nil {
			t.Error(err)
		}
		return v
	}
	click(20, 20)
	p.Press(Key{Name: "a", Text: "a"}, "a")
	p.Release("a")
	p.Press(Key{Name: "é", Text: "é"}, "é")
	p.Release("é")
	p.Type("bc")
	p.Press(Key{Name: "backspace"}, "backspace")
	p.Release("backspace")
	eventually(t, "what is typed", func() bool { return value("i.value") == "aéb" })
	if v := value("keys.join(' ')"); v != "a:KeyA -a é: -é Backspace:Backspace -Backspace" {
		t.Errorf("keys %q", v)
	}
	p.Press(Key{Name: "a", Mods: Meta}, "cmd+a")
	p.Release("a")
	eventually(t, "the selection", func() bool { return p.Selection() == "aéb" })
	eventually(t, "the shape of the pointer", func() bool { click(20, 20); return p.Info().Cursor == "text" })
	click(20, 220)
	eventually(t, "the list of choices", func() bool { return value("String(s.matches(':open'))") == "true" })
	p.Press(Key{Name: "down"}, "down")
	p.Press(Key{Name: "enter"}, "enter")
	eventually(t, "the choice", func() bool { return value("s.value") == "other" })

	click(20, 120)
	eventually(t, "the second page", func() bool { i := p.Info(); return i.Title == "Second" && i.Back && !i.Loading })
	if v, err := p.Text(); err != nil || !strings.Contains(v, "Text of two") {
		t.Errorf("text %q %v", v, err)
	}
	click(20, 120)
	eventually(t, "the dialog", func() bool { d := p.Info().Dialog; return d != nil && d.Message == "Sure?" })
	p.Answer(true, "")
	eventually(t, "the answer", func() bool { return p.Info().Title == "yes" })
	click(20, 220)
	select {
	case u := <-opened:
		if u != s.URL+"index.html" {
			t.Errorf("opened %s", u)
		}
	case <-time.After(5 * time.Second):
		t.Error("the link to another window did nothing")
	}
	p.Move(-1)
	eventually(t, "the way back", func() bool { i := p.Info(); return i.Title == "First" && i.Forward })

	b.mu.Lock()
	_ = b.cmd.Process.Kill()
	b.mu.Unlock()
	eventually(t, "the end of Chrome", func() bool { return p.Info().Err != "" })
	p.Reload()
	eventually(t, "the page again", func() bool { i := p.Info(); return i.Err == "" && i.Title == "First" })
}

func TestPluginPage(t *testing.T) {
	if Find() == "" {
		t.Skip("Chrome is not installed")
	}
	t.Parallel()
	b := NewBrowser(filepath.Join(t.TempDir(), "chrome"))
	defer b.Close()
	dir := t.TempDir()
	write(t, dir, map[string]string{"x.txt": "outside"})
	s, err := Serve(dir, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	src := t.TempDir()
	write(t, src, map[string]string{
		"plugin.json": `{"name": "Test"}`,
		"index.html":  `<title>loading</title><script type="module" src="js/app.js"></script>`,
		"js/app.js": `
const out = {secure: isSecureContext, count: (localStorage.n = +(localStorage.n || 0) + 1), bg: getComputedStyle(document.documentElement).getPropertyValue("--termide-background")};
out.sum = await termide.run("echo", {place: "side"});
out.fail = await termide.send("x").catch(e => e.message);
out.net = await fetch("` + s.URL + `x.txt", {mode: "no-cors"}).then(() => "reached", () => "blocked");
out.socket = await new Promise(done => { try { const w = new WebSocket("` + strings.Replace(s.URL, "http", "ws", 1) + `"); w.onerror = () => done("blocked"); w.onopen = () => done("reached"); } catch (e) { done("blocked"); } });
termide.on("ping", v => { document.title = "ping " + v; });
document.title = JSON.stringify(out);`,
	})
	packed, err := Build(src, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pack, err := OpenPack(packed)
	if err != nil {
		t.Fatal(err)
	}
	defer pack.Close()
	o := Options{
		URL: pack.URL(), Files: pack.Files, Origin: pack.Origin(), Theme: map[string]string{"background": "#123456"},
		Changed: func() {}, Say: func(string) {}, Open: func(string) {},
		Call: func(method string, args json.RawMessage) (any, error) {
			if method == "run" {
				return string(args), nil
			}
			return nil, errors.New("not allowed")
		},
	}
	for n := 1; n <= 2; n++ { // what it stores stays
		p := b.Open(o)
		eventually(t, "the plugin", func() bool { return strings.HasPrefix(p.Info().Title, "{") })
		want := `{"secure":true,"count":` + string(rune('0'+n)) + `,"bg":"#123456","sum":"[\"echo\",{\"place\":\"side\"}]","fail":"not allowed","net":"blocked","socket":"blocked"}`
		if got := p.Info().Title; got != want {
			t.Errorf("got  %s\nwant %s\n%+v", got, want, p.Logs())
		}
		p.Emit("ping", 5)
		eventually(t, "the event", func() bool { return p.Info().Title == "ping 5" })
		p.Close()
	}
}

// An image that was slow to decode does not replace a newer one.
func TestFrameOrder(t *testing.T) {
	encode := func(size int) []byte {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, size, size)), nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	p := &Page{o: Options{Changed: func() {}}}
	p.addFrame(encode(20), 2, 2)
	p.addFrame(encode(10), 1, 1)
	if f := p.Frame(); f == nil || f.Rect.Dx() != 20 {
		t.Errorf("took %v", f)
	}
	p.addFrame(encode(10), 1, 1)
	if f := p.Frame(); f != nil {
		t.Errorf("went back to %v", f.Rect)
	}
}
