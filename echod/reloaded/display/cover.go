package display

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg" // AirPlay covers
	_ "image/png"
	"sync"

	xdraw "golang.org/x/image/draw"
)

const (
	coverSize     = 240     // a cover on the player, px square
	coverRadius   = 24      // its corners
	coverMaxBytes = 1 << 20 // the most a cover file may have
	coverMaxSide  = 1500    // the widest or tallest picture decoded
	coverKeep     = 4       // covers kept, the oldest dropped first
)

// Covers keeps the last few album covers of the player, each under the key a music.Track names it
// by (Track.Cover). The bytes come from the AirPlay data stream (Put); nothing is fetched from the
// network. A file over 1 MiB, one that is not JPEG or PNG, or a picture wider or taller than 1500 px
// is refused before it is decoded in full.
type Covers struct {
	ready chan struct{}

	mu   sync.Mutex
	keys []string // oldest first
	imgs map[string]image.Image
}

// NewCovers returns an empty Covers.
func NewCovers() *Covers {
	return &Covers{ready: make(chan struct{}, 1), imgs: map[string]image.Image{}}
}

// Ready receives (buffer of one) when a cover was stored, so Get now may have it.
func (c *Covers) Ready() <-chan struct{} { return c.ready }

var errCover = errors.New("cover refused")

// Put decodes data (JPEG or PNG, at most 1 MiB) and keeps it under key, replacing an earlier one of
// that key; at most four covers are kept. A cover that is refused is dropped and logged nowhere (the
// bytes and the key may name what the owner plays). An empty key is refused.
func (c *Covers) Put(key string, data []byte) {
	if key == "" {
		return
	}
	img, err := decodeCover(data)
	if err != nil {
		return
	}
	c.mu.Lock()
	if _, ok := c.imgs[key]; ok {
		for i, k := range c.keys {
			if k == key {
				c.keys = append(c.keys[:i], c.keys[i+1:]...)
				break
			}
		}
	}
	c.keys = append(c.keys, key)
	c.imgs[key] = img
	for len(c.keys) > coverKeep {
		delete(c.imgs, c.keys[0])
		c.keys = c.keys[1:]
	}
	c.mu.Unlock()
	notify(c.ready)
}

// Get returns the cover stored under key, scaled and rounded (coverSize square), if there is one.
func (c *Covers) Get(key string) (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	img, ok := c.imgs[key]
	return img, ok
}

// decodeCover checks, decodes and scales one cover.
func decodeCover(b []byte) (image.Image, error) {
	if len(b) == 0 || len(b) > coverMaxBytes {
		return nil, errCover
	}
	// The size first, from the header only: a small file may claim a huge picture.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (format != "jpeg" && format != "png") ||
		cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > coverMaxSide || cfg.Height > coverMaxSide {
		return nil, errCover
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return roundCover(src), nil
}

// roundCover scales src to coverSize square and makes its corners transparent (radius 24), so it
// is drawn with draw.Over.
func roundCover(src image.Image) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, coverSize, coverSize))
	xdraw.ApproxBiLinear.Scale(out, out.Rect, src, src.Bounds(), draw.Src, nil)
	m := cornerMasks(coverRadius)
	at := [4]image.Point{{0, 0}, {coverSize - coverRadius, 0}, {0, coverSize - coverRadius},
		{coverSize - coverRadius, coverSize - coverRadius}}
	for k, p := range at {
		for y := 0; y < coverRadius; y++ {
			for x := 0; x < coverRadius; x++ {
				a := uint32(m[k].Pix[y*coverRadius+x])
				i := out.PixOffset(p.X+x, p.Y+y)
				for j := 0; j < 4; j++ { // premultiplied: every channel scales with the coverage
					out.Pix[i+j] = uint8(uint32(out.Pix[i+j]) * a / 255)
				}
			}
		}
	}
	return out
}
