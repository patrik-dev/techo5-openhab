package radio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif" // logos may be GIF (first frame)
	_ "image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// Limits of station logos (spec "Logos laden"). A logo address is untrusted like a stream address:
// it is fetched only from the internet, small, quickly and in a plain image format, and its size is
// checked before it is decoded, so a hostile image can neither reach the home network nor fill the
// Show's memory. logoMaxSide is 1024 rather than the spec's 2048 (ruling P8-PF2): a decoded logo
// then takes at most 4 MB.
const (
	logoMaxBytes = 256 << 10
	logoTimeout  = 5 * time.Second
	logoMaxSide  = 1024
	LogoSize     = 160 // a cached logo is LogoSize×LogoSize pixels
	logoKeep     = 200
	logoRetry    = 24 * time.Hour

	logoFetches  = 2         // fetches at the same time
	logoInMemory = 32        // decoded logos kept in memory, least recently used dropped
	logoTouch    = time.Hour // a cached file's mtime is refreshed on use at most this often
	logoFileMax  = 1 << 20   // a cached file larger than this is not ours
	logoAccept   = "image/png, image/jpeg, image/gif"
)

var (
	errLogoFormat = errors.New("logo: not PNG, JPEG or GIF")
	errLogoSize   = errors.New("logo: picture too large or empty")
	errLogoBig    = errors.New("logo: answer over 256 KB")
)

// logoOptions are the cache's seams; zero values mean the real ones.
type logoOptions struct {
	client     *http.Client
	pol        policy
	now        func() time.Time
	timeout    time.Duration
	decodeHook func() // called right before a fetched picture is decoded (tests)
}

// Logos fetches station logos and keeps them scaled to LogoSize as PNG files in one folder (named by
// a hash of the address), at most logoKeep of them, the least recently used dropped first. A failed
// fetch leaves a ".miss" file and is not tried again for a day. Logos are never fetched while the
// caller waits in Get; the web page waits in PNG.
type Logos struct {
	dir string
	o   logoOptions

	ready    chan struct{}
	fetches  chan struct{} // semaphore: logoFetches
	decodeMu sync.Mutex    // one decode at a time
	trimMu   sync.Mutex

	mu       sync.Mutex
	mem      map[string]image.Image
	order    []string // keys in mem, most recently used last
	inflight map[string]*logoCall
	touched  map[string]time.Time // when a file's mtime was last refreshed
}

// logoCall is one fetch, shared by everyone asking for the same address while it runs.
type logoCall struct {
	done chan struct{}
	png  []byte
	ok   bool
}

// NewLogos keeps logos in dir, which is created (or set) 0700.
func NewLogos(dir string) (*Logos, error) {
	return newLogos(dir, logoOptions{})
}

func newLogos(dir string, o logoOptions) (*Logos, error) {
	if o.pol.url == nil || o.pol.addr == nil {
		o.pol = defaultPolicy
	}
	if o.client == nil {
		o.client = newClient(o.pol)
	}
	if o.now == nil {
		o.now = time.Now
	}
	if o.timeout <= 0 {
		o.timeout = logoTimeout
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	// Temporary files a crash left behind.
	if tmps, _ := filepath.Glob(filepath.Join(dir, ".*.tmp")); len(tmps) > 0 {
		for _, f := range tmps {
			os.Remove(f)
		}
	}
	return &Logos{
		dir:      dir,
		o:        o,
		ready:    make(chan struct{}, 1),
		fetches:  make(chan struct{}, logoFetches),
		mem:      make(map[string]image.Image),
		inflight: make(map[string]*logoCall),
		touched:  make(map[string]time.Time),
	}, nil
}

// Ready signals (buffered 1) after a logo was fetched, so a Get that answered false may be asked again.
func (l *Logos) Ready() <-chan struct{} { return l.ready }

// logoKey names the files of address u.
func logoKey(u string) string {
	h := sha256.Sum256([]byte(u))
	return hex.EncodeToString(h[:])
}

func (l *Logos) pngPath(key string) string  { return filepath.Join(l.dir, key+".png") }
func (l *Logos) missPath(key string) string { return filepath.Join(l.dir, key+".miss") }

// Get is the logo of u, LogoSize square, from memory or its file. It never waits for the network:
// a logo not cached is fetched in the background (unless it failed within the last day) and Get
// answers false; Ready signals when it arrived. The image is shared and must not be changed.
func (l *Logos) Get(u string) (image.Image, bool) {
	if u == "" {
		return nil, false
	}
	key := logoKey(u)
	l.mu.Lock()
	if img, ok := l.mem[key]; ok {
		l.use(key)
		l.mu.Unlock()
		l.touch(key)
		return img, true
	}
	l.mu.Unlock()
	if img, ok := l.readFile(key); ok {
		l.mu.Lock()
		l.remember(key, img)
		l.mu.Unlock()
		l.touch(key)
		return img, true
	}
	if l.missed(key) {
		return nil, false
	}
	l.start(u, key)
	return nil, false
}

// PNG is the logo of u as PNG bytes, from its file or fetched now (shared with a fetch already
// under way). It waits at most until ctx ends.
func (l *Logos) PNG(ctx context.Context, u string) ([]byte, bool) {
	if u == "" {
		return nil, false
	}
	key := logoKey(u)
	if b, ok := l.readPNG(key); ok {
		l.touch(key)
		return b, true
	}
	if l.missed(key) {
		return nil, false
	}
	c := l.start(u, key)
	select {
	case <-c.done:
		return c.png, c.ok
	case <-ctx.Done():
		return nil, false
	}
}

// start returns the fetch of u under way, starting one if there is none.
func (l *Logos) start(u, key string) *logoCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	if c, ok := l.inflight[key]; ok {
		return c
	}
	c := &logoCall{done: make(chan struct{})}
	l.inflight[key] = c
	safego.Go("radio logo", func() { l.run(u, key, c) })
	return c
}

// errLogoPanic: decoding or scaling a logo panicked (a bug, or a decoder tripped by a hostile file).
var errLogoPanic = errors.New("logo: decoding failed")

// run fetches one logo and ends its call; a panic in it counts as a failure, so the call still ends.
func (l *Logos) run(u, key string, c *logoCall) {
	var img image.Image
	var b []byte
	var err error
	if safego.Run("radio logo", func() { img, b, err = l.load(u) }) {
		img, b, err = nil, nil, errLogoPanic
	}
	if err == nil {
		err = writeAtomic(l.pngPath(key), b)
		if err == nil {
			os.Remove(l.missPath(key))
		}
	}
	l.mu.Lock()
	delete(l.inflight, key)
	if err == nil {
		l.remember(key, img)
		l.touched[key] = l.o.now()
	}
	l.mu.Unlock()
	if err != nil {
		slog.Info("radio: logo not loaded", "why", why(err))
		l.miss(key)
	} else {
		c.png, c.ok = b, true
	}
	l.trim()
	close(c.done)
	if err == nil {
		select {
		case l.ready <- struct{}{}:
		default:
		}
	}
}

// load fetches u and scales it: the image and its PNG encoding.
func (l *Logos) load(u string) (image.Image, []byte, error) {
	// The client checks redirects and dials; the first address is checked here, before any request.
	if !l.o.pol.url(u) {
		return nil, nil, errNotPublic
	}
	data, err := func() ([]byte, error) {
		l.fetches <- struct{}{}
		defer func() { <-l.fetches }()
		return l.fetch(u)
	}()
	if err != nil {
		return nil, nil, err
	}
	l.decodeMu.Lock()
	defer l.decodeMu.Unlock()
	src, err := l.decode(data)
	if err != nil {
		return nil, nil, err
	}
	img := contain(src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, nil, err
	}
	return img, buf.Bytes(), nil
}

// fetch reads u's body: status 200, at most logoMaxBytes, within the timeout.
func (l *Logos) fetch(u string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), l.o.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errNotPublic // an address that does not parse is not one to fetch
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", logoAccept)
	resp, err := l.o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("logo: answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, logoMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > logoMaxBytes {
		return nil, errLogoBig
	}
	return data, nil
}

// decode checks format and size from the header before decoding (a GIF: its first frame).
// Checking the format also keeps out decoders registered elsewhere in the program.
func (l *Logos) decode(data []byte) (image.Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errLogoFormat
	}
	switch format {
	case "png", "jpeg", "gif":
	default:
		return nil, errLogoFormat
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > logoMaxSide || cfg.Height > logoMaxSide {
		return nil, errLogoSize
	}
	if l.o.decodeHook != nil {
		l.o.decodeHook()
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errLogoFormat
	}
	if b := img.Bounds(); b.Dx() < 1 || b.Dy() < 1 || b.Dx() > logoMaxSide || b.Dy() > logoMaxSide {
		return nil, errLogoSize
	}
	return img, nil
}

// contain scales src to fit LogoSize×LogoSize, centered on transparency, keeping its proportions.
func contain(src image.Image) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, LogoSize, LogoSize))
	sb := src.Bounds()
	w, h := LogoSize, LogoSize
	if sb.Dx() > sb.Dy() {
		h = max(1, sb.Dy()*LogoSize/sb.Dx())
	} else if sb.Dy() > sb.Dx() {
		w = max(1, sb.Dx()*LogoSize/sb.Dy())
	}
	x, y := (LogoSize-w)/2, (LogoSize-h)/2
	xdraw.ApproxBiLinear.Scale(dst, image.Rect(x, y, x+w, y+h), src, sb, draw.Src, nil)
	return dst
}

// readPNG is the cached file of key, if it is one of ours.
func (l *Logos) readPNG(key string) ([]byte, bool) {
	f, err := os.Open(l.pngPath(key))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, logoFileMax+1))
	if err != nil || len(b) > logoFileMax {
		return nil, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "png" || cfg.Width != LogoSize || cfg.Height != LogoSize {
		return nil, false
	}
	return b, true
}

// readFile is the cached file of key decoded.
func (l *Logos) readFile(key string) (image.Image, bool) {
	b, ok := l.readPNG(key)
	if !ok {
		return nil, false
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	return img, true
}

// missed is whether key failed within the last day.
func (l *Logos) missed(key string) bool {
	fi, err := os.Stat(l.missPath(key))
	return err == nil && l.o.now().Sub(fi.ModTime()) < logoRetry
}

// miss records a failure of key, dated now.
func (l *Logos) miss(key string) {
	p := l.missPath(key)
	if err := writeAtomic(p, nil); err != nil {
		slog.Warn("radio: logo failure not recorded", "why", why(err))
		return
	}
	now := l.o.now()
	os.Chtimes(p, now, now)
}

// remember keeps img in memory as most recently used. Called with l.mu held.
func (l *Logos) remember(key string, img image.Image) {
	if _, ok := l.mem[key]; !ok {
		l.order = append(l.order, key)
	} else {
		l.use(key)
	}
	l.mem[key] = img
	for len(l.order) > logoInMemory {
		delete(l.mem, l.order[0])
		l.order = l.order[1:]
	}
}

// use moves key to the most recently used end. Called with l.mu held.
func (l *Logos) use(key string) {
	for i, k := range l.order {
		if k == key {
			copy(l.order[i:], l.order[i+1:])
			l.order[len(l.order)-1] = key
			return
		}
	}
}

// Touch marks the logo of u as used, as Get does when it serves it: for a logo shown from a copy in
// memory elsewhere, so page searches filling the folder do not trim it. It never fetches and touches
// a file at most once an hour.
func (l *Logos) Touch(u string) {
	if u == "" {
		return
	}
	l.touch(logoKey(u))
}

// touch refreshes the mtime of key's file, at most once an hour, so the folder is trimmed by use
// rather than by fetch (ruling P8-PF2): logos in sight stay while search hits come and go.
func (l *Logos) touch(key string) {
	now := l.o.now()
	l.mu.Lock()
	if t, ok := l.touched[key]; ok && now.Sub(t) < logoTouch {
		l.mu.Unlock()
		return
	}
	if len(l.touched) > 2*logoKeep {
		clear(l.touched)
	}
	l.touched[key] = now
	l.mu.Unlock()
	os.Chtimes(l.pngPath(key), now, now)
}

// trim removes the oldest files (by mtime) beyond logoKeep; failures count among them.
func (l *Logos) trim() {
	l.trimMu.Lock()
	defer l.trimMu.Unlock()
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, ".") || (!strings.HasSuffix(n, ".png") && !strings.HasSuffix(n, ".miss")) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{n, fi.ModTime()})
	}
	if len(files) <= logoKeep {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files[:len(files)-logoKeep] {
		os.Remove(filepath.Join(l.dir, f.name))
	}
}
