package ui

import (
	"image/color"

	"github.com/ermos/termide/internal/agent"
	"github.com/ermos/termide/internal/vt"
)

type rgba = color.NRGBA

func hex(v uint32) rgba { return rgba{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255} }

func alpha(c rgba, a float32) rgba { c.A = uint8(a * float32(c.A)); return c }

func mix(a, b rgba, t float32) rgba {
	f := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t) }
	return rgba{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B), A: 255}
}

type theme struct {
	bg, term, panel, raised, hover, border      rgba
	text, dim, faint                            rgba
	accent, onAccent                            rgba
	attention, failed, done, added, mod         rgba
	selection                                   rgba
	ansi                                        [16]rgba
	keyword, str, comment, number, fn, typ, tag rgba
}

// The interface is black, with neutral grays. A color always means something:
// gold that an agent calls, red a failure, blue that work is done. The focused
// window has the surface of term, the others that of bg.
var dark = &theme{
	bg: hex(0x000000), term: hex(0x0e0e0f), panel: hex(0x151516), raised: hex(0x1d1d1f), hover: hex(0x2b2b2e), border: hex(0x212123),
	text: hex(0xf2f2f2), dim: hex(0xa3a3a8), faint: hex(0x7d7d83),
	accent: hex(0xf2f2f2), onAccent: hex(0x000000),
	attention: hex(0xe3b76a), failed: hex(0xf0716a), done: hex(0x86b3ea), added: hex(0x82c596), mod: hex(0xc9b58f),
	selection: rgba{R: 0xff, G: 0xff, B: 0xff, A: 0x14},
	ansi: [16]rgba{
		hex(0x2b2b2e), hex(0xf0716a), hex(0x82c596), hex(0xe3c07e), hex(0x86b3ea), hex(0xc59be0), hex(0x74c5c4), hex(0xd2d2d4),
		hex(0x7d7d83), hex(0xff928b), hex(0xa3dcb3), hex(0xf4d9a2), hex(0xa9cbf5), hex(0xdab9ef), hex(0x9adedd), hex(0xffffff),
	},
	keyword: hex(0xc59be0), str: hex(0x93cda3), comment: hex(0x7d7d83), number: hex(0xe3c07e), fn: hex(0x86b3ea), typ: hex(0x74c5c4), tag: hex(0xf0716a),
}

var light = &theme{
	bg: hex(0xf1f1f2), term: hex(0xffffff), panel: hex(0xffffff), raised: hex(0xe4e4e6), hover: hex(0xd8d8db), border: hex(0xdadadd),
	text: hex(0x0e0e0f), dim: hex(0x4c4c51), faint: hex(0x68686e),
	accent: hex(0x0e0e0f), onAccent: hex(0xffffff),
	attention: hex(0x8f5f00), failed: hex(0xbd3730), done: hex(0x2260a3), added: hex(0x28753f), mod: hex(0x755f2c),
	selection: rgba{A: 0x1c},
	ansi: [16]rgba{
		hex(0x0e0e0f), hex(0xbd3730), hex(0x28753f), hex(0x7f6200), hex(0x2260a3), hex(0x7f44a0), hex(0x0f7173), hex(0x8b8b91),
		hex(0x68686e), hex(0xd24a42), hex(0x348b4f), hex(0x977400), hex(0x3079c4), hex(0x9759b8), hex(0x148688), hex(0x4c4c51),
	},
	keyword: hex(0x7f44a0), str: hex(0x28753f), comment: hex(0x68686e), number: hex(0x7f6200), fn: hex(0x2260a3), typ: hex(0x0f7173), tag: hex(0xbd3730),
}

// color resolves a terminal color, def being the default one.
func (t *theme) color(c vt.Color, def rgba) rgba {
	if c.IsDefault() {
		return def
	}
	i, ok := c.Index()
	if !ok {
		r, g, b := c.RGB()
		return rgba{R: r, G: g, B: b, A: 255}
	}
	switch {
	case i < 16:
		return t.ansi[i]
	case i < 232:
		level := func(v uint8) uint8 {
			if v == 0 {
				return 0
			}
			return 55 + v*40
		}
		i -= 16
		return rgba{R: level(i / 36), G: level(i / 6 % 6), B: level(i % 6), A: 255}
	}
	g := 8 + (i-232)*10
	return rgba{R: g, G: g, B: g, A: 255}
}

// surface is the background of code and diagrams in a page.
func (t *theme) surface() rgba { return mix(t.term, t.hover, 0.42) }

func (t *theme) status(s agent.Status) rgba {
	switch s {
	case agent.Working:
		return t.dim
	case agent.Attention:
		return t.attention
	case agent.Failed:
		return t.failed
	case agent.Done:
		return t.done
	}
	return t.faint
}
