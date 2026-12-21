package display

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 200
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCoversPutAndGet(t *testing.T) {
	c := NewCovers()
	if _, ok := c.Get("a"); ok {
		t.Fatal("a cover from nothing")
	}
	c.Put("a", pngOf(t, 640, 640))
	select {
	case <-c.Ready():
	default:
		t.Error("Ready did not signal")
	}
	img, ok := c.Get("a")
	if !ok {
		t.Fatal("cover not kept")
	}
	if b := img.Bounds(); b.Dx() != coverSize || b.Dy() != coverSize {
		t.Errorf("cover %v, want %dx%d", b, coverSize, coverSize)
	}
	// Rounded: a corner pixel is transparent, the middle is not.
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Errorf("corner alpha %d", a)
	}
	if c := color.RGBAModel.Convert(img.At(120, 120)).(color.RGBA); c.A != 255 {
		t.Errorf("middle %v", c)
	}
	c.Put("j", jpegOf(t, 300, 200)) // JPEG too, not square
	if img, ok := c.Get("j"); !ok || img.Bounds().Dx() != coverSize {
		t.Errorf("jpeg cover: %v", ok)
	}
	if _, ok := c.Get("other"); ok {
		t.Error("a cover for another key")
	}
}

func TestCoversPutRejectsOversizeAndOtherFormats(t *testing.T) {
	big := append(pngOf(t, 8, 8), make([]byte, 1<<20)...) // valid start, over 1 MiB in all
	huge := pngOf(t, 9000, 1)                             // small file, far too wide
	c := NewCovers()
	for name, data := range map[string][]byte{
		"big": big, "huge": huge, "junk": []byte("GIF89a not an image"), "empty": nil,
		"truncated": pngOf(t, 64, 64)[:40],
	} {
		c.Put(name, data)
		if _, ok := c.Get(name); ok {
			t.Errorf("%s: cover accepted", name)
		}
	}
	c.Put("", pngOf(t, 8, 8))
	if _, ok := c.Get(""); ok {
		t.Error("a cover under the empty key")
	}
	select {
	case <-c.Ready():
		t.Error("Ready signalled for a refused cover")
	default:
	}
	c.Put("ok", pngOf(t, 8, 8))
	if _, ok := c.Get("ok"); !ok {
		t.Error("a good cover after refused ones")
	}
}

func TestCoversKeepsFour(t *testing.T) {
	c := NewCovers()
	for i := 0; i < 6; i++ {
		c.Put(fmt.Sprint("k", i), pngOf(t, 8, 8))
	}
	for i := 0; i < 6; i++ {
		_, ok := c.Get(fmt.Sprint("k", i))
		if want := i >= 2; ok != want {
			t.Errorf("k%d kept = %v, want %v", i, ok, want)
		}
	}
	// Putting a key again makes it the newest, and does not take a second place.
	c.Put("k2", pngOf(t, 8, 8))
	c.Put("k6", pngOf(t, 8, 8))
	for _, k := range []string{"k2", "k4", "k5", "k6"} {
		if _, ok := c.Get(k); !ok {
			t.Errorf("%s lost", k)
		}
	}
	if _, ok := c.Get("k3"); ok {
		t.Error("k3 kept, the oldest should have gone")
	}
}
