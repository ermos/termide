package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // bitmap glyphs
	_ "image/png"
	"os"
	"sync"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

type face int

const (
	mono face = iota // the next three are bold, italic and bold italic
	monoBold
	monoItalic
	monoBoldItalic
	sans
	sansBold
	sansItalic
	sansBoldItalic
)

const (
	systemFonts  = "/System/Library/Fonts/"
	maxWords     = 12_000
	bitmapStrike = 96
)

// fonts draws text. Characters missing from the chosen font are looked up in
// others, since programs rely on symbols and emoji that no monospace font has.
type fonts struct {
	faces   [8]*font.Face
	ui      *font.Face // for what the faces of the interface lack, such as ⌘
	symbols []*font.Face
	emoji   func() *font.Face // loaded when first needed
	shaper  shaping.HarfbuzzShaper

	once   sync.Once
	system *fontscan.FontMap

	words map[wordKey]*word
	found map[rune]*font.Face
}

type wordKey struct {
	face  face
	px    float32
	cellW int // 0 for proportional text
	cells uint8
	text  string
}

// word is a drawing ready to be replayed at any place in any color.
type word struct {
	ops    op.Ops
	path   clip.PathSpec
	images []glyphImage
	width  float32
}

type glyphImage struct {
	img   paint.ImageOp
	at    f32.Point
	scale float32
}

func loadFaces(path string) ([]*font.Face, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return font.ParseTTC(bytes.NewReader(data))
}

func newFonts(family string) (*fonts, error) {
	f := &fonts{words: map[wordKey]*word{}, found: map[rune]*font.Face{}}
	menlo, err := loadFaces(systemFonts + "Menlo.ttc")
	if err != nil || len(menlo) < 4 {
		return nil, errors.Join(errors.New("cannot load Menlo"), err)
	}
	copy(f.faces[:], menlo[:4])
	if family != "" && family != "Menlo" {
		err = f.useFamily(family)
	}
	ui, uiErr := loadFaces(systemFonts + "SFNS.ttf")
	if uiErr != nil {
		return nil, uiErr
	}
	f.faces[sans] = ui[0]
	f.faces[sansBold] = font.NewFace(ui[0].Font)
	// Small text needs the wider cut of the system font.
	opsz := font.Variation{Tag: ot.MustNewTag("opsz"), Value: 17}
	f.faces[sans].SetVariations([]font.Variation{opsz, {Tag: ot.MustNewTag("wght"), Value: 440}})
	f.faces[sansBold].SetVariations([]font.Variation{opsz, {Tag: ot.MustNewTag("wght"), Value: 580}})
	if next, err := loadFaces(systemFonts + "Avenir Next.ttc"); err == nil {
		f.ui = f.faces[sans]
		for _, face := range next {
			k := sans
			switch a := face.Describe().Aspect; a.Weight {
			case font.WeightSemibold:
				k = sansBold
				fallthrough
			case font.WeightMedium:
				if a.Style == font.StyleItalic {
					k += sansItalic - sans
				}
				f.faces[k] = face
			}
		}
	}
	for k := range sansItalic {
		if k >= sans && f.faces[k+sansItalic-sans] == nil {
			f.faces[k+sansItalic-sans] = f.faces[k]
		}
	}
	for _, name := range []string{"Apple Symbols.ttf", "Supplemental/STIXTwoMath.otf", "ZapfDingbats.ttf"} {
		if list, err := loadFaces(systemFonts + name); err == nil {
			f.symbols = append(f.symbols, list[0])
		}
	}
	f.emoji = sync.OnceValue(loadEmoji)
	return f, err
}

// loadEmoji reads a single face of the file: each one takes 190 MB.
func loadEmoji() *font.Face {
	file, err := os.Open(systemFonts + "Apple Color Emoji.ttc")
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	list, err := ot.NewLoaders(file)
	if err != nil || len(list) == 0 {
		return nil
	}
	ft, err := font.NewFont(list[0])
	if err != nil {
		return nil
	}
	fc := font.NewFace(ft)
	fc.SetPpem(bitmapStrike, bitmapStrike)
	return fc
}

// scan indexes the installed fonts, which takes a while the first time.
func (f *fonts) scan() *fontscan.FontMap {
	f.once.Do(func() {
		fm := fontscan.NewFontMap(quiet{})
		if dir, err := os.UserCacheDir(); err == nil && fm.UseSystemFonts(dir) == nil {
			fm.SetQuery(fontscan.Query{Families: []string{"sans-serif"}})
			f.system = fm
		}
	})
	return f.system
}

type quiet struct{}

func (quiet) Printf(string, ...any) {}

func (f *fonts) useFamily(family string) error {
	fm := f.scan()
	if fm == nil {
		return errors.New("cannot list the installed fonts")
	}
	if _, ok := fm.FindSystemFont(family); !ok {
		return fmt.Errorf("the font %q is not installed, using Menlo", family)
	}
	for i, aspect := range []font.Aspect{
		{}, {Weight: font.WeightBold}, {Style: font.StyleItalic}, {Weight: font.WeightBold, Style: font.StyleItalic},
	} {
		fm.SetQuery(fontscan.Query{Families: []string{family}, Aspect: aspect})
		if fc := fm.ResolveFace('m'); fc != nil {
			f.faces[i] = fc
		}
	}
	fm.SetQuery(fontscan.Query{Families: []string{"sans-serif"}})
	return nil
}

// installedFonts lists the usual fonts of terminals found on this machine.
func installedFonts() []string {
	out := []string{"Menlo"}
	fm := (&fonts{}).scan()
	if fm == nil {
		return out
	}
	for _, name := range []string{
		"Monaco", "SF Mono", "Andale Mono", "Courier New", "PT Mono", "JetBrains Mono", "JetBrainsMono Nerd Font", "Fira Code", "FiraCode Nerd Font",
		"Hack", "Hack Nerd Font", "MesloLGS NF", "MesloLGS Nerd Font", "Iosevka", "Source Code Pro", "Cascadia Code", "IBM Plex Mono", "Geist Mono",
		"Roboto Mono", "Ubuntu Mono", "DejaVu Sans Mono", "Inconsolata", "Victor Mono", "Commit Mono", "Monaspace Neon", "Berkeley Mono", "Input Mono",
	} {
		if _, ok := fm.FindSystemFont(name); ok {
			out = append(out, name)
		}
	}
	return out
}

func has(fc *font.Face, r rune) bool {
	if fc == nil {
		return false
	}
	g, ok := fc.NominalGlyph(r)
	return ok && g != 0
}

// pick returns the font for a character. Wide symbols are emoji if they can,
// narrow ones only as a last resort.
func (f *fonts) pick(want face, r rune, wide bool) *font.Face {
	main := f.faces[want]
	if wide && r > 0xff && has(f.emoji(), r) {
		return f.emoji()
	}
	if has(main, r) {
		return main
	}
	if want >= sans && has(f.ui, r) {
		return f.ui
	}
	if fc, ok := f.found[r]; ok {
		return fc
	}
	fc := main
	for _, s := range append([]*font.Face{f.faces[mono]}, f.symbols...) {
		if has(s, r) {
			f.found[r] = s
			return s
		}
	}
	if has(f.emoji(), r) {
		fc = f.emoji()
	} else if fm := f.scan(); fm != nil {
		if s := fm.ResolveFace(r); has(s, r) {
			fc = s
		}
	}
	f.found[r] = fc
	return fc
}

// cell returns the size of a character cell and the position of its baseline.
func (f *fonts) cell(px float32) (w, h, baseline int) {
	fc := f.faces[mono]
	scale := px / float32(fc.Upem())
	g, _ := fc.NominalGlyph('m')
	ext, _ := fc.FontHExtents()
	asc, desc := ext.Ascender*scale, -ext.Descender*scale
	w = max(1, int(fc.HorizontalAdvance(g)*scale+0.5))
	h = max(1, int((asc+desc)*1.14+0.5))
	return w, h, int((float32(h)-asc-desc)/2 + asc + 0.5)
}

// word prepares a text. With cellW, each character is centered in its own cell
// and the whole takes that many cells.
func (f *fonts) word(k wordKey) *word {
	if w := f.words[k]; w != nil {
		return w
	}
	if len(f.words) > maxWords {
		// ponytail: starts over instead of tracking what was used last
		f.words = map[wordKey]*word{}
	}
	w := &word{}
	f.words[k] = w
	var p clip.Path
	p.Begin(&w.ops)
	runes := []rune(k.text)
	if k.cells > 0 && (len(runes) > 1 || k.cells > 1) && k.cells != uint8(len(runes)) || k.cells == 2 && len(runes) == 1 {
		f.cluster(w, &p, k, runes)
	} else {
		for i, r := range runes {
			fc := f.pick(k.face, r, false)
			g, _ := fc.NominalGlyph(r)
			scale := k.px / float32(fc.Upem())
			adv := fc.HorizontalAdvance(g) * scale
			if k.cellW == 0 {
				f.glyph(w, &p, fc, g, w.width, 0, scale)
				w.width += adv
				continue
			}
			f.fit(w, &p, fc, g, scale, adv, float32(i*k.cellW), float32(k.cellW))
			w.width += float32(k.cellW)
		}
	}
	w.path = p.End()
	return w
}

// fit draws a glyph in a room of a given width, shrinking it if needed.
func (f *fonts) fit(w *word, p *clip.Path, fc *font.Face, g font.GID, scale, adv, x, room float32) {
	if adv > room*1.05 {
		scale *= room / adv
		adv = room
	}
	f.glyph(w, p, fc, g, x+(room-adv)/2, 0, scale)
}

// cluster draws one character made of several code points.
func (f *fonts) cluster(w *word, p *clip.Path, k wordKey, runes []rune) {
	room := float32(int(k.cells) * k.cellW)
	w.width = room
	fc := f.pick(k.face, runes[0], k.cells > 1)
	out := f.shaper.Shape(shaping.Input{
		Text: runes, RunEnd: len(runes), Direction: di.DirectionLTR, Face: fc,
		Size: fixed.Int26_6(k.px * 64), Script: language.LookupScript(runes[0]),
	})
	adv, scale := float32(out.Advance)/64, k.px/float32(fc.Upem())
	shrink := float32(1)
	if adv > room {
		shrink = room / adv
	}
	x := (room - adv*shrink) / 2
	for _, g := range out.Glyphs {
		f.glyph(w, p, fc, g.GlyphID, x+float32(g.XOffset)/64*shrink, -float32(g.YOffset)/64*shrink, scale*shrink)
		x += float32(g.Advance) / 64 * shrink
	}
}

func (f *fonts) glyph(w *word, p *clip.Path, fc *font.Face, g font.GID, x, y, scale float32) {
	switch data := fc.GlyphData(g).(type) {
	case font.GlyphOutline:
		pt := func(s ot.SegmentPoint) f32.Point { return f32.Pt(x+s.X*scale, y-s.Y*scale) }
		open := false
		for _, s := range data.Segments {
			switch s.Op {
			case ot.SegmentOpMoveTo:
				if open {
					p.Close()
				}
				p.MoveTo(pt(s.Args[0]))
				open = true
			case ot.SegmentOpLineTo:
				p.LineTo(pt(s.Args[0]))
			case ot.SegmentOpQuadTo:
				p.QuadTo(pt(s.Args[0]), pt(s.Args[1]))
			case ot.SegmentOpCubeTo:
				p.CubeTo(pt(s.Args[0]), pt(s.Args[1]), pt(s.Args[2]))
			}
		}
		if open {
			p.Close()
		}
	case font.GlyphBitmap:
		img, _, err := image.Decode(bytes.NewReader(data.Data))
		if err != nil {
			return
		}
		em := scale * float32(fc.Upem())
		size := em * 1.1
		w.images = append(w.images, glyphImage{paint.NewImageOp(img), f32.Pt(x-em*0.0, y-em*0.92), size / float32(max(img.Bounds().Dx(), 1))})
	}
}

// outline paints around the letters of a word.
func (w *word) outline(ops *op.Ops, x, y int, width float32, c rgba) {
	defer op.Offset(image.Pt(x, y)).Push(ops).Pop()
	paint.FillShape(ops, c, clip.Stroke{Path: w.path, Width: width}.Op())
}

// draw paints a word with its baseline starting at (x, y).
func (w *word) draw(ops *op.Ops, x, y int, c rgba) {
	defer op.Offset(image.Pt(x, y)).Push(ops).Pop()
	area := clip.Outline{Path: w.path}.Op().Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	area.Pop()
	for _, g := range w.images {
		t := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(g.scale, g.scale)).Offset(g.at)).Push(ops)
		area := clip.Rect{Max: g.img.Size()}.Push(ops)
		g.img.Add(ops)
		paint.PaintOp{}.Add(ops)
		area.Pop()
		t.Pop()
	}
}
