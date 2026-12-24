package receipt

import (
	"fmt"
	"image"
	"math"
	"sync/atomic"
)

const (
	photoBorder = 3
	stampTilt   = -0.16 // radians
)

// Dots across. Every size prints the same fine dots. On a serial cable a printer
// runs out of data part way through a big photo and stops, the paper moves, and
// a white line crosses the picture. A smaller photo is through before that.
var photoWidths = map[string]int{"large": 480, "medium": 400, "small": 320}

var photoMost atomic.Int64

func init() { SetPhotoSize("medium") }

// SetPhotoSize picks large, medium or small, and reports whether it knew it.
func SetPhotoSize(name string) bool {
	w, ok := photoWidths[name]
	if ok {
		photoMost.Store(int64(w))
	}
	return ok
}

// PhotoSize is the portrait this stand's paper takes, in dots. The width is a
// whole number of bytes, so the page can send packed rows.
func PhotoSize() (width, height int) {
	w := min(int(photoMost.Load()), (Width()-2*Gutter)*dotsPerCol) &^ 7
	return w, w * 11 / 10
}

// NewPhoto wraps packed dots from the page, refusing any that are not exactly
// the size this stand prints.
func NewPhoto(bits []byte) (*Raster, error) {
	w, h := PhotoSize()
	if len(bits) != w/8*h {
		return nil, fmt.Errorf("a photo is %d by %d dots, %d bytes; got %d bytes", w, h, w/8*h, len(bits))
	}
	return &Raster{Width: w, Height: h, Bits: bits}, nil
}

// Photo prints a portrait in a frame, centred, with a tilted stamp over its
// lower right corner.
type Photo struct {
	Raster Raster
	Stamp  string
}

func (p Photo) lines() []Line {
	drawMu.Lock()
	defer drawMu.Unlock()

	full := Width() * dotsPerCol
	pw, ph := p.Raster.Width, p.Raster.Height
	left := (full - pw) / 2
	ink := image.NewAlpha(image.Rect(0, 0, full, ph+2*photoBorder+rowDots))
	put := func(x, y int, on bool) {
		if !(image.Point{X: x, Y: y}).In(ink.Rect) {
			return
		}
		var v uint8
		if on {
			v = 0xFF
		}
		ink.Pix[y*ink.Stride+x] = v
	}
	for y := -photoBorder; y < ph+photoBorder; y++ {
		for x := -photoBorder; x < pw+photoBorder; x++ {
			inside := x >= 0 && x < pw && y >= 0 && y < ph
			put(left+x, y+photoBorder, !inside || p.Raster.at(x, y))
		}
	}

	if p.Stamp != "" {
		stamp := drawStamp(p.Stamp)
		sw, sh := stamp.Rect.Dx(), stamp.Rect.Dy()
		sin, cos := math.Sincos(stampTilt)
		cx, cy := float64(left+pw-sw/2-8), float64(ph-36)
		for y := range ink.Rect.Dy() {
			for x := range full {
				dx, dy := float64(x)-cx, float64(y)-cy
				u := int(math.Floor(dx*cos + dy*sin + float64(sw)/2))
				v := int(math.Floor(-dx*sin + dy*cos + float64(sh)/2))
				if u >= 0 && v >= 0 && u < sw && v < sh {
					// Paper shows inside the stamp, so it reads over a dark photo.
					put(x, y, stamp.Pix[v*stamp.Stride+u] >= 0x80)
				}
			}
		}
	}

	out := threshold(ink)
	return []Line{{Bitmap: &out, Alt: "Photo", Photo: true}}
}

// drawStamp sets the words in a double frame. The caller holds drawMu.
func drawStamp(words string) *image.Alpha {
	const cell, row, side, above = 14, 34, 16, 8
	runes := []rune(words)
	w, h := len(runes)*cell+2*side, row+2*above
	img := image.NewAlpha(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if d := min(x, y, w-1-x, h-1-y); d < 4 || d == 6 {
				img.Pix[y*img.Stride+x] = 0xFF
			}
		}
	}
	facesFor(true, 24).draw(img, runes, side, above, row, cell)
	return img
}
