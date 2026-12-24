package receipt

import (
	"fmt"
	"image"
	"math"
	"sync/atomic"
)

// PhotoPrint is how a photo gets on the paper. A printer that runs out of data
// part way stops, and the paper moves before it goes on, which leaves a white
// line across the picture. A serial cable is slower than the print head, so
// there a photo in full detail always does.
type PhotoPrint string

const (
	PhotoFine PhotoPrint = "" // every dot the head has
	// PhotoBig sends a quarter of the dots and has the printer draw each one
	// twice as wide and twice as tall.
	PhotoBig PhotoPrint = "big"
	// PhotoLoaded puts the big dots in the printer's memory first, and only then
	// has it print them, so it never waits for data.
	PhotoLoaded PhotoPrint = "loaded"
)

func (p PhotoPrint) Valid() bool { return p == PhotoFine || p == PhotoBig || p == PhotoLoaded }

var photoPrint atomic.Value

func init() { photoPrint.Store(PhotoFine) }

// HowPhotosPrint is what this stand's photos use.
func HowPhotosPrint() PhotoPrint { return photoPrint.Load().(PhotoPrint) }

func SetHowPhotosPrint(p PhotoPrint) { photoPrint.Store(p) }

const (
	photoMost   = 480   // dots across; a wider portrait only costs paper
	photoBorder = 4     // even, so big dots keep the frame's edges
	stampTilt   = -0.16 // radians
)

// PhotoSize is the portrait this stand's paper takes, in dots. The width is a
// whole number of bytes, so the page can send packed rows.
func PhotoSize() (width, height int) {
	w := min(photoMost, (Width()-2*Gutter)*dotsPerCol) &^ 7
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
	Print  PhotoPrint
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
		stamp := drawStamp(p.Stamp, p.Print != PhotoFine)
		sw, sh := stamp.Rect.Dx(), stamp.Rect.Dy()
		sin, cos := math.Sincos(stampTilt)
		cx, cy := float64(left+pw-sw/2-8), float64(ph-sh/2-sw/21)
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
	if p.Print != PhotoFine {
		out = halved(out).doubled()
	}
	return []Line{{Bitmap: &out, Alt: "Photo", Print: p.Print}}
}

// halved keeps one dot of every two by two, black when at least half of them are.
func halved(r Raster) Raster {
	out := blankRaster(r.Width/2, r.Height/2)
	for y := range out.Height {
		for x := range out.Width {
			ink := 0
			for _, on := range []bool{r.at(2*x, 2*y), r.at(2*x+1, 2*y), r.at(2*x, 2*y+1), r.at(2*x+1, 2*y+1)} {
				if on {
					ink++
				}
			}
			if ink >= 2 {
				out.set(x, y)
			}
		}
	}
	return out
}

func (r Raster) doubled() Raster {
	out := blankRaster(2*r.Width, 2*r.Height)
	for y := range out.Height {
		for x := range out.Width {
			if r.at(x/2, y/2) {
				out.set(x, y)
			}
		}
	}
	return out
}

// drawStamp sets the words in a double frame, or for big dots in larger letters
// and a plain frame, so they stay readable. The caller holds drawMu.
func drawStamp(words string, big bool) *image.Alpha {
	const side, above = 16, 8
	cell, row, size := 14, 34, 24
	if big {
		cell, row, size = 20, 46, 36
	}
	runes := []rune(words)
	w, h := len(runes)*cell+2*side, row+2*above
	img := image.NewAlpha(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if d := min(x, y, w-1-x, h-1-y); d < 4 || d == 6 && !big {
				img.Pix[y*img.Stride+x] = 0xFF
			}
		}
	}
	facesFor(true, size).draw(img, runes, side, above, row, cell)
	return img
}
