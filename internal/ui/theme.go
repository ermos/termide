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

var dark = &theme{
	bg: hex(0x0a0d0f), term: hex(0x0e1214), panel: hex(0x13191c), raised: hex(0x1a2226), hover: hex(0x222d32), border: hex(0x232e33),
	text: hex(0xd3dbde), dim: hex(0x94a2a8), faint: hex(0x6f7e85),
	accent: hex(0x5cc8b5), onAccent: hex(0x08201c),
	attention: hex(0xf0a848), failed: hex(0xee7168), done: hex(0x7fb2ea), added: hex(0x83c092), mod: hex(0xe3b567),
	selection: rgba{R: 0x5c, G: 0xc8, B: 0xb5, A: 0x30},
	ansi: [16]rgba{
		hex(0x242e33), hex(0xee7168), hex(0x83c092), hex(0xe3b567), hex(0x74a8dc), hex(0xc792d4), hex(0x5cc8b5), hex(0xc4ced2),
		hex(0x64737a), hex(0xff8f86), hex(0xa3d9b0), hex(0xf5cd85), hex(0x95c4f2), hex(0xdeb0ea), hex(0x84e2d1), hex(0xf0f5f6),
	},
	keyword: hex(0xc792d4), str: hex(0x9fcf9f), comment: hex(0x6f7e85), number: hex(0xe3b567), fn: hex(0x7fb2ea), typ: hex(0x5cc8b5), tag: hex(0xee7168),
}

var light = &theme{
	bg: hex(0xe6ebed), term: hex(0xfbfcfc), panel: hex(0xf3f6f7), raised: hex(0xffffff), hover: hex(0xe3eaec), border: hex(0xcdd7da),
	text: hex(0x26343a), dim: hex(0x4f6068), faint: hex(0x6a7a82),
	accent: hex(0x0f7b6c), onAccent: hex(0xffffff),
	attention: hex(0xa55c00), failed: hex(0xc2362c), done: hex(0x1f66ad), added: hex(0x2c7a43), mod: hex(0x8f6200),
	selection: rgba{R: 0x0f, G: 0x7b, B: 0x6c, A: 0x30},
	ansi: [16]rgba{
		hex(0x26343a), hex(0xc2362c), hex(0x2c7a43), hex(0x8f6200), hex(0x1f66ad), hex(0x8c3f9e), hex(0x0f7b6c), hex(0x8a979d),
		hex(0x5b6b73), hex(0xd9483d), hex(0x3a9455), hex(0xa87500), hex(0x2f7ecb), hex(0xa556b8), hex(0x149685), hex(0x4f6068),
	},
	keyword: hex(0x8c3f9e), str: hex(0x2c7a43), comment: hex(0x6a7a82), number: hex(0x8f6200), fn: hex(0x1f66ad), typ: hex(0x0f7b6c), tag: hex(0xc2362c),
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
		return t.accent
	case agent.Attention:
		return t.attention
	case agent.Failed:
		return t.failed
	case agent.Done:
		return t.done
	}
	return t.faint
}
