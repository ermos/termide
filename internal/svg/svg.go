// Package svg draws SVG images with the system, which knows their fonts and
// filters.
package svg

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stddef.h>

int svgSize(const void *data, size_t len, double *w, double *h);
int svgDraw(const void *data, size_t len, unsigned char *pix, int w, int h);
*/
import "C"

import (
	"bytes"
	"errors"
	"image"
	"unsafe"
)

var errBad = errors.New("not an SVG image")

// Is tells whether data looks like an SVG document.
func Is(data []byte) bool {
	head := data[:min(len(data), 1024)]
	return bytes.Contains(head, []byte("<svg")) && bytes.HasPrefix(bytes.TrimLeft(head, "\ufeff \t\r\n"), []byte("<"))
}

// Render draws a document at a multiple of its size, less if a side would be
// longer than limit.
func Render(data []byte, scale float64, limit int) (image.Image, error) {
	if !Is(data) {
		return nil, errBad
	}
	p, n := unsafe.Pointer(&data[0]), C.size_t(len(data))
	var w, h C.double
	if C.svgSize(p, n, &w, &h) == 0 || !(w > 0 && h > 0) {
		return nil, errBad
	}
	scale = min(scale, float64(limit)/float64(max(w, h)))
	img := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))))
	if C.svgDraw(p, n, (*C.uchar)(&img.Pix[0]), C.int(img.Rect.Dx()), C.int(img.Rect.Dy())) == 0 {
		return nil, errBad
	}
	return img, nil
}
