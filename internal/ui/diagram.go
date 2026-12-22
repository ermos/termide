package ui

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"github.com/firede/limu"
	"github.com/firede/limu/layout"
	"github.com/firede/limu/scene"
	"github.com/firede/limu/style"
	"github.com/firede/limu/text"
	"github.com/go-text/typesetting/font"

	"github.com/ermos/termide/internal/markdown"
	"github.com/ermos/termide/internal/vt"
)

const (
	diagramFont  = 13.5 // size of the text of diagrams, in their own unit
	diagramLimit = 5 * time.Second
)

// diagram is a Mermaid diagram laid out, or the reason why it is not.
type diagram struct {
	scene *scene.Scene
	err   string
}

func isMermaid(path string) bool {
	return slices.Contains([]string{".mmd", ".mermaid"}, strings.ToLower(filepath.Ext(path)))
}

// layoutDiagrams places the diagrams of a document. Those that did not change
// are taken from known.
func layoutDiagrams(list []*markdown.Block, known, out map[string]*diagram, m text.Measurer) {
	for _, b := range list {
		if b.Kind == markdown.Code && b.Lang == "mermaid" && out[b.Code] == nil {
			if d := known[b.Code]; d != nil {
				out[b.Code] = d
			} else {
				out[b.Code] = newDiagram(b.Code, m)
			}
		}
		layoutDiagrams(b.Blocks, known, out, m)
	}
}

func newDiagram(src string, m text.Measurer) *diagram {
	done := make(chan *diagram, 1)
	go func() {
		// The text comes from anyone: it must not take the application down.
		defer func() {
			if r := recover(); r != nil {
				done <- &diagram{err: fmt.Sprint("This diagram cannot be drawn: ", r)}
			}
		}()
		sc, err := limu.Layout(src, &layout.Options{Measurer: m, FontSize: diagramFont, NoImages: true})
		if err == nil && !(sc.Width > 0 && sc.Height > 0) {
			err = errors.New("it is empty")
		}
		if err != nil {
			done <- &diagram{err: "This diagram cannot be drawn: " + err.Error()}
			return
		}
		done <- &diagram{scene: sc}
	}()
	select {
	case d := <-done:
		return d
	case <-time.After(diagramLimit):
		return &diagram{err: "This diagram is too complex to be drawn"}
	}
}

// measurer gives the width of text outside of the lock, with faces of its own as
// they may not be shared.
type measurer struct {
	faces [len(fonts{}.faces)]*font.Face
}

func (f *fonts) measurer() *measurer {
	m := &measurer{}
	for i, face := range f.faces {
		m.faces[i] = font.NewFace(face.Font)
		m.faces[i].SetCoords(face.Coords())
	}
	return m
}

func (m *measurer) Width(s string, size float64, f text.Face) float64 {
	face := m.faces[faceOf(f)]
	scale := size / float64(face.Upem())
	w := 0.0
	for _, r := range s {
		if g, ok := face.NominalGlyph(r); ok {
			w += float64(face.HorizontalAdvance(g)) * scale
		} else { // close enough for the few characters found in other fonts
			w += float64(vt.Width(r)) * size * 0.6
		}
	}
	return w
}

func faceOf(f text.Face) face {
	k := sans
	if f&text.Mono != 0 {
		k = mono
	}
	if f&text.Bold != 0 {
		k++
	}
	if f&text.Italic != 0 {
		k += 2
	}
	return k
}

func (t *theme) diagrams() *style.Look {
	c := func(v rgba) style.Color { return style.Color{R: v.R, G: v.G, B: v.B, A: v.A} }
	bg := t.surface()
	th := &style.Theme{
		Bg: c(bg), Fg: c(t.text), Muted: c(t.dim), Line: c(t.dim), Border: c(mix(bg, t.text, 0.34)),
		Surface: c(mix(bg, t.text, 0.09)), SurfaceAlt: c(mix(bg, t.text, 0.045)), Accent: c(t.done), Critical: c(t.failed),
		Radius: 5, StrokeWidth: 1.1,
	}
	for i, k := range []rgba{t.done, t.added, t.attention, t.keyword, t.typ, t.failed, t.mod, t.dim} {
		th.Series[i] = c(k)
	}
	return &style.Look{Theme: th}
}

// drawScene draws a diagram from its top left corner, k being the pixels of its
// unit.
func (u *UI) drawScene(sc *scene.Scene, at f32.Point, k float32) {
	d := &sceneDraw{u: u, at: at, k: k, look: u.t.diagrams()}
	for i := range sc.Items {
		it := &sc.Items[i]
		if !d.look.Draws(string(it.Role)) {
			continue
		}
		st := d.look.Cascade(string(it.Role), it.Style, it.Author)
		d.parts(it, st)
		d.ends(it, st)
		d.label(it, st)
	}
}

type sceneDraw struct {
	u    *UI
	at   f32.Point
	k    float32
	look *style.Look
}

func (d *sceneDraw) color(p style.Paint, opacity ...style.Num) rgba {
	c := p.Color(d.look.Theme)
	a := float64(c.A)
	for _, o := range opacity {
		a *= min(max(o.Or(1), 0), 1)
	}
	return rgba{R: c.R, G: c.G, B: c.B, A: uint8(a + 0.5)}
}

func (d *sceneDraw) pt(x, y float64) f32.Point {
	return d.at.Add(f32.Pt(float32(x)*d.k, float32(y)*d.k))
}

func (d *sceneDraw) path(p *scene.Path, closed bool) clip.PathSpec {
	var out clip.Path
	out.Begin(d.u.ops)
	open := false
	end := func() {
		if open && closed {
			out.Close()
		}
		open = false
	}
	p.Each(func(o scene.Op, a []float64) {
		switch o {
		case scene.MoveTo:
			end()
			out.MoveTo(d.pt(a[0], a[1]))
		case scene.LineTo:
			out.LineTo(d.pt(a[0], a[1]))
		case scene.QuadTo:
			out.QuadTo(d.pt(a[0], a[1]), d.pt(a[2], a[3]))
		case scene.CubeTo:
			out.CubeTo(d.pt(a[0], a[1]), d.pt(a[2], a[3]), d.pt(a[4], a[5]))
		case scene.Close:
			out.Close()
		}
		open = o != scene.MoveTo && o != scene.Close
	})
	end()
	return out.End()
}

func (d *sceneDraw) paint(p *scene.Path, fill, stroke rgba, st style.Style, dash []float64) {
	if fill.A > 0 {
		paint.FillShape(d.u.ops, fill, clip.Outline{Path: d.path(p, true)}.Op())
	}
	width := float32(st.StrokeWidth.Or(1)) * d.k
	if stroke.A == 0 || width <= 0 {
		return
	}
	if len(dash) > 0 {
		cut := new(scene.Path)
		for _, l := range scene.Dash(p.Flatten(0.2), dash, 0) {
			if l.Closed { // a pattern that means no dash
				l.Points = append(slices.Clone(l.Points), l.Points[0])
			}
			for i, q := range l.Points {
				if i == 0 {
					cut.MoveTo(q.X, q.Y)
				} else {
					cut.LineTo(q.X, q.Y)
				}
			}
		}
		p = cut
	}
	paint.FillShape(d.u.ops, stroke, clip.Stroke{Path: d.path(p, false), Width: max(width, 1)}.Op())
}

func hollow(st style.Style) style.Paint {
	if st.Ground.Visible() {
		return st.Ground
	}
	return style.Bg
}

func (d *sceneDraw) parts(it *scene.Item, st style.Style) {
	for _, part := range it.Parts {
		p := part.Path
		if p == nil {
			r := 0.0
			if part.Rounded {
				r = min(st.Radius.Or(0), part.Box.W/2, part.Box.H/2)
			}
			p = new(scene.Path).RoundRect(part.Box, r)
		}
		fill, stroke := d.color(st.Fill, st.FillOpacity, st.Opacity), d.color(st.Stroke, st.StrokeOpacity, st.Opacity)
		switch part.Paint {
		case scene.StrokeOnly:
			fill = rgba{}
		case scene.FillOnly:
			stroke = rgba{}
		case scene.Solid:
			fill = d.color(style.Line, st.Opacity)
		case scene.Hollow:
			fill = d.color(hollow(st), st.Opacity)
		case scene.Shade:
			shade, _ := d.look.Shade(it.Author)
			if it.Author.Fill.Set() {
				shade = shade.Alpha(0.6)
			}
			fill, stroke = d.color(shade, st.Opacity), rgba{}
		case scene.Dot:
			fill, stroke = d.color(st.Stroke, st.Opacity), rgba{}
		}
		d.paint(p, fill, stroke, st, st.Dash.Pattern())
	}
}

func (d *sceneDraw) ends(it *scene.Item, st style.Style) {
	for _, m := range it.Ends {
		for _, part := range m.Outline() {
			p := part.Path
			if p == nil {
				p = new(scene.Path).RoundRect(part.Box, 0)
			}
			fill, stroke := d.color(st.Stroke, st.Opacity), d.color(st.Stroke, st.StrokeOpacity, st.Opacity)
			switch part.Paint {
			case scene.FillOnly, scene.Solid:
				stroke = rgba{}
			case scene.StrokeOnly:
				fill = rgba{}
			case scene.Hollow:
				fill = d.color(hollow(st), st.Opacity)
			}
			d.paint(p, fill, stroke, st, nil)
		}
	}
}

func (d *sceneDraw) label(it *scene.Item, st style.Style) {
	l := it.Label
	if l == nil || l.Empty() || float32(l.Size)*d.k < 2 {
		return
	}
	u := d.u
	if it.Rotate != 0 {
		turn := f32.AffineId().Rotate(d.pt(it.At.X, it.At.Y), float32(it.Rotate*math.Pi/180))
		defer op.Affine(turn).Push(u.ops).Pop()
	}
	c, halo := d.color(st.Text, st.Opacity), d.color(st.Halo, st.Opacity)
	y := it.At.Y - l.Height/2 + l.LineHeight/2 + l.Size*0.35
	for _, line := range l.Lines {
		// Measured again, as text drawn at a size is not exactly as wide.
		var words []*word
		width := float32(0)
		for _, s := range line {
			px := float32(l.Size) * d.k
			if s.Face&(text.Sub|text.Sup) != 0 {
				px /= 1.2
			}
			w := u.f.word(wordKey{face: faceOf(s.Face), px: px, text: s.Text})
			words, width = append(words, w), width+w.width
		}
		at := d.pt(it.At.X, y)
		switch it.Align {
		case scene.Middle:
			at.X -= width / 2
		case scene.End:
			at.X -= width
		}
		for i, w := range words {
			o := at
			switch f := line[i].Face; {
			case f&text.Sub != 0:
				o.Y += float32(l.Size) * d.k * 0.2
			case f&text.Sup != 0:
				o.Y -= float32(l.Size) * d.k * 0.35
			}
			p := o.Round()
			if halo.A > 0 && w.width > 0 {
				w.outline(u.ops, p.X, p.Y, float32(st.HaloWidth.Or(0))*d.k, halo)
			}
			w.draw(u.ops, p.X, p.Y, c)
			if line[i].Face&text.Underline != 0 {
				under := p.Y + u.dp(2)
				u.fill(rect{Min: p.Add(f32.Pt(0, 2*u.scale).Round()), Max: p.Add(f32.Pt(w.width, float32(under-p.Y)+u.scale).Round())}, c)
			}
			at.X += w.width
		}
		y += l.LineHeight
	}
}
