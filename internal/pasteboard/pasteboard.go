// Package pasteboard reads the images of the system clipboard, of which Gio only
// gives the text.
package pasteboard

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>

char *pasteFiles(void);
int pasteHasImage(void);
void *pasteImage(size_t *len);
*/
import "C"

import (
	"strings"
	"unsafe"
)

// Files returns the paths of the copied files if they are all images.
func Files() []string {
	s := C.pasteFiles()
	if s == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(s))
	return strings.Split(C.GoString(s), "\n")
}

// HasImage tells whether an image was copied, and no text.
func HasImage() bool { return C.pasteHasImage() != 0 }

// Image returns the copied image as a PNG, or nil.
func Image() []byte {
	var n C.size_t
	p := C.pasteImage(&n)
	if p == nil {
		return nil
	}
	defer C.free(p)
	return C.GoBytes(p, C.int(n))
}
