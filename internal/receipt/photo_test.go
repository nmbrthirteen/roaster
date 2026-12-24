package receipt

import (
	"bytes"
	"testing"
)

func TestAPhotoFitsEveryPaperWidth(t *testing.T) {
	was := Width()
	defer SetWidth(was)
	for _, cols := range []int{32, 42, 48} {
		SetWidth(cols)
		w, h := PhotoSize()
		if w%8 != 0 || w+2*photoBorder > cols*dotsPerCol {
			t.Errorf("%d columns: %d dots does not fit", cols, w)
		}
		photo, err := NewPhoto(make([]byte, w/8*h))
		if err != nil {
			t.Fatalf("%d columns: %v", cols, err)
		}
		line := Photo{Raster: *photo, Stamp: "დადასტურებულია"}.lines()[0]
		if line.Bitmap.Width != cols*dotsPerCol {
			t.Errorf("%d columns: printed %d dots wide", cols, line.Bitmap.Width)
		}
		if _, err := NewPhoto(make([]byte, w/8*h-1)); err == nil {
			t.Errorf("%d columns: a photo missing a byte should be refused", cols)
		}
	}
}

// However a photo goes to the printer, the paper has to show what the preview
// does, and the ways that send less have to send much less.
func TestEveryWayOfPrintingAPhotoPrintsTheSamePicture(t *testing.T) {
	was := Width()
	defer SetWidth(was)
	for _, cols := range []int{32, 42, 48} {
		SetWidth(cols)
		w, h := PhotoSize()
		bits := make([]byte, w/8*h)
		for i := range bits {
			bits[i] = byte(i * 37 >> 3)
		}
		photo, err := NewPhoto(bits)
		if err != nil {
			t.Fatal(err)
		}
		size := map[PhotoPrint]int{}
		for _, how := range []PhotoPrint{PhotoFine, PhotoBig, PhotoLoaded} {
			d := &Doc{}
			d.Add(Text{Value: "above"}, Photo{Raster: *photo, Stamp: "დადასტურებულია", Print: how}, Text{Value: "below"})
			job := d.ESCPOS(nil)
			size[how] = len(job)
			if loads := bytes.Contains(job, []byte{gs, '*'}) && bytes.Contains(job, []byte{gs, '/', 3}); how == PhotoLoaded && !loads {
				t.Errorf("%d columns: the photo is not loaded before it prints", cols)
			}

			rows, img := decode(t, job), d.Picture(nil)
			if len(rows) != img.Rect.Dy()-2*paperMargin {
				t.Fatalf("%d columns, %q: the job is %d rows, the picture %d", cols, how, len(rows), img.Rect.Dy()-2*paperMargin)
			}
			for y, row := range rows {
				for x := range cols * dotsPerCol {
					if on := row[x/8]&(0x80>>(x%8)) != 0; on != (img.GrayAt(x+paperMargin, y+paperMargin).Y == 0) {
						t.Fatalf("%d columns, %q: dot %d,%d differs from the picture", cols, how, x, y)
					}
				}
			}
		}
		if size[PhotoBig]*3 > size[PhotoFine] || size[PhotoLoaded]*3 > size[PhotoFine] {
			t.Errorf("%d columns: big dots should send far less: %v", cols, size)
		}
	}
}
