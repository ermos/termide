package ui

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ermos/termide/internal/core"
	"github.com/ermos/termide/internal/markdown"
	"github.com/ermos/termide/internal/pasteboard"
	"github.com/ermos/termide/internal/shell"
)

// The clipboard, which tests replace.
var (
	copiedFiles = pasteboard.Files
	hasImage    = pasteboard.HasImage
	copiedImage = pasteboard.Image
)

var plainPath = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// pasteImages keeps the copied images in the folder of Termide and writes where
// they are. It returns false if there is only text to paste.
func (u *UI) pasteImages() bool {
	if u.overlay != nil || u.input != nil {
		return false
	}
	p := u.typist()
	if p == nil {
		return false
	}
	d := u.activeDoc(p)
	if d == nil && (p.Kind != core.Terminal || p.Session == nil) {
		return false
	}
	md := d != nil && isMarkdown(d.path)
	var from []string
	if md {
		from = copiedFiles() // elsewhere, their names are pasted
	}
	if len(from) == 0 && !hasImage() {
		return false
	}
	if md && d.view == mdPreview {
		u.say("To paste an image, show the source with " + u.how("shift+cmd+v"))
		return true
	}
	dir, now := u.core.Store.ImagesDir(), u.now
	u.async(func() func() {
		paths, err := keepImages(dir, now, from)
		return func() {
			if err != nil {
				u.say("The image was not pasted: " + err.Error())
				return
			}
			switch {
			case d == nil:
				if u.core.Panes[p.ID] != p || p.Session == nil {
					return
				}
				path := paths[0]
				if !plainPath.MatchString(path) {
					path = shell.Quote(path)
				}
				u.send(p, p.Screen.EncodePaste(path+" "))
			case u.docs[d.path] != d:
			case md:
				links := make([]string, len(paths))
				for i, path := range paths {
					links[i] = u.imageLink(d.path, path)
				}
				text := strings.Join(links, "\n")
				if u.hasPage(d) && d.outline()[d.rowAt(d.buf.Cur.Line)].Kind == markdown.RowBlank {
					d.buf.OpenLine()
					text += "\n\n" // the image shows once the cursor leaves it
				}
				d.buf.Insert(text)
				d.follow = true
			default:
				d.buf.Insert(paths[0])
				d.follow = true
			}
		}
	})
	return true
}

// imageLink is relative in a note, so that the folder of Termide can move.
func (u *UI) imageLink(doc, path string) string {
	if u.isNote(doc) {
		if rel, err := filepath.Rel(filepath.Dir(doc), path); err == nil {
			path = rel
		}
	}
	return "![image](" + strings.NewReplacer("(", "%28", ")", "%29").Replace((&url.URL{Path: path}).EscapedPath()) + ")"
}

// keepImages copies files, or the image of the clipboard if there are none.
func keepImages(dir string, now time.Time, from []string) ([]string, error) {
	if len(from) == 0 {
		data := copiedImage()
		if data == nil {
			return nil, errors.New("it cannot be read")
		}
		path, err := keepImage(dir, now, ".png", data)
		return []string{path}, err
	}
	var paths []string
	for _, f := range from {
		if !isPicture(f) {
			return nil, errors.New(filepath.Base(f) + " has a format that cannot be shown")
		}
		data, _, err := readPicture(f)
		if err != nil {
			return nil, err
		}
		path, err := keepImage(dir, now, strings.ToLower(filepath.Ext(f)), data)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// keepImage writes an image under the current time, never over another one.
func keepImage(dir string, now time.Time, ext string, data []byte) (string, error) {
	if len(data) > maxImageBytes {
		return "", errors.New("it is too large")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	base := filepath.Join(dir, now.Format("2006-01-02-150405"))
	path := base + ext
	for i := 2; ; i++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			path = base + "-" + strconv.Itoa(i) + ext
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
}
