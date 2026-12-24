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

// The margins beside a photo are not sent, and the paper still has to show what
// the preview does.
func TestAPhotoPrintsAsThePictureShowsIt(t *testing.T) {
	was := Width()
	defer SetWidth(was)
	defer SetPhotoSize("medium")
	for _, cols := range []int{32, 42, 48} {
		SetWidth(cols)
		sent := map[string]int{}
		for _, size := range []string{"large", "medium", "small"} {
			if !SetPhotoSize(size) {
				t.Fatalf("%s is not a size", size)
			}
			w, h := PhotoSize()
			bits := make([]byte, w/8*h)
			for i := range bits {
				bits[i] = byte(i * 37 >> 3)
			}
			photo, err := NewPhoto(bits)
			if err != nil {
				t.Fatal(err)
			}
			d := &Doc{}
			d.Add(Text{Value: "above"}, Photo{Raster: *photo, Stamp: "დადასტურებულია"}, Text{Value: "below"})
			job := d.ESCPOS(nil)
			sent[size] = len(job)
			rows, img := decode(t, job), d.Picture(nil)
			if len(rows) != img.Rect.Dy()-2*paperMargin {
				t.Fatalf("%d columns, %s: the job is %d rows, the picture %d", cols, size, len(rows), img.Rect.Dy()-2*paperMargin)
			}
			for y, row := range rows {
				for x := range cols * dotsPerCol {
					if on := row[x/8]&(0x80>>(x%8)) != 0; on != (img.GrayAt(x+paperMargin, y+paperMargin).Y == 0) {
						t.Fatalf("%d columns, %s: dot %d,%d differs from the picture", cols, size, x, y)
					}
				}
			}
			if !bytes.Contains(job, []byte{esc, 'a', byte(AlignCenter), gs, 'v'}) {
				t.Errorf("%d columns, %s: the photo should go centred, without its margins", cols, size)
			}
		}
		if cols == 48 && (sent["medium"] > 26_000 || sent["small"] > 18_000) {
			t.Errorf("smaller photos should send far less: %v", sent)
		}
	}
	if SetPhotoSize("huge") {
		t.Error("an unknown size should be refused")
	}
}
