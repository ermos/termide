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

// The interface is monochrome: a color always means that something concerns the
// user, such as an agent that waits or a command that failed. The focused
// window has the surface of term, the others that of bg.
var dark = &theme{
	bg: hex(0x1a1b1d), term: hex(0x212226), panel: hex(0x27282c), raised: hex(0x303136), hover: hex(0x3a3b41), border: hex(0x313237),
	text: hex(0xe3e3e1), dim: hex(0xa3a4a8), faint: hex(0x7f8086),
	accent: hex(0xe3e3e1), onAccent: hex(0x1a1b1d),
	attention: hex(0xe8a94f), failed: hex(0xe8695f), done: hex(0x7ba9e0), added: hex(0x86bd8f), mod: hex(0xdcb26a),
	selection: rgba{R: 0x7b, G: 0xa9, B: 0xe0, A: 0x26},
	ansi: [16]rgba{
		hex(0x3a3b41), hex(0xe8695f), hex(0x86bd8f), hex(0xdcb26a), hex(0x7ba9e0), hex(0xc095d0), hex(0x6fbfb6), hex(0xcbcbc9),
		hex(0x7f8086), hex(0xfa8a80), hex(0xa4d6ac), hex(0xf0cc8a), hex(0x9dc3f0), hex(0xd8b2e6), hex(0x93d9d1), hex(0xf5f5f3),
	},
	keyword: hex(0xc095d0), str: hex(0x9cc9a3), comment: hex(0x7f8086), number: hex(0xdcb26a), fn: hex(0x7ba9e0), typ: hex(0x6fbfb6), tag: hex(0xe8695f),
}

var light = &theme{
	bg: hex(0xeeeff1), term: hex(0xffffff), panel: hex(0xffffff), raised: hex(0xe3e4e7), hover: hex(0xd8d9dd), border: hex(0xd5d6da),
	text: hex(0x232428), dim: hex(0x55565c), faint: hex(0x6d6e75),
	accent: hex(0x232428), onAccent: hex(0xffffff),
	attention: hex(0x9c5700), failed: hex(0xbf342b), done: hex(0x2162a8), added: hex(0x2b7540), mod: hex(0x85600a),
	selection: rgba{R: 0x21, G: 0x62, B: 0xa8, A: 0x26},
	ansi: [16]rgba{
		hex(0x232428), hex(0xbf342b), hex(0x2b7540), hex(0x85600a), hex(0x2162a8), hex(0x863f99), hex(0x0f766c), hex(0x8d8e94),
		hex(0x5e5f66), hex(0xd4473c), hex(0x378c50), hex(0x9f7100), hex(0x2f7ac6), hex(0x9f54b3), hex(0x148a7e), hex(0x55565c),
	},
	keyword: hex(0x863f99), str: hex(0x2b7540), comment: hex(0x6d6e75), number: hex(0x85600a), fn: hex(0x2162a8), typ: hex(0x0f766c), tag: hex(0xbf342b),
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
