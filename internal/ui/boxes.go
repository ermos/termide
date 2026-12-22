package ui

import (
	"image"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// boxArms gives, for U+2500 to U+257F, the weight of the left, right, up and
// down arms: 1 light, 2 heavy, 3 double. Fonts leave gaps between lines, so
// these characters are drawn rather than typeset.
const boxArms = "" +
	"1100220000110022110022000011002211002200001100220101020101020202" +
	"1001200110022002" + "0110021001200220" + "1010201010202020" +
	"01110211012101120122022102120222" + "10112011102110121022202120122022" +
	"11012101120122011102210212022202" + "11102110121022101120212012202220" +
	"11112111121122111121111211222121122121121212222122122122" + "12222222" +
	"1100220000110022" +
	"33000033" + "030101030303" + "300110033003" + "031001300330" + "301010303030" +
	"031101330333" + "301110333033" + "330111033303" + "331011303330" + "331111333333" +
	"0000000000000000000000000000" +
	"1000001001000001" + "2000002002000002" + "1200001221000021"

// special tells whether a character is drawn by drawBox.
func special(r rune) bool {
	switch {
	case r >= 0x2500 && r <= 0x257f:
		return r < 0x2571 || r > 0x2573
	case r >= 0x2580 && r <= 0x259f, r >= 0x2800 && r <= 0x28ff:
		return true
	}
	return r == 0xe0b0 || r == 0xe0b2 || r == 0x23bf
}

func fillRect(ops *op.Ops, r image.Rectangle, c rgba) {
	if !r.Empty() {
		paint.FillShape(ops, c, clip.Rect(r).Op())
	}
}

func drawBox(ops *op.Ops, r rune, cell image.Rectangle, c rgba) {
	w, h := cell.Dx(), cell.Dy()
	part := func(x0, y0, x1, y1 int, c rgba) { // in eighths of the cell
		fillRect(ops, image.Rect(cell.Min.X+x0*w/8, cell.Min.Y+y0*h/8, cell.Min.X+x1*w/8, cell.Min.Y+y1*h/8), c)
	}
	if r == 0x23bf {
		r = 0x2514 // ⎿, which Claude puts before results
	}
	switch {
	case r >= 0x256d && r <= 0x2570:
		drawArc(ops, r, cell, c)
	case r <= 0x257f:
		drawLines(ops, r, cell, c)
	case r == 0x2580:
		part(0, 0, 8, 4, c)
	case r <= 0x2588:
		part(0, 8-int(r-0x2580), 8, 8, c)
	case r <= 0x258f:
		part(0, 0, int(0x2590-r), 8, c)
	case r == 0x2590:
		part(4, 0, 8, 8, c)
	case r <= 0x2593:
		fillRect(ops, cell, alpha(c, 0.25*float32(r-0x2590)))
	case r == 0x2594:
		part(0, 0, 8, 1, c)
	case r == 0x2595:
		part(7, 0, 8, 8, c)
	case r <= 0x259f:
		// Quadrants: upper left, upper right, lower left, lower right.
		bits := []int{4, 8, 1, 13, 9, 7, 11, 2, 6, 14}[r-0x2596]
		for i := range 4 {
			if bits&(1<<i) != 0 {
				x, y := i%2*4, i/2*4
				part(x, y, x+4, y+4, c)
			}
		}
	case r >= 0x2800 && r <= 0x28ff:
		drawBraille(ops, r, cell, c)
	default:
		left, right := float32(cell.Min.X), float32(cell.Max.X)
		if r == 0xe0b2 {
			left, right = right, left
		}
		var p clip.Path
		p.Begin(ops)
		p.MoveTo(f32.Pt(left, float32(cell.Min.Y)))
		p.LineTo(f32.Pt(right, float32(cell.Min.Y)+float32(h)/2))
		p.LineTo(f32.Pt(left, float32(cell.Max.Y)))
		p.Close()
		paint.FillShape(ops, c, clip.Outline{Path: p.End()}.Op())
	}
}

func lineWidth(cell image.Rectangle) int { return max(1, cell.Dx()/8) }

func drawLines(ops *op.Ops, r rune, cell image.Rectangle, c rgba) {
	arms := boxArms[(r-0x2500)*4:][:4]
	thin := lineWidth(cell)
	cx, cy := cell.Min.X+(cell.Dx()-thin)/2, cell.Min.Y+(cell.Dy()-thin)/2

	dashes := 0
	switch {
	case r >= 0x2504 && r <= 0x2507:
		dashes = 3
	case r >= 0x2508 && r <= 0x250b:
		dashes = 4
	case r >= 0x254c && r <= 0x254f:
		dashes = 2
	}
	if dashes > 0 {
		for i := range dashes {
			if arms[0] != '0' {
				t := thin * int(arms[0]-'0')
				step := cell.Dx() / dashes
				fillRect(ops, image.Rect(cell.Min.X+i*step, cy, cell.Min.X+i*step+step*2/3, cy+t), c)
			} else {
				t := thin * int(arms[2]-'0')
				step := cell.Dy() / dashes
				fillRect(ops, image.Rect(cx, cell.Min.Y+i*step, cx+t, cell.Min.Y+i*step+step*2/3), c)
			}
		}
		return
	}
	// Every arm goes a bit past the center so that corners are closed.
	horizontal := func(x0, x1 int, weight byte) {
		switch weight {
		case '1':
			fillRect(ops, image.Rect(x0, cy, x1, cy+thin), c)
		case '2':
			fillRect(ops, image.Rect(x0, cy-thin/2, x1, cy-thin/2+2*thin), c)
		case '3':
			fillRect(ops, image.Rect(x0, cy-thin, x1, cy), c)
			fillRect(ops, image.Rect(x0, cy+thin, x1, cy+2*thin), c)
		}
	}
	vertical := func(y0, y1 int, weight byte) {
		switch weight {
		case '1':
			fillRect(ops, image.Rect(cx, y0, cx+thin, y1), c)
		case '2':
			fillRect(ops, image.Rect(cx-thin/2, y0, cx-thin/2+2*thin, y1), c)
		case '3':
			fillRect(ops, image.Rect(cx-thin, y0, cx, y1), c)
			fillRect(ops, image.Rect(cx+thin, y0, cx+2*thin, y1), c)
		}
	}
	horizontal(cell.Min.X, cx+thin, arms[0])
	horizontal(cx, cell.Max.X, arms[1])
	vertical(cell.Min.Y, cy+thin, arms[2])
	vertical(cy, cell.Max.Y, arms[3])
}

func drawArc(ops *op.Ops, r rune, cell image.Rectangle, c rgba) {
	thin := lineWidth(cell)
	half := float32(thin) / 2
	cx := float32(cell.Min.X+(cell.Dx()-thin)/2) + half
	cy := float32(cell.Min.Y+(cell.Dy()-thin)/2) + half
	x, y := float32(cell.Max.X), float32(cell.Max.Y) // ╭ goes right and down
	if r == 0x256e || r == 0x256f {
		x = float32(cell.Min.X)
	}
	if r == 0x256f || r == 0x2570 {
		y = float32(cell.Min.Y)
	}
	radius := min(abs(x-cx), abs(y-cy))
	sign := func(v float32) float32 {
		if v < 0 {
			return -1
		}
		return 1
	}
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(x, cy))
	p.LineTo(f32.Pt(cx+sign(x-cx)*radius, cy))
	p.QuadTo(f32.Pt(cx, cy), f32.Pt(cx, cy+sign(y-cy)*radius))
	p.LineTo(f32.Pt(cx, y))
	paint.FillShape(ops, c, clip.Stroke{Path: p.End(), Width: float32(thin)}.Op())
}

func abs[T int | float32](v T) T { return max(v, -v) }

func drawBraille(ops *op.Ops, r rune, cell image.Rectangle, c rgba) {
	dot := max(1, cell.Dx()/4)
	for i, p := range []image.Point{{0, 0}, {0, 1}, {0, 2}, {1, 0}, {1, 1}, {1, 2}, {0, 3}, {1, 3}} {
		if (r-0x2800)&(1<<i) == 0 {
			continue
		}
		x := cell.Min.X + cell.Dx()*(1+2*p.X)/4 - dot/2
		y := cell.Min.Y + cell.Dy()*(1+2*p.Y)/8 - dot/2
		fillRect(ops, image.Rect(x, y, x+dot, y+dot), c)
	}
}
