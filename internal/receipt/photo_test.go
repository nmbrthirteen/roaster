package receipt

import "testing"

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
