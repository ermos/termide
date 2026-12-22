package ui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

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

// preset is a theme that the user can choose.
type preset struct {
	name, title string
	*theme
}

var presets = []preset{
	{"dark", "Black", dark},
	{"light", "White", light},
	{"nord", "Nord", derive(0x2e3440, 0xd8dee9, [16]uint32{
		0x3b4252, 0xbf616a, 0xa3be8c, 0xebcb8b, 0x81a1c1, 0xb48ead, 0x88c0d0, 0xe5e9f0,
		0x4c566a, 0xbf616a, 0xa3be8c, 0xebcb8b, 0x81a1c1, 0xb48ead, 0x8fbcbb, 0xeceff4,
	})},
	{"dracula", "Dracula", derive(0x282a36, 0xf8f8f2, [16]uint32{
		0x21222c, 0xff5555, 0x50fa7b, 0xf1fa8c, 0xbd93f9, 0xff79c6, 0x8be9fd, 0xf8f8f2,
		0x6272a4, 0xff6e6e, 0x69ff94, 0xffffa5, 0xd6acff, 0xff92df, 0xa4ffff, 0xffffff,
	})},
	{"gruvbox", "Gruvbox", derive(0x282828, 0xebdbb2, [16]uint32{
		0x3c3836, 0xcc241d, 0x98971a, 0xd79921, 0x458588, 0xb16286, 0x689d6a, 0xa89984,
		0x928374, 0xfb4934, 0xb8bb26, 0xfabd2f, 0x83a598, 0xd3869b, 0x8ec07c, 0xebdbb2,
	})},
	{"catppuccin", "Catppuccin", derive(0x1e1e2e, 0xcdd6f4, [16]uint32{
		0x45475a, 0xf38ba8, 0xa6e3a1, 0xf9e2af, 0x89b4fa, 0xf5c2e7, 0x94e2d5, 0xbac2de,
		0x585b70, 0xf38ba8, 0xa6e3a1, 0xf9e2af, 0x89b4fa, 0xf5c2e7, 0x94e2d5, 0xa6adc8,
	})},
	{"tokyo-night", "Tokyo Night", derive(0x1a1b26, 0xc0caf5, [16]uint32{
		0x15161e, 0xf7768e, 0x9ece6a, 0xe0af68, 0x7aa2f7, 0xbb9af7, 0x7dcfff, 0xa9b1d6,
		0x414868, 0xf7768e, 0x9ece6a, 0xe0af68, 0x7aa2f7, 0xbb9af7, 0x7dcfff, 0xc0caf5,
	})},
	{"solarized", "Solarized", derive(0xfdf6e3, 0x586e75, [16]uint32{
		0x073642, 0xdc322f, 0x859900, 0xb58900, 0x268bd2, 0xd33682, 0x2aa198, 0xeee8d5,
		0x002b36, 0xcb4b16, 0x586e75, 0x657b83, 0x839496, 0x6c71c4, 0x93a1a1, 0xfdf6e3,
	})},
}

func presetOf(name string) preset {
	for _, p := range presets {
		if p.name == name {
			return p
		}
	}
	return presets[0]
}

// derive makes a theme from the colors of a terminal.
func derive(bg, fg uint32, ansi [16]uint32) *theme {
	t := &theme{term: hex(bg), text: hex(fg), accent: hex(fg), onAccent: over(hex(fg))}
	for i, c := range ansi {
		t.ansi[i] = hex(c)
	}
	t.bg = mix(t.term, rgba{}, 0.05)
	c := t.ansi[:8]
	if !t.light() {
		t.bg = mix(t.term, rgba{}, 0.3)
		c = t.ansi[8:]
	}
	t.grays()
	t.attention, t.failed, t.done, t.added, t.mod = c[3], c[1], c[4], c[2], mix(c[3], t.dim, 0.4)
	t.keyword, t.str, t.comment, t.number, t.fn, t.typ, t.tag = c[5], c[2], t.faint, c[3], c[4], c[6], c[1]
	return t
}

// grays sets the colors between that of windows and that of the text.
func (t *theme) grays() {
	f := func(k float32) rgba { return mix(t.term, t.text, k) }
	t.panel, t.raised, t.border, t.hover = f(0.04), f(0.08), f(0.1), f(0.16)
	t.dim, t.faint = f(0.74), f(0.58)
	t.selection = alpha(t.text, 0.14)
}

// over is black or white, whichever reads better on a color.
func over(c rgba) rgba {
	if brightness(c) < 0.5 {
		return hex(0xffffff)
	}
	return rgba{A: 255}
}

func brightness(c rgba) float32 {
	return (0.299*float32(c.R) + 0.587*float32(c.G) + 0.114*float32(c.B)) / 255
}

func (t *theme) light() bool { return brightness(t.term) > 0.5 }

// colorName is a color that the user can change.
type colorName struct {
	name, title string
	of          func(t *theme) *rgba
}

var colorNames = []colorName{
	{"background", "Background", func(t *theme) *rgba { return &t.bg }},
	{"window", "Focused window", func(t *theme) *rgba { return &t.term }},
	{"text", "Text", func(t *theme) *rgba { return &t.text }},
	{"accent", "Cursor and main buttons", func(t *theme) *rgba { return &t.accent }},
	{"attention", "An agent needs you", func(t *theme) *rgba { return &t.attention }},
	{"failed", "Failed", func(t *theme) *rgba { return &t.failed }},
	{"done", "Done", func(t *theme) *rgba { return &t.done }},
	{"added", "Added lines", func(t *theme) *rgba { return &t.added }},
}

func init() {
	for i, n := range []string{"Black", "Red", "Green", "Yellow", "Blue", "Magenta", "Cyan", "White"} {
		colorNames = append(colorNames, colorName{"ansi-" + strings.ToLower(n), n, func(t *theme) *rgba { return &t.ansi[i] }})
	}
	for i, n := range []string{"Black", "Red", "Green", "Yellow", "Blue", "Magenta", "Cyan", "White"} {
		colorNames = append(colorNames, colorName{"ansi-bright-" + strings.ToLower(n), "Bright " + strings.ToLower(n), func(t *theme) *rgba { return &t.ansi[i+8] }})
	}
}

// parseColor reads a color such as #1a2b3c.
func parseColor(s string) (rgba, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	v, err := strconv.ParseUint(s, 16, 32)
	return hex(uint32(v)), err == nil && len(s) == 6
}

func hexOf(c rgba) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// with replaces some colors of a theme. Those that cannot be read are left out.
func (t *theme) with(colors map[string]string) *theme {
	if len(colors) == 0 {
		return t
	}
	n := *t
	set := map[string]bool{}
	for _, c := range colorNames {
		if v, ok := parseColor(colors[c.name]); ok {
			*c.of(&n) = v
			set[c.name] = true
		}
	}
	if set["text"] && !set["accent"] {
		n.accent = n.text
	}
	if set["window"] || set["text"] {
		n.grays()
	}
	if n.accent != t.accent {
		n.onAccent = over(n.accent)
	}
	return &n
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
