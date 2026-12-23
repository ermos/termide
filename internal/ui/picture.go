package ui

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif" // the other formats are registered with the fonts
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // common in documentation

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/svg"
)

const (
	maxImageSide  = 2048 // pixels, larger ones are reduced
	maxImageArea  = 64 << 20
	maxImageBytes = 32 << 20
	imageRetry    = 30 * time.Second
)

type mdPicture struct {
	op    paint.ImageOp
	ready bool
	mod   time.Time // of the file, or when it was fetched
}

func onWeb(src string) bool {
	return strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://")
}

func isPicture(path string) bool {
	return slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg"}, strings.ToLower(filepath.Ext(path)))
}

// picture returns an image of the disk or the web, which shows up later if it is
// not loaded yet.
func (u *UI) picture(src string) *mdPicture {
	if img := u.images[src]; img != nil {
		return img
	}
	img := &mdPicture{}
	u.images[src] = img
	u.async(func() func() {
		var data []byte
		var mod time.Time
		var err error
		if onWeb(src) {
			data, err = fetch(src)
			mod = time.Now()
		} else {
			data, mod, err = readPicture(src)
		}
		var pic image.Image
		if err == nil {
			pic = decodePicture(data)
		}
		return func() {
			img.mod = mod
			if pic != nil {
				img.op, img.ready = paint.NewImageOp(pic), true
				u.pictures++
			}
		}
	})
	return img
}

// publicOnly keeps a document from reaching the programs of this machine and its
// network, which trust whoever is on it.
var publicOnly = func(_, address string, _ syscall.RawConn) error {
	at, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if ip := at.Addr().Unmap(); !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errors.New("not a public address")
	}
	return nil
}

var client = http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, c syscall.RawConn) error {
			return publicOnly(network, address, c)
		}}).DialContext,
		ForceAttemptHTTP2: true, MaxConnsPerHost: 6, IdleConnTimeout: time.Minute,
	},
}

func fetch(src string) ([]byte, error) {
	res, err := client.Get(src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New(res.Status)
	}
	return readAll(res.Body)
}

func readPicture(path string) ([]byte, time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, time.Time{}, errors.Join(errors.New("not a regular file"), err)
	}
	data, err := readAll(f)
	return data, info.ModTime(), err
}

func readAll(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxImageBytes+1))
	if len(data) > maxImageBytes {
		return nil, errors.New("this image is too large")
	}
	return data, err
}

// decodePicture returns nil if data is not an image that can be shown.
func decodePicture(data []byte) image.Image {
	if svg.Is(data) {
		img, err := svg.Render(data, 2, maxImageSide)
		if err != nil {
			return nil
		}
		return img
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width < 1 || c.Height < 1 || c.Width > maxImageArea/c.Height {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	side := max(c.Width, c.Height)
	if side <= maxImageSide {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, c.Width*maxImageSide/side), max(1, c.Height*maxImageSide/side)))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst
}

// reloadPictures forgets the images that changed on disk, and those of the web
// that could not be fetched a while ago.
func (u *UI) reloadPictures() {
	for path, img := range u.images {
		if onWeb(path) {
			if !img.ready && !img.mod.IsZero() && time.Since(img.mod) > imageRetry {
				delete(u.images, path)
				u.pictures++
			}
			continue
		}
		u.async(func() func() {
			info, err := os.Stat(path)
			if err != nil || info.ModTime().Equal(img.mod) {
				return nil
			}
			return func() {
				if u.images[path] == img {
					delete(u.images, path)
					u.pictures++
				}
			}
		})
	}
}

func (u *UI) drawPicture(img *mdPicture, r rect) {
	if img == nil || !img.ready {
		return
	}
	size := img.op.Size()
	s := f32.Pt(float32(r.Dx())/float32(size.X), float32(r.Dy())/float32(size.Y))
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, s).Offset(pt(r.Min.X, r.Min.Y))).Push(u.ops).Pop()
	defer clip.Rect{Max: size}.Push(u.ops).Pop()
	img.op.Add(u.ops)
	paint.PaintOp{}.Add(u.ops)
}

// drawPictureFile shows an image in the place of an editor.
func (u *UI) drawPictureFile(p *core.Pane, path string, r rect) {
	img := u.picture(path)
	u.hit(hit{
		r: r, id: "picture:" + p.ID,
		press: func(_ pointer.Event, clicks int) {
			if u.focusPane(p.ID); clicks == 2 && img.ready {
				u.overlay = &viewer{picture: img}
			}
		},
		menu: func(pointer.Event) {
			u.focusPane(p.ID)
			items := []menuItem{
				{"Copy the path", func() { u.copy(path) }},
				{"Show in Finder", func() { reveal(path) }},
			}
			if strings.EqualFold(filepath.Ext(path), ".svg") {
				items = append(items, menuItem{"Show the source", func() { u.asText[path] = true }})
			}
			u.menu(items)
		},
	})
	if !img.ready {
		if !img.mod.IsZero() {
			u.str(r.Min.X+u.dp(14), r.Min.Y+u.dp(22), "This image cannot be shown", 12.5, sans, u.t.dim, 0)
		}
		return
	}
	size := img.op.Size()
	k := min(u.scale/2, float32(r.Dx()-u.dp(32))/float32(size.X), float32(r.Dy()-u.dp(32))/float32(size.Y))
	if k <= 0 {
		return
	}
	w, h := int(float32(size.X)*k), int(float32(size.Y)*k)
	at := r.Min.Add(image.Pt((r.Dx()-w)/2, (r.Dy()-h)/2))
	u.within(r, func() { u.drawPicture(img, rect{Min: at, Max: at.Add(image.Pt(w, h))}) })
}

/* Viewer */

// viewer shows an image or a diagram as large as the window, and larger.
type viewer struct {
	picture *mdPicture
	diagram *diagram
	zoom    float32     // 1 fits the window
	at      image.Point // moved from the center
}

func (v *viewer) field() *field { return nil }

func (v *viewer) key(u *UI, chord string) bool {
	step := u.dp(60)
	switch strings.TrimPrefix(strings.TrimPrefix(chord, "shift+"), "cmd+") {
	case "=", "+", "shift++":
		v.scale(1.25)
	case "-":
		v.scale(0.8)
	case "0", "à":
		v.zoom, v.at = 1, image.Point{}
	case "left":
		v.at.X += step
	case "right":
		v.at.X -= step
	case "up":
		v.at.Y += step
	case "down":
		v.at.Y -= step
	default:
		return false
	}
	return true
}

// scale zooms around the center of the window.
func (v *viewer) scale(by float32) {
	next := min(max(v.zoom*by, 0.25), 12)
	by = next / v.zoom
	v.zoom, v.at = next, image.Pt(int(float32(v.at.X)*by), int(float32(v.at.Y)*by))
}

func (v *viewer) draw(u *UI) {
	if v.zoom == 0 {
		v.zoom = 1
	}
	all := rect{Max: u.size}.Inset(u.dp(28))
	u.shadow(all, 12)
	u.round(all, 12, u.t.surface())
	u.outline(all, 12, 1, u.t.hover)
	var size f32.Point
	natural := u.scale / 2
	if v.diagram != nil {
		size, natural = f32.Pt(float32(v.diagram.scene.Width), float32(v.diagram.scene.Height)), u.scale*1.6
	} else if v.picture != nil && v.picture.ready {
		s := v.picture.op.Size()
		size = pt(s.X, s.Y)
	} else {
		return
	}
	room := all.Inset(u.dp(28))
	k := min(float32(room.Dx())/size.X, float32(room.Dy())/size.Y, natural) * v.zoom
	w, h := int(size.X*k), int(size.Y*k)
	// Some of it always stays in sight.
	v.at.X = min(max(v.at.X, -(w+room.Dx())/2+u.dp(80)), (w+room.Dx())/2-u.dp(80))
	v.at.Y = min(max(v.at.Y, -(h+room.Dy())/2+u.dp(80)), (h+room.Dy())/2-u.dp(80))
	at := all.Min.Add(all.Size().Div(2)).Add(v.at).Sub(image.Pt(w/2, h/2))
	var from image.Point
	u.hit(hit{
		r: all, id: "viewer", cursor: pointer.CursorGrab,
		press: func(e pointer.Event, clicks int) {
			if from = e.Position.Round().Sub(v.at); clicks == 2 {
				v.zoom, v.at = 1, image.Point{}
			}
		},
		drag: func(e pointer.Event) { v.at = e.Position.Round().Sub(from) },
		scroll: func(e pointer.Event) {
			if e.Modifiers.Contain(key.ModCommand) {
				v.scale(float32(math.Exp(-float64(e.Scroll.Y) / 300)))
			} else {
				v.at = v.at.Sub(e.Scroll.Round())
			}
		},
	})
	u.rounded(all, 12, func() {
		if v.diagram != nil {
			u.drawScene(v.diagram.scene, pt(at.X, at.Y), k)
		} else {
			u.drawPicture(v.picture, rect{Min: at, Max: at.Add(image.Pt(w, h))})
		}
	})
	y, right := all.Max.Y-u.dp(24), all.Max.X-u.dp(14)
	for _, b := range []struct {
		name string
		run  func()
	}{{"Close", u.closeOverlay}, {"Fit", func() { v.zoom, v.at = 1, image.Point{} }}, {"+", func() { v.scale(1.25) }}, {"−", func() { v.scale(0.8) }}} {
		right -= u.buttonWidth(b.name)
		u.button("viewer-"+b.name, right, y, b.name, false, b.run)
		right -= u.dp(6)
	}
}
