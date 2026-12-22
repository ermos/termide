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

// The colors are those of a butler's pantry: the green baize of its door, ivory,
// and the brass of the bells. Brass only means that an agent calls the user. The
// focused window has the surface of term, the others that of bg.
var dark = &theme{
	bg: hex(0x1a211e), term: hex(0x212a26), panel: hex(0x28322d), raised: hex(0x313d37), hover: hex(0x3c4a43), border: hex(0x303b36),
	text: hex(0xece8dc), dim: hex(0xb0b5aa), faint: hex(0x8c958c),
	accent: hex(0xece8dc), onAccent: hex(0x1a211e),
	attention: hex(0xe0ad4f), failed: hex(0xe8786c), done: hex(0x8db8dc), added: hex(0x8fc48a), mod: hex(0xd3b98a),
	selection: rgba{R: 0xec, G: 0xe8, B: 0xdc, A: 0x1a},
	ansi: [16]rgba{
		hex(0x3c4a43), hex(0xe8786c), hex(0x8fc48a), hex(0xdcc07c), hex(0x8db8dc), hex(0xc9a0cf), hex(0x7cc4b8), hex(0xd3d0c5),
		hex(0x8c958c), hex(0xf79a8f), hex(0xadd9a8), hex(0xf0d99c), hex(0xafd0ec), hex(0xdfbde4), hex(0x9fddd2), hex(0xfaf7ee),
	},
	keyword: hex(0xc9a0cf), str: hex(0x9fcb9a), comment: hex(0x8c958c), number: hex(0xdcc07c), fn: hex(0x8db8dc), typ: hex(0x7cc4b8), tag: hex(0xe8786c),
}

var light = &theme{
	bg: hex(0xe6ebe7), term: hex(0xfbfcfb), panel: hex(0xffffff), raised: hex(0xd9e0db), hover: hex(0xccd6cf), border: hex(0xcbd4ce),
	text: hex(0x1e2a25), dim: hex(0x4a5851), faint: hex(0x5f6d66),
	accent: hex(0x1f3d32), onAccent: hex(0xffffff),
	attention: hex(0x8f5f00), failed: hex(0xb8382e), done: hex(0x24639c), added: hex(0x2b7337), mod: hex(0x7a6120),
	selection: rgba{R: 0x1f, G: 0x3d, B: 0x32, A: 0x20},
	ansi: [16]rgba{
		hex(0x1e2a25), hex(0xb8382e), hex(0x2b7337), hex(0x7f6200), hex(0x24639c), hex(0x83459a), hex(0x0f7266), hex(0x87938c),
		hex(0x5f6d66), hex(0xcf4a3f), hex(0x378a45), hex(0x977400), hex(0x327bbb), hex(0x9a59b0), hex(0x14877a), hex(0x4a5851),
	},
	keyword: hex(0x83459a), str: hex(0x2b7337), comment: hex(0x5f6d66), number: hex(0x7f6200), fn: hex(0x24639c), typ: hex(0x0f7266), tag: hex(0xb8382e),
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
